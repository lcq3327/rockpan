package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	stdpath "path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lcq3327/rockpan/core/dlna"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/gw"
)

const (
	dlnaDiscoverTimeout = 2500 * time.Millisecond
	dlnaStreamTTL       = 6 * time.Hour
	dlnaRelayBufSize    = 512 * 1024
)

var (
	dlnaDiscoverFn           = dlna.Discover
	dlnaAllowLoopbackForTest = false
	allowLoopbackTestRelay   = false

	dlnaRelayStates  sync.Map // map[*Server]*dlnaRelayHolder
	dlnaRelayBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, dlnaRelayBufSize)
			return &b
		},
	}
)

type dlnaRelayHolder struct {
	mu    sync.Mutex
	relay *dlnaRelayServer
}

type dlnaRelayEntry struct {
	vfsPath    string
	fileName   string
	isSubtitle bool
	subIsVTT   bool
	controlURL string
	expiresAt  time.Time
}

type dlnaRelayServer struct {
	apiSrv        *Server
	bindIP        string
	addr          string
	allowLoopback bool
	hmacKey       []byte
	ln            net.Listener
	httpSrv       *http.Server

	mu      sync.RWMutex
	entries map[string]dlnaRelayEntry
}

func getDLNARelayHolder(s *Server) *dlnaRelayHolder {
	if val, ok := dlnaRelayStates.Load(s); ok {
		return val.(*dlnaRelayHolder)
	}
	fresh := &dlnaRelayHolder{}
	actual, _ := dlnaRelayStates.LoadOrStore(s, fresh)
	return actual.(*dlnaRelayHolder)
}

func cleanupDLNARelayForTest(s *Server) {
	if s == nil {
		return
	}
	val, ok := dlnaRelayStates.LoadAndDelete(s)
	if !ok {
		return
	}
	holder := val.(*dlnaRelayHolder)
	holder.mu.Lock()
	relay := holder.relay
	holder.relay = nil
	holder.mu.Unlock()
	if relay != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		relay.close(ctx)
	}
}

func (r *dlnaRelayServer) close(ctx context.Context) {
	if r == nil || r.httpSrv == nil {
		return
	}
	r.httpSrv.SetKeepAlivesEnabled(false)
	if err := r.httpSrv.Shutdown(ctx); err != nil {
		_ = r.httpSrv.Close()
	}
}

func computeDLNARelayMAC(hmacKey []byte, expStr, subPath string) []byte {
	mac := hmac.New(sha256.New, hmacKey)
	_, _ = mac.Write([]byte(expStr + "\n" + subPath))
	return mac.Sum(nil)
}

func (r *dlnaRelayServer) registerEntry(ent dlnaRelayEntry, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		ttl = dlnaStreamTTL
	}
	tok, err := randomHex(16)
	if err != nil {
		return "", err
	}
	now := time.Now()
	ent.expiresAt = now.Add(ttl)

	r.mu.Lock()
	for k, existing := range r.entries {
		if now.After(existing.expiresAt) {
			delete(r.entries, k)
		}
	}
	r.entries[tok] = ent
	r.mu.Unlock()

	subPath := "/media/" + tok
	if ent.isSubtitle {
		subPath = "/sub/" + tok + ".vtt"
	}
	expStr := strconv.FormatInt(ent.expiresAt.Unix(), 10)
	sigHex := hex.EncodeToString(computeDLNARelayMAC(r.hmacKey, expStr, subPath))
	return fmt.Sprintf("http://%s/s/%s/%s%s", r.addr, expStr, sigHex, subPath), nil
}

func (r *dlnaRelayServer) revokeByControlURL(controlURL string) {
	if r == nil || strings.TrimSpace(controlURL) == "" {
		return
	}
	r.mu.Lock()
	for k, ent := range r.entries {
		if ent.controlURL == controlURL {
			delete(r.entries, k)
		}
	}
	r.mu.Unlock()
}

