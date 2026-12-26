package gw

import (
	"context"
	"crypto/subtle"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	remuxMaxActiveSessions = 2
	remuxIdleTTL           = 2 * time.Minute
	remuxStartupWait       = 12 * time.Second
)

var reRemuxSegmentName = regexp.MustCompile(`^seg_\d{5}\.ts$`)

// DetectFFmpeg 探测可用 FFmpeg 可执行文件路径（优先级：自定义路径 -> PATH -> 常见系统安装位置）。
func DetectFFmpeg(customPath string) string {
	trimmed := strings.TrimSpace(customPath)
	if trimmed != "" {
		if fi, err := os.Stat(trimmed); err == nil && !fi.IsDir() {
			return filepath.Clean(trimmed)
		}
		if lp, err := exec.LookPath(trimmed); err == nil {
			return filepath.Clean(lp)
		}
		return ""
	}
	if lp, err := exec.LookPath("ffmpeg"); err == nil {
		return filepath.Clean(lp)
	}
	var candidates []string
	if runtime.GOOS == "windows" {
		pf := os.Getenv("ProgramFiles")
		pf86 := os.Getenv("ProgramFiles(x86)")
		localApp := os.Getenv("LOCALAPPDATA")
		candidates = []string{
			filepath.Join(pf, "ffmpeg", "bin", "ffmpeg.exe"),
			filepath.Join(pf86, "ffmpeg", "bin", "ffmpeg.exe"),
			filepath.Join(localApp, "Microsoft", "WinGet", "Links", "ffmpeg.exe"),
			`C:\ffmpeg\bin\ffmpeg.exe`,
			`C:\ProgramData\chocolatey\bin\ffmpeg.exe`,
		}
	} else {
		candidates = []string{
			"/usr/bin/ffmpeg",
			"/usr/local/bin/ffmpeg",
			"/opt/homebrew/bin/ffmpeg",
		}
	}
	for _, p := range candidates {
		if strings.TrimSpace(p) == "" {
			continue
		}
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return filepath.Clean(p)
		}
	}
	return ""
}

// BuildFFmpegRemuxArgs 构造 FFmpeg 本机按需 HLS 封装/转码参数（copy 模式零重编码视频，h264 模式软转 H.264 兜底）。
func BuildFFmpegRemuxArgs(inputURL, outDir string, transcodeH264 bool) []string {
	args := []string{
		"-hide_banner",
		"-loglevel", "warning",
		"-nostdin",
		"-y",
		"-reconnect", "1",
		"-reconnect_streamed", "1",
		"-reconnect_delay_max", "5",
		"-i", inputURL,
		"-map", "0:v:0",
		"-map", "0:a:0?",
	}
	if transcodeH264 {
		args = append(args,
			"-c:v", "libx264",
			"-preset", "veryfast",
			"-crf", "23",
			"-pix_fmt", "yuv420p",
		)
	} else {
		args = append(args, "-c:v", "copy")
	}
	args = append(args,
		"-c:a", "aac",
		"-ac", "2",
		"-b:a", "192k",
		"-f", "hls",
		"-hls_time", "4",
		"-hls_list_size", "0",
		"-hls_flags", "independent_segments",
		"-hls_segment_filename", filepath.Join(outDir, "seg_%05d.ts"),
		filepath.Join(outDir, "index.m3u8"),
	)
	return args
}

type remuxSession struct {
	key        string
	dir        string
	cmd        *exec.Cmd
	cancel     context.CancelFunc
	done       chan struct{}
	lastAccess time.Time
	exited     bool
}

func (rs *remuxSession) stop() {
	if rs.cancel != nil {
		rs.cancel()
	}
	select {
	case <-rs.done:
	case <-time.After(3 * time.Second):
		if rs.cmd != nil && rs.cmd.Process != nil {
			_ = rs.cmd.Process.Kill()
		}
		<-rs.done
	}
	_ = os.RemoveAll(rs.dir)
}

type remuxManager struct {
	mu           sync.Mutex
	customFFmpeg string
	sessions     map[string]*remuxSession
	reaperStop   chan struct{}
	reaperOn     bool
}

func newRemuxManager() *remuxManager {
	return &remuxManager{
		sessions: make(map[string]*remuxSession),
	}
}

