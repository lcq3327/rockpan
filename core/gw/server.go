package gw

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	stdpath "path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vfs"
	"golang.org/x/net/webdav"
)

var lanCGNATPrefix = netip.MustParsePrefix("100.64.0.0/10")

const (
	// DefaultListenAddr 默认仅绑定本机回环 8730 端口（D-007 / D-013）。
	DefaultListenAddr     = "127.0.0.1:8730"
	mountCapPrefix        = "/dav/"
	relayBufSize          = 1024 * 1024 // 1 MiB 流式拷贝缓冲池，禁止整文件读入内存
	maxPooledStreamReader = 64
	pooledReaderIdleTTL   = 5 * time.Minute
)

type pooledStreamReader struct {
	key        string
	reader     *vfs.CachedFileReader
	linkURL    string
	linkPolicy driver.LinkPolicy
	linkHasHdr bool
	linkSize   int64
	linkExp    time.Time
	lastAccess time.Time
}

var relayBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, relayBufSize)
		return &b
	},
}

func init() {
	// 预注册 Obsidian 笔记库与常见文档/媒体扩展名到内存 MIME 表，
	// 避免 Windows 下 mime.TypeByExtension 对大量 .md/.canvas 文件逐个发起 HKCR 注册表系统调用。
	presetMIMEs := map[string]string{
		".md":       "text/markdown; charset=utf-8",
		".markdown": "text/markdown; charset=utf-8",
		".canvas":   "application/json",
		".yaml":     "application/yaml",
		".yml":      "application/yaml",
		".toml":     "application/toml",
		".txt":      "text/plain; charset=utf-8",
		".csv":      "text/csv; charset=utf-8",
		".mp4":      "video/mp4",
		".mkv":      "video/x-matroska",
		".mp3":      "audio/mpeg",
		".flac":     "audio/flac",
		".zip":      "application/zip",
		".docx":     "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		".xlsx":     "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		".pptx":     "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	}
	for ext, typ := range presetMIMEs {
		_ = mime.AddExtensionType(ext, typ)
	}
}

// Config 定义 WebDAV 与流中继网关参数。
type Config struct {
	ListenAddr             string
	AllowLAN               bool
	BasicUser              string
	BasicKey               string
	VFS                    *vfs.VFS
	AllowTestRedirectHTTP  bool
	PropfindRetryBaseDelay time.Duration
}

// LANStatus 描述局域网 WebDAV 动态监听的实时状态。
type LANStatus struct {
	Enabled        bool   `json:"enabled"`
	ListenAddr     string `json:"listen_addr"`
	BindIP         string `json:"bind_ip"`
	Port           int    `json:"port"`
	BaseURL        string `json:"base_url"`
	BasicUser      string `json:"basic_user"`
	SourceCodePath string `json:"source_code_path"`
}

// ValidateLANListenAddr 校验并规范化局域网 WebDAV 监听地址，仅允许绑定的可信私网（RFC1918/ULA）、Tailscale (100.64/10) 或回环 IP，严禁全网卡通配地址与公网 IP。
func ValidateLANListenAddr(addr string) (normalizedAddr string, bindIP netip.Addr, err error) {
	trimmed := strings.TrimSpace(addr)
	if trimmed == "" {
		return "", netip.Addr{}, errs.WrapWithDetail(errs.ErrPermission, "gw", "validate_lan", "empty_lan_addr", "局域网监听地址不能为空", nil)
	}
	host, portStr, splitErr := net.SplitHostPort(trimmed)
	if splitErr != nil {
		return "", netip.Addr{}, errs.WrapWithDetail(errs.ErrNotSupported, "gw", "validate_lan", "bad_lan_addr", fmt.Sprintf("非法监听地址 %q", trimmed), splitErr)
	}
	port, portErr := strconv.Atoi(strings.TrimSpace(portStr))
	if portErr != nil || port < 0 || port > 65535 {
		return "", netip.Addr{}, errs.WrapWithDetail(errs.ErrNotSupported, "gw", "validate_lan", "bad_lan_port", fmt.Sprintf("非法端口 %q", portStr), portErr)
	}
	cleanHost := strings.Trim(strings.TrimSpace(host), "[]")
	if cleanHost == "" || cleanHost == "*" {
		return "", netip.Addr{}, errs.WrapWithDetail(errs.ErrPermission, "gw", "validate_lan", "wildcard_bind_forbidden", "禁止绑定通配监听地址，请选择具体的局域网私网 IP", nil)
	}
	ip, parseErr := netip.ParseAddr(cleanHost)
	if parseErr != nil {
		return "", netip.Addr{}, errs.WrapWithDetail(errs.ErrPermission, "gw", "validate_lan", "non_ip_bind_forbidden", "局域网 WebDAV 必须绑定明确的内网 IP 地址", parseErr)
	}
	ip = ip.Unmap()
	if ip.IsUnspecified() {
		return "", netip.Addr{}, errs.WrapWithDetail(errs.ErrPermission, "gw", "validate_lan", "unspecified_bind_forbidden", "安全拦截：禁止绑定全网卡未指定监听地址，请指定明确私网 IP", nil)
	}
	if !ip.IsPrivate() && !lanCGNATPrefix.Contains(ip) && !ip.IsLoopback() {
		return "", netip.Addr{}, errs.WrapWithDetail(errs.ErrPermission, "gw", "validate_lan", "untrusted_lan_bind", "安全拦截：局域网 WebDAV 仅允许绑定 RFC1918 私网、Tailscale (100.64/10) 或回环地址", nil)
	}
	return net.JoinHostPort(ip.String(), strconv.Itoa(port)), ip, nil
}

// Server 承载本机鉴权 WebDAV Class 2 服务、302/Range 智能分流、动态局域网网关与 HMAC 签名直连流旁路。
type Server struct {
	cfg             Config
	bindIP          netip.Addr
	basicUser       string
	basicKey        string
	mountCap        string
	hmacKey         []byte
	sourceContent   []byte
	sourceModTime   time.Time
	davFS           *davFS
	davHandler      *webdav.Handler
	tokenDAVHandler *webdav.Handler
	httpSrv         *http.Server
	ln              net.Listener

	readerMu            sync.Mutex
	readers             map[string]*pooledStreamReader
	hlsState            *hlsProxyState
	remuxState          *remuxManager
	lastMediaActiveUnix atomic.Int64

	lanMu       sync.RWMutex
	lanSrv      *Server
	localDAVMu  sync.RWMutex
	localDAVSrv *Server
}

// MarkMediaStreamActive 记录最近一次活跃音视频流请求时间戳，用于观影期间后台传输让渡。
func (s *Server) MarkMediaStreamActive() {
	if s == nil {
		return
	}
	s.lastMediaActiveUnix.Store(time.Now().Unix())
}

// IsMediaStreamActive 判断近 15 秒内是否存在活跃的音视频流或 HLS 播放请求。
func (s *Server) IsMediaStreamActive() bool {
	if s == nil {
		return false
	}
	last := s.lastMediaActiveUnix.Load()
	return last > 0 && time.Now().Unix()-last <= 15
}

// NewServer 校验监听边界并初始化网关实例（未传入凭据时自动生成高熵随机凭据驻留内存）。
func NewServer(cfg Config) (*Server, error) {
	if cfg.VFS == nil {
		return nil, errors.New("gw: Config.VFS 不能为空")
	}
	addr := strings.TrimSpace(cfg.ListenAddr)
	if addr == "" {
		addr = DefaultListenAddr
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("gw: 非法监听地址 %q: %w", addr, err)
	}
	var bindIP netip.Addr
	if !cfg.AllowLAN {
		if !isLoopbackHost(host) {
			return nil, errs.WrapWithDetail(errs.ErrPermission, "gw", "init", "non_loopback_bind", "默认禁止监听非回环地址，如需局域网访问请显式开启 AllowLAN 并设置强凭据", nil)
		}
	} else {
		normAddr, parsedIP, lanErr := ValidateLANListenAddr(addr)
		if lanErr != nil {
			return nil, lanErr
		}
		addr = normAddr
		bindIP = parsedIP
		if len(strings.TrimSpace(cfg.BasicKey)) < 12 {
			return nil, errs.WrapWithDetail(errs.ErrPermission, "gw", "init", "weak_lan_cred", "开启局域网监听时必须设置至少 12 位强凭据", nil)
		}
	}
	cfg.ListenAddr = addr

	user := strings.TrimSpace(cfg.BasicUser)
	if user == "" {
		user = "rockpan"
	}
	key := strings.TrimSpace(cfg.BasicKey)
	if key == "" {
		rnd := make([]byte, 16)
		if _, err := rand.Read(rnd); err != nil {
			return nil, err
		}
		key = hex.EncodeToString(rnd)
	}

	hmacKey := make([]byte, 32)
	if _, err := rand.Read(hmacKey); err != nil {
		return nil, err
	}

	var mountCap string
	if !cfg.AllowLAN {
		capBytes := make([]byte, 16)
		if _, err := rand.Read(capBytes); err != nil {
			return nil, err
		}
		mountCap = hex.EncodeToString(capBytes)
	}

	var srcContent []byte
	var srcMod time.Time
	if cfg.AllowLAN {
		srcContent = buildSourceCodeText()
		srcMod = time.Now().UTC().Truncate(time.Second)
	}

	dfs := newDAVFS(cfg.VFS, cfg.AllowLAN, cfg.PropfindRetryBaseDelay)
	lockSys := webdav.NewMemLS()
	var tokenHandler *webdav.Handler
	if mountCap != "" {
		tokenHandler = &webdav.Handler{
			Prefix:     mountCapPrefix + mountCap,
			FileSystem: dfs,
			LockSystem: lockSys,
		}
	}
	s := &Server{
		cfg:           cfg,
		bindIP:        bindIP,
		basicUser:     user,
		basicKey:      key,
		mountCap:      mountCap,
		hmacKey:       hmacKey,
		sourceContent: srcContent,
		sourceModTime: srcMod,
		davFS:         dfs,
		davHandler: &webdav.Handler{
			FileSystem: dfs,
			LockSystem: lockSys,
		},
		tokenDAVHandler: tokenHandler,
		readers:         make(map[string]*pooledStreamReader),
		hlsState:        newHLSProxyState(cfg.AllowTestRedirectHTTP),
		remuxState:      newRemuxManager(),
	}
	s.httpSrv = &http.Server{
		Handler:           http.HandlerFunc(s.serveHTTP),
		ReadHeaderTimeout: 15 * time.Second,
	}
	return s, nil
}

// Start 启动监听并在后台运行网关（支持传入 :0 自动分配空闲端口供测试使用）。
func (s *Server) Start() error {
	ln, err := net.Listen("tcp", s.cfg.ListenAddr)
	if err != nil {
		return err
	}
	s.ln = ln
	go func() {
		_ = s.httpSrv.Serve(ln)
	}()
	return nil
}

// Close 优雅停止主网关与可能开启的局域网子网关监听，并清理分块读句柄与 FFmpeg 转码会话。
func (s *Server) Close(ctx context.Context) error {
	_ = s.DisableLocalDAV(ctx)
	_ = s.DisableLAN(ctx)
	if s.remuxState != nil {
		s.remuxState.closeAll()
	}
	s.readerMu.Lock()
	for k, pr := range s.readers {
		if pr.reader != nil {
			_ = pr.reader.Close()
		}
		delete(s.readers, k)
	}
	s.readerMu.Unlock()
	if s.httpSrv == nil {
		return nil
	}
	s.httpSrv.SetKeepAlivesEnabled(false)
	return s.httpSrv.Shutdown(ctx)
}

// InvalidatePooledLinks 清空网关缓存的 302 直链与 HLS M3U8 列表缓存，并释放空闲上游连接池，确保网络恢复或自愈后立即刷新。
func (s *Server) InvalidatePooledLinks() {
	if s == nil {
		return
	}
	s.readerMu.Lock()
	for _, pr := range s.readers {
		pr.linkURL = ""
		pr.linkExp = time.Time{}
	}
	s.readerMu.Unlock()
	if s.hlsState != nil {
		s.hlsState.clearPlaylists()
		if s.hlsState.httpCli != nil {
			s.hlsState.httpCli.CloseIdleConnections()
		}
	}
}

// EnableLAN 动态启停或热更新独立局域网 WebDAV 监听（仅允许选定私网/Tailscale IP 且必须提供 ≥12 位强凭据，根目录自动暴露只读 SOURCE-CODE.txt）。
func (s *Server) EnableLAN(ctx context.Context, listenAddr, basicUser, basicKey string) (LANStatus, error) {
	normAddr, _, err := ValidateLANListenAddr(listenAddr)
	if err != nil {
		return LANStatus{}, err
	}
	trimmedKey := strings.TrimSpace(basicKey)
	if len(trimmedKey) < 12 {
		return LANStatus{}, errs.WrapWithDetail(errs.ErrPermission, "gw", "enable_lan", "weak_lan_cred", "开启局域网监听时必须设置至少 12 位强凭据", nil)
	}
	trimmedUser := strings.TrimSpace(basicUser)
	if trimmedUser == "" {
		trimmedUser = s.basicUser
	}

	s.lanMu.Lock()
	defer s.lanMu.Unlock()

	if s.lanSrv != nil {
		if s.lanSrv.httpSrv != nil {
			s.lanSrv.httpSrv.SetKeepAlivesEnabled(false)
		}
		shutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if cErr := s.lanSrv.Close(shutCtx); errors.Is(cErr, context.DeadlineExceeded) && ctx.Err() == nil && s.lanSrv.httpSrv != nil {
			_ = s.lanSrv.httpSrv.Close()
		}
		cancel()
		s.lanSrv = nil
	}

	lanSrv, err := NewServer(Config{
		ListenAddr:             normAddr,
		AllowLAN:               true,
		BasicUser:              trimmedUser,
		BasicKey:               trimmedKey,
		VFS:                    s.cfg.VFS,
		AllowTestRedirectHTTP:  s.cfg.AllowTestRedirectHTTP,
		PropfindRetryBaseDelay: s.cfg.PropfindRetryBaseDelay,
	})
	if err != nil {
		return LANStatus{}, err
	}
	if err := lanSrv.Start(); err != nil {
		return LANStatus{}, err
	}
	s.lanSrv = lanSrv
	return lanSrv.ownLANStatus(), nil
}

// DisableLAN 停止当前激活的局域网 WebDAV 监听（主回环网关保持运行）。
func (s *Server) DisableLAN(ctx context.Context) error {
	s.lanMu.Lock()
	lan := s.lanSrv
	s.lanSrv = nil
	s.lanMu.Unlock()
	if lan == nil {
		return nil
	}
	if lan.httpSrv != nil {
		lan.httpSrv.SetKeepAlivesEnabled(false)
	}
	shutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := lan.Close(shutCtx)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil && lan.httpSrv != nil {
		_ = lan.httpSrv.Close()
		return nil
	}
	return err
}

// LANStatus 返回当前局域网 WebDAV 监听状态快照。
func (s *Server) LANStatus() LANStatus {
	s.lanMu.RLock()
	lan := s.lanSrv
	s.lanMu.RUnlock()
	if lan != nil {
		return lan.ownLANStatus()
	}
	if s.cfg.AllowLAN {
		return s.ownLANStatus()
	}
	return LANStatus{
		Enabled:        false,
		SourceCodePath: SourceCodeVFSPath,
	}
}

// LANCredentials 返回当前激活局域网监听的 BasicAuth 凭据（未启用时 ok=false，严禁写入日志）。
func (s *Server) LANCredentials() (user string, key string, ok bool) {
	s.lanMu.RLock()
	lan := s.lanSrv
	s.lanMu.RUnlock()
	if lan != nil {
		return lan.basicUser, lan.basicKey, true
	}
	if s.cfg.AllowLAN {
		return s.basicUser, s.basicKey, true
	}
	return "", "", false
}

func (s *Server) ownLANStatus() LANStatus {
	actual := s.Addr()
	host, portStr, _ := net.SplitHostPort(actual)
	port, _ := strconv.Atoi(portStr)
	cleanHost := strings.Trim(host, "[]")
	if cleanHost == "" && s.bindIP.IsValid() {
		cleanHost = s.bindIP.String()
	}
	return LANStatus{
		Enabled:        true,
		ListenAddr:     actual,
		BindIP:         cleanHost,
		Port:           port,
		BaseURL:        s.BaseURL(),
		BasicUser:      s.basicUser,
		SourceCodePath: SourceCodeVFSPath,
	}
}

// Addr 返回实际监听的 host:port（如 "127.0.0.1:8730"）。
func (s *Server) Addr() string {
	if s.ln != nil {
		return s.ln.Addr().String()
	}
	return s.cfg.ListenAddr
}

// BaseURL 返回网关基础 HTTP 地址（不含末尾斜杠）。
func (s *Server) BaseURL() string {
	return "http://" + s.Addr()
}

// Credentials 返回当前网关内存中生效的 BasicAuth 用户名与凭据（仅供进程内挂载器使用，严禁写入日志）。
func (s *Server) Credentials() (user string, key string) {
	return s.basicUser, s.basicKey
}

// MountToken 返回本机回环网关随机生成的路径能力令牌（供 Windows 回环挂载绕开 BasicAuthLevel=1 限制；局域网模式恒为空且绝不写入日志）。
func (s *Server) MountToken() string {
	if s == nil || s.cfg.AllowLAN {
		return ""
	}
	return s.mountCap
}

// SignStreamURL 签发带有效期的 HMAC 本机直连流 URL（D-014：供外部播放器绕开 WebClient 4GB 限制直接拖拽 >4GB 视频）。
func (s *Server) SignStreamURL(vfsPath string, ttl time.Duration) string {
	if ttl <= 0 {
		ttl = 6 * time.Hour
	}
	cleanP := normalizeReqPath(vfsPath)
	exp := strconv.FormatInt(time.Now().Add(ttl).Unix(), 10)
	sig := s.computeHMAC(exp, cleanP)

	segs := strings.Split(strings.TrimPrefix(cleanP, "/"), "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return fmt.Sprintf("%s/s/%s/%s/%s", s.BaseURL(), exp, sig, strings.Join(segs, "/"))
}

func (s *Server) computeHMAC(expStr, cleanVFSPath string) string {
	mac := hmac.New(sha256.New, s.hmacKey)
	_, _ = mac.Write([]byte(expStr + "\n" + cleanVFSPath))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	// 1. Host 头校验（回环模式阻断 DNS Rebinding；局域网模式仅放行私网/Tailscale/回环/.local 主机）。
	if !s.cfg.AllowLAN {
		if !isAllowedRequestHost(r.Host) {
			http.Error(w, "Forbidden Host", http.StatusForbidden)
			return
		}
	} else if !isAllowedLANRequestHost(r.Host, s.bindIP) {
		http.Error(w, "Forbidden Host", http.StatusForbidden)
		return
	}

	// 2. HMAC 签名直连流旁路：/s/<exp>/<sig>/<vfsPath...>、/s-hls/...、/s-hls-seg/...、/s-remux/...
	if strings.HasPrefix(r.URL.Path, "/s/") {
		if applyLoopbackCORS(w, r) {
			return
		}
		s.handleSignedStream(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/s-hls/") {
		if applyLoopbackCORS(w, r) {
			return
		}
		s.handleSignedHLSPlaylist(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/s-hls-seg/") {
		if applyLoopbackCORS(w, r) {
			return
		}
		s.handleHLSSegment(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/s-remux/") {
		if applyLoopbackCORS(w, r) {
			return
		}
		s.handleSignedRemux(w, r)
		return
	}

	// 2b. 本机回环专用 WebDAV 能力令牌路径与根 OPTIONS 探测（免触发 BasicAuth 401 以绕开 Win11 家庭版 BasicAuthLevel=1 拦截）。
	useTokenHandler := false
	effVFSPath := r.URL.Path
	if !s.cfg.AllowLAN && s.mountCap != "" {
		if r.Method == http.MethodOptions && (r.URL.Path == "/" || r.URL.Path == "") {
			w.Header().Set("Allow", "OPTIONS, LOCK, PUT, MKCOL, GET, HEAD, POST, DELETE, PROPPATCH, PROPFIND, COPY, MOVE, UNLOCK")
			w.Header().Set("DAV", "1, 2")
			w.Header().Set("MS-Author-Via", "DAV")
			w.WriteHeader(http.StatusOK)
			return
		}
		if strings.HasPrefix(r.URL.Path, mountCapPrefix) && s.tokenDAVHandler != nil {
			rest := strings.TrimPrefix(r.URL.Path, mountCapPrefix)
			cand, subPath, _ := strings.Cut(rest, "/")
			if subtle.ConstantTimeCompare([]byte(cand), []byte(s.mountCap)) != 1 {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			useTokenHandler = true
			effVFSPath = normalizeReqPath("/" + subPath)
		}
	}

	// 3. BasicAuth 常量时间鉴权（能力令牌路径已在 Step 2b 完成常量时间鉴权与 Host 隔离）。
	if !useTokenHandler {
		u, k, ok := r.BasicAuth()
		userOK := subtle.ConstantTimeCompare([]byte(u), []byte(s.basicUser)) == 1
		keyOK := subtle.ConstantTimeCompare([]byte(k), []byte(s.basicKey)) == 1
		if !ok || !userOK || !keyOK {
			w.Header().Set("WWW-Authenticate", `Basic realm="RockPan WebDAV"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
	}

	// 3b. 局域网模式下根目录自动暴露 AGPL-3.0 §13 虚拟文件 /SOURCE-CODE.txt（严格只读）。
	if s.cfg.AllowLAN && isSourceCodePath(effVFSPath) {
		switch r.Method {
		case http.MethodPut, http.MethodDelete, http.MethodPost, "MKCOL", "MOVE":
			http.Error(w, "Forbidden: SOURCE-CODE.txt is read-only", http.StatusForbidden)
			return
		case http.MethodGet, http.MethodHead:
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("ETag", computeETag(s.sourceModTime, int64(len(s.sourceContent))))
			http.ServeContent(w, r, SourceCodeFileName, s.sourceModTime, bytes.NewReader(s.sourceContent))
			return
		}
	}

	// 4. PROPPATCH 优雅返回 501 Not Implemented（设计方案 §23.3：避免探测自定义属性的客户端把 403/500 当成致命故障）。
	// 严守 D-019 红线：完整保留 DAV Class 2 LOCK / UNLOCK，保障 Windows Office / WPS 两段式保存。
	if r.Method == "PROPPATCH" {
		http.Error(w, "Not Implemented", http.StatusNotImplemented)
		return
	}

	// 4b. 只读挂载写操作显式返回 403 Forbidden（避免 x/net/webdav 将 os.ErrPermission 误报为 404 导致 FUSE/管理器提示路径不存在）。
	if r.Method == http.MethodPut || r.Method == "MKCOL" || r.Method == http.MethodDelete || r.Method == "MOVE" {
		if binding, _, resErr := s.cfg.VFS.Resolve(effVFSPath); resErr == nil && binding.Mount.ReadOnly {
			http.Error(w, "Read-only mount", http.StatusForbidden)
			return
		}
	}

	// 5. PUT 的 If-Match / If-None-Match ETag 条件并发保护（兼容 Obsidian Remotely Save 冲突检测与防覆盖新建）。
	if r.Method == http.MethodPut {
		ifMatch := strings.TrimSpace(r.Header.Get("If-Match"))
		ifNoneMatch := strings.TrimSpace(r.Header.Get("If-None-Match"))
		if ifMatch != "" || ifNoneMatch != "" {
			ent, statErr := s.cfg.VFS.Stat(r.Context(), effVFSPath)
			if statErr != nil && !errors.Is(statErr, errs.ErrNotFound) {
				http.Error(w, statErr.Error(), errs.HTTPStatus(statErr))
				return
			}
			exists := statErr == nil
			curETag := ""
			if exists && !ent.IsDir {
				curETag = computeEntryETag(ent)
			}
			if ifMatch != "" {
				if !exists || ent.IsDir || !etagMatchesHeader(ifMatch, curETag, false) {
					http.Error(w, "Precondition Failed", http.StatusPreconditionFailed)
					return
				}
			}
			if ifNoneMatch != "" {
				if ifNoneMatch == "*" {
					if exists {
						http.Error(w, "Precondition Failed", http.StatusPreconditionFailed)
						return
					}
				} else if exists && !ent.IsDir && etagMatchesHeader(ifNoneMatch, curETag, true) {
					http.Error(w, "Precondition Failed", http.StatusPreconditionFailed)
					return
				}
			}
		}
	}

	// 5b. 并发 PROPFIND singleflight 请求合并与 429 指数退避（保护 Obsidian 并发扫描不被上游限流）。
	if r.Method == "PROPFIND" && s.davFS != nil {
		depth := strings.TrimSpace(r.Header.Get("Depth"))
		if depth == "" || depth == "0" || depth == "1" || strings.EqualFold(depth, "infinity") {
			cleanPath := normalizeReqPath(effVFSPath)
			fi, statErr := s.davFS.statCoalesced(r.Context(), cleanPath)
			if statErr != nil {
				if errors.Is(statErr, errs.ErrRateLimited) {
					w.Header().Set("Retry-After", "2")
					http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
					return
				}
				http.Error(w, statErr.Error(), errs.HTTPStatus(statErr))
				return
			}
			var dirEntries []driver.Entry
			hasEntries := false
			if fi.IsDir() && depth != "0" {
				entries, listErr := s.davFS.listDirCoalesced(r.Context(), cleanPath)
				if listErr != nil {
					if errors.Is(listErr, errs.ErrRateLimited) {
						w.Header().Set("Retry-After", "2")
						http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
						return
					}
					http.Error(w, listErr.Error(), errs.HTTPStatus(listErr))
					return
				}
				dirEntries = entries
				hasEntries = true
			}
			r = r.WithContext(withPropfindSnapshot(r.Context(), cleanPath, fi, dirEntries, hasEntries))
		}
	}

	// 6. 文件 GET / HEAD 走条件缓存校验、智能 302 或流式 1MiB 缓冲 Range 中继；目录与其他 WebDAV 方法交由 DAV Class 2 处理器。
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		ent, err := s.cfg.VFS.Stat(r.Context(), effVFSPath)
		if err != nil {
			http.Error(w, err.Error(), errs.HTTPStatus(err))
			return
		}
		if !ent.IsDir {
			s.serveFileContent(w, r, effVFSPath, ent)
			return
		}
	}

	if useTokenHandler && s.tokenDAVHandler != nil {
		s.tokenDAVHandler.ServeHTTP(w, r)
		return
	}
	s.davHandler.ServeHTTP(w, r)
}

func (s *Server) handleSignedStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	trimmed := strings.TrimPrefix(r.URL.Path, "/s/")
	parts := strings.SplitN(trimmed, "/", 3)
	if len(parts) < 3 {
		http.Error(w, "Bad Stream URL", http.StatusBadRequest)
		return
	}
	expStr, sigHex, rawRest := parts[0], parts[1], parts[2]
	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > expUnix {
		http.Error(w, "Stream Link Expired", http.StatusForbidden)
		return
	}
	cleanVFSPath := normalizeReqPath("/" + rawRest)
	expectedSig := s.computeHMAC(expStr, cleanVFSPath)
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(sigHex)), []byte(expectedSig)) != 1 {
		http.Error(w, "Invalid Stream Signature", http.StatusForbidden)
		return
	}

	ent, err := s.cfg.VFS.Stat(r.Context(), cleanVFSPath)
	if err != nil || ent.IsDir {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	s.serveFileContent(w, r, cleanVFSPath, ent)
}

func (s *Server) getPooledReader(vfsPath string, ent driver.Entry) *pooledStreamReader {
	key := fmt.Sprintf("%s|%d|%d|%s", vfsPath, ent.Size, ent.ModTime.UnixNano(), ent.Hash)
	now := time.Now()
	s.readerMu.Lock()
	defer s.readerMu.Unlock()
	if pr, ok := s.readers[key]; ok {
		pr.lastAccess = now
		return pr
	}
	if len(s.readers) >= maxPooledStreamReader {
		for k, pr := range s.readers {
			if now.Sub(pr.lastAccess) > pooledReaderIdleTTL {
				_ = pr.reader.Close()
				delete(s.readers, k)
			}
		}
	}
	if len(s.readers) >= maxPooledStreamReader {
		var oldestKey string
		var oldestAt time.Time
		for k, pr := range s.readers {
			if oldestKey == "" || pr.lastAccess.Before(oldestAt) {
				oldestKey = k
				oldestAt = pr.lastAccess
			}
		}
		if oldestKey != "" {
			_ = s.readers[oldestKey].reader.Close()
			delete(s.readers, oldestKey)
		}
	}
	pr := &pooledStreamReader{
		key:        key,
		reader:     s.cfg.VFS.NewCachedFileReader(vfsPath, ent),
		lastAccess: now,
	}
	s.readers[key] = pr
	return pr
}

func (s *Server) serveFileContent(w http.ResponseWriter, r *http.Request, vfsPath string, ent driver.Entry) {
	preETag := computeEntryETag(ent)
	if ifMatch := strings.TrimSpace(r.Header.Get("If-Match")); ifMatch != "" {
		if !etagMatchesHeader(ifMatch, preETag, false) {
			http.Error(w, "Precondition Failed", http.StatusPreconditionFailed)
			return
		}
	}
	if ifNoneMatch := strings.TrimSpace(r.Header.Get("If-None-Match")); ifNoneMatch != "" {
		if etagMatchesHeader(ifNoneMatch, preETag, true) {
			w.Header().Set("ETag", preETag)
			w.Header().Set("Last-Modified", ent.ModTime.UTC().Format(http.TimeFormat))
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}

	binding, _, err := s.cfg.VFS.Resolve(vfsPath)
	if err != nil {
		http.Error(w, err.Error(), errs.HTTPStatus(err))
		return
	}

	forceProxy := r.URL.Query().Get("proxy") == "1"
	// 按挂载点生效的场景配置档决定分流策略（obsidian 强制 proxy 保 ETag；stream/docs/transfer 默认优先 302）。
	linkMode := vfs.EffectiveLinkMode(binding.Mount.Profile, binding.Mount.LinkMode)
	if forceProxy {
		linkMode = "proxy"
	}

	totalSize := ent.Size
	pr := s.getPooledReader(vfsPath, ent)
	if linkMode != "proxy" {
		now := time.Now()
		s.readerMu.Lock()
		cachedValid := pr.linkExp.After(now) && pr.linkURL != ""
		linkURL := pr.linkURL
		linkPolicy := pr.linkPolicy
		linkHasHdr := pr.linkHasHdr
		linkSize := pr.linkSize
		s.readerMu.Unlock()

		if !cachedValid {
			lk, _, resErr := s.cfg.VFS.ResolveLink(r.Context(), vfsPath, r.Header)
			if resErr != nil {
				http.Error(w, resErr.Error(), errs.HTTPStatus(resErr))
				return
			}
			linkURL = lk.URL
			linkPolicy = lk.Policy
			linkHasHdr = len(lk.Header) > 0
			linkSize = lk.ContentLength
			s.readerMu.Lock()
			pr.linkURL = linkURL
			pr.linkPolicy = linkPolicy
			pr.linkHasHdr = linkHasHdr
			pr.linkSize = linkSize
			pr.linkExp = now.Add(vfs.DefaultReadLinkTTL)
			s.readerMu.Unlock()
		}
		if linkSize > 0 {
			totalSize = linkSize
		}

		canRedirect := linkURL != "" &&
			!linkHasHdr &&
			linkPolicy != driver.LinkMustProxy &&
			(linkMode == "redirect" || linkPolicy == driver.LinkAuto)
		if canRedirect {
			if ValidateRedirectURL(linkURL, s.cfg.AllowTestRedirectHTTP) == nil {
				http.Redirect(w, r, linkURL, http.StatusFound)
				return
			}
		}
	} else if sz := pr.reader.Size(); sz > 0 {
		totalSize = sz
	}
	if totalSize <= 0 {
		if sz := pr.reader.EnsureSize(r.Context()); sz > 0 {
			totalSize = sz
		}
	}

	mimeType := detectStaticMIME(ent.Name)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("ETag", computeETagWithHash(ent.Hash, ent.ModTime, totalSize))
	w.Header().Set("Last-Modified", ent.ModTime.UTC().Format(http.TimeFormat))
	w.Header().Set("Content-Type", mimeType)
	if r.Method == http.MethodGet && (strings.HasPrefix(mimeType, "video/") || strings.HasPrefix(mimeType, "audio/")) {
		s.MarkMediaStreamActive()
	}

	rangeHdr := strings.TrimSpace(r.Header.Get("Range"))
	var start, length int64 = 0, totalSize
	isPartial := false

	if rangeHdr != "" {
		if totalSize == 0 {
			w.Header().Set("Content-Range", "bytes */0")
			http.Error(w, "Range Not Satisfiable", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		rngStart, rngEnd, ok := parseSingleByteRange(rangeHdr, totalSize)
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
	if r.Method == http.MethodHead {
		if isPartial {
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		return
	}

	if length == 0 {
		if isPartial {
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		return
	}

	// 通过共享 CachedFileReader（2 MiB LRU + singleflight + 顺序预读 + 失效自动重签直链）流式输出。
	const readSlice int64 = 256 * 1024
	bufPtr := relayBufPool.Get().(*[]byte)
	defer relayBufPool.Put(bufPtr)
	buf := *bufPtr
	if int64(len(buf)) > readSlice {
		buf = buf[:readSlice]
	}

	// 先读取首块再写状态头，确保上游失败时仍能准确返回错误状态码而非半截 200。
	firstWant := length
	if firstWant > int64(len(buf)) {
		firstWant = int64(len(buf))
	}
	n, readErr := pr.reader.ReadAt(r.Context(), buf[:firstWant], start)
	if n == 0 && readErr != nil && !errors.Is(readErr, io.EOF) {
		http.Error(w, readErr.Error(), errs.HTTPStatus(readErr))
		return
	}

	if isPartial {
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.WriteHeader(http.StatusOK)
	}

	var sent int64
	if n > 0 {
		if _, wErr := w.Write(buf[:n]); wErr != nil {
			return
		}
		sent += int64(n)
	}
	for sent < length && readErr == nil {
		want := length - sent
		if want > int64(len(buf)) {
			want = int64(len(buf))
		}
		n, readErr = pr.reader.ReadAt(r.Context(), buf[:want], start+sent)
		if n > 0 {
			if _, wErr := w.Write(buf[:n]); wErr != nil {
				return
			}
			sent += int64(n)
		}
		if n == 0 {
			break
		}
	}
}

func applyLoopbackCORS(w http.ResponseWriter, r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin != "" {
		if u, err := url.Parse(origin); err == nil {
			sch := strings.ToLower(u.Scheme)
			if (sch == "http" || sch == "https") && isLoopbackHost(u.Hostname()) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Range, Content-Type, Authorization")
				w.Header().Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges, Content-Type, ETag")
			}
		}
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	return false
}

func parseSingleByteRange(rangeHeader string, size int64) (start int64, end int64, ok bool) {
	if !strings.HasPrefix(rangeHeader, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(rangeHeader, "bytes="))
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
		// 后缀范围 bytes=-500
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

func normalizeReqPath(p string) string {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if s == "" || s == "/" {
		return "/"
	}
	return stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func isAllowedRequestHost(hostPort string) bool {
	if hostPort == "" {
		return false
	}
	h := hostPort
	if splitHost, _, err := net.SplitHostPort(hostPort); err == nil {
		h = splitHost
	} else {
		// 处理 Windows WebClient 可能发送的不带端口的 127.0.0.1 或 [::1]
		h = strings.Trim(h, "[]")
	}
	return isLoopbackHost(h)
}

func isAllowedLANRequestHost(hostPort string, bindIP netip.Addr) bool {
	if hostPort == "" {
		return false
	}
	h := hostPort
	if splitHost, _, err := net.SplitHostPort(hostPort); err == nil {
		h = splitHost
	} else {
		h = strings.Trim(h, "[]")
	}
	if isLoopbackHost(h) || strings.HasSuffix(strings.ToLower(h), ".local") {
		return true
	}
	ip, err := netip.ParseAddr(strings.Trim(h, "[]"))
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	if bindIP.IsValid() && ip == bindIP {
		return true
	}
	return ip.IsPrivate() || lanCGNATPrefix.Contains(ip) || ip.IsLoopback()
}

// etagMatchesHeader 按 RFC 7232 匹配 If-Match（强比较）或 If-None-Match（允许 W/ 弱比较）条件列表。
func etagMatchesHeader(headerVal, currentETag string, allowWeak bool) bool {
	raw := strings.TrimSpace(headerVal)
	if raw == "" || currentETag == "" {
		return false
	}
	if raw == "*" {
		return true
	}
	for _, part := range strings.Split(raw, ",") {
		cand := strings.TrimSpace(part)
		if cand == "" {
			continue
		}
		if strings.HasPrefix(cand, "W/") || strings.HasPrefix(cand, "w/") {
			if !allowWeak {
				continue
			}
			cand = strings.TrimSpace(cand[2:])
		}
		if cand == currentETag {
			return true
		}
		if !strings.Contains(cand, `"`) && `"`+cand+`"` == currentETag {
			return true
		}
	}
	return false
}
