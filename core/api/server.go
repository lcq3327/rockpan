// Package api 实现面向桌面 WebView 的受保护本机回环桥接服务（127.0.0.1 动态端口 + Host/Origin/CSRF 校验 + 随机会话鉴权），
// 承载环境体检、五盘加密建号、本地回环 OAuth、代理预检与盘符挂载管理，绝不向前端回传任何明文凭据。
package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	stdpath "path"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lcq3327/rockpan/core/auth"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/cloud189"
	"github.com/lcq3327/rockpan/core/driver/gdrive"
	"github.com/lcq3327/rockpan/core/driver/quarkuc"
	"github.com/lcq3327/rockpan/core/driver/wopan"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/share"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/syncmount"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/version"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

const sidCookieKey = "rp_sid"

// StreamURLSigner 抽象本机网关的 HMAC 签名流签发能力，使无网关轻量单测与无头/移动端可按需注入。
type StreamURLSigner interface {
	SignStreamURL(vfsPath string, ttl time.Duration) string
}

// VideoStreamURLSigner 为支持云端 HLS 代理与本机 FFmpeg 按需封装/转码的可选网关扩展接口。
type VideoStreamURLSigner interface {
	SignHLSURL(vfsPath, quality string, ttl time.Duration) string
	SignRemuxURL(vfsPath, mode string, ttl time.Duration) string
	SetFFmpegPath(path string)
}

// Config 配置本机 UI 桥接与静态资源服务。
type Config struct {
	ListenAddr         string // 默认 "127.0.0.1:0"
	Store              *store.Store
	Vault              *vault.Vault
	DriverMgr          *driver.Manager
	VFS                *vfs.VFS
	Xfer               *xfer.Engine
	Gateway            *gw.Server
	StreamSigner       StreamURLSigner
	Platform           platform.Platform
	StaticFS           fs.FS
	// 外部桥接与可选工具链
	OpenURLFn           func(url string) error
	LaunchPlayerFn      func(playerExe, streamURL string) error
	SpawnHelperFn       func(spec LoginHelperSpec) error
	StagingDir          string
	WinFspOps           WinFspOps
	SelfUpdateSupported bool
	CheckExeWritableFn  func() error
	ApplySelfUpdateFn   func(req SelfUpdateApplyRequest) error
	ExtraDiagInfoFn     func() map[string]any
	C189QREndpoints    *cloud189.QREndpoints
	QuarkUCQREndpoints *quarkuc.QREndpoints
	WoPanQREndpoints   *wopan.QREndpoints
	ShareEndpoints     *share.Endpoints
	CryptKDF           *vfs.CryptKDFParams
	WoPanRoundTripper  http.RoundTripper
	OAuthHTTPClient    *http.Client
	ExtraDiagLogsFn    func() []string
	ProbeScheduler     *driver.ProbeScheduler
	OnVaultUnlocked      func(ctx context.Context)
	OnVaultLocked        func(ctx context.Context) error
	VaultLockWaitTimeout time.Duration
	ProxyDetectFn       func(ctx context.Context) auth.ProxyDetectResult
	BaiduDeviceEndpoint string
	BaiduTokenEndpoint  string
	BaiduWebQREndpoints     *baidu.WebQREndpoints
	GoogleTokenEndpoint     string
	SearchIndexInitialDelay time.Duration
	SearchIndexTickInterval time.Duration
	WebConsole              WebConsoleConfig
	MCPOverride             MCPRuntimeOverride
}

// Server 提供受随机会话保护的本机 UI 桥接服务。
type Server struct {
	cfg        Config
	launchCode string
	authKey    string
	webConsole *webConsoleState
	partStreamKey []byte
	diagLogs        *diagLogRing
	vaultOpMu       sync.Mutex
	vaultPwdLimiter *masterPasswordRateLimiter
	probeSchedMu    sync.Mutex
	probeSched      *driver.ProbeScheduler
	probeClosed     bool
	statusNotes   sync.Map
	scanSessions  sync.Map
	smsSessions   sync.Map
	oauthSessions    sync.Map
	shareSessions    sync.Map
	driveUploadGates    sync.Map
	connectRootDirs     sync.Map
	autoMountInProgress atomic.Bool
	quickAccessMu       sync.Mutex
	mediaProgressMu     sync.Mutex
	mediaLibMu          sync.Mutex
	mediaLibScanMu      sync.Mutex
	thumbCacheMu        sync.Mutex
	thumbCache          *thumbLRUCache
	dedupeMu            sync.Mutex
	dedupeScans         map[string]*dedupeScanJob
	latestDedupeID      string
	emptyDirMu          sync.Mutex
	emptyDirScans       map[string]*emptyDirScanJob
	latestEmptyDirID    string
	localRootsMu        sync.Mutex
	localRootsCached    []LocalFSRoot
	localRootsKey       string
	localRootsAt        time.Time
	searchIdxMu         sync.Mutex
	searchIdxCancel     context.CancelFunc
	searchIdxWG         sync.WaitGroup
	searchIdxRunning    atomic.Bool
	searchIdxLastRun    atomic.Int64
	searchIdxLastErr    string
	startedAt           time.Time
	winfspMu            sync.Mutex
	winfspState         winfspRuntimeState
	selfUpdateMu              sync.Mutex
	selfUpdateState           SelfUpdateStateDTO
	stagedUpdate              *stagedPortableUpdate
	lastCheckedUpdate         *cachedUpdateCandidate
	selfUpdateCancel          context.CancelFunc
	selfUpdateTaskID          uint64
	selfUpdateOnTerminalHook  func(taskID uint64)
	selfUpdateOnDeferDoneHook func(taskID uint64)
	mcpState            mcpRuntimeState
	syncMountMu         sync.Mutex
	syncMountMgr        *syncmount.SessionManager
	syncMountStage      *syncMountStagingStore
	syncMountConsumedMu sync.Mutex
	mountAllocMu        sync.Mutex
	reservedMountSlots  map[string]map[uint64]string
	mountAllocSeq       uint64
	httpSrv             *http.Server
	ln                  net.Listener
}

// SetAutoMountInProgress 更新启动后台自动挂载恢复状态。
func (s *Server) SetAutoMountInProgress(active bool) {
	if s != nil {
		s.autoMountInProgress.Store(active)
	}
}

// IsAutoMountInProgress 返回后台启动自动挂载是否仍在进行中。
func (s *Server) IsAutoMountInProgress() bool {
	return s != nil && s.autoMountInProgress.Load()
}

// NewServer 初始化本机回环 API 与静态页面服务。
func NewServer(cfg Config) (*Server, error) {
	addr := strings.TrimSpace(cfg.ListenAddr)
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if cfg.WebConsole.Enabled && cfg.WebConsole.AllowLAN {
		normAddr, _, lanErr := gw.ValidateLANListenAddr(addr)
		if lanErr != nil {
			return nil, lanErr
		}
		addr = normAddr
	} else {
		if ip := net.ParseIP(host); (ip == nil || !ip.IsLoopback()) && strings.ToLower(host) != "localhost" {
			return nil, errs.WrapWithDetail(errs.ErrPermission, "api", "init", "loopback_only", "UI 桥接服务仅允许绑定 127.0.0.1 回环地址", nil)
		}
	}
	wcCfg := cfg.WebConsole
	cfg.WebConsole.AdminPassphrase = ""
	cfg.ListenAddr = addr
	if cfg.OpenURLFn == nil {
		cfg.OpenURLFn = defaultOpenBrowser
	}
	if cfg.StreamSigner == nil && cfg.Gateway != nil {
		cfg.StreamSigner = cfg.Gateway
	}

	lc, err := randomHex(16)
	if err != nil {
		return nil, err
	}
	ak, err := randomHex(24)
	if err != nil {
		return nil, err
	}
	pk := make([]byte, 32)
	if _, err := rand.Read(pk); err != nil {
		return nil, err
	}

	s := &Server{
		cfg:           cfg,
		launchCode:    lc,
		authKey:       ak,
		partStreamKey: pk,
		diagLogs:      newDiagLogRing(diagLogRingCapacity),
		probeSched:    cfg.ProbeScheduler,
		startedAt:     time.Now(),
	}
	wc, wcErr := newWebConsoleState(
		wcCfg,
		cfg.Store,
		cfg.VFS,
		s.isVaultLocked,
		s.isPathCryptConfiguredInStore,
		s.Addr,
	)
	if wcErr != nil {
		return nil, wcErr
	}
	s.webConsole = wc
	if cfg.Xfer != nil && cfg.Gateway != nil {
		cfg.Xfer.SetMediaActiveFn(cfg.Gateway.IsMediaStreamActive)
	}
	s.applyPersistedPerfTuning(context.Background())
	s.httpSrv = &http.Server{
		Handler:           http.HandlerFunc(s.serveHTTP),
		ReadHeaderTimeout: 15 * time.Second,
	}
	return s, nil
}

func (s *Server) webConsoleEnabled() bool {
	return s != nil && s.webConsole != nil && s.webConsole.enabled
}