func (rm *remuxManager) setFFmpegPath(p string) {
	rm.mu.Lock()
	rm.customFFmpeg = strings.TrimSpace(p)
	rm.mu.Unlock()
}

func (rm *remuxManager) ffmpegPath() string {
	rm.mu.Lock()
	p := rm.customFFmpeg
	rm.mu.Unlock()
	return p
}

func (rm *remuxManager) ensureReaperLocked() {
	if rm.reaperOn {
		return
	}
	rm.reaperStop = make(chan struct{})
	stopCh := rm.reaperStop
	rm.reaperOn = true
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				now := time.Now()
				var stale []*remuxSession
				rm.mu.Lock()
				for k, sess := range rm.sessions {
					if now.Sub(sess.lastAccess) > remuxIdleTTL {
						stale = append(stale, sess)
						delete(rm.sessions, k)
					}
				}
				rm.mu.Unlock()
				for _, s := range stale {
					s.stop()
				}
			}
		}
	}()
}

func (rm *remuxManager) getOrStart(key, ffmpegExe, inputURL string, transcodeH264 bool) (*remuxSession, error) {
	now := time.Now()
	rm.mu.Lock()
	if existing, ok := rm.sessions[key]; ok {
		existing.lastAccess = now
		rm.mu.Unlock()
		return existing, nil
	}

	var evict []*remuxSession
	for len(rm.sessions) >= remuxMaxActiveSessions {
		var oldestKey string
		var oldest *remuxSession
		for k, s := range rm.sessions {
			if oldest == nil || s.lastAccess.Before(oldest.lastAccess) {
				oldestKey = k
				oldest = s
			}
		}
		if oldest == nil {
			break
		}
		delete(rm.sessions, oldestKey)
		evict = append(evict, oldest)
	}
	rm.ensureReaperLocked()
	rm.mu.Unlock()

	for _, old := range evict {
		old.stop()
	}

	outDir, err := os.MkdirTemp("", "rockpan-remux-*")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	args := BuildFFmpegRemuxArgs(inputURL, outDir, transcodeH264)
	cmd := exec.CommandContext(ctx, ffmpegExe, args...)
	if err := cmd.Start(); err != nil {
		cancel()
		_ = os.RemoveAll(outDir)
		return nil, err
	}

	sess := &remuxSession{
		key:        key,
		dir:        outDir,
		cmd:        cmd,
		cancel:     cancel,
		done:       make(chan struct{}),
		lastAccess: now,
	}
	go func() {
		_ = cmd.Wait()
		rm.mu.Lock()
		sess.exited = true
		rm.mu.Unlock()
		close(sess.done)
	}()

	rm.mu.Lock()
	rm.sessions[key] = sess
	rm.mu.Unlock()
	return sess, nil
}

func (rm *remuxManager) touch(key string) (*remuxSession, bool) {
	rm.mu.Lock()
	sess, ok := rm.sessions[key]
	if ok {
		sess.lastAccess = time.Now()
	}
	rm.mu.Unlock()
	return sess, ok
}

func (rm *remuxManager) closeAll() {
	rm.mu.Lock()
	if rm.reaperOn {
		close(rm.reaperStop)
		rm.reaperOn = false
	}
	list := make([]*remuxSession, 0, len(rm.sessions))
	for k, s := range rm.sessions {
		list = append(list, s)
		delete(rm.sessions, k)
	}
	rm.mu.Unlock()
	for _, s := range list {
		s.stop()
	}
}

// SetFFmpegPath 设置自定义 FFmpeg 可执行文件路径（空字符串表示自动探测）。
func (s *Server) SetFFmpegPath(p string) {
	if s != nil && s.remuxState != nil {
		s.remuxState.setFFmpegPath(p)
	}
}

// FFmpegPath 返回当前配置的自定义 FFmpeg 路径。
func (s *Server) FFmpegPath() string {
	if s == nil || s.remuxState == nil {
		return ""
	}
	return s.remuxState.ffmpegPath()
}

