package api

import (
	"bytes"
	"container/list"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	stdpath "path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
	qrcode "github.com/skip2/go-qrcode"
)

const (
	prefMediaResume = "media.resume.v1"
	prefMediaMeta   = "media.meta.v1"

	maxMediaResumeItems      = 200
	maxMediaMetaItems        = 500
	subtitleMaxBytes         = 2 * 1024 * 1024
	maxSubtitleOffsetMs      = 60_000
	thumbMaxSourceBytes      = 20 * 1024 * 1024
	thumbPassThroughMaxBytes = 2 * 1024 * 1024
	videoThumbMaxSourceBytes = 4 * 1024 * 1024
	videoThumbFetchTimeout   = 10 * time.Second
	videoThumbMaxRedirects   = 3
	thumbMaxPixels           = 64_000_000
	thumbMaxDimension        = 16384
	thumbCacheMaxEntries     = 160
	thumbCacheMaxBytes       = 16 * 1024 * 1024
)

// videoThumbAllowLoopbackForTest 仅限单测覆盖以允许本地 httptest 回环桩；生产环境恒为 false 严格拦截 SSRF。
var videoThumbAllowLoopbackForTest = false

// videoThumbLookupIPFunc 默认使用标准库 DNS 解析；单测可注入可控 DNS 结果验证 SSRF 防护。
var videoThumbLookupIPFunc = func(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}

// videoThumbDialIPFunc 默认走 net.Dialer；单测可在 SSRF IP 校验放行后将公网目标路由至本地桩验证重定向防护。
var videoThumbDialIPFunc func(ctx context.Context, dialer *net.Dialer, network, ipStr, port string) (net.Conn, error)

var (
	srtCueTimeLineRE   = regexp.MustCompile(`^(\d{1,2}:)?\d{2}:\d{2}[.,]\d{3}\s*-->\s*(\d{1,2}:)?\d{2}:\d{2}[.,]\d{3}(.*)$`)
	srtCommaTimeRE     = regexp.MustCompile(`(\d{2}),(\d{3})`)
	srtIndexLineRE     = regexp.MustCompile(`^\d+$`)
	subtitleScriptRE   = regexp.MustCompile(`(?is)<\s*(script|style|iframe|svg|object|embed)\b[^>]*>.*?<\s*/\s*(script|style|iframe|svg|object|embed)\s*>`)
	subtitleHTMLTagRE  = regexp.MustCompile(`<[^>\n]{1,256}>`)
)

// DriveSubtitleTrackDTO 描述同目录自动发现的外挂字幕轨元数据。
type DriveSubtitleTrackDTO struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Ext   string `json:"ext"`
	Label string `json:"label"`
	Lang  string `json:"lang"`
}

// MediaResumeItem 描述单个视频/音频在 SQLite pref 中的断点续播记录。
type MediaResumeItem struct {
	DriveID     string  `json:"drive_id"`
	Path        string  `json:"path"`
	PositionSec float64 `json:"position_sec"`
	DurationSec float64 `json:"duration_sec"`
	PosterPath  string  `json:"poster_path,omitempty"`
	UpdatedAt   int64   `json:"updated_at"`
}

// MediaMetaItem 描述单个未加密视频的持久化时长、已看进度、完播状态与海报路径。
type MediaMetaItem struct {
	DriveID     string  `json:"drive_id"`
	Path        string  `json:"path"`
	PositionSec float64 `json:"position_sec"`
	DurationSec float64 `json:"duration_sec"`
	Completed   bool    `json:"completed"`
	PosterPath  string  `json:"poster_path,omitempty"`
	UpdatedAt   int64   `json:"updated_at"`
}

type thumbCacheEntry struct {
	key      string
	mimeType string
	data     []byte
}

type thumbLRUCache struct {
	maxEntries int
	maxBytes   int64
	usedBytes  int64
	ll         *list.List
	items      map[string]*list.Element
}

func newThumbLRUCache(maxEntries int, maxBytes int64) *thumbLRUCache {
	return &thumbLRUCache{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		ll:         list.New(),
		items:      make(map[string]*list.Element, maxEntries),
	}
}

func (c *thumbLRUCache) Get(key string) (mimeType string, data []byte, ok bool) {
	if c == nil {
		return "", nil, false
	}
	elem, exists := c.items[key]
	if !exists {
		return "", nil, false
	}
	c.ll.MoveToFront(elem)
	ent := elem.Value.(*thumbCacheEntry)
	return ent.mimeType, ent.data, true
}

func (c *thumbLRUCache) Put(key, mimeType string, data []byte) {
	if c == nil || len(data) == 0 || int64(len(data)) > c.maxBytes {
		return
	}
	if elem, exists := c.items[key]; exists {
		c.ll.MoveToFront(elem)
		old := elem.Value.(*thumbCacheEntry)
		c.usedBytes -= int64(len(old.data))
		old.mimeType = mimeType
		old.data = data
		c.usedBytes += int64(len(data))
		c.evictOverflow()
		return
	}
	entry := &thumbCacheEntry{key: key, mimeType: mimeType, data: data}
	elem := c.ll.PushFront(entry)
	c.items[key] = elem
	c.usedBytes += int64(len(data))
	c.evictOverflow()
}

func (c *thumbLRUCache) evictOverflow() {
	for c.ll.Len() > c.maxEntries || c.usedBytes > c.maxBytes {
		tail := c.ll.Back()
		if tail == nil {
			break
		}
		c.ll.Remove(tail)
		ent := tail.Value.(*thumbCacheEntry)
		delete(c.items, ent.key)
		c.usedBytes -= int64(len(ent.data))
	}
}

func (s *Server) getOrInitThumbCache() *thumbLRUCache {
	if s.thumbCache == nil {
		s.thumbCache = newThumbLRUCache(thumbCacheMaxEntries, thumbCacheMaxBytes)
	}
	return s.thumbCache
}

func validateDriveFileQueryPath(rawPath, emptyMsg string) (string, int, string) {
	trimmed := strings.TrimSpace(rawPath)
	if hasDotDotSegment(trimmed) {
		return "", http.StatusBadRequest, "禁止访问包含 .. 越界片段的路径"
	}
	relPath := normalizeBrowserVFSPath(trimmed)
	if relPath == "/" {
		return "", http.StatusBadRequest, emptyMsg
	}
	return relPath, 0, ""
}

func isSubtitleTrackMatch(videoStem, candFilename string) (ext string, ok bool) {
	ext = strings.ToLower(stdpath.Ext(strings.TrimSpace(candFilename)))
	if ext != ".srt" && ext != ".vtt" {
		return "", false
	}
	candStem := strings.TrimSuffix(candFilename, stdpath.Ext(candFilename))
	vLower := strings.ToLower(strings.TrimSpace(videoStem))
	cLower := strings.ToLower(strings.TrimSpace(candStem))
	if vLower == "" || cLower == "" {
		return "", false
	}
	if cLower == vLower {
		return ext, true
	}
	if !strings.HasPrefix(cLower, vLower) {
		return "", false
	}
	next := cLower[len(vLower)]
	return ext, next == '.' || next == '_' || next == '-'
}

func inferSubtitleMeta(videoStem, candFilename, ext string) (label string, lang string) {
	candStem := strings.TrimSuffix(candFilename, stdpath.Ext(candFilename))
	suffix := ""
	if len(candStem) > len(videoStem) {
		suffix = strings.TrimLeft(candStem[len(videoStem):], "._- ")
	}
	low := strings.ToLower(suffix)
	switch {
	case strings.Contains(low, "chs") || strings.Contains(low, "zh-cn") || strings.Contains(low, "sc") || low == "zh" || strings.Contains(low, "中文") || strings.Contains(low, "简"):
		return fmt.Sprintf("简体中文 (%s)", ext), "zh"
	case strings.Contains(low, "cht") || strings.Contains(low, "zh-tw") || strings.Contains(low, "tc") || strings.Contains(low, "繁"):
		return fmt.Sprintf("繁体中文 (%s)", ext), "zh-Hant"
	case low == "en" || strings.Contains(low, "eng") || strings.Contains(low, "english"):
		return fmt.Sprintf("English (%s)", ext), "en"
	case low == "ja" || low == "jp" || strings.Contains(low, "jpn"):
		return fmt.Sprintf("日本語 (%s)", ext), "ja"
	case low == "ko" || strings.Contains(low, "kor"):
		return fmt.Sprintf("한국어 (%s)", ext), "ko"
	case suffix != "":
		return fmt.Sprintf("%s (%s)", suffix, ext), "und"
	default:
		return fmt.Sprintf("默认外挂字幕 (%s)", ext), "und"
	}
}

