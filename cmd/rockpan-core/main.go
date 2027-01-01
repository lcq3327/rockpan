// Package main 实现 RockPan 无头核心守护进程（rockpan-core）：
// 面向 Linux NAS / Docker / systemd 服务器及跨平台命令行场景，集成九大网盘驱动、Vault 凭据保险箱、
// VFS（含透明加密视图与临时分享恢复）、Xfer 断点传输队列、本机鉴权 WebDAV/API 网关及原生 FUSE 挂载与残留清理。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/lcq3327/rockpan/core/api"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/aliyundrive"
	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/cloud189"
	"github.com/lcq3327/rockpan/core/driver/gdrive"
	"github.com/lcq3327/rockpan/core/driver/onedrive"
	"github.com/lcq3327/rockpan/core/driver/pikpak"
	"github.com/lcq3327/rockpan/core/driver/quarkuc"
	"github.com/lcq3327/rockpan/core/driver/s3"
	"github.com/lcq3327/rockpan/core/driver/thunder"
	"github.com/lcq3327/rockpan/core/driver/webdav"
	"github.com/lcq3327/rockpan/core/driver/wopan"
	"github.com/lcq3327/rockpan/core/driver/yun139"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/logx"
	"github.com/lcq3327/rockpan/core/mcp"
	"github.com/lcq3327/rockpan/core/platform"
	linuxplat "github.com/lcq3327/rockpan/core/platform/linux"
	_ "github.com/lcq3327/rockpan/core/platform/windows"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/version"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
	uiassets "github.com/lcq3327/rockpan/ui"
)

const (
	defaultHeadlessAPIAddr = "127.0.0.1:8731"
	adminPassEnvName       = "ROCKPAN_ADMIN_PASSWORD"
)

// HeadlessConfig 定义 rockpan-core 无头守护进程启动参数。
type HeadlessConfig struct {
	DataDir         string
	GWAddr          string
	APIAddr         string
	AllowLAN        bool
	WebConsole      bool
	APIAllowLAN     bool
	APIBindPrivate  bool
	AllowedHosts    []string
	TrustedProxies  []string
	AdminPassphrase string
	BasicUser       string
	BasicAuthKey    string
	MountTarget     string
	MountRO         bool
	CleanupStale    bool
	SmokeTest       bool
	MCPOverride          api.MCPRuntimeOverride
	OnReady              func(gwAddr, apiAddr string)
	vaultLockWaitTimeout time.Duration
	activateMountHook    func(ctx context.Context, m store.Mount, next func(context.Context, store.Mount) error) error
}

func registerAllAdapters() {
	yun139.Register()
	wopan.Register()
	cloud189.Register()
	baidu.Register()
	gdrive.Register()
	quarkuc.Register()
	aliyundrive.Register()
	thunder.Register()
	webdav.Register()
	s3.Register()
	onedrive.Register()
	pikpak.Register()
	driver.MarkSlice1Initialized()
}

func resolveDefaultDataDir() string {
	if custom := strings.TrimSpace(os.Getenv("ROCKPAN_DATA_DIR")); custom != "" {
		return custom
	}
	if runtime.GOOS == "windows" {
		if appData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); appData != "" {
			return filepath.Join(appData, "RockPan")
		}
		return filepath.Join(os.TempDir(), "rockpan-core")
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
		return filepath.Join(xdg, "rockpan")
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" && home != "/" {
		return filepath.Join(home, ".local", "share", "rockpan")
	}
	return "/var/lib/rockpan"
}

func parseEnvBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func parseCSVFlagList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		s := strings.TrimSpace(p)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func findFirstPrivateIPv4() (netip.Addr, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return netip.Addr{}, fmt.Errorf("扫描本机网卡失败: %w", err)
	}
	var addrs []net.Addr
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		ifAddrs, aErr := ifc.Addrs()
		if aErr != nil {
			continue
		}
		addrs = append(addrs, ifAddrs...)
	}
	return pickFirstRFC1918IPv4(addrs)
}

