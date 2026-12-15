// Package main 实现 RockPan 桌面端单文件入口：集成五盘驱动适配、三层凭据保险箱、VFS、鉴权 WebDAV/中继网关、
// Windows 盘符生命周期管理与内嵌 Apple HIG WebView2 界面。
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
	"path/filepath"
	"strings"
	"sync"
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
	_ "github.com/lcq3327/rockpan/core/platform/windows"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/version"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
	uiassets "github.com/lcq3327/rockpan/ui"
)

func registerSlice1Adapters() {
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

func main() {
	defaultData := filepath.Join(os.TempDir(), "rockpan-desktop")
	if appData := os.Getenv("LOCALAPPDATA"); appData != "" {
		defaultData = filepath.Join(appData, "RockPan")
	}

	var (
		dataDir     string
		gwAddr      string
		smokeTest   bool
		loginHelper bool
		showVer     bool
	)
	flag.StringVar(&dataDir, "data-dir", defaultData, "本地加密数据库与暂存目录")
	flag.StringVar(&gwAddr, "gw-addr", gw.DefaultListenAddr, "本机 WebDAV 网关监听地址")
	flag.BoolVar(&smokeTest, "smoke-test", false, "无窗口自检全栈启动、内嵌 UI 与鉴权 API 后立即退出")
	flag.BoolVar(&loginHelper, "login-helper", false, "内部子进程模式：运行独立隔离的官方扫码登录 WebView2 窗口")
	flag.BoolVar(&showVer, "version", false, "打印版本与源码提交信息后退出")
	flag.Parse()

	if showVer {
		fmt.Println(version.String())
		return
	}

	if loginHelper {
		if err := runLoginHelperWindow(); err != nil {
			fmt.Fprintf(os.Stderr, "扫码窗口退出: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if err := runApp(dataDir, gwAddr, smokeTest); err != nil {
		fmt.Fprintf(os.Stderr, "RockPan 启动失败: %v\n", err)
		os.Exit(1)
	}
}

func runApp(dataDir, gwAddr string, smokeTest bool) error {
	registerSlice1Adapters()
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	stageDir := filepath.Join(dataDir, "staging")
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		return err
	}

	logger := logx.NewLogger(os.Stderr, slog.LevelInfo)
	bootCtx, bootCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer bootCancel()

	st, err := store.Open(bootCtx, filepath.Join(dataDir, "rockpan.db"))
	if err != nil {
		return err
	}
	defer st.Close()

	masterKey := os.Getenv("ROCKPAN_MASTER_PASSWORD")
	v := vault.New(nil)
	vm, err := st.GetVaultMeta(bootCtx)
	if errors.Is(err, errs.ErrNotFound) {
		env, initErr := v.InitNew(masterKey)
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
	} else if vm.HasMasterPwd && masterKey == "" {
		// D-017：启用主密码且未注入环境变量时，以锁定态拉起回环 UI 等待用户输口令解锁。
		logger.Info("vault locked at startup; waiting for master password unlock")
	} else {
		if unlockErr := v.Unlock(vault.Envelope{
			HasMasterPwd: vm.HasMasterPwd,
			WrappedDEK:   vm.WrappedDEK,
			Nonce:        vm.Nonce,
			Salt:         vm.Salt,
		}, masterKey); unlockErr != nil {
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
	gwSrv, err := gw.NewServer(gw.Config{
		ListenAddr: gwAddr,
		VFS:        vfsInst,
	})
	if err != nil {
		return err
	}
	if err := gwSrv.Start(); err != nil {
		// 若默认 8730 端口已被占用，自动回退到空闲本机回环端口，确保桌面端仍可正常启动。
		gwSrv, err = gw.NewServer(gw.Config{
			ListenAddr: "127.0.0.1:0",
			VFS:        vfsInst,
		})
		if err != nil {
			return err
		}
		if err := gwSrv.Start(); err != nil {
			return err
		}
	}

	plat := platform.NewDefault()
	distFS, err := uiassets.DistFS()
	if err != nil {
		return err
	}

	appCtx, appCancel := context.WithCancel(context.Background())
	var (
		apiSrv        *api.Server
		probeSched    *driver.ProbeScheduler
		xferStartOnce sync.Once
		runtimeMu     sync.Mutex
		bgWg          sync.WaitGroup
	)
	startUnlockedRuntime := func() {
		if smokeTest {
			return
		}
		runtimeMu.Lock()
		defer runtimeMu.Unlock()
		if !v.IsUnlocked() || appCtx.Err() != nil {
			return
		}
		xferStartOnce.Do(func() {
			_ = xferEng.Start(appCtx)
		})
		apiSrv.SetAutoMountInProgress(true)
		bgWg.Add(1)
		go func() {
			defer bgWg.Done()
			defer apiSrv.SetAutoMountInProgress(false)
			autoCtx, cancel := context.WithTimeout(appCtx, 60*time.Second)
			defer cancel()
			apiSrv.RestoreLANGateway(autoCtx)
			mounts, listErr := st.ListMounts(autoCtx)
			if listErr == nil {
				for _, m := range mounts {
					if autoCtx.Err() != nil {
						break
					}
					if m.AutoMount {
						_ = apiSrv.ActivateMount(autoCtx, m)
					}
				}
			}
			apiSrv.RestoreTempShareMounts(autoCtx)
			apiSrv.RestorePairedPeerMounts(autoCtx)
		}()
		if probeSched != nil {
			probeSched.Start(appCtx)
		}
	}

	apiSrv, err = api.NewServer(api.Config{
		ListenAddr:   "127.0.0.1:0",
		Store:        st,
		Vault:        v,
		DriverMgr:    drvMgr,
		VFS:          vfsInst,
		Xfer:         xferEng,
		Gateway:      gwSrv,
		StreamSigner: gwSrv,
		Platform:     plat,
		StaticFS:     distFS,
		OnVaultUnlocked: func(_ context.Context) {
			startUnlockedRuntime()
		},
		OnVaultLocked: func(_ context.Context) {
			if probeSched != nil {
				probeSched.Stop()
			}
		},
	})
	if err != nil {
		appCancel()
		return err
	}
	probeSched = driver.NewProbeScheduler(driver.ProbeSchedulerConfig{
		Store:          st,
		Vault:          v,
		Manager:        drvMgr,
		Logger:         logger,
		ProbeFunc:      apiSrv.ProbeAccount,
		OnAccountEvent: apiSrv.HandleProbeEvent,
	})
	apiSrv.SetProbeScheduler(probeSched)

	if err := apiSrv.Start(); err != nil {
		appCancel()
		return err
	}

	defer func() {
		appCancel()
		if probeSched != nil {
			probeSched.Stop()
		}
		bgWg.Wait()
		shutCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		xferEng.Close()
		if plat != nil {
			_ = plat.UnmountAll(shutCtx)
		}
		_ = apiSrv.Close(shutCtx)
		_ = gwSrv.Close(shutCtx)
	}()

	// 仅在保险箱已解锁时启动自动挂载恢复与后台温和探针；锁定态则等待前端解锁后激活。
	if !smokeTest && v.IsUnlocked() {
		startUnlockedRuntime()
	}

	if smokeTest {
		return runSmokeVerify(apiSrv)
	}

	configureDesktopHost(st)
	winTitle := "RockPan — 统一网盘挂载客户端"
	if ver := strings.TrimSpace(version.Current().Version); ver != "" && ver != "dev" {
		winTitle = fmt.Sprintf("RockPan %s — 统一网盘挂载客户端", ver)
	}
	return runDesktopWebView(winTitle, apiSrv.LaunchURL())
}

func runSmokeVerify(apiSrv *api.Server) error {
	jar, _ := cookiejar.New(nil)
	cli := &http.Client{
		Jar:     jar,
		Timeout: 10 * time.Second,
	}
	resp, err := cli.Get(apiSrv.LaunchURL())
	if err != nil {
		return err
	}
	htmlBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(htmlBytes), "RockPan") {
		return fmt.Errorf("smoke UI index check failed: status=%d", resp.StatusCode)
	}

	pfReq, _ := http.NewRequest(http.MethodGet, apiSrv.BaseURL()+"/api/preflight", nil)
	pfReq.Header.Set("X-RockPan-Client", "webview")
	pfResp, err := cli.Do(pfReq)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, pfResp.Body)
	_ = pfResp.Body.Close()
	if pfResp.StatusCode != http.StatusOK {
		return fmt.Errorf("smoke /api/preflight check failed: status=%d", pfResp.StatusCode)
	}
	fmt.Printf("RockPan SmokeOK UI=%s GatewayReady=true\n", apiSrv.BaseURL())
	return nil
}