func sanitizeSubtitleText(line string) string {
	cleaned := subtitleScriptRE.ReplaceAllString(line, "")
	cleaned = subtitleHTMLTagRE.ReplaceAllString(cleaned, "")
	cleaned = strings.ReplaceAll(cleaned, "<", "&lt;")
	cleaned = strings.ReplaceAll(cleaned, ">", "&gt;")
	return cleaned
}

// convertSubtitleToWebVTT 将 SRT/VTT 原文转为合法安全的 WebVTT（统一换行、剥离危险 HTML/脚本并将逗号毫秒转为点号）。
func convertSubtitleToWebVTT(raw []byte, isVTT bool) string {
	// 去除 UTF-8 BOM 与 NUL 字节。
	s := strings.TrimPrefix(string(raw), "\xEF\xBB\xBF")
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = subtitleScriptRE.ReplaceAllString(s, "")

	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines)+4)
	out = append(out, "WEBVTT", "")

	startIdx := 0
	if isVTT {
		for idx, ln := range lines {
			if strings.TrimSpace(ln) != "" {
				if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(ln)), "WEBVTT") {
					startIdx = idx + 1
				}
				break
			}
		}
	}

	atCueStart := true
	for i := startIdx; i < len(lines); i++ {
		rawLine := lines[i]
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			if len(out) > 0 && out[len(out)-1] != "" {
				out = append(out, "")
			}
			atCueStart = true
			continue
		}

		// 在 SRT/VTT cue 起始行检测并丢弃纯数字序号行（当下一行为时间轴时）。
		if atCueStart && srtIndexLineRE.MatchString(trimmed) && i+1 < len(lines) && srtCueTimeLineRE.MatchString(strings.TrimSpace(lines[i+1])) {
			continue
		}

		if srtCueTimeLineRE.MatchString(trimmed) {
			cueLine := srtCommaTimeRE.ReplaceAllString(trimmed, "$1.$2")
			out = append(out, cueLine)
			atCueStart = false
			continue
		}

		safeText := sanitizeSubtitleText(rawLine)
		if strings.TrimSpace(safeText) == "" {
			continue
		}
		out = append(out, safeText)
		atCueStart = false
	}

	return strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n"
}

func (s *Server) handleListDriveSubtitles(w http.ResponseWriter, r *http.Request, driveID string) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统未初始化")
		return
	}
	relPath, errCode, errMsg := validateDriveFileQueryPath(r.URL.Query().Get("path"), "请指定视频文件路径")
	if errMsg != "" {
		writeJSONError(w, errCode, errMsg)
		return
	}

	metaCtx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	if pool, isUnion, pErr := s.tryGetUnionPool(metaCtx, driveID); pErr != nil {
		writeJSONError(w, errs.HTTPStatus(pErr), pErr.Error())
		return
	} else if isUnion {
		s.handleListUnionDriveSubtitles(w, r, *pool, relPath)
		return
	}

	binding, _, _, err := s.ensureDriveVFSBinding(metaCtx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	parentRel := stdpath.Dir(relPath)
	parentVFS := joinDriveVFSPath(binding.Mount.VFSPath, parentRel)
	entries, err := s.cfg.VFS.List(metaCtx, parentVFS)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	videoBase := stdpath.Base(relPath)
	videoStem := strings.TrimSuffix(videoBase, stdpath.Ext(videoBase))
	tracks := make([]DriveSubtitleTrackDTO, 0, 4)

	for _, ent := range entries {
		if ent.IsDir {
			continue
		}
		ext, matched := isSubtitleTrackMatch(videoStem, ent.Name)
		if !matched {
			continue
		}
		label, lang := inferSubtitleMeta(videoStem, ent.Name, ext)
		subRel := stdpath.Join(parentRel, ent.Name)
		if !strings.HasPrefix(subRel, "/") {
			subRel = "/" + subRel
		}
		tracks = append(tracks, DriveSubtitleTrackDTO{
			Name:  ent.Name,
			Path:  subRel,
			Ext:   ext,
			Label: label,
			Lang:  lang,
		})
	}

	sort.Slice(tracks, func(i, j int) bool {
		if tracks[i].Ext != tracks[j].Ext {
			return tracks[i].Ext == ".vtt"
		}
		return strings.ToLower(tracks[i].Name) < strings.ToLower(tracks[j].Name)
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"tracks": tracks,
	})
}

func parseWebVTTTimestampMs(raw string) (int64, bool) {
	norm := strings.ReplaceAll(strings.TrimSpace(raw), ",", ".")
	dotParts := strings.Split(norm, ".")
	if len(dotParts) != 2 || len(dotParts[1]) != 3 {
		return 0, false
	}
	ms, err := strconv.ParseInt(dotParts[1], 10, 64)
	if err != nil || ms < 0 || ms > 999 {
		return 0, false
	}
	hms := strings.Split(dotParts[0], ":")
	var h, m, s int64
	switch len(hms) {
	case 2:
		m, err = strconv.ParseInt(hms[0], 10, 64)
		if err != nil {
			return 0, false
		}
		s, err = strconv.ParseInt(hms[1], 10, 64)
		if err != nil {
			return 0, false
		}
	case 3:
		h, err = strconv.ParseInt(hms[0], 10, 64)
		if err != nil {
			return 0, false
		}
		m, err = strconv.ParseInt(hms[1], 10, 64)
		if err != nil {
			return 0, false
		}
		s, err = strconv.ParseInt(hms[2], 10, 64)
		if err != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	if h < 0 || m < 0 || m > 59 || s < 0 || s > 59 {
		return 0, false
	}
	return ((h*60+m)*60+s)*1000 + ms, true
}

func formatWebVTTTimestampMs(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	h := ms / 3_600_000
	rem := ms % 3_600_000
	m := rem / 60_000
	rem %= 60_000
	s := rem / 1000
	milli := rem % 1000
	return fmt.Sprintf("%02d:%02d:%02d.%03d", h, m, s, milli)
}

func clampSubtitleOffsetMs(raw int) int {
	if raw < -maxSubtitleOffsetMs {
		return -maxSubtitleOffsetMs
	}
	if raw > maxSubtitleOffsetMs {
		return maxSubtitleOffsetMs
	}
	return raw
}

// shiftWebVTTTimestamps 平移 WebVTT 时间轴（支持 HH:MM:SS.mmm 与 MM:SS.mmm，保留 cue 样式后缀并夹紧至 >= 0）。
func shiftWebVTTTimestamps(vttBody string, offsetMs int) string {
	clamped := clampSubtitleOffsetMs(offsetMs)
	if clamped == 0 {
		return vttBody
	}
	lines := strings.Split(vttBody, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !srtCueTimeLineRE.MatchString(trimmed) {
			continue
		}
		arrowIdx := strings.Index(trimmed, "-->")
		if arrowIdx < 0 {
			continue
		}
		startStr := strings.TrimSpace(trimmed[:arrowIdx])
		right := strings.TrimSpace(trimmed[arrowIdx+3:])
		endStr := right
		suffix := ""
		if spIdx := strings.IndexAny(right, " \t"); spIdx >= 0 {
			endStr = right[:spIdx]
			suffix = right[spIdx:]
		}
		startMs, ok1 := parseWebVTTTimestampMs(startStr)
		endMs, ok2 := parseWebVTTTimestampMs(endStr)
		if !ok1 || !ok2 {
			continue
		}
		newStart := startMs + int64(clamped)
		if newStart < 0 {
			newStart = 0
		}
		newEnd := endMs + int64(clamped)
		if newEnd < newStart {
			newEnd = newStart
		}
		lines[i] = fmt.Sprintf("%s --> %s%s", formatWebVTTTimestampMs(newStart), formatWebVTTTimestampMs(newEnd), suffix)
	}
	return strings.Join(lines, "\n")
}

func (s *Server) handleServeDriveSubtitle(w http.ResponseWriter, r *http.Request, driveID string) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Cache-Control", "private, no-store")

	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统未初始化")
		return
	}
	relPath, errCode, errMsg := validateDriveFileQueryPath(r.URL.Query().Get("path"), "请指定字幕文件路径")
	if errMsg != "" {
		writeJSONError(w, errCode, errMsg)
		return
	}

	ext := strings.ToLower(stdpath.Ext(relPath))
	if ext != ".srt" && ext != ".vtt" {
		writeJSONError(w, http.StatusUnsupportedMediaType, "仅支持加载 .srt 或 .vtt 外挂字幕")
		return
	}

	metaCtx, metaCancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer metaCancel()

	_, fullVFSPath, err := s.resolveDriveReadFileVFS(metaCtx, driveID, relPath)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	ent, err := s.cfg.VFS.Stat(metaCtx, fullVFSPath)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if ent.IsDir {
		writeJSONError(w, http.StatusBadRequest, "字幕路径不能是文件夹")
		return
	}
	if ent.Size > subtitleMaxBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "字幕文件超过 2 MiB 安全上限")
		return
	}

	lk, _, err := s.cfg.VFS.ResolveLink(metaCtx, fullVFSPath, make(http.Header))
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if lk.ContentLength > subtitleMaxBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "字幕文件超过 2 MiB 安全上限")
		return
	}
	if lk.OpenRange == nil {
		writeJSONError(w, http.StatusNotImplemented, "当前网盘驱动不支持读取外挂字幕")
		return
	}

	streamCtx, streamCancel := context.WithCancel(r.Context())
	defer streamCancel()

	rc, err := lk.OpenRange(streamCtx, 0, subtitleMaxBytes+1)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	idleRC := guard.NewIdleTimeoutReadCloser(rc, streamCancel, "drive_subtitle", 30*time.Second)
	defer idleRC.Close()

	raw, rdErr := io.ReadAll(io.LimitReader(idleRC, subtitleMaxBytes+1))
	if rdErr != nil {
		writeJSONError(w, errs.HTTPStatus(rdErr), rdErr.Error())
		return
	}
	if int64(len(raw)) > subtitleMaxBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "字幕文件超过 2 MiB 安全上限")
		return
	}

	vttBody := convertSubtitleToWebVTT(raw, ext == ".vtt")
	if rawOffset := strings.TrimSpace(r.URL.Query().Get("offset_ms")); rawOffset != "" {
		if parsed, parseErr := strconv.Atoi(rawOffset); parseErr == nil {
			vttBody = shiftWebVTTTimestamps(vttBody, parsed)
		}
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, vttBody)
}