func pickFirstRFC1918IPv4(addrs []net.Addr) (netip.Addr, error) {
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip == nil {
			continue
		}
		v4 := ip.To4()
		if v4 == nil {
			continue
		}
		addr, ok := netip.AddrFromSlice(v4)
		if !ok {
			continue
		}
		addr = addr.Unmap()
		if addr.IsUnspecified() || addr.IsLoopback() {
			continue
		}
		if addr.IsPrivate() {
			return addr, nil
		}
	}
	return netip.Addr{}, errs.WrapWithDetail(
		errs.ErrNotFound,
		"headless",
		"bind_private",
		"no_private_ipv4",
		"未在本机有效非回环网卡上检测到 RFC1918 私网 IPv4 地址",
		nil,
	)
}

func main() {
	var cfg HeadlessConfig
	var showVer bool
	var mcpStdio bool
	var mcpURL string
	var mcpEnableSet bool
	var mcpAllowLANSet bool
	var mcpEnableVal bool
	var mcpAllowLANVal bool
	var mcpAddrRaw string
	var mcpModeRaw string
	allowedHostsRaw := strings.TrimSpace(os.Getenv("ROCKPAN_ALLOWED_HOSTS"))
	trustedProxiesRaw := strings.TrimSpace(os.Getenv("ROCKPAN_TRUSTED_PROXIES"))

	flag.StringVar(&cfg.DataDir, "data-dir", resolveDefaultDataDir(), "本地加密数据库、平台密钥与暂存目录")
	flag.StringVar(&cfg.GWAddr, "gw-addr", gw.DefaultListenAddr, "WebDAV 与流中继网关监听地址（默认仅绑定本机回环 127.0.0.1:8730）")
	flag.StringVar(&cfg.APIAddr, "api-addr", defaultHeadlessAPIAddr, "本机控制与管理 API 监听地址（默认仅限 127.0.0.1 回环）")
	flag.BoolVar(&cfg.AllowLAN, "allow-lan", false, "显式允许 WebDAV 网关监听局域网网卡（须同时设置 >=12 位 ROCKPAN_WEBDAV_KEY）")
	flag.BoolVar(&cfg.WebConsole, "web-console", parseEnvBool("ROCKPAN_WEB_CONSOLE"), "启用无头 NAS / Docker 受保护 Web 控制台与只读外链服务（需设置 >=12 位 ROCKPAN_ADMIN_PASSWORD）")
	flag.BoolVar(&cfg.APIAllowLAN, "api-allow-lan", parseEnvBool("ROCKPAN_API_ALLOW_LAN"), "允许 Web 控制台监听明确指定的私网 IP（禁止全网卡未指定地址，须配合 --web-console）")
	flag.BoolVar(&cfg.APIBindPrivate, "api-bind-private", parseEnvBool("ROCKPAN_API_BIND_PRIVATE"), "自动扫描本机首个有效 RFC1918 私网 IPv4 并绑定 Web 控制台端口（须配合 --web-console）")
	flag.StringVar(&allowedHostsRaw, "allowed-hosts", allowedHostsRaw, "逗号分隔的 Web 控制台 Host 白名单（除回环与监听地址外额外放行）")
	flag.StringVar(&trustedProxiesRaw, "trusted-proxies", trustedProxiesRaw, "逗号分隔的可信反向代理 CIDR/IP 列表（仅命中时才采信 X-Forwarded-* 请求头）")
	flag.StringVar(&cfg.BasicUser, "webdav-user", strings.TrimSpace(os.Getenv("ROCKPAN_WEBDAV_USER")), "WebDAV BasicAuth 用户名（默认 rockpan）")
	flag.StringVar(&cfg.MountTarget, "mount", "", "启动后自动将全局 VFS 根挂载到指定本地目录或盘符（如 /mnt/rockpan）")
	flag.BoolVar(&cfg.MountRO, "mount-ro", false, "是否以只读模式挂载 --mount 指定的目标路径")
	flag.BoolVar(&cfg.CleanupStale, "cleanup-stale", true, "Linux 启动时自动扫描 /proc/mounts 并清理异常退出残留的 FUSE 挂载点")
	flag.BoolVar(&cfg.SmokeTest, "smoke-test", false, "执行全栈无头自检（Store/Vault/WebDAV/API）后立即干净退出")
	flag.BoolVar(&mcpStdio, "mcp-stdio", false, "以 MCP stdio 桥接模式运行（透传至本机 RockPan MCP Streamable HTTP 端点）")
	flag.StringVar(&mcpURL, "mcp-url", "http://127.0.0.1:8732/mcp", "MCP Streamable HTTP 端点 URL（配合 --mcp-stdio）")
	flag.BoolVar(&mcpEnableVal, "mcp-enable", parseEnvBool("ROCKPAN_MCP_ENABLE"), "覆盖启用/关闭 MCP Streamable HTTP 服务（环境变量 ROCKPAN_MCP_ENABLE）")
	flag.StringVar(&mcpAddrRaw, "mcp-addr", strings.TrimSpace(os.Getenv("ROCKPAN_MCP_ADDR")), "覆盖 MCP 监听地址（环境变量 ROCKPAN_MCP_ADDR，默认 127.0.0.1:8732）")
	flag.BoolVar(&mcpAllowLANVal, "mcp-allow-lan", parseEnvBool("ROCKPAN_MCP_ALLOW_LAN"), "允许 MCP 监听私网 IP（环境变量 ROCKPAN_MCP_ALLOW_LAN）")
	flag.StringVar(&mcpModeRaw, "mcp-mode", strings.TrimSpace(os.Getenv("ROCKPAN_MCP_MODE")), "覆盖 MCP 权限档位：read_only | read_write | full（环境变量 ROCKPAN_MCP_MODE）")
	flag.BoolVar(&showVer, "version", false, "打印版本与源码提交信息后退出")
	flag.Parse()
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "mcp-enable":
			mcpEnableSet = true
		case "mcp-allow-lan":
			mcpAllowLANSet = true
		}
	})

	if showVer {
		fmt.Println(version.String())
		return
	}

	if mcpStdio {
		sigCtx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stopSig()
		if err := mcp.RunStdioBridge(sigCtx, mcp.StdioBridgeConfig{
			EndpointURL: mcpURL,
			AuthKey:     strings.TrimSpace(os.Getenv("ROCKPAN_MCP_TOKEN")),
		}); err != nil {
			fmt.Fprintf(os.Stderr, "MCP stdio 桥接退出: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// 凭据与口令严禁经命令行参数明文暴露给 ps，仅从环境变量读取。
	cfg.BasicAuthKey = strings.TrimSpace(os.Getenv("ROCKPAN_WEBDAV_KEY"))
	cfg.AdminPassphrase = strings.TrimSpace(os.Getenv(adminPassEnvName))
	cfg.AllowedHosts = parseCSVFlagList(allowedHostsRaw)
	cfg.TrustedProxies = parseCSVFlagList(trustedProxiesRaw)
	if mcpEnableSet || strings.TrimSpace(os.Getenv("ROCKPAN_MCP_ENABLE")) != "" {
		v := mcpEnableVal
		cfg.MCPOverride.Enable = &v
	}
	if mcpAllowLANSet || strings.TrimSpace(os.Getenv("ROCKPAN_MCP_ALLOW_LAN")) != "" {
		v := mcpAllowLANVal
		cfg.MCPOverride.AllowLAN = &v
	}
	cfg.MCPOverride.Addr = strings.TrimSpace(mcpAddrRaw)
	cfg.MCPOverride.Mode = strings.TrimSpace(mcpModeRaw)
	cfg.MCPOverride.AuthKey = strings.TrimSpace(os.Getenv("ROCKPAN_MCP_TOKEN"))

	sigCtx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSig()

	if err := runHeadless(sigCtx, cfg); err != nil {
		fmt.Fprintf(os.Stderr, "rockpan-core 运行失败: %v\n", err)
		os.Exit(1)
	}
}

func runHeadless(ctx context.Context, cfg HeadlessConfig) error {
	err := runHeadlessInner(ctx, cfg)
	if err != nil && ctx != nil && ctx.Err() != nil && errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func runHeadlessInner(ctx context.Context, cfg HeadlessConfig) error {
	adminPass := strings.TrimSpace(cfg.AdminPassphrase)
	cfg.AdminPassphrase = ""
	if cfg.WebConsole && adminPass == "" {
		adminPass = strings.TrimSpace(os.Getenv(adminPassEnvName))
	}
	if cfg.APIBindPrivate && !cfg.WebConsole {
		return errs.WrapWithDetail(errs.ErrPermission, "headless", "web_console", "bind_private_requires_console", "启用 --api-bind-private 时必须同时开启 --web-console 与强管理员口令", nil)
	}
	if cfg.APIAllowLAN && !cfg.WebConsole {
		return errs.WrapWithDetail(errs.ErrPermission, "headless", "web_console", "api_lan_requires_console", "启用 --api-allow-lan 时必须同时开启 --web-console 与强管理员口令", nil)
	}
	if cfg.WebConsole && utf8.RuneCountInString(adminPass) < 12 {
		return errs.WrapWithDetail(errs.ErrPermission, "headless", "web_console", "weak_admin_pass", "启用 --web-console 时必须通过 ROCKPAN_ADMIN_PASSWORD 提供至少 12 位管理员口令", nil)
	}

	apiAddr := strings.TrimSpace(cfg.APIAddr)
	if apiAddr == "" {
		apiAddr = defaultHeadlessAPIAddr
	}
	apiAllowLAN := cfg.APIAllowLAN
	if cfg.APIBindPrivate && !cfg.SmokeTest {
		_, port, splitErr := net.SplitHostPort(apiAddr)
		if splitErr != nil || strings.TrimSpace(port) == "" {
			port = "8731"
		}
		privIP, privErr := findFirstPrivateIPv4()
		if privErr != nil {
			return privErr
		}
		apiAddr = net.JoinHostPort(privIP.String(), port)
		apiAllowLAN = true
	}

	registerAllAdapters()

	dataDir := strings.TrimSpace(cfg.DataDir)
	if dataDir == "" {
		dataDir = resolveDefaultDataDir()
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("创建数据目录失败: %w", err)
	}
	stageDir := filepath.Join(dataDir, "staging")
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		return fmt.Errorf("创建暂存目录失败: %w", err)
	}

	// Linux 无头模式下若未显式指定外部密钥路径，默认将 0600 平台密钥文件与持久化数据卷放在同一目录，保证容器重建不丢密钥。
	if runtime.GOOS == "linux" && strings.TrimSpace(os.Getenv("ROCKPAN_VAULT_KEY_FILE")) == "" {
		_ = os.Setenv("ROCKPAN_VAULT_KEY_FILE", filepath.Join(dataDir, "vault.key"))
	}

	logger := logx.NewLogger(os.Stderr, slog.LevelInfo)
	plat := platform.NewDefault()

	// 启动前清理上次崩溃遗留的 Linux FUSE 僵尸挂载点。
	if cfg.CleanupStale {
		if lm, ok := plat.(*linuxplat.Manager); ok {
			cleanCtx, cleanCancel := context.WithTimeout(ctx, 10*time.Second)
			cleaned, cleanErr := lm.CleanupStaleMounts(cleanCtx)
			cleanCancel()
			if len(cleaned) > 0 {
				logger.Info("已自动清理残留 FUSE 挂载点", "op", "cleanup_stale", "path", fmt.Sprintf("count=%d", len(cleaned)))
			}
			if cleanErr != nil {
				logger.Debug("清理残留挂载点部分返回提示", "op", "cleanup_stale", "err_class", vault.Redact(cleanErr.Error()))
			}
		}
	}

	bootCtx, bootCancel := context.WithTimeout(ctx, 30*time.Second)
	defer bootCancel()

	st, err := store.Open(bootCtx, filepath.Join(dataDir, "rockpan.db"))
	if err != nil {
		return err
	}
	defer st.Close()

	masterPwd := os.Getenv("ROCKPAN_MASTER_PASSWORD")
	v := vault.New(nil)
	vm, err := st.GetVaultMeta(bootCtx)
	if errors.Is(err, errs.ErrNotFound) {
		env, initErr := v.InitNew(masterPwd)
		if initErr != nil {
			return initErr
		}
		if saveErr := st.SaveVaultMeta(bootCtx, store.VaultMeta{
			HasMasterPwd: env.HasMasterPwd,
			WrappedDEK:   env.WrappedDEK,
			Nonce:        env.Nonce,
			Salt:         env.Salt,
		}); saveErr != nil {
			return saveErr
		}
	} else if err != nil {
		return err
	} else if cfg.WebConsole && !cfg.SmokeTest && vm.HasMasterPwd && masterPwd == "" {
		// D-017：无头 Web 控制台启用主密码且未注入环境变量时以锁定态启动，等待前端通过 /api/vault/unlock 解锁。
		logger.Info("vault locked at startup; waiting for master password unlock", "op", "startup")
	} else {
		if unlockErr := v.Unlock(vault.Envelope{
			HasMasterPwd: vm.HasMasterPwd,
			WrappedDEK:   vm.WrappedDEK,
			Nonce:        vm.Nonce,
			Salt:         vm.Salt,
		}, masterPwd); unlockErr != nil {
			return unlockErr
		}
	}

	drvMgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: dataDir,
		TempDir: stageDir,
		Store:   st,
		Vault:   v,
		Logger:  logger,
	})
	if err != nil {
		return err
	}

	vfsInst := vfs.New(vfs.Config{StagingDir: stageDir})
	xferEng := xfer.NewEngine(xfer.Config{
		Store: st,
		VFS:   vfsInst,
	})

	gwAddr := strings.TrimSpace(cfg.GWAddr)
	if gwAddr == "" {
		gwAddr = gw.DefaultListenAddr
	}
	gwSrv, err := gw.NewServer(gw.Config{
		ListenAddr: gwAddr,
		AllowLAN:   cfg.AllowLAN,
		BasicUser:  cfg.BasicUser,
		BasicKey:   cfg.BasicAuthKey,
		VFS:        vfsInst,
	})
	if err != nil {
		xferEng.Close()
		return err
	}
	if err := gwSrv.Start(); err != nil {
		xferEng.Close()
		return err
	}

	var (
		runtimeMu     sync.Mutex
		stopping      bool
		restoreGen    uint64
		restoreCancel context.CancelFunc
		restoreDone   chan struct{}
		xferStartOnce sync.Once
		bgWG          sync.WaitGroup
		apiSrv        *api.Server
	)
	cancelAndWaitAutoMount := func(waitCtx context.Context) error {
		runtimeMu.Lock()
		// 推进代际以阻断旧恢复协程继续挂载或清零状态，并在有界超时内等待其退出后再卸载 VFS/锁箱。
		restoreGen++
		cancel := restoreCancel
		done := restoreDone
		restoreCancel = nil
		runtimeMu.Unlock()
		if cancel != nil {
			cancel()
		}
		if done != nil {
			select {
			case <-done:
			case <-waitCtx.Done():
				return waitCtx.Err()
			}
		}
		runtimeMu.Lock()
		if restoreDone == nil && apiSrv != nil {
			apiSrv.SetAutoMountInProgress(false)
		}
		runtimeMu.Unlock()
		return nil
	}
	restoreUnlockedMounts := func(runCtx context.Context, gen uint64) {
		shouldContinue := func() bool {
			if runCtx.Err() != nil || !v.IsUnlocked() {
				return false
			}
			runtimeMu.Lock()
			ok := !stopping && restoreGen == gen
			runtimeMu.Unlock()
			return ok
		}
		if !shouldContinue() {
			return
		}
		autoCtx, autoCancel := context.WithTimeout(runCtx, 60*time.Second)
		defer autoCancel()
		if mounts, listErr := st.ListMounts(autoCtx); listErr == nil {
			for _, m := range mounts {
				if !shouldContinue() {
					return
				}
				if m.AutoMount {
					if cfg.activateMountHook != nil {
						_ = cfg.activateMountHook(autoCtx, m, apiSrv.ActivateMount)
					} else {
						_ = apiSrv.ActivateMount(autoCtx, m)
					}
				}
			}
		}
		if !shouldContinue() {
			return
		}
		apiSrv.RestoreTempShareMounts(autoCtx)
	}
	startUnlockedRuntime := func(async bool) {
		if cfg.SmokeTest {
			return
		}
		runtimeMu.Lock()
		if stopping || ctx.Err() != nil || !v.IsUnlocked() || restoreDone != nil {
			runtimeMu.Unlock()
			return
		}
		xferStartOnce.Do(func() {
			_ = xferEng.Start(ctx)
		})
		restoreGen++
		gen := restoreGen
		runCtx, runCancel := context.WithCancel(ctx)
		done := make(chan struct{})
		restoreCancel = runCancel
		restoreDone = done
		apiSrv.SetAutoMountInProgress(true)
		finish := func() {
			runCancel()
			runtimeMu.Lock()
			if restoreGen == gen {
				apiSrv.SetAutoMountInProgress(false)
				restoreCancel = nil
				restoreDone = nil
			} else if restoreDone == done {
				restoreDone = nil
			}
			runtimeMu.Unlock()
			close(done)
		}
		if !async {
			runtimeMu.Unlock()
			defer finish()
			restoreUnlockedMounts(runCtx, gen)
			return
		}
		bgWG.Add(1)
		runtimeMu.Unlock()
		go func() {
			defer bgWG.Done()
			defer finish()
			restoreUnlockedMounts(runCtx, gen)
		}()
	}

	distFS, _ := uiassets.DistFS()
	wcCfg := api.WebConsoleConfig{
		Enabled:           cfg.WebConsole,
		Headless:          true,
		AllowLAN:          apiAllowLAN,
		AdminPassphrase:   adminPass,
		AllowedHosts:      cfg.AllowedHosts,
		TrustedProxyCIDRs: cfg.TrustedProxies,
		GatewayAddr:       gwSrv.Addr(),
	}
	apiCfg := api.Config{
		ListenAddr:  apiAddr,
		Store:       st,
		Vault:       v,
		DriverMgr:   drvMgr,
		VFS:         vfsInst,
		Xfer:        xferEng,
		Gateway:     gwSrv,
		Platform:    plat,
		StaticFS:    distFS,
		WebConsole:  wcCfg,
		MCPOverride: cfg.MCPOverride,
		OnVaultUnlocked: func(_ context.Context) {
			startUnlockedRuntime(true)
		},
		OnVaultLocked: func(waitCtx context.Context) error {
			return cancelAndWaitAutoMount(waitCtx)
		},
		VaultLockWaitTimeout: cfg.vaultLockWaitTimeout,
	}
	apiSrv, err = api.NewServer(apiCfg)
	if err != nil {
		_ = gwSrv.Close(bootCtx)
		xferEng.Close()
		return err
	}
	if err := apiSrv.Start(); err != nil && !apiAllowLAN && apiAddr == defaultHeadlessAPIAddr {
		// 默认 8731 已被本机桌面端实例占用时，无头核心自动回退随机回环端口避免冲突。
		apiCfg.ListenAddr = "127.0.0.1:0"
		apiSrv, err = api.NewServer(apiCfg)
		if err == nil {
			err = apiSrv.Start()
		}
	}
	adminPass = ""
	wcCfg.AdminPassphrase = ""
	apiCfg.WebConsole.AdminPassphrase = ""
	if err != nil {
		_ = gwSrv.Close(bootCtx)
		xferEng.Close()
		return err
	}

	defer func() {
		runtimeMu.Lock()
		stopping = true
		runtimeMu.Unlock()
		stopWaitCtx, stopWaitCancel := context.WithTimeout(context.Background(), 5*time.Second)
		waitErr := cancelAndWaitAutoMount(stopWaitCtx)
		stopWaitCancel()
		if waitErr == nil {
			bgWG.Wait()
		}
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		xferEng.Close()
		if plat != nil {
			_ = plat.UnmountAll(shutCtx)
		}
		_ = apiSrv.Close(shutCtx)
		_ = gwSrv.Close(shutCtx)
	}()

	// 恢复数据库中已启用 AutoMount 的网盘挂载与有效期内的只读临时分享视图（锁定态则待解锁后延迟激活）。
	if cfg.SmokeTest {
		xferStartOnce.Do(func() {
			_ = xferEng.Start(bootCtx)
		})
	} else if v.IsUnlocked() {
		startUnlockedRuntime(false)
	}

	// 若通过 --mount 指定了全局挂载目录/盘符，立即执行系统级挂载。
	if target := strings.TrimSpace(cfg.MountTarget); target != "" {
		if plat == nil {
			return errs.WrapWithDetail(errs.ErrNotSupported, "headless", "mount", "no_platform", "当前操作系统未注册挂载实现", nil)
		}
		gwUser, gwKey := gwSrv.Credentials()
		mntCtx, mntCancel := context.WithTimeout(ctx, 15*time.Second)
		_, mntErr := plat.Mount(mntCtx, platform.MountRequest{
			MountID:    "headless-root",
			Letter:     target,
			MountPoint: target,
			GatewayURL: gwSrv.BaseURL(),
			VFSPath:    "/",
			Username:   gwUser,
			AuthKey:    gwKey,
			MountToken: gwSrv.MountToken(),
			ReadOnly:   cfg.MountRO,
			VolumeName: "RockPan",
			VFS:        vfsInst,
		})
		mntCancel()
		if mntErr != nil {
			return mntErr
		}
	}

	if cfg.SmokeTest {
		return runHeadlessSmokeCheck(gwSrv, apiSrv)
	}

	if cfg.OnReady != nil {
		cfg.OnReady(gwSrv.Addr(), apiSrv.Addr())
	}

	logger.Info("rockpan-core 无头守护进程已就绪",
		"op", "startup",
		"path", fmt.Sprintf("gw=%s api=%s", gwSrv.Addr(), apiSrv.Addr()),
	)

	<-ctx.Done()
	logger.Info("收到退出信号，正在执行优雅卸载与停机", "op", "shutdown")
	return nil
}