// SignRemuxURL 签发受 HMAC 保护的本机 FFmpeg 按需 HLS 封装/转码 URL。
// mode 仅允许 "copy"（无损封装视频 + AAC 音频）或 "h264"（软转 H.264 兼容兜底）。
func (s *Server) SignRemuxURL(vfsPath, mode string, ttl time.Duration) string {
	if ttl <= 0 {
		ttl = 2 * time.Hour
	}
	cleanP := normalizeReqPath(vfsPath)
	cleanMode := strings.ToLower(strings.TrimSpace(mode))
	if cleanMode != "h264" {
		cleanMode = "copy"
	}
	exp := strconv.FormatInt(time.Now().Add(ttl).Unix(), 10)
	sig := s.computeHLSHMAC("remux", exp, cleanMode, cleanP)

	segs := strings.Split(strings.TrimPrefix(cleanP, "/"), "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return fmt.Sprintf("%s/s-remux/%s/%s/%s/%s/index.m3u8", s.BaseURL(), exp, sig, cleanMode, strings.Join(segs, "/"))
}

func (s *Server) handleSignedRemux(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	trimmed := strings.TrimPrefix(r.URL.Path, "/s-remux/")
	parts := strings.SplitN(trimmed, "/", 4)
	if len(parts) < 4 {
		http.Error(w, "Bad Remux URL", http.StatusBadRequest)
		return
	}
	expStr, sigHex, mode, rawRest := parts[0], parts[1], strings.ToLower(parts[2]), parts[3]
	if mode != "copy" && mode != "h264" {
		http.Error(w, "Bad Remux Mode", http.StatusBadRequest)
		return
	}
	slashIdx := strings.LastIndexByte(rawRest, '/')
	if slashIdx < 0 {
		http.Error(w, "Bad Remux File", http.StatusBadRequest)
		return
	}
	filePart := rawRest[slashIdx+1:]
	vfsRest := rawRest[:slashIdx]
	cleanVFSPath := normalizeReqPath("/" + vfsRest)

	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > expUnix {
		http.Error(w, "Remux Link Expired", http.StatusForbidden)
		return
	}
	expectedSig := s.computeHLSHMAC("remux", expStr, mode, cleanVFSPath)
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(sigHex)), []byte(expectedSig)) != 1 {
		http.Error(w, "Invalid Remux Signature", http.StatusForbidden)
		return
	}

	sessKey := cleanVFSPath + "|" + mode
	if filePart == "index.m3u8" {
		ffmpegExe := DetectFFmpeg(s.remuxState.ffmpegPath())
		if ffmpegExe == "" {
			http.Error(w, "FFmpeg Not Available", http.StatusServiceUnavailable)
			return
		}
		inputURL := s.SignStreamURL(cleanVFSPath, 2*time.Hour) + "?proxy=1"
		sess, err := s.remuxState.getOrStart(sessKey, ffmpegExe, inputURL, mode == "h264")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		playlistPath := filepath.Join(sess.dir, "index.m3u8")
		firstSegPath := filepath.Join(sess.dir, "seg_00000.ts")
		deadline := time.Now().Add(remuxStartupWait)
		for time.Now().Before(deadline) {
			if _, pErr := os.Stat(playlistPath); pErr == nil {
				if _, sErr := os.Stat(firstSegPath); sErr == nil {
					break
				}
			}
			select {
			case <-r.Context().Done():
				return
			case <-sess.done:
				deadline = time.Time{}
			case <-time.After(150 * time.Millisecond):
			}
		}
		data, rdErr := os.ReadFile(playlistPath)
		if rdErr != nil || !strings.Contains(string(data), "#EXTM3U") {
			http.Error(w, "FFmpeg Remux Failed", http.StatusBadGateway)
			return
		}
		writeM3U8Response(w, r, string(data))
		return
	}

	if !reRemuxSegmentName.MatchString(filePart) {
		http.Error(w, "Forbidden Segment Name", http.StatusForbidden)
		return
	}
	sess, ok := s.remuxState.touch(sessKey)
	if !ok {
		http.Error(w, "Remux Session Expired", http.StatusNotFound)
		return
	}
	segPath := filepath.Join(sess.dir, filePart)
	f, err := os.Open(segPath)
	if err != nil {
		http.Error(w, "Segment Not Found", http.StatusNotFound)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		http.Error(w, "Segment Stat Failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, filePart, fi.ModTime(), f)
}
