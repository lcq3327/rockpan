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
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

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

const defaultHeadlessAPIAddr = "127.0.0.1:8731"

// HeadlessConfig 定义 rockpan-core 无头守护进程启动参数。
type HeadlessConfig struct {
	DataDir      string
	GWAddr       string
	APIAddr      string
	AllowLAN     bool
	BasicUser    string
	BasicAuthKey string
	MountTarget  string
	MountRO      bool
	CleanupStale bool
	SmokeTest    bool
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

func main() {
	var cfg HeadlessConfig
	var showVer bool
	flag.StringVar(&cfg.DataDir, "data-dir", resolveDefaultDataDir(), "本地加密数据库、平台密钥与暂存目录")
	flag.StringVar(&cfg.GWAddr, "gw-addr", gw.DefaultListenAddr, "WebDAV 与流中继网关监听地址（默认仅绑定本机回环 127.0.0.1:8730）")
	flag.StringVar(&cfg.APIAddr, "api-addr", defaultHeadlessAPIAddr, "本机控制与管理 API 监听地址（仅限 127.0.0.1 回环）")
	flag.BoolVar(&cfg.AllowLAN, "allow-lan", false, "显式允许 WebDAV 网关监听局域网网卡（须同时设置 >=12 位 ROCKPAN_WEBDAV_KEY）")
	flag.StringVar(&cfg.BasicUser, "webdav-user", strings.TrimSpace(os.Getenv("ROCKPAN_WEBDAV_USER")), "WebDAV BasicAuth 用户名（默认 rockpan）")
	flag.StringVar(&cfg.MountTarget, "mount", "", "启动后自动将全局 VFS 根挂载到指定本地目录或盘符（如 /mnt/rockpan）")
	flag.BoolVar(&cfg.MountRO, "mount-ro", false, "是否以只读模式挂载 --mount 指定的目标路径")
	flag.BoolVar(&cfg.CleanupStale, "cleanup-stale", true, "Linux 启动时自动扫描 /proc/mounts 并清理异常退出残留的 FUSE 挂载点")
	flag.BoolVar(&cfg.SmokeTest, "smoke-test", false, "执行全栈无头自检（Store/Vault/WebDAV/API）后立即干净退出")
	flag.BoolVar(&showVer, "version", false, "打印版本与源码提交信息后退出")
	flag.Parse()

	if showVer {
		fmt.Println(version.String())
		return
	}

	// 凭据严禁经命令行参数明文暴露给 ps，仅从环境变量读取可选自定义网关鉴权串（未设置时自动随机生成）。
	cfg.BasicAuthKey = strings.TrimSpace(os.Getenv("ROCKPAN_WEBDAV_KEY"))

	sigCtx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSig()

	if err := runHeadless(sigCtx, cfg); err != nil {
		fmt.Fprintf(os.Stderr, "rockpan-core 运行失败: %v\n", err)
		os.Exit(1)
	}
}

func runHeadless(ctx context.Context, cfg HeadlessConfig) error {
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
	_ = xferEng.Start(bootCtx)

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

	distFS, _ := uiassets.DistFS()
	apiAddr := strings.TrimSpace(cfg.APIAddr)
	if apiAddr == "" {
		apiAddr = defaultHeadlessAPIAddr
	}
	apiSrv, err := api.NewServer(api.Config{
		ListenAddr: apiAddr,
		Store:      st,
		Vault:      v,
		DriverMgr:  drvMgr,
		VFS:        vfsInst,
		Xfer:       xferEng,
		Gateway:    gwSrv,
		Platform:   plat,
		StaticFS:   distFS,
	})
	if err != nil {
		_ = gwSrv.Close(bootCtx)
		xferEng.Close()
		return err
	}
	if err := apiSrv.Start(); err != nil && apiAddr == defaultHeadlessAPIAddr {
		// 默认 8731 已被本机桌面端实例占用时，无头核心自动回退随机回环端口避免冲突。
		apiSrv, err = api.NewServer(api.Config{
			ListenAddr: "127.0.0.1:0",
			Store:      st,
			Vault:      v,
			DriverMgr:  drvMgr,
			VFS:        vfsInst,
			Xfer:       xferEng,
			Gateway:    gwSrv,
			Platform:   plat,
			StaticFS:   distFS,
		})
		if err == nil {
			err = apiSrv.Start()
		}
	}
	if err != nil {
		_ = gwSrv.Close(bootCtx)
		xferEng.Close()
		return err
	}

	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		xferEng.Close()
		if plat != nil {
			_ = plat.UnmountAll(shutCtx)
		}
		_ = apiSrv.Close(shutCtx)
		_ = gwSrv.Close(shutCtx)
	}()

	// 恢复数据库中已启用 AutoMount 的网盘挂载与有效期内的只读临时分享视图。
	if !cfg.SmokeTest {
		apiSrv.SetAutoMountInProgress(true)
		autoCtx, autoCancel := context.WithTimeout(ctx, 60*time.Second)
		if mounts, listErr := st.ListMounts(autoCtx); listErr == nil {
			for _, m := range mounts {
				if m.AutoMount {
					_ = apiSrv.ActivateMount(autoCtx, m)
				}
			}
		}
		apiSrv.RestoreTempShareMounts(autoCtx)
		autoCancel()
		apiSrv.SetAutoMountInProgress(false)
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