func isAllowedDLNARelayHost(hostPort, bindIP string, allowLoopback bool) bool {
	if strings.TrimSpace(hostPort) == "" {
		return false
	}
	h := hostPort
	if sh, _, err := net.SplitHostPort(hostPort); err == nil {
		h = sh
	} else {
		h = strings.Trim(h, "[]")
	}
	if strings.EqualFold(h, "localhost") {
		return allowLoopback
	}
	ip, err := netip.ParseAddr(strings.Trim(h, "[]"))
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	if ip.IsUnspecified() {
		return false
	}
	if ip.IsLoopback() {
		return allowLoopback
	}
	if bindIP != "" && ip.String() == bindIP {
		return true
	}
	return ip.IsPrivate() || apiCGNATPrefix.Contains(ip)
}

func (r *dlnaRelayServer) serveHTTP(w http.ResponseWriter, req *http.Request) {
	if !isAllowedDLNARelayHost(req.Host, r.bindIP, r.allowLoopback) {
		http.Error(w, "Forbidden Host", http.StatusForbidden)
		return
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if !strings.HasPrefix(req.URL.Path, "/s/") {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}

	trimmed := strings.TrimPrefix(req.URL.Path, "/s/")
	parts := strings.SplitN(trimmed, "/", 3)
	if len(parts) < 3 {
		http.Error(w, "Bad Relay URL", http.StatusBadRequest)
		return
	}
	expStr, sigHex, rawRest := parts[0], parts[1], parts[2]
	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > expUnix {
		http.Error(w, "Relay Link Expired", http.StatusForbidden)
		return
	}
	sigBytes, err := hex.DecodeString(strings.TrimSpace(sigHex))
	if err != nil {
		http.Error(w, "Invalid Relay Signature", http.StatusForbidden)
		return
	}
	subPath := "/" + rawRest
	expectedMAC := computeDLNARelayMAC(r.hmacKey, expStr, subPath)
	if !hmac.Equal(sigBytes, expectedMAC) {
		http.Error(w, "Invalid Relay Signature", http.StatusForbidden)
		return
	}

	var (
		tok     string
		wantSub bool
	)
	switch {
	case strings.HasPrefix(subPath, "/media/"):
		tok = strings.TrimPrefix(subPath, "/media/")
	case strings.HasPrefix(subPath, "/sub/") && strings.HasSuffix(subPath, ".vtt"):
		tok = strings.TrimSuffix(strings.TrimPrefix(subPath, "/sub/"), ".vtt")
		wantSub = true
	default:
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	if tok == "" || strings.Contains(tok, "/") {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}

	r.mu.RLock()
	entry, exists := r.entries[tok]
	r.mu.RUnlock()
	if !exists || entry.isSubtitle != wantSub {
		http.Error(w, "Relay Session Not Found", http.StatusNotFound)
		return
	}
	if time.Now().After(entry.expiresAt) {
		http.Error(w, "Relay Session Expired", http.StatusForbidden)
		return
	}

	if r.apiSrv == nil || r.apiSrv.cfg.VFS == nil {
		http.Error(w, "VFS Unavailable", http.StatusServiceUnavailable)
		return
	}
	if wantSub {
		r.serveSubtitle(w, req, entry)
		return
	}
	r.serveMedia(w, req, entry)
}

func (r *dlnaRelayServer) serveSubtitle(w http.ResponseWriter, req *http.Request, entry dlnaRelayEntry) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")

	metaCtx, metaCancel := context.WithTimeout(req.Context(), vfsMetaOpTimeout)
	defer metaCancel()

	ent, err := r.apiSrv.cfg.VFS.Stat(metaCtx, entry.vfsPath)
	if err != nil {
		http.Error(w, "Subtitle Not Found", errs.HTTPStatus(err))
		return
	}
	if ent.IsDir || ent.Size > subtitleMaxBytes {
		http.Error(w, "Invalid Subtitle", http.StatusRequestEntityTooLarge)
		return
	}

	lk, _, err := r.apiSrv.cfg.VFS.ResolveLink(metaCtx, entry.vfsPath, make(http.Header))
	if err != nil {
		http.Error(w, "Resolve Subtitle Failed", errs.HTTPStatus(err))
		return
	}
	if lk.ContentLength > subtitleMaxBytes {
		http.Error(w, "Subtitle Too Large", http.StatusRequestEntityTooLarge)
		return
	}
	if lk.OpenRange == nil {
		http.Error(w, "Subtitle Streaming Unsupported", http.StatusNotImplemented)
		return
	}

	streamCtx, streamCancel := context.WithCancel(req.Context())
	defer streamCancel()

	rc, err := lk.OpenRange(streamCtx, 0, subtitleMaxBytes+1)
	if err != nil {
		http.Error(w, "Open Subtitle Failed", errs.HTTPStatus(err))
		return
	}
	idleRC := guard.NewIdleTimeoutReadCloser(rc, streamCancel, "dlna_sub_relay", 30*time.Second)
	defer idleRC.Close()

	raw, rdErr := io.ReadAll(io.LimitReader(idleRC, subtitleMaxBytes+1))
	if rdErr != nil {
		http.Error(w, "Read Subtitle Failed", errs.HTTPStatus(rdErr))
		return
	}
	if int64(len(raw)) > subtitleMaxBytes {
		http.Error(w, "Subtitle Too Large", http.StatusRequestEntityTooLarge)
		return
	}

	vttBody := convertSubtitleToWebVTT(raw, entry.subIsVTT)
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	modTime := ent.ModTime
	if modTime.IsZero() {
		modTime = time.Now().UTC()
	}
	http.ServeContent(w, req, entry.fileName+".vtt", modTime, strings.NewReader(vttBody))
}

func (r *dlnaRelayServer) serveMedia(w http.ResponseWriter, req *http.Request, entry dlnaRelayEntry) {
	metaCtx, metaCancel := context.WithTimeout(req.Context(), vfsMetaOpTimeout)
	defer metaCancel()

	ent, err := r.apiSrv.cfg.VFS.Stat(metaCtx, entry.vfsPath)
	if err != nil || ent.IsDir {
		http.Error(w, "Media Not Found", http.StatusNotFound)
		return
	}

	// 严格在本地中继代理字节流与 Range，绝不返回 302 跳转，防止向电视泄露上游网盘 Cookie/Token。
	lk, _, err := r.apiSrv.cfg.VFS.ResolveLink(metaCtx, entry.vfsPath, req.Header)
	if err != nil {
		http.Error(w, "Resolve Media Failed", errs.HTTPStatus(err))
		return
	}
	totalSize := ent.Size
	if lk.ContentLength > 0 {
		totalSize = lk.ContentLength
	}

	mimeType, _, _ := classifyStreamMedia(entry.fileName)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("transferMode.dlna.org", "Streaming")
	w.Header().Set("contentFeatures.dlna.org", "DLNA.ORG_OP=01;DLNA.ORG_FLAGS=01700000000000000000000000000000")
	if !ent.ModTime.IsZero() {
		w.Header().Set("Last-Modified", ent.ModTime.UTC().Format(http.TimeFormat))
	}

	rangeHdr := strings.TrimSpace(req.Header.Get("Range"))
	var start, length int64 = 0, totalSize
	isPartial := false

	if rangeHdr != "" {
		if totalSize <= 0 {
			w.Header().Set("Content-Range", "bytes */0")
			http.Error(w, "Range Not Satisfiable", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		rngStart, rngEnd, ok := parseDLNAByteRange(rangeHdr, totalSize)
		if !ok {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", totalSize))
			http.Error(w, "Range Not Satisfiable", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		start = rngStart
		length = rngEnd - rngStart + 1
		isPartial = true
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", rngStart, rngEnd, totalSize))
	}

	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	if req.Method == http.MethodHead || length == 0 {
		if isPartial {
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		return
	}

	if lk.OpenRange == nil {
		http.Error(w, "Media Streaming Unsupported", http.StatusNotImplemented)
		return
	}

	streamCtx, streamCancel := context.WithCancel(req.Context())
	defer streamCancel()

	rc, err := lk.OpenRange(streamCtx, start, length)
	if err != nil {
		http.Error(w, "Open Media Range Failed", errs.HTTPStatus(err))
		return
	}
	idleRC := guard.NewIdleTimeoutReadCloser(rc, streamCancel, "dlna_media_relay", 60*time.Second)
	defer idleRC.Close()

	if isPartial {
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.WriteHeader(http.StatusOK)
	}

	bufPtr := dlnaRelayBufPool.Get().(*[]byte)
	defer dlnaRelayBufPool.Put(bufPtr)
	_, _ = io.CopyBuffer(w, io.LimitReader(idleRC, length), *bufPtr)
}

func parseDLNAByteRange(rangeHeader string, size int64) (start int64, end int64, ok bool) {
	if !strings.HasPrefix(strings.ToLower(rangeHeader), "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(rangeHeader[len("bytes="):])
	if comma := strings.IndexByte(spec, ','); comma >= 0 {
		spec = strings.TrimSpace(spec[:comma])
	}
	dash := strings.IndexByte(spec, '-')
	if dash < 0 {
		return 0, 0, false
	}
	startStr := strings.TrimSpace(spec[:dash])
	endStr := strings.TrimSpace(spec[dash+1:])

	if startStr == "" {
		suffixLen, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || suffixLen <= 0 {
			return 0, 0, false
		}
		if suffixLen > size {
			suffixLen = size
		}
		return size - suffixLen, size - 1, true
	}

	s, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || s < 0 || s >= size {
		return 0, 0, false
	}
	if endStr == "" {
		return s, size - 1, true
	}
	e, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil || e < s {
		return 0, 0, false
	}
	if e >= size {
		e = size - 1
	}
	return s, e, true
}

func probeLocalPrivateIPForTarget(targetHostIP string) string {
	ip := net.ParseIP(strings.TrimSpace(targetHostIP))
	if ip == nil {
		return ""
	}
	v4 := ip.To4()
	if v4 == nil || v4.IsLoopback() || v4.IsUnspecified() {
		return ""
	}
	c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: v4, Port: 1900})
	if err != nil {
		return ""
	}
	defer c.Close()
	la, ok := c.LocalAddr().(*net.UDPAddr)
	if !ok || la.IP == nil {
		return ""
	}
	lv4 := la.IP.To4()
	if lv4 == nil {
		return ""
	}
	na, ok := netip.AddrFromSlice(lv4)
	if !ok || na.IsLoopback() || na.IsUnspecified() || na.IsLinkLocalUnicast() {
		return ""
	}
	if na.IsPrivate() || apiCGNATPrefix.Contains(na) {
		return na.String()
	}
	return ""
}

func pickDLNARelayBindIP(targetHostIP string) (bindIP string, allowLoopback bool, err error) {
	testLoopbackOK := dlnaAllowLoopbackForTest || allowLoopbackTestRelay
	if trimmedTarget := strings.TrimSpace(targetHostIP); trimmedTarget != "" {
		if parsed, pErr := netip.ParseAddr(trimmedTarget); pErr == nil {
			unmapped := parsed.Unmap()
			if unmapped.IsLoopback() {
				if !testLoopbackOK {
					return "", false, errs.WrapWithDetail(errs.ErrPermission, "api", "dlna_relay", "loopback_forbidden", "安全拦截：生产环境禁止向回环地址建立投屏中继", nil)
				}
				return "127.0.0.1", true, nil
			}
			if routed := probeLocalPrivateIPForTarget(unmapped.String()); routed != "" {
				return routed, false, nil
			}
		}
	}

	privateIPs := discoverPrivateLANIPs()
	if len(privateIPs) > 0 {
		if trimmedTarget := strings.TrimSpace(targetHostIP); trimmedTarget != "" {
			if dot := strings.LastIndexByte(trimmedTarget, '.'); dot > 0 {
				prefix24 := trimmedTarget[:dot+1]
				for _, cand := range privateIPs {
					if strings.HasPrefix(cand, prefix24) {
						return cand, false, nil
					}
				}
			}
		}
		return privateIPs[0], false, nil
	}

	if testLoopbackOK {
		return "127.0.0.1", true, nil
	}
	return "", false, errs.WrapWithDetail(errs.ErrNotFound, "api", "dlna_relay", "no_private_lan_ip", "未检测到可用的局域网私网网卡 IP，无法开启单接口 HMAC 媒体中继", nil)
}

func (s *Server) ensureDLNARelay(targetHostIP string) (*dlnaRelayServer, error) {
	bindIP, allowLoopback, err := pickDLNARelayBindIP(targetHostIP)
	if err != nil {
		return nil, err
	}
	normAddr, parsedIP, err := gw.ValidateLANListenAddr(net.JoinHostPort(bindIP, "0"))
	if err != nil {
		return nil, err
	}
	if parsedIP.IsLoopback() && !allowLoopback {
		return nil, errs.WrapWithDetail(errs.ErrPermission, "api", "dlna_relay", "loopback_forbidden", "安全拦截：禁止在非测试模式下绑定回环中继", nil)
	}

	holder := getDLNARelayHolder(s)
	holder.mu.Lock()
	defer holder.mu.Unlock()

	if holder.relay != nil {
		if holder.relay.bindIP == parsedIP.String() && holder.relay.allowLoopback == allowLoopback {
			return holder.relay, nil
		}
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		holder.relay.close(shutCtx)
		cancel()
		holder.relay = nil
	}

	hmacKey := make([]byte, 32)
	if _, err := rand.Read(hmacKey); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", normAddr)
	if err != nil {
		return nil, err
	}

	relay := &dlnaRelayServer{
		apiSrv:        s,
		bindIP:        parsedIP.String(),
		addr:          ln.Addr().String(),
		allowLoopback: allowLoopback,
		hmacKey:       hmacKey,
		ln:            ln,
		entries:       make(map[string]dlnaRelayEntry),
	}
	relay.httpSrv = &http.Server{
		Handler:           http.HandlerFunc(relay.serveHTTP),
		ReadHeaderTimeout: 15 * time.Second,
	}
	go func() {
		_ = relay.httpSrv.Serve(ln)
	}()
	holder.relay = relay
	return relay, nil
}

func (s *Server) handleListDLNADevices(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	devices, err := dlnaDiscoverFn(ctx, dlnaDiscoverTimeout)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "扫描局域网 DLNA 设备失败: "+err.Error())
		return
	}
	if devices == nil {
		devices = []dlna.Device{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"devices": devices,
	})
}

func (s *Server) findMatchingDLNASubtitle(ctx context.Context, mountVFSRoot, videoRelPath string) (relSubPath string, isVTT bool, ok bool) {
	parentRel := stdpath.Dir(videoRelPath)
	parentVFS := joinDriveVFSPath(mountVFSRoot, parentRel)
	entries, err := s.cfg.VFS.List(ctx, parentVFS)
	if err != nil {
		return "", false, false
	}
	videoBase := stdpath.Base(videoRelPath)
	videoStem := strings.TrimSuffix(videoBase, stdpath.Ext(videoBase))

	type candSub struct {
		name  string
		path  string
		isVTT bool
	}
	var cands []candSub
	for _, ent := range entries {
		if ent.IsDir || ent.Size > subtitleMaxBytes {
			continue
		}
		ext, matched := isSubtitleTrackMatch(videoStem, ent.Name)
		if !matched {
			continue
		}
		subRel := stdpath.Join(parentRel, ent.Name)
		if !strings.HasPrefix(subRel, "/") {
			subRel = "/" + subRel
		}
		cands = append(cands, candSub{
			name:  ent.Name,
			path:  subRel,
			isVTT: ext == ".vtt",
		})
	}
	if len(cands) == 0 {
		return "", false, false
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].isVTT != cands[j].isVTT {
			return cands[i].isVTT
		}
		return strings.ToLower(cands[i].name) < strings.ToLower(cands[j].name)
	})
	return cands[0].path, cands[0].isVTT, true
}

func (s *Server) handleDLNACast(w http.ResponseWriter, r *http.Request) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}

	var req struct {
		ControlURL   string `json:"control_url"`
		DriveID      string `json:"drive_id"`
		Path         string `json:"path"`
		SubtitlePath string `json:"subtitle_path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "投屏参数 JSON 格式非法")
		return
	}

	validatedURL, hostIP, ssrfErr := dlna.ValidateControlURL(req.ControlURL, dlnaAllowLoopbackForTest)
	if ssrfErr != nil {
		writeJSONErrorWithCode(w, http.StatusForbidden, "ssrf_blocked", ssrfErr.Error())
		return
	}
	controlURL := validatedURL.String()

	driveID, ok := sanitizeP5Segment(req.DriveID)
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "非法的网盘标识")
		return
	}
	relPath, errCode, errMsg := validateDriveFileQueryPath(req.Path, "请指定要投屏的媒体文件路径")
	if errMsg != "" {
		writeJSONError(w, errCode, errMsg)
		return
	}

	metaCtx, metaCancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer metaCancel()

	binding, _, _, err := s.ensureDriveVFSBinding(metaCtx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	fullVFSPath := joinDriveVFSPath(binding.Mount.VFSPath, relPath)
	ent, err := s.cfg.VFS.Stat(metaCtx, fullVFSPath)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if ent.IsDir {
		writeJSONError(w, http.StatusBadRequest, "不支持直接投屏文件夹，请导出 .m3u 播单或选择单个媒体文件")
		return
	}

	mimeType, mediaKind, _ := classifyStreamMedia(ent.Name)
	if mimeType == "application/octet-stream" {
		mimeType = "video/mp4"
	}

	var (
		subFullVFS string
		subName    string
		subIsVTT   bool
	)
	if strings.TrimSpace(req.SubtitlePath) != "" {
		subRel, subCode, subMsg := validateDriveFileQueryPath(req.SubtitlePath, "字幕路径不能为空")
		if subMsg != "" {
			writeJSONError(w, subCode, subMsg)
			return
		}
		subExt := strings.ToLower(stdpath.Ext(subRel))
		if subExt != ".srt" && subExt != ".vtt" {
			writeJSONError(w, http.StatusBadRequest, "外挂字幕仅支持 .srt 或 .vtt 格式")
			return
		}
		candFull := joinDriveVFSPath(binding.Mount.VFSPath, subRel)
		subEnt, sErr := s.cfg.VFS.Stat(metaCtx, candFull)
		if sErr != nil {
			writeJSONError(w, errs.HTTPStatus(sErr), sErr.Error())
			return
		}
		if subEnt.IsDir || subEnt.Size > subtitleMaxBytes {
			writeJSONError(w, http.StatusBadRequest, "字幕文件无效或超出 2 MiB 上限")
			return
		}
		subFullVFS = candFull
		subName = subEnt.Name
		subIsVTT = subExt == ".vtt"
	} else if mediaKind == "video" {
		if foundRel, foundVTT, foundOK := s.findMatchingDLNASubtitle(metaCtx, binding.Mount.VFSPath, relPath); foundOK {
			subFullVFS = joinDriveVFSPath(binding.Mount.VFSPath, foundRel)
			subName = stdpath.Base(foundRel)
			subIsVTT = foundVTT
		}
	}

	relay, err := s.ensureDLNARelay(hostIP)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	relay.revokeByControlURL(controlURL)

	streamURL, err := relay.registerEntry(dlnaRelayEntry{
		vfsPath:    fullVFSPath,
		fileName:   ent.Name,
		controlURL: controlURL,
	}, dlnaStreamTTL)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "签发投屏流地址失败: "+err.Error())
		return
	}

	var subtitleURL string
	if subFullVFS != "" {
		subtitleURL, err = relay.registerEntry(dlnaRelayEntry{
			vfsPath:    subFullVFS,
			fileName:   subName,
			isSubtitle: true,
			subIsVTT:   subIsVTT,
			controlURL: controlURL,
		}, dlnaStreamTTL)
		if err != nil {
			relay.revokeByControlURL(controlURL)
			writeJSONError(w, http.StatusInternalServerError, "签发投屏字幕地址失败: "+err.Error())
			return
		}
	}

	soapCtx, soapCancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer soapCancel()

	client := &dlna.Client{AllowLoopbackForTest: dlnaAllowLoopbackForTest}
	if err := client.SetAVTransportURI(soapCtx, controlURL, streamURL, ent.Name, mimeType, subtitleURL); err != nil {
		relay.revokeByControlURL(controlURL)
		writeJSONError(w, http.StatusBadGateway, "向 DLNA 设备发送媒体地址失败: "+err.Error())
		return
	}
	if err := client.Play(soapCtx, controlURL); err != nil {
		relay.revokeByControlURL(controlURL)
		writeJSONError(w, http.StatusBadGateway, "触发 DLNA 播放失败: "+err.Error())
		return
	}

	resp := map[string]any{
		"ok":         true,
		"stream_url": streamURL,
	}
	if subtitleURL != "" {
		resp["subtitle_url"] = subtitleURL
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDLNAControl(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ControlURL  string `json:"control_url"`
		Action      string `json:"action"`
		PositionSec *int   `json:"position_sec"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "控制参数 JSON 格式非法")
		return
	}

	validatedURL, _, ssrfErr := dlna.ValidateControlURL(req.ControlURL, dlnaAllowLoopbackForTest)
	if ssrfErr != nil {
		writeJSONErrorWithCode(w, http.StatusForbidden, "ssrf_blocked", ssrfErr.Error())
		return
	}
	controlURL := validatedURL.String()

	action := strings.ToLower(strings.TrimSpace(req.Action))
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	client := &dlna.Client{AllowLoopbackForTest: dlnaAllowLoopbackForTest}
	switch action {
	case "play":
		if err := client.Play(ctx, controlURL); err != nil {
			writeJSONError(w, http.StatusBadGateway, "DLNA 播放控制失败: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "pause":
		if err := client.Pause(ctx, controlURL); err != nil {
			writeJSONError(w, http.StatusBadGateway, "DLNA 暂停控制失败: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "stop":
		if err := client.Stop(ctx, controlURL); err != nil {
			writeJSONError(w, http.StatusBadGateway, "DLNA 停止控制失败: "+err.Error())
			return
		}
		if val, ok := dlnaRelayStates.Load(s); ok {
			holder := val.(*dlnaRelayHolder)
			holder.mu.Lock()
			relay := holder.relay
			holder.mu.Unlock()
			if relay != nil {
				relay.revokeByControlURL(controlURL)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "seek":
		if req.PositionSec == nil || *req.PositionSec < 0 {
			writeJSONError(w, http.StatusBadRequest, "seek 操作必须提供非负 position_sec 参数")
			return
		}
		if err := client.Seek(ctx, controlURL, *req.PositionSec); err != nil {
			writeJSONError(w, http.StatusBadGateway, "DLNA 进度跳转失败: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "position":
		pos, err := client.GetPositionInfo(ctx, controlURL)
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, "获取 DLNA 播放进度失败: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"duration_sec": pos.TrackDurationSec,
			"position_sec": pos.RelTimeSec,
		})
	default:
		writeJSONError(w, http.StatusBadRequest, "不支持的 DLNA 控制指令（仅支持 play / pause / stop / seek / position）")
	}
}

func dlnaNaturalLess(a, b string) bool {
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		ra, wa := utf8.DecodeRuneInString(a[ia:])
		rb, wb := utf8.DecodeRuneInString(b[ib:])

		isDigA := ra >= '0' && ra <= '9'
		isDigB := rb >= '0' && rb <= '9'
		if isDigA && isDigB {
			endA := ia
			for endA < len(a) && a[endA] >= '0' && a[endA] <= '9' {
				endA++
			}
			endB := ib
			for endB < len(b) && b[endB] >= '0' && b[endB] <= '9' {
				endB++
			}
			numA := a[ia:endA]
			numB := b[ib:endB]
			sigA := strings.TrimLeft(numA, "0")
			sigB := strings.TrimLeft(numB, "0")
			if len(sigA) != len(sigB) {
				return len(sigA) < len(sigB)
			}
			if sigA != sigB {
				return sigA < sigB
			}
			if len(numA) != len(numB) {
				return len(numA) < len(numB)
			}
			ia = endA
			ib = endB
			continue
		}

		la := unicode.ToLower(ra)
		lb := unicode.ToLower(rb)
		if la != lb {
			return la < lb
		}
		ia += wa
		ib += wb
	}
	if len(a) != len(b) {
		return len(a) < len(b)
	}
	return a < b
}

func (s *Server) handleDrivePlaylistM3U(w http.ResponseWriter, r *http.Request, driveID string) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}

	rawDir := strings.TrimSpace(r.URL.Query().Get("dir"))
	if hasDotDotSegment(rawDir) {
		writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
		return
	}
	relDir := normalizeBrowserVFSPath(rawDir)

	mode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("mode")))
	if mode == "" {
		mode = "loopback"
	}
	if mode != "loopback" && mode != "lan" {
		writeJSONError(w, http.StatusBadRequest, "mode 仅支持 loopback 或 lan")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	binding, _, _, err := s.ensureDriveVFSBinding(ctx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	if mode == "loopback" && s.cfg.StreamSigner == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "本机 HMAC 直连流签名器尚未就绪")
		return
	}
	var relay *dlnaRelayServer
	if mode == "lan" {
		relay, err = s.ensureDLNARelay("")
		if err != nil {
			writeAPIStatusError(w, err)
			return
		}
	}

	dirVFS := joinDriveVFSPath(binding.Mount.VFSPath, relDir)
	entries, err := s.cfg.VFS.List(ctx, dirVFS)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	mediaEntries := make([]driver.Entry, 0, len(entries))
	for _, ent := range entries {
		if ent.IsDir {
			continue
		}
		_, kind, _ := classifyStreamMedia(ent.Name)
		if kind == "video" || kind == "audio" {
			mediaEntries = append(mediaEntries, ent)
		}
	}

	sort.Slice(mediaEntries, func(i, j int) bool {
		return dlnaNaturalLess(mediaEntries[i].Name, mediaEntries[j].Name)
	})

	var m3u strings.Builder
	m3u.WriteString("#EXTM3U\n")
	nameSanitizer := strings.NewReplacer("\r", " ", "\n", " ")

	for _, ent := range mediaEntries {
		relFile := stdpath.Join(relDir, ent.Name)
		if !strings.HasPrefix(relFile, "/") {
			relFile = "/" + relFile
		}
		fullVFS := joinDriveVFSPath(binding.Mount.VFSPath, relFile)

		var streamURL string
		if mode == "lan" {
			streamURL, err = relay.registerEntry(dlnaRelayEntry{
				vfsPath:  fullVFS,
				fileName: ent.Name,
			}, dlnaStreamTTL)
			if err != nil {
				writeJSONError(w, http.StatusInternalServerError, "签发局域网播单流地址失败: "+err.Error())
				return
			}
		} else {
			streamURL = s.cfg.StreamSigner.SignStreamURL(fullVFS, dlnaStreamTTL)
		}

		m3u.WriteString("#EXTINF:-1,")
		m3u.WriteString(nameSanitizer.Replace(ent.Name))
		m3u.WriteByte('\n')
		m3u.WriteString(streamURL)
		m3u.WriteByte('\n')
	}

	w.Header().Set("Content-Type", "audio/x-mpegurl; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="playlist.m3u"`)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, m3u.String())
}