func (s *Server) isPathCryptConfiguredInStore(ctx context.Context, vfsPath string) bool {
	if s.cfg.Store == nil {
		return false
	}
	var mountID, cloudPath string
	if s.cfg.VFS != nil {
		if binding, cp, err := s.cfg.VFS.Resolve(vfsPath); err == nil && binding.Mount.ID != "" {
			mountID = binding.Mount.ID
			cloudPath = cp
		}
	}
	if mountID == "" {
		clean := normalizeBrowserVFSPath(vfsPath)
		mounts, err := s.cfg.Store.ListMounts(ctx)
		if err != nil {
			return false
		}
		var bestMP string
		for _, m := range mounts {
			mp := normalizeBrowserVFSPath(m.VFSPath)
			if mp == "/" || mp == "" {
				continue
			}
			if (clean == mp || strings.HasPrefix(clean, mp+"/")) && len(mp) > len(bestMP) {
				bestMP = mp
				mountID = m.ID
			}
		}
		if mountID == "" {
			return false
		}
		if clean == bestMP {
			cloudPath = "/"
		} else {
			cloudPath = "/" + strings.TrimPrefix(clean, bestMP+"/")
		}
	}
	env, ok := s.loadCryptMountEnvelope(ctx, mountID)
	if !ok || !env.Enabled {
		return false
	}
	scope, scErr := vfs.NormalizeCryptScopePrefix(env.ScopePrefix)
	if scErr != nil || scope == "" {
		return true
	}
	return cloudPath == scope || strings.HasPrefix(cloudPath, scope+"/")
}

// Start 启动本机回环监听。
func (s *Server) Start() error {
	ln, err := net.Listen("tcp", s.cfg.ListenAddr)
	if err != nil {
		return err
	}
	s.ln = ln
	s.syncExternalFFmpegPath()
	s.startSearchIndexer()
	s.initMCPOnStart()
	go func() {
		_ = s.httpSrv.Serve(ln)
	}()
	return nil
}

// Close 优雅停止服务。
func (s *Server) Close(ctx context.Context) error {
	s.closeSyncMountInfra()
	s.stopMCPServer(ctx)
	s.stopSearchIndexer()
	s.cancelAllDedupeScans()
	s.cancelAllEmptyDirScans()
	s.cancelSelfUpdateTask()
	_ = s.closeProbeScheduler(ctx)
	if s.httpSrv == nil {
		return nil
	}
	return s.httpSrv.Shutdown(ctx)
}

// Addr 返回实际监听地址（如 "127.0.0.1:52190"）。
func (s *Server) Addr() string {
	if s.ln != nil {
		return s.ln.Addr().String()
	}
	return s.cfg.ListenAddr
}

// BaseURL 返回基础回环地址。
func (s *Server) BaseURL() string {
	return "http://" + s.Addr()
}

// LaunchURL 返回供桌面壳 WebView2 首次导航的安全启动入口（种下 HttpOnly Strict 会话后跳转首页）。
func (s *Server) LaunchURL() string {
	return s.BaseURL() + "/__launch/" + s.launchCode
}

// AuthKey 返回进程内测试或 IPC 调用所需的 Bearer 鉴权串（严禁打印日志）。
func (s *Server) AuthKey() string {
	return s.authKey
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if s.webConsoleEnabled() {
		if !s.webConsole.isAllowedRequestHost(r) {
			http.Error(w, "Forbidden Host", http.StatusForbidden)
			return
		}
	} else if !isLoopbackHostPort(r.Host) {
		http.Error(w, "Forbidden Host", http.StatusForbidden)
		return
	}

	// 1. WebView 启动引导端点：校验一次性/进程内随机码并种下 HttpOnly + SameSite=Strict 会话。
	if strings.HasPrefix(r.URL.Path, "/__launch/") {
		code := strings.TrimPrefix(r.URL.Path, "/__launch/")
		if subtle.ConstantTimeCompare([]byte(code), []byte(s.launchCode)) != 1 {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     sidCookieKey,
			Value:    s.authKey,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
		})
		dest := "/"
		if pairURI := strings.TrimSpace(r.URL.Query().Get("pair_uri")); pairURI != "" {
			dest = "/?pair_uri=" + url.QueryEscape(pairURI)
		}
		http.Redirect(w, r, dest, http.StatusFound)
		return
	}

	// 1b. 内嵌扫码子窗口本机一次性密钥回传端点。
	if strings.HasPrefix(r.URL.Path, "/__scan_ipc/") {
		sid := strings.TrimPrefix(r.URL.Path, "/__scan_ipc/")
		s.handleScanIPCDeliver(w, r, sid)
		return
	}

	// 1c. 受 HMAC 签名保护的边下边播本地 .part 只读 Range 流（仅回环、6 小时过期）。
	if strings.HasPrefix(r.URL.Path, "/__part_stream/") {
		s.handleSignedPartStream(w, r)
		return
	}

	// 1d. 无头 Web 控制台匿名登录、登出与公开只读外链路由（仅在显式开启 WebConsole 时暴露）。
	if s.webConsoleEnabled() {
		switch {
		case r.URL.Path == "/console/login":
			s.webConsole.handleLoginPage(w, r)
			return
		case r.URL.Path == "/api/console/login":
			s.webConsole.handleLoginPOST(w, r)
			return
		case r.URL.Path == "/api/console/logout":
			s.webConsole.handleLogoutPOST(w, r)
			return
		case strings.HasPrefix(r.URL.Path, "/share/"):
			s.webConsole.handleShareRoute(w, r)
			return
		}
	}

	// 2. 受保护的 /api/* JSON 接口。
	if strings.HasPrefix(r.URL.Path, "/api/") {
		if !s.checkAPIAuth(r) {
			writeJSONError(w, http.StatusUnauthorized, "未授权的本机接口访问")
			return
		}
		s.routeAPI(w, r)
		return
	}

	// 3. 静态前端资源要求已通过 __launch 或 Web 控制台登录会话验证，未登录在无头控制台模式跳转至 /console/login。
	hasUIAuth := s.hasValidSession(r) || (s.webConsoleEnabled() && s.webConsole.hasValidSession(r))
	if !hasUIAuth {
		if s.webConsoleEnabled() {
			http.Redirect(w, r, "/console/login", http.StatusFound)
			return
		}
		http.Error(w, "Unauthorized UI Session", http.StatusUnauthorized)
		return
	}
	if s.cfg.StaticFS == nil {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RockPan UI not embedded"))
		return
	}
	http.FileServer(http.FS(s.cfg.StaticFS)).ServeHTTP(w, r)
}

func (s *Server) hasValidSession(r *http.Request) bool {
	if c, err := r.Cookie(sidCookieKey); err == nil {
		if subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.authKey)) == 1 {
			return true
		}
	}
	authHdr := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(authHdr, "Bearer ") {
		b := strings.TrimSpace(strings.TrimPrefix(authHdr, "Bearer "))
		if subtle.ConstantTimeCompare([]byte(b), []byte(s.authKey)) == 1 {
			return true
		}
	}
	return false
}

func isValidRockPanClientHeader(r *http.Request) bool {
	if r == nil {
		return false
	}
	clientHdr := strings.TrimSpace(r.Header.Get("X-RockPan-Client"))
	return clientHdr == "webview" || clientHdr == "android-native"
}

func (s *Server) checkAPIAuth(r *http.Request) bool {
	isValidClient := isValidRockPanClientHeader(r)
	isSafeMethod := r.Method == http.MethodGet || r.Method == http.MethodHead

	if s.hasValidSession(r) && isValidClient {
		if !isSafeMethod {
			if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
				if s.webConsoleEnabled() {
					return s.webConsole.isAllowedOrigin(r, origin)
				}
				if origin != s.BaseURL() {
					return false
				}
			}
		}
		return true
	}
	if s.webConsoleEnabled() && s.webConsole.hasValidSession(r) {
		if !isSafeMethod {
			if !isValidClient {
				return false
			}
			return s.webConsole.hasSameOriginWriteProof(r)
		}
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			return s.webConsole.isAllowedOrigin(r, origin)
		}
		return true
	}
	return false
}