func (s *Server) loadMediaResumeListLocked(ctx context.Context) ([]MediaResumeItem, error) {
	if s.cfg.Store == nil {
		return nil, nil
	}
	raw, err := s.cfg.Store.GetPref(ctx, prefMediaResume)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	var items []MediaResumeItem
	if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
		return nil, nil
	}
	return items, nil
}

func (s *Server) saveMediaResumeListLocked(ctx context.Context, items []MediaResumeItem) error {
	if s.cfg.Store == nil {
		return nil
	}
	if len(items) > maxMediaResumeItems {
		items = items[:maxMediaResumeItems]
	}
	data, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return s.cfg.Store.SetPref(ctx, prefMediaResume, string(data))
}

func (s *Server) loadMediaMetaListLocked(ctx context.Context) ([]MediaMetaItem, error) {
	if s.cfg.Store == nil {
		return nil, nil
	}
	raw, err := s.cfg.Store.GetPref(ctx, prefMediaMeta)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	var items []MediaMetaItem
	if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
		return nil, nil
	}
	return items, nil
}

func (s *Server) saveMediaMetaListLocked(ctx context.Context, items []MediaMetaItem) error {
	if s.cfg.Store == nil {
		return nil
	}
	if len(items) > maxMediaMetaItems {
		items = items[:maxMediaMetaItems]
	}
	data, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return s.cfg.Store.SetPref(ctx, prefMediaMeta, string(data))
}

func mediaResumeKey(driveID, relPath string) string {
	return strings.TrimSpace(driveID) + ":" + normalizeBrowserVFSPath(relPath)
}

func (s *Server) handleGetMediaProgress(w http.ResponseWriter, r *http.Request) {
	driveID := strings.TrimSpace(r.URL.Query().Get("drive_id"))
	if driveID == "" {
		writeJSONError(w, http.StatusBadRequest, "drive_id 不能为空")
		return
	}
	relPath, errCode, errMsg := validateDriveFileQueryPath(r.URL.Query().Get("path"), "path 不能为空且不能为根目录")
	if errMsg != "" {
		writeJSONError(w, errCode, errMsg)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	targetKey := mediaResumeKey(driveID, relPath)
	s.mediaProgressMu.Lock()
	items, err := s.loadMediaResumeListLocked(ctx)
	s.mediaProgressMu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	for _, it := range items {
		if mediaResumeKey(it.DriveID, it.Path) == targetKey {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":           true,
				"drive_id":     driveID,
				"path":         relPath,
				"position_sec": it.PositionSec,
				"duration_sec": it.DurationSec,
				"updated_at":   it.UpdatedAt,
			})
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"drive_id":     driveID,
		"path":         relPath,
		"position_sec": 0,
		"duration_sec": 0,
		"updated_at":   0,
	})
}

// RecentMediaProgressItemDTO 描述「继续观看」列表中的单条未加密播放进度记录。
type RecentMediaProgressItemDTO struct {
	DriveID     string  `json:"drive_id"`
	DriveLabel  string  `json:"drive_label"`
	Path        string  `json:"path"`
	FileName    string  `json:"file_name"`
	PositionSec float64 `json:"position_sec"`
	DurationSec float64 `json:"duration_sec"`
	PosterPath  string  `json:"poster_path,omitempty"`
	UpdatedAt   int64   `json:"updated_at"`
}

func (s *Server) isDriveRelPathEncryptedLocal(ctx context.Context, driveID, relPath string) bool {
	if s.cfg.VFS == nil {
		return false
	}
	cleanRel := normalizeBrowserVFSPath(relPath)
	for _, b := range s.cfg.VFS.ListMounts() {
		if b.Mount.AccountID == driveID || b.Mount.ID == driveID {
			fullVFS := joinDriveVFSPath(b.Mount.VFSPath, cleanRel)
			if s.cfg.VFS.IsEncryptedPath(fullVFS) || s.isPathCryptConfiguredInStore(ctx, fullVFS) {
				return true
			}
		}
	}
	return false
}