func runHeadlessSmokeCheck(gwSrv *gw.Server, apiSrv *api.Server) error {
	jar, _ := cookiejar.New(nil)
	cli := &http.Client{
		Jar:     jar,
		Timeout: 10 * time.Second,
	}

	// 1. 验证 WebDAV 网关拒绝未授权裸访问。
	unauthReq, _ := http.NewRequest("PROPFIND", gwSrv.BaseURL()+"/", nil)
	unauthReq.Header.Set("Depth", "0")
	unauthResp, err := cli.Do(unauthReq)
	if err != nil {
		return fmt.Errorf("smoke webdav unauth probe failed: %w", err)
	}
	_, _ = io.Copy(io.Discard, unauthResp.Body)
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		return fmt.Errorf("smoke webdav expected 401 without credentials, got %d", unauthResp.StatusCode)
	}

	// 2. 验证携带进程随机 BasicAuth 凭据后 PROPFIND 正常返回 207 Multi-Status。
	gwUser, gwKey := gwSrv.Credentials()
	authReq, _ := http.NewRequest("PROPFIND", gwSrv.BaseURL()+"/", nil)
	authReq.Header.Set("Depth", "1")
	authReq.SetBasicAuth(gwUser, gwKey)
	authResp, err := cli.Do(authReq)
	if err != nil {
		return fmt.Errorf("smoke webdav auth PROPFIND failed: %w", err)
	}
	_, _ = io.Copy(io.Discard, authResp.Body)
	_ = authResp.Body.Close()
	if authResp.StatusCode != http.StatusMultiStatus {
		return fmt.Errorf("smoke webdav PROPFIND expected 207, got %d", authResp.StatusCode)
	}

	// 3. 验证本机管理 API 预检端点与会话保护。
	launchResp, err := cli.Get(apiSrv.LaunchURL())
	if err != nil {
		return fmt.Errorf("smoke api launch failed: %w", err)
	}
	_, _ = io.Copy(io.Discard, launchResp.Body)
	_ = launchResp.Body.Close()

	pfReq, _ := http.NewRequest(http.MethodGet, apiSrv.BaseURL()+"/api/preflight", nil)
	pfReq.Header.Set("X-RockPan-Client", "webview")
	pfResp, err := cli.Do(pfReq)
	if err != nil {
		return fmt.Errorf("smoke /api/preflight failed: %w", err)
	}
	_, _ = io.Copy(io.Discard, pfResp.Body)
	_ = pfResp.Body.Close()
	if pfResp.StatusCode != http.StatusOK {
		return fmt.Errorf("smoke /api/preflight expected 200, got %d", pfResp.StatusCode)
	}

	fmt.Printf("RockPanHeadless SmokeOK GW=%s API=%s GatewayReady=true\n", gwSrv.BaseURL(), apiSrv.BaseURL())
	return nil
}