func (s *Server) routeAPI(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if s.isVaultLocked() {
		switch {
		case path == "/api/vault/status" && r.Method == http.MethodGet:
			s.handleVaultStatus(w, r)
		case path == "/api/vault/unlock" && r.Method == http.MethodPost:
			s.handleVaultUnlock(w, r)
		default:
			writeJSON(w, http.StatusLocked, map[string]any{
				"error":  "保险箱已锁定，请先输入主密码解锁",
				"code":   "vault_locked",
				"locked": true,
			})
		}
		return
	}
	switch {
	case path == "/api/vault/status" && r.Method == http.MethodGet:
		s.handleVaultStatus(w, r)
	case path == "/api/vault/unlock" && r.Method == http.MethodPost:
		s.handleVaultUnlock(w, r)
	case path == "/api/vault/master-password" && r.Method == http.MethodPost:
		s.handleVaultMasterPassword(w, r)
	case path == "/api/vault/lock" && r.Method == http.MethodPost:
		s.handleVaultLock(w, r)
	case path == "/api/probes/summary" && r.Method == http.MethodGet:
		s.handleProbesSummary(w, r)
	case path == "/api/probes/run" && r.Method == http.MethodPost:
		s.handleProbesRun(w, r)
	case path == "/api/probes/heal" && r.Method == http.MethodPost:
		s.handleProbesHeal(w, r)
	case path == "/api/preflight" && r.Method == http.MethodGet:
		s.handlePreflight(w, r)
	case path == "/api/accounts" && r.Method == http.MethodGet:
		s.handleListAccounts(w, r)
	case path == "/api/accounts" && r.Method == http.MethodPost:
		s.handleCreateAccount(w, r)
	case strings.HasPrefix(path, "/api/accounts/") && strings.HasSuffix(path, "/patch") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/accounts/"), "/patch")
		s.handlePatchAccount(w, r, id)
	case strings.HasPrefix(path, "/api/accounts/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(path, "/api/accounts/")
		s.handleDeleteAccount(w, r, id)
	case path == "/api/proxy-check" && r.Method == http.MethodPost:
		s.handleProxyCheck(w, r)
	case path == "/api/oauth/start" && r.Method == http.MethodPost:
		s.handleOAuthStart(w, r)
	case path == "/api/scan-login/start" && r.Method == http.MethodPost:
		s.handleScanLoginStart(w, r)
	case strings.HasPrefix(path, "/api/scan-login/") && strings.HasSuffix(path, "/status") && r.Method == http.MethodGet:
		sid := strings.TrimSuffix(strings.TrimPrefix(path, "/api/scan-login/"), "/status")
		s.handleScanLoginStatus(w, r, sid)
	case path == "/api/sms-login/start" && r.Method == http.MethodPost:
		s.handleSMSLoginStart(w, r)
	case path == "/api/sms-login/verify" && r.Method == http.MethodPost:
		s.handleSMSLoginVerify(w, r)
	case path == "/api/oauth-link/start" && r.Method == http.MethodPost:
		s.handleOAuthLinkStart(w, r)
	case strings.HasPrefix(path, "/api/oauth-link/") && strings.HasSuffix(path, "/status") && r.Method == http.MethodGet:
		sid := strings.TrimSuffix(strings.TrimPrefix(path, "/api/oauth-link/"), "/status")
		s.handleOAuthLinkStatus(w, r, sid)
	case path == "/api/oauth-link/exchange" && r.Method == http.MethodPost:
		s.handleOAuthLinkExchange(w, r)
	case path == "/api/open-url" && r.Method == http.MethodPost:
		s.handleOpenURL(w, r)
	case path == "/api/proxy/detect" && r.Method == http.MethodGet:
		s.handleProxyDetect(w, r)
	case path == "/api/auth/capabilities" && r.Method == http.MethodGet:
		s.handleAuthCapabilities(w, r)
	case path == "/api/mounts" && r.Method == http.MethodGet:
		s.handleListMounts(w, r)
	case path == "/api/mounts" && r.Method == http.MethodPost:
		s.handleSaveMount(w, r)
	case path == "/api/profiles" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"profiles": vfs.AllProfiles()})
	case strings.HasPrefix(path, "/api/mounts/") && strings.HasSuffix(path, "/profile") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/mounts/"), "/profile")
		s.handleUpdateMountProfile(w, r, id)
	case strings.HasPrefix(path, "/api/mounts/") && strings.HasSuffix(path, "/toggle") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/mounts/"), "/toggle")
		s.handleToggleMount(w, r, id)
	case strings.HasPrefix(path, "/api/mounts/") && strings.HasSuffix(path, "/reveal") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/mounts/"), "/reveal")
		s.handleRevealMount(w, r, id)
	case strings.HasPrefix(path, "/api/mounts/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(path, "/api/mounts/")
		s.handleDeleteMount(w, r, id)
	case path == "/api/diagnostics/export" && r.Method == http.MethodGet:
		s.handleExportDiagnostics(w, r)
	case path == "/api/diagnostics/summary" && r.Method == http.MethodGet:
		s.handleDiagnosticsSummary(w, r)
	case path == "/api/system/winfsp/status" && r.Method == http.MethodGet:
		s.handleGetWinFspStatus(w, r)
	case path == "/api/system/winfsp/install" && r.Method == http.MethodPost:
		s.handleStartWinFspInstall(w, r)
	case path == "/api/gateway/lan" && r.Method == http.MethodGet:
		s.handleGetGatewayLAN(w, r)
	case path == "/api/gateway/lan" && r.Method == http.MethodPost:
		s.handleSetGatewayLAN(w, r)
	case path == "/api/local-mount/status" && r.Method == http.MethodGet:
		s.handleGetLocalMountStatus(w, r)
	case path == "/api/local-mount/config" && r.Method == http.MethodPost:
		s.handleUpdateLocalMountConfig(w, r)
	case path == "/api/local-mount/drive-mode" && r.Method == http.MethodPost:
		s.handleSetLocalMountDriveMode(w, r)
	case path == "/api/local-mount/batch" && r.Method == http.MethodPost:
		s.handleLocalMountBatch(w, r)
	case path == "/api/local-mount/commit-stage" && r.Method == http.MethodPost:
		s.handleLocalMountCommitStage(w, r)
	case path == "/api/mobile/rom-guides" && r.Method == http.MethodGet:
		s.handleGetROMGuides(w, r)
	case path == "/api/mobile/lan-candidates" && r.Method == http.MethodGet:
		s.handleListLANCandidates(w, r)
	case path == "/api/mobile/pair/create" && r.Method == http.MethodPost:
		s.handleCreatePairQR(w, r)
	case path == "/api/mobile/pair/import" && r.Method == http.MethodPost:
		s.handleImportPairQR(w, r)
	case path == "/api/mobile/pair/peers" && r.Method == http.MethodGet:
		s.handleListPairedPeers(w, r)
	case strings.HasPrefix(path, "/api/mobile/pair/peers/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(path, "/api/mobile/pair/peers/")
		s.handleDeletePairedPeer(w, r, id)
	case path == "/api/vfs/ls" && r.Method == http.MethodGet:
		s.handleVFSList(w, r)
	case path == "/api/vfs/settings" && r.Method == http.MethodGet:
		s.handleGetVFSSettings(w, r)
	case path == "/api/vfs/settings" && r.Method == http.MethodPost:
		s.handleSetVFSSettings(w, r)
	case path == "/api/vfs/mkdir" && r.Method == http.MethodPost:
		s.handleVFSMkdir(w, r)
	case path == "/api/vfs/create-file" && r.Method == http.MethodPost:
		s.handleVFSCreateFile(w, r)
	case path == "/api/vfs/rename" && r.Method == http.MethodPost:
		s.handleVFSRename(w, r)
	case path == "/api/vfs/move" && r.Method == http.MethodPost:
		s.handleVFSMove(w, r)
	case path == "/api/vfs/copy" && r.Method == http.MethodPost:
		s.handleVFSCopy(w, r)
	case path == "/api/vfs/delete" && r.Method == http.MethodPost:
		s.handleVFSDelete(w, r)
	case path == "/api/fs/local-list" && r.Method == http.MethodGet:
		s.handleLocalFSList(w, r)
	case path == "/api/xfer/speed-tier" && r.Method == http.MethodGet:
		s.handleGetXferSpeedTier(w, r)
	case path == "/api/xfer/speed-tier" && r.Method == http.MethodPost:
		s.handleSetXferSpeedTier(w, r)
	case path == "/api/xfer/limits" && r.Method == http.MethodGet:
		s.handleGetXferLimits(w, r)
	case path == "/api/xfer/limits" && r.Method == http.MethodPost:
		s.handleSetXferLimits(w, r)
	case path == "/api/perf/tuning":
		switch r.Method {
		case http.MethodGet:
			s.handleGetPerfTuning(w, r)
		case http.MethodPost:
			s.handleSavePerfTuning(w, r)
		default:
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		}
	case path == "/api/perf/cache/clear":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		} else {
			s.handleClearPerfCache(w, r)
		}
	case path == "/api/settings/download-path" && r.Method == http.MethodGet:
		s.handleGetDownloadPathSettings(w, r)
	case path == "/api/settings/download-path" && r.Method == http.MethodPost:
		s.handleSaveDownloadPathSettings(w, r)
	case path == "/api/settings/default-location" && r.Method == http.MethodGet:
		s.handleGetWorkspaceDefaultLocation(w, r)
	case path == "/api/settings/default-location" && r.Method == http.MethodPost:
		s.handleSaveWorkspaceDefaultLocation(w, r)
	case path == "/api/xfer/network-policy" && r.Method == http.MethodGet:
		s.handleGetNetworkPolicy(w, r)
	case path == "/api/xfer/network-policy" && r.Method == http.MethodPost:
		s.handleSetNetworkPolicy(w, r)
	case path == "/api/xfer/network-state" && r.Method == http.MethodPost:
		s.handleReportNetworkState(w, r)
	case path == "/api/xfer/tasks" && r.Method == http.MethodGet:
		s.handleListXferTasks(w, r)
	case path == "/api/xfer/tasks" && r.Method == http.MethodPost:
		s.handleCreateXferTask(w, r)
	case path == "/api/xfer/batch" && r.Method == http.MethodPost:
		s.handleCreateXferBatch(w, r)
	case path == "/api/xfer/cloud-batch" && r.Method == http.MethodPost:
		s.handleCreateCloudXferBatch(w, r)
	case path == "/api/xfer/cloud-settings" && r.Method == http.MethodGet:
		s.handleGetCloudXferSettings(w, r)
	case path == "/api/xfer/cloud-settings" && r.Method == http.MethodPost:
		s.handleSetCloudXferSettings(w, r)
	case strings.HasPrefix(path, "/api/xfer/tasks/") && strings.HasSuffix(path, "/pause") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/xfer/tasks/"), "/pause")
		s.handlePauseXferTask(w, r, id)
	case strings.HasPrefix(path, "/api/xfer/tasks/") && strings.HasSuffix(path, "/resume") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/xfer/tasks/"), "/resume")
		s.handleResumeXferTask(w, r, id)
	case strings.HasPrefix(path, "/api/xfer/tasks/") && strings.HasSuffix(path, "/limit") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/xfer/tasks/"), "/limit")
		s.handleSetXferTaskLimit(w, r, id)
	case strings.HasPrefix(path, "/api/xfer/tasks/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(path, "/api/xfer/tasks/")
		s.handleDeleteXferTask(w, r, id)
	case path == "/api/xfer/clear-done" && r.Method == http.MethodPost:
		s.handleClearDoneXferTasks(w, r)
	case path == "/api/backups" && r.Method == http.MethodGet:
		s.handleListBackupJobs(w, r)
	case path == "/api/backups" && r.Method == http.MethodPost:
		s.handleSaveBackupJob(w, r)
	case path == "/api/backups/preview-ignore" && r.Method == http.MethodPost:
		s.handlePreviewBackupIgnore(w, r)
	case strings.HasPrefix(path, "/api/backups/") && strings.HasSuffix(path, "/run") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/backups/"), "/run")
		s.handleRunBackupJob(w, r, id)
	case strings.HasPrefix(path, "/api/backups/") && strings.HasSuffix(path, "/state") && r.Method == http.MethodGet:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/backups/"), "/state")
		s.handleGetBackupState(w, r, id)
	case strings.HasPrefix(path, "/api/backups/") && strings.HasSuffix(path, "/failures") && r.Method == http.MethodGet:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/backups/"), "/failures")
		s.handleListBackupFailures(w, r, id)
	case strings.HasPrefix(path, "/api/backups/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(path, "/api/backups/")
		s.handleDeleteBackupJob(w, r, id)
	case path == "/api/search" && r.Method == http.MethodGet:
		s.handleCrossDriveSearch(w, r)
	case path == "/api/search/reindex" && r.Method == http.MethodPost:
		s.handleSearchReindex(w, r)
	case path == "/api/search/index-status" && r.Method == http.MethodGet:
		s.handleGetSearchIndexStatus(w, r)
	case path == "/api/search/index-config" && r.Method == http.MethodPost:
		s.handleUpdateSearchIndexConfig(w, r)
	case path == "/api/quick-access" && r.Method == http.MethodGet:
		s.handleGetQuickAccess(w, r)
	case path == "/api/quick-access/favorites" && r.Method == http.MethodPost:
		s.handleAddQuickAccessFavorite(w, r)
	case path == "/api/quick-access/favorites" && r.Method == http.MethodDelete:
		s.handleDeleteQuickAccessFavorite(w, r)
	case path == "/api/quick-access/favorites/order" && r.Method == http.MethodPut:
		s.handleReorderQuickAccessFavorites(w, r)
	case path == "/api/quick-access/recents" && r.Method == http.MethodPost:
		s.handleRecordQuickAccessRecent(w, r)
	case path == "/api/quick-access/recents" && r.Method == http.MethodDelete:
		s.handleDeleteQuickAccessRecent(w, r)
	case path == "/api/media/progress" && r.Method == http.MethodGet:
		s.handleGetMediaProgress(w, r)
	case path == "/api/media/progress" && r.Method == http.MethodPost:
		s.handleSaveMediaProgress(w, r)
	case path == "/api/media/progress/recent" && r.Method == http.MethodGet:
		s.handleGetRecentMediaProgress(w, r)
	case path == "/api/media/meta" && r.Method == http.MethodGet:
		s.handleGetMediaMeta(w, r)
	case path == "/api/media/library" && r.Method == http.MethodGet:
		s.handleGetMediaLibrary(w, r)
	case path == "/api/media/library/sources" && r.Method == http.MethodGet:
		s.handleListMediaLibrarySources(w, r)
	case path == "/api/media/library/sources" && r.Method == http.MethodPost:
		s.handleAddMediaLibrarySource(w, r)
	case strings.HasPrefix(path, "/api/media/library/sources/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(path, "/api/media/library/sources/")
		s.handleDeleteMediaLibrarySource(w, r, id)
	case path == "/api/media/library/scan" && r.Method == http.MethodPost:
		s.handleScanMediaLibrary(w, r)
	case path == "/api/tools/qr-png" && r.Method == http.MethodGet:
		s.handleToolsQRPNG(w, r)
	case path == "/api/dedupe/scans" && r.Method == http.MethodPost:
		s.handleStartDedupeScan(w, r)
	case path == "/api/dedupe/scans/latest" && r.Method == http.MethodGet:
		s.handleGetLatestDedupeScan(w, r)
	case strings.HasPrefix(path, "/api/dedupe/scans/") && strings.HasSuffix(path, "/cancel") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/dedupe/scans/"), "/cancel")
		s.handleCancelDedupeScan(w, r, id)
	case strings.HasPrefix(path, "/api/dedupe/scans/") && r.Method == http.MethodGet:
		id := strings.TrimPrefix(path, "/api/dedupe/scans/")
		s.handleGetDedupeScan(w, r, id)
	case path == "/api/dedupe/clean" && r.Method == http.MethodPost:
		s.handleDedupeClean(w, r)
	case path == "/api/op-logs" && r.Method == http.MethodGet:
		s.handleListOpLogs(w, r)
	case strings.HasPrefix(path, "/api/op-logs/") && strings.HasSuffix(path, "/retry") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/op-logs/"), "/retry")
		s.handleRetryOpLog(w, r, id)
	case path == "/api/migration/export" && r.Method == http.MethodPost:
		s.handleMigrationExport(w, r)
	case path == "/api/migration/import" && r.Method == http.MethodPost:
		s.handleMigrationImport(w, r)
	case strings.HasPrefix(path, "/api/crypt/mounts/") && r.Method == http.MethodPost:
		id := strings.TrimPrefix(path, "/api/crypt/mounts/")
		s.handleConfigureMountCrypt(w, r, id)
	case path == "/api/crypt/migrate" && r.Method == http.MethodPost:
		s.handleCryptMigrate(w, r)
	case path == "/api/share/settings" && r.Method == http.MethodGet:
		s.handleGetShareSettings(w, r)
	case path == "/api/share/settings" && r.Method == http.MethodPost:
		s.handleSaveShareSettings(w, r)
	case path == "/api/share/decode-qr" && r.Method == http.MethodPost:
		s.handleDecodeShareQR(w, r)
	case path == "/api/share/parse" && r.Method == http.MethodPost:
		s.handleParseShare(w, r)
	case path == "/api/share/save" && r.Method == http.MethodPost:
		s.handleSaveShareToCloud(w, r)
	case path == "/api/share/direct-link" && r.Method == http.MethodPost:
		s.handleShareDirectLink(w, r)
	case path == "/api/share/temp-mounts" && r.Method == http.MethodPost:
		s.handleCreateTempShareMount(w, r)
	case strings.HasPrefix(path, "/api/share/temp-mounts/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(path, "/api/share/temp-mounts/")
		s.handleDeleteTempShareMount(w, r, id)
	case path == "/api/external/settings" && r.Method == http.MethodGet:
		s.handleGetExternalSettings(w, r)
	case path == "/api/external/settings" && r.Method == http.MethodPost:
		s.handleSaveExternalSettings(w, r)
	case path == "/api/external/test-rpc" && r.Method == http.MethodPost:
		s.handleTestExternalRPC(w, r)
	case path == "/api/external/push-rpc" && r.Method == http.MethodPost:
		s.handlePushExternalRPC(w, r)
	case path == "/api/external/open-player" && r.Method == http.MethodPost:
		s.handleOpenExternalPlayer(w, r)
	case path == "/api/settings/developer-mode" && r.Method == http.MethodGet:
		s.handleGetDeveloperMode(w, r)
	case path == "/api/settings/developer-mode" && r.Method == http.MethodPost:
		s.handleSetDeveloperMode(w, r)
	case path == "/api/settings/proxy" && r.Method == http.MethodGet:
		s.handleGetProxySettings(w, r)
	case path == "/api/settings/proxy" && r.Method == http.MethodPost:
		s.handleSaveProxySettings(w, r)
	case path == "/api/settings/proxy/test" && r.Method == http.MethodPost:
		s.handleTestProxySettings(w, r)
	case path == "/api/settings/oauth-apps" && r.Method == http.MethodGet:
		s.handleListOAuthApps(w, r)
	case path == "/api/settings/oauth-apps" && r.Method == http.MethodPost:
		s.handleSaveOAuthApp(w, r)
	case strings.HasPrefix(path, "/api/settings/oauth-apps/") && r.Method == http.MethodDelete:
		drv := strings.TrimPrefix(path, "/api/settings/oauth-apps/")
		s.handleDeleteOAuthApp(w, r, drv)
	case path == "/api/settings/update" && r.Method == http.MethodGet:
		s.handleGetUpdateSettings(w, r)
	case path == "/api/settings/update/config" && r.Method == http.MethodPost:
		s.handleSaveUpdateConfig(w, r)
	case path == "/api/settings/update/check" && r.Method == http.MethodPost:
		s.handleCheckForUpdates(w, r)
	case path == "/api/settings/update/status" && r.Method == http.MethodGet:
		s.handleGetSelfUpdateStatus(w, r)
	case path == "/api/settings/update/download" && r.Method == http.MethodPost:
		s.handleDownloadSelfUpdate(w, r)
	case path == "/api/settings/update/apply" && r.Method == http.MethodPost:
		s.handleApplySelfUpdate(w, r)
	case path == "/api/settings/mcp" && r.Method == http.MethodGet:
		s.handleGetMCPSettings(w, r)
	case path == "/api/settings/mcp" && r.Method == http.MethodPost:
		s.handleSaveMCPSettings(w, r)
	case path == "/api/settings/mcp/rotate" && r.Method == http.MethodPost:
		s.handleRotateMCPAuth(w, r)
	case path == "/api/sync-mount/lan-ips" && r.Method == http.MethodGet:
		s.handleListSyncMountLANIPs(w, r)
	case path == "/api/sync-mount/sessions" && r.Method == http.MethodPost:
		s.handleCreateSyncMountSession(w, r)
	case strings.HasPrefix(path, "/api/sync-mount/sessions/") && r.Method == http.MethodGet:
		id := strings.TrimPrefix(path, "/api/sync-mount/sessions/")
		s.handleGetSyncMountSession(w, r, id)
	case strings.HasPrefix(path, "/api/sync-mount/sessions/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(path, "/api/sync-mount/sessions/")
		s.handleRevokeSyncMountSession(w, r, id)
	case path == "/api/sync-mount/receive-sessions" && r.Method == http.MethodPost:
		s.handleCreateSyncMountReceiveSession(w, r)
	case strings.HasPrefix(path, "/api/sync-mount/receive-sessions/") && r.Method == http.MethodGet:
		id := strings.TrimPrefix(path, "/api/sync-mount/receive-sessions/")
		s.handleGetSyncMountReceiveSession(w, r, id)
	case strings.HasPrefix(path, "/api/sync-mount/receive-sessions/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(path, "/api/sync-mount/receive-sessions/")
		s.handleRevokeSyncMountReceiveSession(w, r, id)
	case path == "/api/sync-mount/push-probe" && r.Method == http.MethodPost:
		s.handleProbeSyncMountPush(w, r)
	case path == "/api/sync-mount/push" && r.Method == http.MethodPost:
		s.handlePushSyncMountToPeer(w, r)
	case path == "/api/sync-mount/preview" && r.Method == http.MethodPost:
		s.handlePreviewSyncMount(w, r)
	case path == "/api/sync-mount/apply" && r.Method == http.MethodPost:
		s.handleApplySyncMount(w, r)
	case path == "/api/sync-mount/decode-image" && r.Method == http.MethodPost:
		s.handleDecodeSyncMountImage(w, r)
	case path == "/api/drives/connect/catalog" && r.Method == http.MethodGet:
		s.handleDriveConnectCatalog(w, r)
	case path == "/api/drives/connect/start" && r.Method == http.MethodPost:
		s.handleDriveConnectStart(w, r)
	case path == "/api/drives/connect/validate-dir" && r.Method == http.MethodPost:
		s.handleValidatePresetDir(w, r)
	case strings.HasPrefix(path, "/api/drives/connect/") && strings.HasSuffix(path, "/status") && r.Method == http.MethodGet:
		cid := strings.TrimSuffix(strings.TrimPrefix(path, "/api/drives/connect/"), "/status")
		s.handleDriveConnectStatus(w, r, cid)
	case strings.HasPrefix(path, "/api/drives/connect/") && strings.HasSuffix(path, "/verify") && r.Method == http.MethodPost:
		cid := strings.TrimSuffix(strings.TrimPrefix(path, "/api/drives/connect/"), "/verify")
		s.handleDriveConnectVerify(w, r, cid)
	case s.routeP5API(w, r):
		return
	case s.routeP6API(w, r):
		return
	case path == "/api/drives" || strings.HasPrefix(path, "/api/drives/"):
		s.routeDrivesAPI(w, r)
	default:
		writeJSONError(w, http.StatusNotFound, "未知接口路径")
	}
}

// AccountDTO 为脱敏后的前端展示模型，严禁包含任何凭据字段。
type AccountDTO struct {
	ID            string `json:"id"`
	Driver        string `json:"driver"`
	Label         string `json:"label"`
	Proxy         string `json:"proxy"`
	PrimaryDriver string `json:"primary_driver"`
	BackupDriver  string `json:"backup_driver"`
	Status        string `json:"status"`
	StatusMsg     string `json:"status_msg"`
	UpdatedAt     int64  `json:"updated_at"`
}

func (s *Server) toAccountDTO(a store.Account) AccountDTO {
	primary := a.PrimaryDriver
	if primary == "" {
		primary = a.Driver
	}
	var note string
	if v, ok := s.statusNotes.Load(a.ID); ok {
		note, _ = v.(string)
	}
	return AccountDTO{
		ID:            a.ID,
		Driver:        a.Driver,
		Label:         a.Label,
		Proxy:         a.Proxy,
		PrimaryDriver: primary,
		BackupDriver:  a.BackupDriver,
		Status:        a.Status,
		StatusMsg:     note,
		UpdatedAt:     a.UpdatedAt,
	}
}

func (s *Server) handlePreflight(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var rep platform.PreflightReport
	if s.cfg.Platform != nil {
		var err error
		rep, err = s.cfg.Platform.PreflightCheck(ctx)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	accCount := 0
	if s.cfg.Store != nil {
		if accs, err := s.cfg.Store.ListAccounts(ctx); err == nil {
			accCount = len(accs)
		}
	}
	actCount := 0
	if s.cfg.Platform != nil {
		actCount = len(s.cfg.Platform.ListActiveMounts())
	}
	gwAddr := gw.DefaultListenAddr
	if s.cfg.Gateway != nil {
		gwAddr = s.cfg.Gateway.Addr()
	}
	verInfo := version.Current()

	writeJSON(w, http.StatusOK, map[string]any{
		"os":                  rep.OS,
		"ready":               rep.Ready,
		"backend":             rep.Backend,
		"winfsp_installed":    rep.WinFspInstalled,
		"winfsp_compiled":     rep.WinFspCompiled,
		"is_elevated":         rep.IsElevated,
		"items":               rep.Items,
		"gateway_addr":        gwAddr,
		"accounts_count":      accCount,
		"active_mounts_count": actCount,
		"app_version":         verInfo.Version,
		"git_commit":          verInfo.Commit,
		"build_time":          verInfo.BuildTime,
	})
}

func (s *Server) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	accs, err := s.cfg.Store.ListAccounts(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	dtos := make([]AccountDTO, len(accs))
	for i, a := range accs {
		dtos[i] = s.toAccountDTO(a)
	}
	var free []string
	if s.cfg.Platform != nil {
		free, _ = s.cfg.Platform.AvailableDriveLetters()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"accounts":     dtos,
		"free_letters": free,
	})
}

func (s *Server) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, 64*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(bodyBytes)

	var req struct {
		Driver       string         `json:"driver"`
		Label        string         `json:"label"`
		Proxy        string         `json:"proxy"`
		UseOnlineAPI bool           `json:"use_online_api"`
		BackupDriver string         `json:"backup_driver"`
		AutoMount    bool           `json:"auto_mount"`
		Letter       string         `json:"letter"`
		Profile      string         `json:"profile"`
		Addition     map[string]any `json:"addition"`
	}
	if err := json.Unmarshal(bodyBytes, &req); err != nil || strings.TrimSpace(req.Driver) == "" {
		writeJSONError(w, http.StatusBadRequest, "请求参数格式非法")
		return
	}
	if req.Addition == nil {
		req.Addition = make(map[string]any)
	}
	if req.UseOnlineAPI {
		req.Addition["use_online_api"] = true
	}

	rawAdd, err := json.Marshal(req.Addition)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "序列化配置失败")
		return
	}
	defer vault.WipeBytes(rawAdd)

	cleanJSON := string(rawAdd)
	if spec, ok := driver.LookupAdapter(req.Driver); ok && spec.SanitizeAddition != nil {
		cleanJSON, err = spec.SanitizeAddition(cleanJSON, req.UseOnlineAPI)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	idSuffix, _ := randomHex(6)
	accID := "acc-" + idSuffix
	lbl := strings.TrimSpace(req.Label)
	if lbl == "" {
		lbl = friendlyDriverTitle(req.Driver) + "-" + idSuffix[:4]
	}

	cleanBytes := []byte(cleanJSON)
	defer vault.WipeBytes(cleanBytes)
	cipherBlob, nonce, err := s.cfg.Vault.SealCredential(accID, cleanBytes)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "凭据保险箱加密失败")
		return
	}

	err = s.cfg.Store.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        req.Driver,
		Label:         lbl,
		Proxy:         strings.TrimSpace(req.Proxy),
		UseOnlineAPI:  req.UseOnlineAPI,
		PrimaryDriver: req.Driver,
		BackupDriver:  strings.TrimSpace(req.BackupDriver),
		Status:        "ok",
	}, store.Credential{
		AccountID: accID,
		Cipher:    cipherBlob,
		Nonce:     nonce,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var mountedLetter string
	if req.AutoMount && strings.TrimSpace(req.Letter) != "" {
		if normL, lErr := platform.NormalizeDriveLetter(req.Letter); lErr == nil {
			prof, ok := vfs.NormalizeProfile(req.Profile)
			if !ok {
				prof = vfs.ProfileStream
			}
			lm, _ := vfs.NormalizeLinkModeForProfile(prof, "")
			mSuf, _ := randomHex(4)
			mnt := store.Mount{
				ID:        "mnt-" + mSuf,
				AccountID: accID,
				VFSPath:   "/" + strings.ToLower(strings.TrimSuffix(normL, ":")) + "-" + mSuf[:4],
				Letter:    normL,
				Profile:   prof,
				AutoMount: true,
				LinkMode:  lm,
			}
			if s.cfg.Store.SaveMount(ctx, mnt) == nil {
				if s.ActivateMount(ctx, mnt) == nil {
					mountedLetter = normL
				}
			}
		}
	}
	s.RecordAuditEvent(accID, req.Driver, "create_account", "/", 0, nil, "account sealed in vault")
	writeJSON(w, http.StatusOK, map[string]any{"id": accID, "mounted_letter": mountedLetter})
}

func (s *Server) handlePatchAccount(w http.ResponseWriter, r *http.Request, accID string) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	patchBytes, err := io.ReadAll(io.LimitReader(r.Body, 32*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(patchBytes)

	var patch map[string]any
	if err := json.Unmarshal(patchBytes, &patch); err != nil {
		writeJSONError(w, http.StatusBadRequest, "增量 JSON 非法")
		return
	}

	acc, err := s.cfg.Store.GetAccount(ctx, accID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	cred, err := s.cfg.Store.GetCredential(ctx, accID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	plain, err := s.cfg.Vault.OpenCredential(accID, cred.Cipher, cred.Nonce)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "解密原凭据失败")
		return
	}
	defer vault.WipeBytes(plain)

	merged := make(map[string]any)
	_ = json.Unmarshal(plain, &merged)
	for k, v := range patch {
		merged[k] = v
	}
	mergedBytes, err := json.Marshal(merged)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer vault.WipeBytes(mergedBytes)

	cleanJSON := string(mergedBytes)
	if spec, ok := driver.LookupAdapter(acc.Driver); ok && spec.SanitizeAddition != nil {
		cleanJSON, err = spec.SanitizeAddition(cleanJSON, acc.UseOnlineAPI)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	cleanBytes := []byte(cleanJSON)
	defer vault.WipeBytes(cleanBytes)

	cipherBlob, nonce, err := s.cfg.Vault.SealCredential(accID, cleanBytes)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	acc.Status = "ok"
	s.statusNotes.Delete(accID)
	if err := s.cfg.Store.SaveAccountWithCredential(ctx, acc, store.Credential{
		AccountID: accID,
		Cipher:    cipherBlob,
		Nonce:     nonce,
	}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.cfg.DriverMgr != nil {
		_ = s.cfg.DriverMgr.CloseAccount(ctx, accID)
	}
	if sched := s.cachedProbeScheduler(); sched != nil {
		sched.ResetAccount(accID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request, accID string) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	if mounts, err := s.cfg.Store.ListMounts(ctx); err == nil {
		for _, m := range mounts {
			if m.AccountID == accID {
				if s.cfg.Platform != nil && m.Letter != "" {
					_ = s.cfg.Platform.Unmount(ctx, m.Letter)
				}
				if s.cfg.VFS != nil {
					s.cfg.VFS.Unmount(m.VFSPath)
				}
			}
		}
	}
	if s.cfg.DriverMgr != nil {
		_ = s.cfg.DriverMgr.CloseAccount(ctx, accID)
	}
	if err := s.cfg.Store.DeleteAccount(ctx, accID); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if sched := s.cachedProbeScheduler(); sched != nil {
		sched.ResetAccount(accID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleProxyCheck(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProxyURL string `json:"proxy_url"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求格式非法")
		return
	}
	res, err := gdrive.CheckProxy(r.Context(), req.ProxyURL)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"reachable":   res.Reachable,
		"latency_ms":  res.LatencyMs,
		"status_code": res.StatusCode,
	})
}

func (s *Server) handleOAuthStart(w http.ResponseWriter, r *http.Request) {
	oauthCtx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()

	inBytes, err := io.ReadAll(io.LimitReader(r.Body, 16*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(inBytes)

	var req struct {
		Provider  string `json:"provider"`
		Label     string `json:"label"`
		Proxy     string `json:"proxy"`
		ClientID  string `json:"client_id"`
		ClientSec string `json:"client_secret"`
	}
	if err := json.Unmarshal(inBytes, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "JSON 解析失败")
		return
	}
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if provider != "baidu" && provider != "gdrive" {
		writeJSONError(w, http.StatusBadRequest, "不支持的 OAuth 网盘类型")
		return
	}
	if strings.TrimSpace(req.ClientID) == "" && strings.TrimSpace(req.ClientSec) == "" {
		defaults := auth.CurrentOAuthDefaults()
		if provider == "baidu" && defaults.Baidu.HasDirectCredentials() {
			req.ClientID = defaults.Baidu.ClientID
			req.ClientSec = defaults.Baidu.ClientSecret
		} else if provider == "gdrive" && defaults.Google.HasDirectCredentials() {
			req.ClientID = defaults.Google.ClientID
			req.ClientSec = defaults.Google.ClientSecret
		}
	}
	if strings.TrimSpace(req.ClientID) == "" || strings.TrimSpace(req.ClientSec) == "" {
		writeJSONError(w, http.StatusBadRequest, "请填写完整的自建 OAuth Client ID 与密钥")
		return
	}
	if provider == "gdrive" && strings.TrimSpace(req.Proxy) == "" {
		if det := s.detectLocalProxies(oauthCtx); det.Found && strings.TrimSpace(det.Recommended) != "" {
			req.Proxy = det.Recommended
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer ln.Close()

	port := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)
	state, _ := randomHex(12)

	var verifier, challenge, authURL, drvName string
	if provider == "baidu" {
		drvName = baidu.DriverName
		authURL = baidu.BuildAuthorizeURL(req.ClientID, redirectURI, state)
	} else {
		drvName = gdrive.DriverName
		verifier, challenge, err = gdrive.GeneratePKCE()
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		authURL = gdrive.BuildAuthorizeURL(req.ClientID, redirectURI, state, challenge)
	}

	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)
	cbMux := http.NewServeMux()
	cbMux.HandleFunc("/callback", func(cw http.ResponseWriter, cr *http.Request) {
		if cr.URL.Query().Get("state") != state {
			http.Error(cw, "State mismatch", http.StatusBadRequest)
			select {
			case errCh <- errors.New("OAuth state 校验不匹配"):
			default:
			}
			return
		}
		code := strings.TrimSpace(cr.URL.Query().Get("code"))
		if code == "" {
			http.Error(cw, "Missing authorization code", http.StatusBadRequest)
			select {
			case errCh <- errors.New("未收到浏览器授权码"):
			default:
			}
			return
		}
		cw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = cw.Write([]byte("RockPan 本地授权已完成，可关闭此标签页返回桌面客户端。"))
		select {
		case codeCh <- code:
		default:
		}
	})
	cbSrv := &http.Server{Handler: cbMux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = cbSrv.Serve(ln) }()
	defer func() {
		sc, scCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer scCancel()
		_ = cbSrv.Shutdown(sc)
	}()

	if err := s.cfg.OpenURLFn(authURL); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "打开系统浏览器失败: "+err.Error())
		return
	}

	var code string
	select {
	case <-oauthCtx.Done():
		writeJSONError(w, http.StatusGatewayTimeout, "等待浏览器授权超时")
		return
	case cbErr := <-errCh:
		writeJSONError(w, http.StatusBadRequest, cbErr.Error())
		return
	case code = <-codeCh:
	}

	addMap := map[string]any{
		"client_id":     strings.TrimSpace(req.ClientID),
		"client_secret": strings.TrimSpace(req.ClientSec),
	}
	if provider == "baidu" {
		res, exErr := baidu.ExchangeAuthCode(oauthCtx, nil, req.ClientID, req.ClientSec, code, redirectURI)
		if exErr != nil {
			writeJSONError(w, http.StatusBadGateway, exErr.Error())
			return
		}
		addMap["access_token"] = res.AccessToken
		addMap["refresh_token"] = res.RefreshToken
	} else {
		res, exErr := s.exchangeGoogleAuthCode(oauthCtx, req.Proxy, req.ClientID, req.ClientSec, code, redirectURI, verifier)
		if exErr != nil {
			writeJSONError(w, http.StatusBadGateway, vault.Redact(exErr.Error()))
			return
		}
		addMap["access_token"] = res.AccessToken
		addMap["refresh_token"] = res.RefreshToken
	}

	rawBytes, _ := json.Marshal(addMap)
	defer vault.WipeBytes(rawBytes)

	cleanJSON := string(rawBytes)
	if spec, ok := driver.LookupAdapter(drvName); ok && spec.SanitizeAddition != nil {
		cleanJSON, err = spec.SanitizeAddition(cleanJSON, false)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	cleanBytes := []byte(cleanJSON)
	defer vault.WipeBytes(cleanBytes)

	idSuffix, _ := randomHex(6)
	accID := "acc-" + idSuffix
	lbl := strings.TrimSpace(req.Label)
	if lbl == "" {
		lbl = drvName + "-" + idSuffix[:4]
	}
	cipherBlob, nonce, err := s.cfg.Vault.SealCredential(accID, cleanBytes)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.cfg.Store.SaveAccountWithCredential(oauthCtx, store.Account{
		ID:            accID,
		Driver:        drvName,
		Label:         lbl,
		Proxy:         strings.TrimSpace(req.Proxy),
		PrimaryDriver: drvName,
		Status:        "ok",
	}, store.Credential{
		AccountID: accID,
		Cipher:    cipherBlob,
		Nonce:     nonce,
	}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": accID, "label": lbl})
}

func (s *Server) handleListMounts(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	mounts, err := s.cfg.Store.ListMounts(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	accs, _ := s.cfg.Store.ListAccounts(ctx)
	accMap := make(map[string]store.Account, len(accs))
	for _, a := range accs {
		accMap[a.ID] = a
	}

	actMap := make(map[string]platform.ActiveMount)
	var free []string
	if s.cfg.Platform != nil {
		for _, am := range s.cfg.Platform.ListActiveMounts() {
			actMap[strings.ToUpper(am.Letter)] = am
		}
		free, _ = s.cfg.Platform.AvailableDriveLetters()
	}

	out := make([]map[string]any, 0, len(mounts))
	for _, m := range mounts {
		a := accMap[m.AccountID]
		am, isActive := actMap[strings.ToUpper(m.Letter)]
		cryptEnv, _ := s.loadCryptMountEnvelope(ctx, m.ID)
		spec := vfs.LookupProfile(m.Profile)
		out = append(out, map[string]any{
			"id":                  m.ID,
			"account_id":          m.AccountID,
			"account_label":       a.Label,
			"driver":              a.Driver,
			"vfs_path":            m.VFSPath,
			"letter":              m.Letter,
			"profile":             spec.Name,
			"link_mode":           m.LinkMode,
			"effective_link_mode": vfs.EffectiveLinkMode(spec.Name, m.LinkMode),
			"read_only":           m.ReadOnly,
			"auto_mount":          m.AutoMount,
			"active":              isActive,
			"remote_unc":          am.RemoteUNC,
			"crypt_enabled":       cryptEnv.Enabled,
			"crypt_encrypt_names": cryptEnv.EncryptNames,
			"crypt_scope_prefix":  cryptEnv.ScopePrefix,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mounts":       out,
		"free_letters": free,
		"profiles":     vfs.AllProfiles(),
	})
}

func (s *Server) handleSaveMount(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	var req struct {
		ID        string `json:"id"`
		AccountID string `json:"account_id"`
		Letter    string `json:"letter"`
		Profile   string `json:"profile"`
		LinkMode  string `json:"link_mode"`
		ReadOnly  bool   `json:"read_only"`
		AutoMount bool   `json:"auto_mount"`
		MountNow  bool   `json:"mount_now"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "挂载配置参数非法")
		return
	}
	letter, err := platform.NormalizeDriveLetter(req.Letter)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := s.cfg.Store.GetAccount(ctx, req.AccountID); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), "目标网盘账号不存在")
		return
	}

	normProf, profOK := vfs.NormalizeProfile(req.Profile)
	if !profOK {
		writeJSONError(w, http.StatusBadRequest, "不支持的场景配置档")
		return
	}
	normLM, lmErr := vfs.NormalizeLinkModeForProfile(normProf, req.LinkMode)
	if lmErr != nil {
		writeJSONError(w, http.StatusBadRequest, lmErr.Error())
		return
	}

	mntID := strings.TrimSpace(req.ID)
	if mntID == "" {
		suf, _ := randomHex(4)
		mntID = "mnt-" + suf
	}
	vfsSlug := "/" + strings.ToLower(strings.TrimSuffix(letter, ":")) + "-" + mntID[len(mntID)-4:]
	m := store.Mount{
		ID:        mntID,
		AccountID: req.AccountID,
		VFSPath:   vfsSlug,
		Letter:    letter,
		Profile:   normProf,
		ReadOnly:  req.ReadOnly,
		AutoMount: req.AutoMount,
		LinkMode:  normLM,
	}
	if err := s.cfg.Store.SaveMount(ctx, m); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	active := false
	if req.MountNow {
		if err := s.ActivateMount(ctx, m); err != nil {
			writeJSONError(w, http.StatusBadGateway, err.Error())
			return
		}
		active = true
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": mntID, "active": active})
}

func (s *Server) handleUpdateMountProfile(w http.ResponseWriter, r *http.Request, mntID string) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var req struct {
		Profile  string `json:"profile"`
		LinkMode string `json:"link_mode"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求参数非法")
		return
	}
	if strings.TrimSpace(req.Profile) == "" {
		writeJSONError(w, http.StatusBadRequest, "场景配置档不能为空")
		return
	}
	normProf, ok := vfs.NormalizeProfile(req.Profile)
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "不支持的场景配置档: "+req.Profile)
		return
	}
	normLM, err := vfs.NormalizeLinkModeForProfile(normProf, req.LinkMode)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	m, err := s.cfg.Store.GetMount(ctx, mntID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	m.Profile = normProf
	m.LinkMode = normLM
	if err := s.cfg.Store.SaveMount(ctx, m); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	hotApplied := false
	if s.cfg.VFS != nil {
		if _, vErr := s.cfg.VFS.UpdateMountProfile(m.VFSPath, normProf, normLM); vErr == nil {
			hotApplied = true
		} else if !errors.Is(vErr, errs.ErrNotFound) {
			writeJSONError(w, errs.HTTPStatus(vErr), vErr.Error())
			return
		}
	}

	effLM := vfs.EffectiveLinkMode(normProf, normLM)
	s.RecordAuditEvent(m.AccountID, "vfs", "update_mount_profile", m.VFSPath, time.Since(start), nil, "profile="+normProf+",effective_link_mode="+effLM)
	writeJSON(w, http.StatusOK, map[string]any{
		"id":                  m.ID,
		"profile":             normProf,
		"link_mode":           normLM,
		"effective_link_mode": effLM,
		"hot_applied":         hotApplied,
	})
}

func (s *Server) handleToggleMount(w http.ResponseWriter, r *http.Request, mntID string) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	var req struct {
		Enable bool `json:"enable"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数错误")
		return
	}
	m, err := s.cfg.Store.GetMount(ctx, mntID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	if req.Enable {
		if err := s.ActivateMount(ctx, m); err != nil {
			writeJSONError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"active": true, "letter": m.Letter})
		return
	}

	if s.cfg.Platform != nil && m.Letter != "" {
		_ = s.cfg.Platform.Unmount(ctx, m.Letter)
	}
	if s.cfg.VFS != nil {
		s.cfg.VFS.Unmount(m.VFSPath)
	}
	writeJSON(w, http.StatusOK, map[string]any{"active": false, "letter": m.Letter})
}

// canonicalMountSlot 将 Windows/Android 盘符（如 "z:"）或 Linux 绝对挂载目录规范为统一去重键。
func canonicalMountSlot(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "/") {
		s := strings.ReplaceAll(trimmed, "\\", "/")
		return stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
	}
	if norm, err := platform.NormalizeDriveLetter(trimmed); err == nil && norm != "" {
		return norm
	}
	return trimmed
}

func normalizeMountTargetForAlloc(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if strings.HasPrefix(trimmed, "/") {
		return canonicalMountSlot(trimmed), nil
	}
	return platform.NormalizeDriveLetter(trimmed)
}

func (s *Server) addMountSlotReservationLocked(canon, mountID string) func() {
	if canon == "" {
		return func() {}
	}
	if s.reservedMountSlots == nil {
		s.reservedMountSlots = make(map[string]map[uint64]string)
	}
	s.mountAllocSeq++
	token := s.mountAllocSeq
	owners := s.reservedMountSlots[canon]
	if owners == nil {
		owners = make(map[uint64]string)
		s.reservedMountSlots[canon] = owners
	}
	owners[token] = mountID

	var once sync.Once
	return func() {
		once.Do(func() {
			s.mountAllocMu.Lock()
			defer s.mountAllocMu.Unlock()
			if m := s.reservedMountSlots[canon]; m != nil {
				delete(m, token)
				if len(m) == 0 {
					delete(s.reservedMountSlots, canon)
				}
			}
		})
	}
}

func (s *Server) isMountSlotReservedByOtherLocked(canon, mountID string) bool {
	if canon == "" {
		return false
	}
	owners := s.reservedMountSlots[canon]
	if len(owners) == 0 {
		return false
	}
	if mountID == "" {
		return true
	}
	for _, owner := range owners {
		if owner != mountID {
			return true
		}
	}
	return false
}

// reserveSpecificMountSlot 在进程级预留一个已选定的盘符或 Linux 挂载目录，覆盖分配到平台登记的竞态窗口。
func (s *Server) reserveSpecificMountSlot(mountID, target string) func() {
	canon := canonicalMountSlot(target)
	if canon == "" {
		return func() {}
	}
	s.mountAllocMu.Lock()
	defer s.mountAllocMu.Unlock()
	return s.addMountSlotReservationLocked(canon, mountID)
}

// reserveMountSlot 在进程级互斥锁保护下为挂载分配唯一盘符或 Linux 挂载目录并立即登记预留，
// 防止并发自动挂载或批量挂载拿到同一空闲槽位而互相断开覆盖。
func (s *Server) reserveMountSlot(mountID, requested, configured string, extraUsed map[string]bool) (string, func(), error) {
	s.mountAllocMu.Lock()
	defer s.mountAllocMu.Unlock()

	used := make(map[string]bool, len(extraUsed)+8)
	for raw, ok := range extraUsed {
		if !ok {
			continue
		}
		if c := canonicalMountSlot(raw); c != "" {
			used[c] = true
		}
	}
	var linuxBaseHint string
	if s.cfg.Platform != nil {
		for _, am := range s.cfg.Platform.ListActiveMounts() {
			cLetter := canonicalMountSlot(am.Letter)
			cMP := canonicalMountSlot(am.MountPoint)
			if linuxBaseHint == "" {
				if strings.HasPrefix(cMP, "/") {
					linuxBaseHint = cMP
				} else if strings.HasPrefix(cLetter, "/") {
					linuxBaseHint = cLetter
				}
			}
			if mountID != "" && am.MountID == mountID {
				continue
			}
			if cLetter != "" {
				used[cLetter] = true
			}
			if cMP != "" {
				used[cMP] = true
			}
		}
	}

	isTaken := func(canon string) bool {
		if canon == "" {
			return true
		}
		return used[canon] || s.isMountSlotReservedByOtherLocked(canon, mountID)
	}

	// 1. 显式指定盘符/路径时严格校验并预留。
	if strings.TrimSpace(requested) != "" {
		norm, err := normalizeMountTargetForAlloc(requested)
		if err != nil {
			return "", func() {}, err
		}
		return norm, s.addMountSlotReservationLocked(norm, mountID), nil
	}

	// 2. 已有历史配置盘符/路径且当前未被其他挂载占用时优先复用。
	if strings.TrimSpace(configured) != "" {
		if norm, err := normalizeMountTargetForAlloc(configured); err == nil && norm != "" && !isTaken(norm) {
			return norm, s.addMountSlotReservationLocked(norm, mountID), nil
		}
	}

	if s.cfg.Platform == nil {
		return "", func() {}, nil
	}

	free, err := s.cfg.Platform.AvailableDriveLetters()
	if err != nil {
		return "", func() {}, err
	}
	for _, cand := range free {
		norm, nErr := normalizeMountTargetForAlloc(cand)
		if nErr != nil || norm == "" {
			continue
		}
		if linuxBaseHint == "" && strings.HasPrefix(norm, "/") {
			linuxBaseHint = norm
		}
		if !isTaken(norm) {
			return norm, s.addMountSlotReservationLocked(norm, mountID), nil
		}
	}

	// 3. Linux 挂载目录场景下若默认候选目录已被占用，按唯一后缀派生子挂载目录，避免冲突覆盖。
	if linuxBaseHint != "" {
		base := strings.TrimRight(linuxBaseHint, "/")
		if base != "" {
			if slug := sanitizeMountSlug(mountID); slug != "" {
				cand := canonicalMountSlot(base + "-" + slug)
				if !isTaken(cand) {
					return cand, s.addMountSlotReservationLocked(cand, mountID), nil
				}
			}
			for idx := 2; idx <= 128; idx++ {
				cand := canonicalMountSlot(base + "-" + strconv.Itoa(idx))
				if !isTaken(cand) {
					return cand, s.addMountSlotReservationLocked(cand, mountID), nil
				}
			}
		}
	}

	return "", func() {}, &apiStatusError{http.StatusConflict, "本机 D:～Z: 盘符已全部占用，请先释放一个盘符"}
}

// ActivateMount 打开受保护的网盘驱动（含天翼主备自动降级包装），挂入 VFS 并映射系统盘符。
func (s *Server) ActivateMount(ctx context.Context, m store.Mount) error {
	acc, err := s.cfg.Store.GetAccount(ctx, m.AccountID)
	if err != nil {
		return err
	}
	drv, err := s.openAccountWithFallback(ctx, acc)
	if err != nil {
		status := "error"
		if errors.Is(err, errs.ErrNeedRelogin) {
			status = "need_relogin"
		}
		s.statusNotes.Store(acc.ID, err.Error())
		_ = s.cfg.Store.UpdateAccountStatus(ctx, acc.ID, status)
		return err
	}
	s.statusNotes.Delete(acc.ID)
	_ = s.cfg.Store.UpdateAccountStatus(ctx, acc.ID, "ok")

	drv, err = s.maybeWrapCryptDriver(ctx, m.ID, drv)
	if err != nil {
		return err
	}

	if err := s.cfg.VFS.Mount(m, drv); err != nil {
		return err
	}
	if s.cfg.Platform == nil || s.cfg.Gateway == nil {
		return nil
	}
	var releaseSlot func()
	if m.AutoMount && strings.TrimSpace(m.Letter) == "" && !(s.webConsole != nil && s.webConsole.headless) {
		if chosen, release, lErr := s.reserveMountSlot(m.ID, "", "", nil); lErr == nil && chosen != "" {
			releaseSlot = release
			m.Letter = chosen
			if s.cfg.Store != nil {
				_ = s.cfg.Store.SaveMount(ctx, m)
			}
			_ = s.cfg.VFS.Mount(m, drv)
		}
	} else if strings.TrimSpace(m.Letter) != "" {
		releaseSlot = s.reserveSpecificMountSlot(m.ID, m.Letter)
	}
	if releaseSlot != nil {
		defer releaseSlot()
	}
	if strings.TrimSpace(m.Letter) == "" {
		return nil
	}
	fallbackVol := DefaultMountVolumeName(acc.Driver)
	rawVol := strings.TrimSpace(m.VolumeName)
	volName := platform.SanitizeMountVolumeName(rawVol, fallbackVol)
	if rawVol == "" {
		m.VolumeName = volName
		if s.cfg.Store != nil {
			_ = s.cfg.Store.SaveMount(ctx, m)
		}
	}
	user, key := s.cfg.Gateway.Credentials()
	act, err := s.cfg.Platform.Mount(ctx, platform.MountRequest{
		MountID:          m.ID,
		Letter:           m.Letter,
		GatewayURL:       s.cfg.Gateway.BaseURL(),
		VFSPath:          m.VFSPath,
		Username:         user,
		AuthKey:          key,
		MountToken:       s.cfg.Gateway.MountToken(),
		ReadOnly:         m.ReadOnly,
		PreferredBackend: platform.BackendAuto,
		VolumeName:       volName,
		VFS:              s.cfg.VFS,
	})
	if err != nil {
		s.cfg.VFS.Unmount(m.VFSPath)
		return err
	}
	if act.Letter != "" && !strings.EqualFold(act.Letter, m.Letter) {
		m.Letter = act.Letter
		if s.cfg.Store != nil {
			_ = s.cfg.Store.SaveMount(ctx, m)
		}
		_ = s.cfg.VFS.Mount(m, drv)
	}
	return nil
}

func (s *Server) openAccountWithFallback(ctx context.Context, acc store.Account) (driver.FSDriver, error) {
	primary, err := s.cfg.DriverMgr.OpenAccount(ctx, acc.ID)
	if err != nil {
		return nil, err
	}
	if _, alreadyFallback := primary.(*cloud189.FallbackDriver); alreadyFallback {
		return primary, nil
	}
	if strings.TrimSpace(acc.BackupDriver) == "" {
		return primary, nil
	}
	cred, err := s.cfg.Store.GetCredential(ctx, acc.ID)
	if err != nil {
		return primary, nil
	}
	plain, err := s.cfg.Vault.OpenCredential(acc.ID, cred.Cipher, cred.Nonce)
	if err != nil {
		return primary, nil
	}
	defer vault.WipeBytes(plain)

	backupAcc := acc
	backupAcc.ID = acc.ID + "#backup"
	backupAcc.Driver = acc.BackupDriver
	backupAcc.PrimaryDriver = acc.BackupDriver
	backupDrv, bErr := s.cfg.DriverMgr.InstantiateRaw(ctx, backupAcc, string(plain))
	if bErr != nil {
		return primary, nil
	}
	fb := cloud189.NewFallbackDriver(primary, backupDrv, func(deg bool) {
		bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if deg {
			s.statusNotes.Store(acc.ID, "主驱动异常，已自动降级至备用驱动")
			_ = s.cfg.Store.UpdateAccountStatus(bgCtx, acc.ID, "degraded")
		} else {
			s.statusNotes.Delete(acc.ID)
			_ = s.cfg.Store.UpdateAccountStatus(bgCtx, acc.ID, "ok")
		}
	})
	actual, replaced, regErr := s.cfg.DriverMgr.ReplaceCustomDriver(acc.ID, primary, fb)
	if regErr != nil {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = backupDrv.Close(closeCtx)
		closeCancel()
		return nil, regErr
	}
	if !replaced {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = backupDrv.Close(closeCtx)
		closeCancel()
		return actual, nil
	}
	return fb, nil
}

func (s *Server) handleRevealMount(w http.ResponseWriter, r *http.Request, mntID string) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	m, err := s.cfg.Store.GetMount(ctx, mntID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	letter, err := platform.NormalizeDriveLetter(m.Letter)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if runtime.GOOS == "windows" {
		_ = exec.Command("explorer.exe", letter+`\`).Start()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteMount(w http.ResponseWriter, r *http.Request, mntID string) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	m, err := s.cfg.Store.GetMount(ctx, mntID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if s.cfg.Platform != nil && m.Letter != "" {
		_ = s.cfg.Platform.Unmount(ctx, m.Letter)
	}
	if s.cfg.VFS != nil {
		s.cfg.VFS.Unmount(m.VFSPath)
	}
	if err := s.cfg.Store.DeleteMount(ctx, mntID); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	_ = s.cfg.Store.SetPref(ctx, prefCryptMountPrefix+mntID, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func isLoopbackHostPort(hostPort string) bool {
	if hostPort == "" {
		return false
	}
	h := hostPort
	if sh, _, err := net.SplitHostPort(hostPort); err == nil {
		h = sh
	} else {
		h = strings.Trim(h, "[]")
	}
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