func (s *Server) handleGetRecentMediaProgress(w http.ResponseWriter, r *http.Request) {
	limit := 20
	if rawLim := strings.TrimSpace(r.URL.Query().Get("limit")); rawLim != "" {
		if parsed, err := strconv.Atoi(rawLim); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > 50 {
		limit = 50
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	s.mediaProgressMu.Lock()
	items, err := s.loadMediaResumeListLocked(ctx)
	s.mediaProgressMu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	metaMap := s.buildQuickAccessDriveMetaMap(ctx)
	out := make([]RecentMediaProgressItemDTO, 0, min(limit, len(items)))
	for _, it := range items {
		dm, ok := metaMap[it.DriveID]
		if !ok {
			continue
		}
		if it.PositionSec < 3 {
			continue
		}
		if s.isDriveRelPathEncryptedLocal(ctx, it.DriveID, it.Path) {
			continue
		}
		cleanPath := normalizeBrowserVFSPath(it.Path)
		label := strings.TrimSpace(dm.Name)
		if label == "" {
			label = strings.TrimSpace(dm.Title)
		}
		if label == "" {
			label = it.DriveID
		}
		posterPath := strings.TrimSpace(it.PosterPath)
		if posterPath != "" && s.isDriveRelPathEncryptedLocal(ctx, it.DriveID, posterPath) {
			posterPath = ""
		}
		out = append(out, RecentMediaProgressItemDTO{
			DriveID:     it.DriveID,
			DriveLabel:  label,
			Path:        cleanPath,
			FileName:    stdpath.Base(cleanPath),
			PositionSec: it.PositionSec,
			DurationSec: it.DurationSec,
			PosterPath:  posterPath,
			UpdatedAt:   it.UpdatedAt,
		})
		if len(out) >= limit {
			break
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"items": out,
	})
}

func (s *Server) handleGetMediaMeta(w http.ResponseWriter, r *http.Request) {
	driveID := strings.TrimSpace(r.URL.Query().Get("drive_id"))
	if driveID == "" {
		writeJSONError(w, http.StatusBadRequest, "drive_id 不能为空")
		return
	}
	rawDir := strings.TrimSpace(r.URL.Query().Get("dir"))
	cleanDir := ""
	if rawDir != "" {
		if hasDotDotSegment(rawDir) {
			writeJSONError(w, http.StatusBadRequest, "禁止访问包含 .. 越界片段的路径")
			return
		}
		cleanDir = normalizeBrowserVFSPath(rawDir)
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	s.mediaProgressMu.Lock()
	items, err := s.loadMediaMetaListLocked(ctx)
	s.mediaProgressMu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	out := make([]MediaMetaItem, 0)
	for _, it := range items {
		if it.DriveID != driveID {
			continue
		}
		cleanPath := normalizeBrowserVFSPath(it.Path)
		if cleanDir != "" && stdpath.Dir(cleanPath) != cleanDir {
			continue
		}
		if s.isDriveRelPathEncryptedLocal(ctx, driveID, cleanPath) {
			continue
		}
		posterPath := strings.TrimSpace(it.PosterPath)
		if posterPath != "" && s.isDriveRelPathEncryptedLocal(ctx, driveID, posterPath) {
			posterPath = ""
		}
		out = append(out, MediaMetaItem{
			DriveID:     it.DriveID,
			Path:        cleanPath,
			PositionSec: it.PositionSec,
			DurationSec: it.DurationSec,
			Completed:   it.Completed,
			PosterPath:  posterPath,
			UpdatedAt:   it.UpdatedAt,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"items": out,
	})
}

func (s *Server) handleToolsQRPNG(w http.ResponseWriter, r *http.Request) {
	text := strings.TrimSpace(r.URL.Query().Get("text"))
	if text == "" {
		writeJSONError(w, http.StatusBadRequest, "text 参数不能为空")
		return
	}
	if len(text) > 512 {
		writeJSONError(w, http.StatusBadRequest, "text 参数过长（上限 512 字节）")
		return
	}
	pngBytes, err := qrcode.Encode(text, qrcode.Medium, 320)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "生成二维码失败: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(pngBytes)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pngBytes)
}

func (s *Server) handleSaveMediaProgress(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DriveID     string  `json:"drive_id"`
		Path        string  `json:"path"`
		PositionSec float64 `json:"position_sec"`
		DurationSec float64 `json:"duration_sec"`
		PosterPath  string  `json:"poster_path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "播放进度参数格式非法")
		return
	}
	driveID := strings.TrimSpace(req.DriveID)
	if driveID == "" {
		writeJSONError(w, http.StatusBadRequest, "drive_id 不能为空")
		return
	}
	relPath, errCode, errMsg := validateDriveFileQueryPath(req.Path, "path 不能为空且不能为根目录")
	if errMsg != "" {
		writeJSONError(w, errCode, errMsg)
		return
	}
	sanitizedPoster := ""
	if strings.TrimSpace(req.PosterPath) != "" {
		pRel, pCode, pMsg := validateDriveFileQueryPath(req.PosterPath, "poster_path 非法")
		if pMsg != "" {
			writeJSONError(w, pCode, pMsg)
			return
		}
		sanitizedPoster = pRel
	}
	if math.IsNaN(req.PositionSec) || math.IsInf(req.PositionSec, 0) || req.PositionSec < 0 {
		writeJSONError(w, http.StatusBadRequest, "position_sec 必须为非负有限数值")
		return
	}
	if math.IsNaN(req.DurationSec) || math.IsInf(req.DurationSec, 0) || req.DurationSec < 0 {
		writeJSONError(w, http.StatusBadRequest, "duration_sec 必须为非负有限数值")
		return
	}

	isFinished := (req.DurationSec > 30 && req.PositionSec >= req.DurationSec-5) ||
		(req.DurationSec > 0 && req.PositionSec/req.DurationSec >= 0.97)
	shouldClear := req.PositionSec < 3 || isFinished

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	if sanitizedPoster != "" && s.isDriveRelPathEncryptedLocal(ctx, driveID, sanitizedPoster) {
		sanitizedPoster = ""
	}
	pathEncrypted := s.isDriveRelPathEncryptedLocal(ctx, driveID, relPath)

	targetKey := mediaResumeKey(driveID, relPath)
	nowSec := time.Now().Unix()

	s.mediaProgressMu.Lock()
	defer s.mediaProgressMu.Unlock()

	existing, err := s.loadMediaResumeListLocked(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	next := make([]MediaResumeItem, 0, len(existing)+1)
	if !shouldClear {
		next = append(next, MediaResumeItem{
			DriveID:     driveID,
			Path:        relPath,
			PositionSec: math.Round(req.PositionSec*10) / 10,
			DurationSec: math.Round(req.DurationSec*10) / 10,
			PosterPath:  sanitizedPoster,
			UpdatedAt:   nowSec,
		})
	}
	for _, it := range existing {
		if mediaResumeKey(it.DriveID, it.Path) == targetKey {
			continue
		}
		next = append(next, it)
	}
	sort.SliceStable(next, func(i, j int) bool {
		return next[i].UpdatedAt > next[j].UpdatedAt
	})
	if len(next) > maxMediaResumeItems {
		next = next[:maxMediaResumeItems]
	}

	if err := s.saveMediaResumeListLocked(ctx, next); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if !pathEncrypted {
		metaExisting, mErr := s.loadMediaMetaListLocked(ctx)
		if mErr != nil {
			writeJSONError(w, http.StatusInternalServerError, mErr.Error())
			return
		}
		var prev *MediaMetaItem
		for i := range metaExisting {
			if mediaResumeKey(metaExisting[i].DriveID, metaExisting[i].Path) == targetKey {
				copyItem := metaExisting[i]
				prev = &copyItem
				break
			}
		}
		durSec := req.DurationSec
		if durSec == 0 && prev != nil {
			durSec = prev.DurationSec
		}
		durRounded := math.Round(durSec*10) / 10
		poster := sanitizedPoster
		if poster == "" && prev != nil && prev.PosterPath != "" && !s.isDriveRelPathEncryptedLocal(ctx, driveID, prev.PosterPath) {
			poster = prev.PosterPath
		}
		shouldUpsertMeta := true
		metaItem := MediaMetaItem{
			DriveID:     driveID,
			Path:        relPath,
			DurationSec: durRounded,
			PosterPath:  poster,
			UpdatedAt:   nowSec,
		}
		if isFinished {
			metaItem.Completed = true
			metaItem.PositionSec = durRounded
		} else if req.PositionSec < 3 {
			if prev == nil && req.DurationSec == 0 {
				shouldUpsertMeta = false
			} else {
				metaItem.Completed = false
				metaItem.PositionSec = 0
			}
		} else {
			metaItem.Completed = false
			metaItem.PositionSec = math.Round(req.PositionSec*10) / 10
		}
		if shouldUpsertMeta {
			metaNext := make([]MediaMetaItem, 0, len(metaExisting)+1)
			metaNext = append(metaNext, metaItem)
			for _, it := range metaExisting {
				if mediaResumeKey(it.DriveID, it.Path) == targetKey {
					continue
				}
				metaNext = append(metaNext, it)
			}
			sort.SliceStable(metaNext, func(i, j int) bool {
				return metaNext[i].UpdatedAt > metaNext[j].UpdatedAt
			})
			if len(metaNext) > maxMediaMetaItems {
				metaNext = metaNext[:maxMediaMetaItems]
			}
			if err := s.saveMediaMetaListLocked(ctx, metaNext); err != nil {
				writeJSONError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
	}

	if shouldClear {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"cleared":      true,
			"drive_id":     driveID,
			"path":         relPath,
			"position_sec": 0,
			"duration_sec": req.DurationSec,
			"updated_at":   nowSec,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"cleared":      false,
		"drive_id":     driveID,
		"path":         relPath,
		"position_sec": next[0].PositionSec,
		"duration_sec": next[0].DurationSec,
		"updated_at":   nowSec,
	})
}

func (s *Server) handleSaveDriveTextFile(w http.ResponseWriter, r *http.Request, driveID string) {
	start := time.Now()
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统未初始化")
		return
	}

	var req struct {
		Path            string `json:"path"`
		Content         string `json:"content"`
		ExpectedModTime int64  `json:"expected_mod_time"`
		ExpectedSize    *int64 `json:"expected_size"`
		Force           bool   `json:"force"`
	}
	const maxReqBody = previewMaxTextBytes + 128*1024
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, maxReqBody+1))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求内容失败")
		return
	}
	if int64(len(rawBody)) > maxReqBody {
		writeJSONError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("请求体超过在线编辑上限 (%d KiB)", previewMaxTextBytes/1024))
		return
	}
	if err := json.Unmarshal(rawBody, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "保存参数 JSON 格式非法")
		return
	}

	relPath, errCode, errMsg := validateDriveFileQueryPath(req.Path, "请指定具体的文件路径进行保存")
	if errMsg != "" {
		writeJSONError(w, errCode, errMsg)
		return
	}

	spec, allowed := classifyPreviewFile(stdpath.Base(relPath))
	if !allowed || spec.kind != "text" {
		writeJSONError(w, http.StatusUnsupportedMediaType, "该文件格式不支持在线文本保存（仅支持安全纯文本/Markdown/JSON/配置与代码文件）")
		return
	}
	if int64(len(req.Content)) > previewMaxTextBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("文本大小超出在线编辑上限 (%d KiB)", previewMaxTextBytes/1024))
		return
	}
	if strings.ContainsRune(req.Content, '\x00') || !utf8.ValidString(req.Content) {
		writeJSONError(w, http.StatusBadRequest, "文件内容包含非法 NUL 字节或非 UTF-8 编码")
		return
	}

	metaCtx, cancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer cancel()

	var (
		binding     vfs.MountBinding
		fullVFSPath string
	)
	if pool, isUnion, pErr := s.tryGetUnionPool(metaCtx, driveID); pErr != nil {
		writeJSONError(w, errs.HTTPStatus(pErr), pErr.Error())
		return
	} else if isUnion {
		_, ub, uFull, _, _, rErr := s.resolveUnionPoolEntryVFS(metaCtx, pool.ID, relPath)
		if rErr == nil {
			binding = ub
			fullVFSPath = uFull
		} else if errors.Is(rErr, errs.ErrNotFound) {
			target, fullTargetDir, stCode, errCode, errMsg := s.selectUnionWriteTargetForDir(metaCtx, *pool, stdpath.Dir(relPath))
			if stCode != 0 {
				writeJSONErrorWithCode(w, stCode, errCode, errMsg)
				return
			}
			var ok bool
			binding, ok = s.findMountBindingByVFSPath(target.Binding.MountVFSPath)
			if !ok {
				binding, _, _, err = s.ensureDriveVFSBinding(metaCtx, target.Binding.AccountID)
				if err != nil {
					writeAPIStatusError(w, err)
					return
				}
			}
			fullVFSPath = stdpath.Join(fullTargetDir, stdpath.Base(relPath))
		} else {
			writeAPIStatusError(w, rErr)
			return
		}
	} else {
		binding, _, _, err = s.ensureDriveVFSBinding(metaCtx, driveID)
		if err != nil {
			writeAPIStatusError(w, err)
			return
		}
		fullVFSPath = joinDriveVFSPath(binding.Mount.VFSPath, relPath)
	}
	if status, code, msg := s.checkVFSBindingPermission(metaCtx, binding, "create_file"); status != 0 {
		writeJSONErrorWithCode(w, status, code, msg)
		return
	}

	curEnt, statErr := s.cfg.VFS.Stat(metaCtx, fullVFSPath)
	if statErr == nil {
		if curEnt.IsDir {
			writeJSONError(w, http.StatusBadRequest, "目标路径是文件夹，无法保存为文本文件")
			return
		}
		if !req.Force {
			modChanged := req.ExpectedModTime > 0 && !curEnt.ModTime.IsZero() && curEnt.ModTime.Unix() != req.ExpectedModTime
			sizeChanged := req.ExpectedSize != nil && curEnt.Size != *req.ExpectedSize
			if modChanged || sizeChanged {
				writeJSON(w, http.StatusConflict, map[string]any{
					"error":            "远端文件已发生变更，为避免覆盖其他终端修改请先确认冲突",
					"code":             "conflict",
					"current_mod_time": curEnt.ModTime.Unix(),
					"current_size":     curEnt.Size,
				})
				return
			}
		}
	} else if !errors.Is(statErr, errs.ErrNotFound) {
		writeJSONError(w, errs.HTTPStatus(statErr), statErr.Error())
		return
	}

	// 同账号同云盘复用并发保护，避免同时提交多个覆写损坏文件。
	releaseSlot, slotErr := s.acquireDriveUploadSlot(r.Context(), binding.Mount.AccountID)
	if slotErr != nil {
		writeJSONError(w, http.StatusRequestTimeout, "请求已取消")
		return
	}
	defer releaseSlot()

	now := time.Now()
	putCtx, putCancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer putCancel()

	contentSize := int64(len(req.Content))
	err = s.cfg.VFS.PutStream(putCtx, fullVFSPath, strings.NewReader(req.Content), contentSize, now, true)
	s.RecordAuditEvent(binding.Mount.AccountID, "drives", "drive_save_text", relPath, time.Since(start), err, "")
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	outSize := contentSize
	outModTime := now.Unix()
	if updatedEnt, err := s.cfg.VFS.Stat(metaCtx, fullVFSPath); err == nil && !updatedEnt.IsDir {
		outSize = updatedEnt.Size
		if !updatedEnt.ModTime.IsZero() {
			outModTime = updatedEnt.ModTime.Unix()
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"path":     relPath,
		"size":     outSize,
		"mod_time": outModTime,
	})
}

func parseThumbnailWidth(raw string) int {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 256
	}
	v, err := strconv.Atoi(trimmed)
	if err != nil {
		return 256
	}
	if v < 96 {
		return 96
	}
	if v > 512 {
		return 512
	}
	return v
}

func resizeImageAspectFit(src image.Image, maxDim int) *image.RGBA {
	sb := src.Bounds()
	srcW := sb.Dx()
	srcH := sb.Dy()
	if srcW <= 0 || srcH <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}

	dstW, dstH := srcW, srcH
	if srcW >= srcH && srcW > maxDim {
		dstW = maxDim
		dstH = max(1, (srcH*maxDim+srcW/2)/srcW)
	} else if srcH > srcW && srcH > maxDim {
		dstH = maxDim
		dstW = max(1, (srcW*maxDim+srcH/2)/srcH)
	}

	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	// 先铺不透明浅灰底，保证带 Alpha 透明通道的 PNG 转为 JPEG 后观感干净一致。
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.RGBA{R: 248, G: 250, B: 252, A: 255}), image.Point{}, draw.Src)

	if dstW == srcW && dstH == srcH {
		draw.Draw(dst, dst.Bounds(), src, sb.Min, draw.Over)
		return dst
	}

	xScale := float64(srcW) / float64(dstW)
	yScale := float64(srcH) / float64(dstH)

	for dy := 0; dy < dstH; dy++ {
		syF := (float64(dy)+0.5)*yScale - 0.5
		if syF < 0 {
			syF = 0
		}
		y0 := int(math.Floor(syF))
		y1 := y0 + 1
		if y0 >= srcH-1 {
			y0 = srcH - 1
			y1 = srcH - 1
		}
		wy := syF - float64(y0)

		for dx := 0; dx < dstW; dx++ {
			sxF := (float64(dx)+0.5)*xScale - 0.5
			if sxF < 0 {
				sxF = 0
			}
			x0 := int(math.Floor(sxF))
			x1 := x0 + 1
			if x0 >= srcW-1 {
				x0 = srcW - 1
				x1 = srcW - 1
			}
			wx := sxF - float64(x0)

			c00 := compositeOverWhite(src.At(sb.Min.X+x0, sb.Min.Y+y0))
			c10 := compositeOverWhite(src.At(sb.Min.X+x1, sb.Min.Y+y0))
			c01 := compositeOverWhite(src.At(sb.Min.X+x0, sb.Min.Y+y1))
			c11 := compositeOverWhite(src.At(sb.Min.X+x1, sb.Min.Y+y1))

			r := bilinearChan(c00.R, c10.R, c01.R, c11.R, wx, wy)
			g := bilinearChan(c00.G, c10.G, c01.G, c11.G, wx, wy)
			b := bilinearChan(c00.B, c10.B, c01.B, c11.B, wx, wy)
			dst.SetRGBA(dx, dy, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return dst
}

func compositeOverWhite(c color.Color) color.RGBA {
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	if n.A == 255 {
		return color.RGBA{R: n.R, G: n.G, B: n.B, A: 255}
	}
	alpha := uint32(n.A)
	inv := 255 - alpha
	r := uint8((uint32(n.R)*alpha + 248*inv + 127) / 255)
	g := uint8((uint32(n.G)*alpha + 250*inv + 127) / 255)
	b := uint8((uint32(n.B)*alpha + 252*inv + 127) / 255)
	return color.RGBA{R: r, G: g, B: b, A: 255}
}

func bilinearChan(v00, v10, v01, v11 uint8, wx, wy float64) uint8 {
	top := float64(v00)*(1-wx) + float64(v10)*wx
	bot := float64(v01)*(1-wx) + float64(v11)*wx
	val := top*(1-wy) + bot*wy
	if val < 0 {
		return 0
	}
	if val > 255 {
		return 255
	}
	return uint8(math.Round(val))
}

func encodeJPEGThumbnail(raw []byte, targetW int) ([]byte, string, int, string) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, "", http.StatusUnsupportedMediaType, "无法识别的图片格式，已跳过缩略图生成"
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > thumbMaxDimension || cfg.Height > thumbMaxDimension || int64(cfg.Width)*int64(cfg.Height) > thumbMaxPixels {
		return nil, "", http.StatusRequestEntityTooLarge, "图片分辨率超出缩略图安全解码上限"
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, "", http.StatusUnsupportedMediaType, "图片解码失败，已跳过缩略图生成"
	}
	resized := resizeImageAspectFit(img, targetW)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, resized, &jpeg.Options{Quality: 82}); err != nil {
		return nil, "", http.StatusInternalServerError, "编码缩略图失败"
	}
	return buf.Bytes(), "image/jpeg", 0, ""
}

func isVideoThumbnailFile(filename string) bool {
	ext := strings.ToLower(stdpath.Ext(strings.TrimSpace(filename)))
	switch ext {
	case ".mp4", ".mkv", ".mov", ".webm", ".avi", ".m4v", ".ts", ".m2ts", ".flv", ".wmv", ".rmvb", ".3gp", ".mpg", ".mpeg":
		return true
	default:
		return false
	}
}

func isBlockedVideoThumbIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if videoThumbAllowLoopbackForTest && ip.IsLoopback() {
		return false
	}
	if ip.IsMulticast() {
		return true
	}
	return isBlockedUpdateIP(ip)
}

func validateVideoThumbURL(rawURL string) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || len(trimmed) > 2048 {
		return nil, errors.New("缩略图地址为空或过长")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u == nil {
		return nil, errors.New("缩略图地址格式非法")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, errors.New("仅允许 http/https 缩略图地址")
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return nil, errors.New("缩略图地址缺少主机名")
	}
	if !videoThumbAllowLoopbackForTest && strings.EqualFold(host, "localhost") {
		return nil, errors.New("拒绝访问回环缩略图地址")
	}
	if ip := net.ParseIP(host); ip != nil && isBlockedVideoThumbIP(ip) {
		return nil, errors.New("拒绝访问受禁内网或回环缩略图地址")
	}
	return u, nil
}

func buildVideoThumbHTTPClient() *http.Client {
	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 15 * time.Second,
	}
	tr := &http.Transport{
		Proxy:                 nil,
		MaxIdleConns:          8,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   6 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := videoThumbLookupIPFunc(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if isBlockedVideoThumbIP(ip) {
					return nil, errs.WrapWithDetail(errs.ErrOutboundBlocked, "video_thumb", "http", "ssrf_blocked", "缩略图目标解析到受禁地址", nil)
				}
			}
			var lastErr error
			for _, ip := range ips {
				var (
					conn net.Conn
					dErr error
				)
				if videoThumbDialIPFunc != nil {
					conn, dErr = videoThumbDialIPFunc(ctx, dialer, network, ip.String(), port)
				} else {
					conn, dErr = dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				}
				if dErr == nil {
					return conn, nil
				}
				lastErr = dErr
			}
			if lastErr == nil {
				lastErr = errors.New("未解析到可用缩略图目标 IP")
			}
			return nil, lastErr
		},
	}
	return &http.Client{
		Transport: tr,
		Timeout:   videoThumbFetchTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= videoThumbMaxRedirects {
				return errors.New("缩略图重定向次数超过安全上限")
			}
			_, err := validateVideoThumbURL(req.URL.String())
			return err
		},
	}
}

func looksLikeWebP(raw []byte) bool {
	return len(raw) >= 12 && bytes.Equal(raw[:4], []byte("RIFF")) && bytes.Equal(raw[8:12], []byte("WEBP"))
}

func checkThumbDimensions(w, h int) (int, string) {
	if w <= 0 || h <= 0 {
		return http.StatusUnsupportedMediaType, "非法图片尺寸，已跳过缩略图处理"
	}
	if w > thumbMaxDimension || h > thumbMaxDimension || int64(w)*int64(h) > thumbMaxPixels {
		return http.StatusRequestEntityTooLarge, "图片分辨率超出缩略图安全解码上限"
	}
	return 0, ""
}

func parseWebPVP8Dimensions(payload []byte) (int, int, bool) {
	// RFC 6386 VP8 关键帧头至少 10 字节：3B frame tag（bit0==0 为关键帧）+ 3B 起始码 9d 01 2a + 2B 宽 + 2B 高。
	if len(payload) < 10 {
		return 0, 0, false
	}
	if payload[0]&0x01 != 0 {
		return 0, 0, false
	}
	if payload[3] != 0x9d || payload[4] != 0x01 || payload[5] != 0x2a {
		return 0, 0, false
	}
	w := int(binary.LittleEndian.Uint16(payload[6:8]) & 0x3FFF)
	h := int(binary.LittleEndian.Uint16(payload[8:10]) & 0x3FFF)
	return w, h, w > 0 && h > 0
}

func parseWebPVP8LDimensions(payload []byte) (int, int, bool) {
	// VP8L 无损流头至少 5 字节：0x2F 签名 + 32 位位域（14 位宽-1 | 14 位高-1 | 1 位 alpha | 3 位版本==0）。
	if len(payload) < 5 || payload[0] != 0x2F {
		return 0, 0, false
	}
	bits := binary.LittleEndian.Uint32(payload[1:5])
	if (bits>>29)&0x07 != 0 {
		return 0, 0, false
	}
	w := int(bits&0x3FFF) + 1
	h := int((bits>>14)&0x3FFF) + 1
	return w, h, w > 0 && h > 0
}

// parseAndValidateStaticWebP 使用纯标准库解析 RIFF WebP 容器头（VP8 / VP8L / VP8X），
// 拒绝畸形容器、动画 WebP（VP8X 0x02 动画位或 ANIM/ANMF 块）及超出服务端像素上限的图片。
func parseAndValidateStaticWebP(raw []byte) (int, int, int, string) {
	if len(raw) < 20 || !looksLikeWebP(raw) {
		return 0, 0, http.StatusUnsupportedMediaType, "非法或残缺的 WebP 文件头"
	}
	riffSize := int64(binary.LittleEndian.Uint32(raw[4:8]))
	containerEnd := riffSize + 8
	if riffSize < 12 || containerEnd > int64(len(raw)) {
		return 0, 0, http.StatusUnsupportedMediaType, "WebP RIFF 容器长度非法"
	}

	chunkID := string(raw[12:16])
	chunkSize := int64(binary.LittleEndian.Uint32(raw[16:20]))
	if chunkSize <= 0 || 20+chunkSize > containerEnd {
		return 0, 0, http.StatusUnsupportedMediaType, "WebP 首块长度越界"
	}
	payload := raw[20 : 20+chunkSize]

	switch chunkID {
	case "VP8 ":
		w, h, ok := parseWebPVP8Dimensions(payload)
		if !ok {
			return 0, 0, http.StatusUnsupportedMediaType, "无法解析 WebP VP8 关键帧头"
		}
		if st, msg := checkThumbDimensions(w, h); st != 0 {
			return w, h, st, msg
		}
		return w, h, 0, ""

	case "VP8L":
		w, h, ok := parseWebPVP8LDimensions(payload)
		if !ok {
			return 0, 0, http.StatusUnsupportedMediaType, "无法解析 WebP VP8L 无损帧头"
		}
		if st, msg := checkThumbDimensions(w, h); st != 0 {
			return w, h, st, msg
		}
		return w, h, 0, ""

	case "VP8X":
		if chunkSize != 10 {
			return 0, 0, http.StatusUnsupportedMediaType, "WebP VP8X 扩展头长度非法"
		}
		flags := payload[0]
		if flags&0x02 != 0 {
			return 0, 0, http.StatusUnsupportedMediaType, "暂不支持动画 WebP 缩略图"
		}
		w := (int(payload[4]) | int(payload[5])<<8 | int(payload[6])<<16) + 1
		h := (int(payload[7]) | int(payload[8])<<8 | int(payload[9])<<16) + 1
		if st, msg := checkThumbDimensions(w, h); st != 0 {
			return w, h, st, msg
		}

		// 继续扫描后续 RIFF 子块，拦截隐藏 ANIM/ANMF 动画块或尺寸伪造的 VP8/VP8L 子块。
		offset := int64(20) + chunkSize + (chunkSize & 1)
		for offset+8 <= containerEnd {
			subID := string(raw[offset : offset+4])
			subSize := int64(binary.LittleEndian.Uint32(raw[offset+4 : offset+8]))
			if subSize < 0 || offset+8+subSize > containerEnd {
				return 0, 0, http.StatusUnsupportedMediaType, "WebP 扩展子块长度越界"
			}
			subPayload := raw[offset+8 : offset+8+subSize]
			switch subID {
			case "ANIM", "ANMF":
				return 0, 0, http.StatusUnsupportedMediaType, "暂不支持动画 WebP 缩略图"
			case "VP8 ":
				sw, sh, ok := parseWebPVP8Dimensions(subPayload)
				if !ok {
					return 0, 0, http.StatusUnsupportedMediaType, "WebP VP8X 内嵌 VP8 帧头非法"
				}
				if st, msg := checkThumbDimensions(sw, sh); st != 0 {
					return sw, sh, st, msg
				}
			case "VP8L":
				sw, sh, ok := parseWebPVP8LDimensions(subPayload)
				if !ok {
					return 0, 0, http.StatusUnsupportedMediaType, "WebP VP8X 内嵌 VP8L 帧头非法"
				}
				if st, msg := checkThumbDimensions(sw, sh); st != 0 {
					return sw, sh, st, msg
				}
			}
			offset += 8 + subSize + (subSize & 1)
		}
		return w, h, 0, ""

	default:
		return 0, 0, http.StatusUnsupportedMediaType, "不支持的 WebP 容器块类型"
	}
}

func encodeProxyThumbBytes(raw []byte, targetW int) ([]byte, string, int, string, bool) {
	if len(raw) == 0 {
		return nil, "", http.StatusNotFound, "空缩略图内容", false
	}
	sniff := raw[:min(512, len(raw))]
	if looksLikeScriptableMarkup(sniff) {
		return nil, "", http.StatusUnsupportedMediaType, "安全拦截：禁止脚本或 SVG 标记", false
	}
	if looksLikeWebP(raw) {
		if _, _, st, msg := parseAndValidateStaticWebP(raw); st != 0 {
			return nil, "", st, msg, true
		}
		if int64(len(raw)) > thumbPassThroughMaxBytes {
			return nil, "", http.StatusRequestEntityTooLarge, "WebP 缩略图超出 2 MiB 安全透传上限", true
		}
		return raw, "image/webp", 0, "", false
	}
	outBytes, outMime, encCode, encErr := encodeJPEGThumbnail(raw, targetW)
	if encCode == 0 && len(outBytes) > 0 {
		return outBytes, outMime, 0, "", false
	}
	return nil, "", encCode, encErr, false
}

func (s *Server) fetchUpstreamVideoThumb(ctx context.Context, rawURL string, targetW int) ([]byte, string, int, string, bool) {
	parsedURL, err := validateVideoThumbURL(rawURL)
	if err != nil {
		return nil, "", 0, "", false
	}
	fetchCtx, cancel := context.WithTimeout(ctx, videoThumbFetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return nil, "", 0, "", false
	}
	req.Header.Set("Accept", "image/jpeg,image/png,image/webp,image/*;q=0.8")

	resp, err := buildVideoThumbHTTPClient().Do(req)
	if err != nil {
		return nil, "", 0, "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", 0, "", false
	}
	if resp.ContentLength > videoThumbMaxSourceBytes {
		return nil, "", http.StatusRequestEntityTooLarge, "上游视频缩略图超过体积上限", false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, videoThumbMaxSourceBytes+1))
	if err != nil || len(raw) == 0 {
		return nil, "", 0, "", false
	}
	if int64(len(raw)) > videoThumbMaxSourceBytes {
		return nil, "", http.StatusRequestEntityTooLarge, "上游视频缩略图超过体积上限", false
	}
	return encodeProxyThumbBytes(raw, targetW)
}

func selectSiblingPosterEntry(videoBase string, entries []driver.Entry) (driver.Entry, bool) {
	videoStem := strings.ToLower(strings.TrimSuffix(videoBase, stdpath.Ext(videoBase)))
	bestScore := 0
	var best driver.Entry
	for _, ent := range entries {
		if ent.IsDir || ent.Size <= 0 || ent.Size > thumbMaxSourceBytes {
			continue
		}
		ext := strings.ToLower(stdpath.Ext(ent.Name))
		if ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".webp" {
			continue
		}
		nameLower := strings.ToLower(ent.Name)
		stemLower := strings.TrimSuffix(nameLower, ext)
		score := 0
		switch {
		case videoStem != "" && stemLower == videoStem:
			score = 100
		case videoStem != "" && (stemLower == videoStem+"-poster" || stemLower == videoStem+"_poster" || stemLower == videoStem+".poster"):
			score = 90
		case stemLower == "poster":
			score = 70
		case stemLower == "cover":
			score = 60
		case stemLower == "folder":
			score = 50
		}
		if score > bestScore {
			bestScore = score
			best = ent
		}
	}
	return best, bestScore > 0
}

func (s *Server) fetchSiblingPosterThumb(ctx context.Context, fullVideoVFSPath string, targetW int) ([]byte, string, int, string, bool) {
	parentVFS := stdpath.Dir(fullVideoVFSPath)
	if parentVFS == "" || parentVFS == "." {
		return nil, "", 0, "", false
	}
	listCtx, cancel := context.WithTimeout(ctx, vfsMetaOpTimeout)
	defer cancel()
	entries, err := s.cfg.VFS.List(listCtx, parentVFS)
	if err != nil || len(entries) == 0 {
		return nil, "", 0, "", false
	}
	poster, found := selectSiblingPosterEntry(stdpath.Base(fullVideoVFSPath), entries)
	if !found {
		return nil, "", 0, "", false
	}
	posterVFS := poster.Path
	if posterVFS == "" {
		posterVFS = stdpath.Join(parentVFS, poster.Name)
	}
	if s.cfg.VFS.IsEncryptedPath(posterVFS) || s.isPathCryptConfiguredInStore(listCtx, posterVFS) {
		return nil, "", 0, "", false
	}

	lk, _, err := s.cfg.VFS.ResolveLink(listCtx, posterVFS, make(http.Header))
	if err != nil || lk == nil || lk.OpenRange == nil || lk.ContentLength > thumbMaxSourceBytes {
		return nil, "", 0, "", false
	}
	streamCtx, streamCancel := context.WithCancel(ctx)
	defer streamCancel()
	rc, err := lk.OpenRange(streamCtx, 0, thumbMaxSourceBytes+1)
	if err != nil {
		return nil, "", 0, "", false
	}
	idleRC := guard.NewIdleTimeoutReadCloser(rc, streamCancel, "video_poster_thumb", 15*time.Second)
	defer idleRC.Close()

	raw, rdErr := io.ReadAll(io.LimitReader(idleRC, thumbMaxSourceBytes+1))
	if rdErr != nil || len(raw) == 0 || int64(len(raw)) > thumbMaxSourceBytes {
		return nil, "", 0, "", false
	}
	return encodeProxyThumbBytes(raw, targetW)
}

func (s *Server) handleVideoThumbnail(w http.ResponseWriter, r *http.Request, driveID, relPath string, targetW int) {
	metaCtx, metaCancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer metaCancel()

	_, fullVFSPath, err := s.resolveDriveReadFileVFS(metaCtx, driveID, relPath)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	// 严格遵守 D-020：加密盘/局部加密路径绝不拉取上游视频缩略图或同目录海报。
	if s.cfg.VFS.IsEncryptedPath(fullVFSPath) ||
		s.isPathCryptConfiguredInStore(metaCtx, fullVFSPath) ||
		s.isDriveRelPathEncryptedLocal(metaCtx, driveID, relPath) {
		writeJSONErrorWithCode(w, http.StatusForbidden, "crypt_video_thumb_blocked", "加密目录禁止拉取上游视频缩略图")
		return
	}

	ent, err := s.cfg.VFS.Stat(metaCtx, fullVFSPath)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if ent.IsDir {
		writeJSONError(w, http.StatusBadRequest, "不能为文件夹生成缩略图")
		return
	}

	cacheKey := fmt.Sprintf("vthumb|%s|%s|%d|%d|%d", driveID, relPath, ent.ModTime.Unix(), ent.Size, targetW)
	s.thumbCacheMu.Lock()
	cachedMime, cachedBytes, hit := s.getOrInitThumbCache().Get(cacheKey)
	s.thumbCacheMu.Unlock()
	if hit {
		w.Header().Set("Content-Type", cachedMime)
		w.Header().Set("X-RockPan-Thumb-Cache", "HIT")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(cachedBytes)
		return
	}

	var (
		outBytes       []byte
		outMime        string
		rejectStatus   int
		rejectMsg      string
		hasWebPReject  bool
	)
	if strings.TrimSpace(ent.ThumbURL) != "" {
		b, m, st, msg, webpRejected := s.fetchUpstreamVideoThumb(r.Context(), ent.ThumbURL, targetW)
		if st == 0 && len(b) > 0 {
			outBytes, outMime = b, m
		} else if webpRejected {
			rejectStatus, rejectMsg, hasWebPReject = st, msg, true
		}
	}
	if len(outBytes) == 0 {
		b, m, st, msg, webpRejected := s.fetchSiblingPosterThumb(r.Context(), fullVFSPath, targetW)
		if st == 0 && len(b) > 0 {
			outBytes, outMime = b, m
		} else if webpRejected && !hasWebPReject {
			rejectStatus, rejectMsg, hasWebPReject = st, msg, true
		}
	}
	if len(outBytes) == 0 {
		if hasWebPReject && (rejectStatus == http.StatusUnsupportedMediaType || rejectStatus == http.StatusRequestEntityTooLarge) {
			writeJSONError(w, rejectStatus, rejectMsg)
			return
		}
		writeJSONError(w, http.StatusNotFound, "该视频暂无可用封面缩略图")
		return
	}

	s.thumbCacheMu.Lock()
	s.getOrInitThumbCache().Put(cacheKey, outMime, outBytes)
	s.thumbCacheMu.Unlock()

	w.Header().Set("Content-Type", outMime)
	w.Header().Set("X-RockPan-Thumb-Cache", "MISS")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(outBytes)
}

func (s *Server) handleDriveThumbnail(w http.ResponseWriter, r *http.Request, driveID string) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Cache-Control", "private, max-age=300")

	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统未初始化")
		return
	}
	relPath, errCode, errMsg := validateDriveFileQueryPath(r.URL.Query().Get("path"), "请指定图片或视频文件路径")
	if errMsg != "" {
		writeJSONError(w, errCode, errMsg)
		return
	}

	base := stdpath.Base(relPath)
	targetW := parseThumbnailWidth(r.URL.Query().Get("w"))
	if isVideoThumbnailFile(base) {
		s.handleVideoThumbnail(w, r, driveID, relPath, targetW)
		return
	}

	spec, allowed := classifyPreviewFile(base)
	if !allowed || spec.kind != "image" {
		writeJSONError(w, http.StatusUnsupportedMediaType, "该文件格式不支持缩略图生成")
		return
	}

	metaCtx, metaCancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer metaCancel()

	_, fullVFSPath, err := s.resolveDriveReadFileVFS(metaCtx, driveID, relPath)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	ent, err := s.cfg.VFS.Stat(metaCtx, fullVFSPath)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if ent.IsDir {
		writeJSONError(w, http.StatusBadRequest, "不能为文件夹生成缩略图")
		return
	}
	if ent.Size == 0 {
		writeJSONError(w, http.StatusNotFound, "空图片文件无缩略图")
		return
	}
	if ent.Size > thumbMaxSourceBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "原图超过 20 MiB 缩略图处理上限")
		return
	}

	cacheKey := fmt.Sprintf("%s|%s|%d|%d|%d", driveID, relPath, ent.ModTime.Unix(), ent.Size, targetW)
	s.thumbCacheMu.Lock()
	cachedMime, cachedBytes, hit := s.getOrInitThumbCache().Get(cacheKey)
	s.thumbCacheMu.Unlock()
	if hit {
		w.Header().Set("Content-Type", cachedMime)
		w.Header().Set("X-RockPan-Thumb-Cache", "HIT")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(cachedBytes)
		return
	}

	lk, _, err := s.cfg.VFS.ResolveLink(metaCtx, fullVFSPath, make(http.Header))
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if lk.ContentLength > thumbMaxSourceBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "原图超过 20 MiB 缩略图处理上限")
		return
	}
	if lk.OpenRange == nil {
		writeJSONError(w, http.StatusNotImplemented, "当前驱动不支持读取图片缩略图")
		return
	}

	streamCtx, streamCancel := context.WithCancel(r.Context())
	defer streamCancel()

	rc, err := lk.OpenRange(streamCtx, 0, thumbMaxSourceBytes+1)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	idleRC := guard.NewIdleTimeoutReadCloser(rc, streamCancel, "drive_thumb", 30*time.Second)
	defer idleRC.Close()

	raw, rdErr := io.ReadAll(io.LimitReader(idleRC, thumbMaxSourceBytes+1))
	if rdErr != nil {
		writeJSONError(w, errs.HTTPStatus(rdErr), rdErr.Error())
		return
	}
	if int64(len(raw)) > thumbMaxSourceBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "原图超过 20 MiB 缩略图处理上限")
		return
	}
	if len(raw) == 0 {
		writeJSONError(w, http.StatusNotFound, "空图片文件无缩略图")
		return
	}
	sniff := raw[:min(512, len(raw))]
	if looksLikeScriptableMarkup(sniff) {
		writeJSONError(w, http.StatusUnsupportedMediaType, "安全拦截：文件内容为可疑脚本或 SVG 标记")
		return
	}

	ext := strings.ToLower(stdpath.Ext(base))
	var (
		outBytes []byte
		outMime  string
	)
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif":
		var encCode int
		var encErr string
		outBytes, outMime, encCode, encErr = encodeJPEGThumbnail(raw, targetW)
		if encCode != 0 {
			writeJSONError(w, encCode, encErr)
			return
		}
	case ".webp":
		if _, _, st, msg := parseAndValidateStaticWebP(raw); st != 0 {
			writeJSONError(w, st, msg)
			return
		}
		if int64(len(raw)) > thumbPassThroughMaxBytes {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "WebP 图片超过 2 MiB 缩略图安全透传上限")
			return
		}
		outBytes = raw
		outMime = "image/webp"
	default:
		if looksLikeWebP(raw) {
			if _, _, st, msg := parseAndValidateStaticWebP(raw); st != 0 {
				writeJSONError(w, st, msg)
				return
			}
			if int64(len(raw)) > thumbPassThroughMaxBytes {
				writeJSONError(w, http.StatusRequestEntityTooLarge, "WebP 图片超过 2 MiB 缩略图安全透传上限")
				return
			}
			outBytes = raw
			outMime = "image/webp"
		} else {
			if int64(len(raw)) > thumbPassThroughMaxBytes {
				writeJSONError(w, http.StatusUnsupportedMediaType, "该拓展格式大图暂不直传缩略图")
				return
			}
			outBytes = raw
			outMime = spec.mimeType
		}
	}

	s.thumbCacheMu.Lock()
	s.getOrInitThumbCache().Put(cacheKey, outMime, outBytes)
	s.thumbCacheMu.Unlock()

	w.Header().Set("Content-Type", outMime)
	w.Header().Set("X-RockPan-Thumb-Cache", "MISS")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(outBytes)
}

var _ = driver.Entry{}
var _ = store.Account{}
