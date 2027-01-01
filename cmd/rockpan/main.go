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
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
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
	"github.com/lcq3327/rockpan/core/mcp"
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

type stringListFlag []string

func (f *stringListFlag) String() string {
	return strings.Join(*f, ",")
}

func (f *stringListFlag) Set(val string) error {
	trimmed := strings.TrimSpace(val)
	if trimmed != "" {
		*f = append(*f, trimmed)
	}
	return nil
}

func main() {
	enableHighDPI()

	defaultData := filepath.Join(os.TempDir(), "rockpan-desktop")
	if appData := os.Getenv("LOCALAPPDATA"); appData != "" {
		defaultData = filepath.Join(appData, "RockPan")
	}

	var (
		dataDir        string
		gwAddr         string
		smokeTest      bool
		startMinimized bool
		loginHelper    bool
		showVer        bool
		mcpStdio       bool
		mcpURL         string
		mcpAuthFlag    string
		uploadPaths    stringListFlag
	)
	flag.StringVar(&dataDir, "data-dir", defaultData, "本地加密数据库与暂存目录")
	flag.StringVar(&gwAddr, "gw-addr", gw.DefaultListenAddr, "本机 WebDAV 网关监听地址")
	flag.BoolVar(&smokeTest, "smoke-test", false, "无窗口自检全栈启动、内嵌 UI 与鉴权 API 后立即退出")
	flag.BoolVar(&startMinimized, "minimized", false, "启动后隐藏主窗口并驻留系统托盘（常用于开机自启）")
	flag.BoolVar(&loginHelper, "login-helper", false, "内部子进程模式：运行独立隔离的官方扫码登录 WebView2 窗口")
	flag.BoolVar(&showVer, "version", false, "打印版本与源码提交信息后退出")
	flag.BoolVar(&mcpStdio, "mcp-stdio", false, "以 MCP stdio 桥接模式运行（透传至本机 RockPan MCP Streamable HTTP 端点）")
	flag.StringVar(&mcpURL, "mcp-url", "http://127.0.0.1:8732/mcp", "MCP Streamable HTTP 端点 URL（配合 --mcp-stdio）")
	flag.StringVar(&mcpAuthFlag, "mcp-token", "", "MCP Bearer 密钥（推荐改用环境变量 ROCKPAN_MCP_TOKEN）")
	flag.Var(&uploadPaths, "upload", "从资源管理器右键快速上传指定的本地文件或文件夹（可重复传入）")
	flag.Parse()

	if showVer {
		fmt.Println(version.String())
		return
	}

	if mcpStdio {
		authKey := strings.TrimSpace(os.Getenv("ROCKPAN_MCP_TOKEN"))
		if authKey == "" {
			authKey = strings.TrimSpace(mcpAuthFlag)
		}
		sigCtx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stopSig()
		if err := mcp.RunStdioBridge(sigCtx, mcp.StdioBridgeConfig{
			EndpointURL: mcpURL,
			AuthKey:     authKey,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "MCP stdio 桥接退出: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if loginHelper {
		if err := runLoginHelperWindow(); err != nil {
			fmt.Fprintf(os.Stderr, "扫码窗口退出: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if err := runApp(dataDir, gwAddr, smokeTest, startMinimized, uploadPaths); err != nil {
		fmt.Fprintf(os.Stderr, "RockPan 启动失败: %v\n", err)
		os.Exit(1)
	}
}

func defaultDesktopDataDir() string {
	if appData := os.Getenv("LOCALAPPDATA"); appData != "" {
		return filepath.Join(appData, "RockPan")
	}
	return filepath.Join(os.TempDir(), "rockpan-desktop")
}

func runApp(dataDir, gwAddr string, smokeTest, startMinimized bool, uploadPaths []string) error {
	registerSlice1Adapters()
	if !smokeTest {
		if exePath, exeErr := os.Executable(); exeErr == nil {
			cleanupPreviousExeBackup(exePath)
		}
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	if len(uploadPaths) > 0 && !smokeTest {
		if err := enqueuePendingUploadPaths(dataDir, uploadPaths); err != nil {
			fmt.Fprintf(os.Stderr, "警告：写入待上传队列失败: %v\n", err)
		}
	}
	if !smokeTest {
		releaseLock, alreadyRunning, lockErr := acquireSingleInstance(dataDir, len(uploadPaths) > 0)
		if lockErr != nil {
			fmt.Fprintf(os.Stderr, "警告：初始化单实例锁失败，继续启动: %v\n", lockErr)
		} else if alreadyRunning {
			return nil
		} else {
			defer releaseLock()
		}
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
		stopping      bool
		restoreGen    uint64
		restoreCancel context.CancelFunc
		restoreDone   chan struct{}
		bgWg          sync.WaitGroup
	)
	cancelAndWaitAutoMount := func() {
		runtimeMu.Lock()
		restoreGen++
		cancel := restoreCancel
		done := restoreDone
		restoreCancel = nil
		runtimeMu.Unlock()
		if cancel != nil {
			cancel()
		}
		if done != nil {
			<-done
		}
		runtimeMu.Lock()
		if restoreDone == nil && apiSrv != nil {
			apiSrv.SetAutoMountInProgress(false)
		}
		runtimeMu.Unlock()
	}
	startUnlockedRuntime := func() {
		if smokeTest {
			return
		}
		runtimeMu.Lock()
		if stopping || !v.IsUnlocked() || appCtx.Err() != nil {
			runtimeMu.Unlock()
			return
		}
		xferStartOnce.Do(func() {
			_ = xferEng.Start(appCtx)
		})
		if probeSched != nil {
			probeSched.Start(appCtx)
		}
		if restoreDone != nil {
			runtimeMu.Unlock()
			return
		}
		restoreGen++
		gen := restoreGen
		runCtx, runCancel := context.WithCancel(appCtx)
		done := make(chan struct{})
		restoreCancel = runCancel
		restoreDone = done
		apiSrv.SetAutoMountInProgress(true)
		bgWg.Add(1)
		runtimeMu.Unlock()
		go func() {
			defer func() {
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
				bgWg.Done()
			}()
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
			autoCtx, cancel := context.WithTimeout(runCtx, 60*time.Second)
			defer cancel()
			apiSrv.RestoreLANGateway(autoCtx)
			if !shouldContinue() {
				return
			}
			mounts, listErr := st.ListMounts(autoCtx)
			if listErr != nil {
				logger.Warn("startup list mounts failed", "error", listErr)
			} else if shouldContinue() {
				runParallelAutoMount(autoCtx, mounts, 4, 25*time.Second, apiSrv.ActivateMount, logger)
			}
			if !shouldContinue() {
				return
			}
			apiSrv.RestoreTempShareMounts(autoCtx)
			if !shouldContinue() {
				return
			}
			apiSrv.RestorePairedPeerMounts(autoCtx)
		}()
	}

	defaultData := defaultDesktopDataDir()
	apiSrv, err = api.NewServer(api.Config{
		ListenAddr:          "127.0.0.1:0",
		Store:               st,
		Vault:               v,
		DriverMgr:           drvMgr,
		VFS:                 vfsInst,
		Xfer:                xferEng,
		Gateway:             gwSrv,
		StreamSigner:        gwSrv,
		Platform:            plat,
		StaticFS:            distFS,
		StagingDir:          stageDir,
		SelfUpdateSupported: desktopSelfUpdateSupported(),
		CheckExeWritableFn:  checkCurrentExeDirWritable,
		ApplySelfUpdateFn: func(req api.SelfUpdateApplyRequest) error {
			return applyDesktopSelfUpdate(dataDir, defaultData, req)
		},
		ExtraDiagInfoFn: func() map[string]any {
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			defer cancel()
			minToTray := true
			if raw, pErr := st.GetPref(ctx, "desktop_minimize_to_tray"); pErr == nil && strings.TrimSpace(raw) == "false" {
				minToTray = false
			}
			alwaysOnTop := false
			if raw, pErr := st.GetPref(ctx, "desktop_always_on_top"); pErr == nil && strings.TrimSpace(raw) == "true" {
				alwaysOnTop = true
			}
			return map[string]any{
				"autostart":             isAutoStartEnabled(),
				"explorer_context_menu": isExplorerContextMenuEnabled(),
				"minimize_to_tray":      minToTray,
				"always_on_top":         alwaysOnTop,
				"webview2_isolated":     true,
			}
		},
		OnVaultUnlocked: func(_ context.Context) {
			startUnlockedRuntime()
		},
		OnVaultLocked: func(_ context.Context) {
			cancelAndWaitAutoMount()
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
		Store:             st,
		Vault:             v,
		Manager:           drvMgr,
		Logger:            logger,
		AuthFailThreshold: 1,
		ProbeFunc:         apiSrv.ProbeAccount,
		OnAccountEvent:    apiSrv.HandleProbeEvent,
	})
	apiSrv.SetProbeScheduler(probeSched)

	if err := apiSrv.Start(); err != nil {
		appCancel()
		return err
	}

	defer func() {
		runtimeMu.Lock()
		stopping = true
		runtimeMu.Unlock()
		appCancel()
		cancelAndWaitAutoMount()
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

	configureDesktopHost(desktopHostDeps{
		Store:   st,
		DataDir: dataDir,
		ListActiveMounts: func() []trayMountItem {
			if plat == nil {
				return nil
			}
			active := plat.ListActiveMounts()
			if len(active) == 0 {
				return nil
			}
			mountMap := make(map[string]store.Mount)
			accMap := make(map[string]store.Account)
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			if ms, err := st.ListMounts(ctx); err == nil {
				for _, m := range ms {
					mountMap[m.ID] = m
				}
			}
			if accs, err := st.ListAccounts(ctx); err == nil {
				for _, a := range accs {
					accMap[a.ID] = a
				}
			}
			cancel()

			items := make([]trayMountItem, 0, len(active))
			for _, am := range active {
				if strings.TrimSpace(am.Letter) == "" {
					continue
				}
				label := ""
				if m, ok := mountMap[am.MountID]; ok {
					if a, aok := accMap[m.AccountID]; aok && strings.TrimSpace(a.Label) != "" {
						label = a.Label
					} else if strings.TrimSpace(m.VFSPath) != "" {
						label = m.VFSPath
					}
				}
				if label == "" {
					label = am.VFSPath
				}
				items = append(items, trayMountItem{
					Letter:  am.Letter,
					Label:   label,
					Backend: am.Backend,
				})
			}
			sort.Slice(items, func(i, j int) bool {
				return items[i].Letter < items[j].Letter
			})
			return items
		},
		GetTransferStats: func() trayTransferStats {
			if xferEng == nil || st == nil {
				return trayTransferStats{}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			tasks, err := st.ListXferTasks(ctx, 200)
			cancel()
			if err != nil {
				return trayTransferStats{}
			}
			_, sum := xferEng.SnapshotTelemetry(tasks)
			return trayTransferStats{
				ActiveCount: sum.ActiveDownloads + sum.ActiveUploads,
				DownloadBPS: sum.TotalDownloadBPS,
				UploadBPS:   sum.TotalUploadBPS,
			}
		},
		GetHealthStats: func() trayHealthStats {
			if apiSrv == nil || !v.IsUnlocked() {
				return trayHealthStats{VaultLocked: !v.IsUnlocked()}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			sum, err := apiSrv.ProbesSummary(ctx)
			cancel()
			if err != nil {
				return trayHealthStats{}
			}
			return trayHealthStats{
				TotalAccounts:     sum.TotalAccounts,
				AlertCount:        sum.AlertCount,
				NeedReloginCount:  sum.NeedReloginCount,
				ExpiringSoonCount: sum.ExpiringSoonCount,
			}
		},
		HealAll: func() (int, error) {
			if apiSrv == nil || !v.IsUnlocked() {
				return 0, nil
			}
			ctx, cancel := context.WithTimeout(appCtx, 60*time.Second)
			defer cancel()
			sum, err := apiSrv.HealAllDrives(ctx)
			if err != nil {
				return 0, err
			}
			return sum.AlertCount, nil
		},
		MountAll: func() (int, int) {
			if apiSrv == nil || !v.IsUnlocked() {
				return 0, 0
			}
			ctx, cancel := context.WithTimeout(appCtx, 60*time.Second)
			defer cancel()
			res, err := apiSrv.BatchMountDrives(ctx, "mount_all", true)
			if err != nil {
				return res.Succeeded, res.Failed + 1
			}
			return res.Succeeded, res.Failed
		},
		UnmountAll: func() int {
			if apiSrv == nil {
				return 0
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			res, _ := apiSrv.BatchMountDrives(ctx, "unmount_all", false)
			return res.Succeeded
		},
	})

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	sigDone := make(chan struct{})
	defer func() {
		signal.Stop(sigCh)
		close(sigDone)
	}()
	go func() {
		select {
		case <-sigCh:
			requestDesktopQuit()
		case <-sigDone:
		}
	}()

	// 保留非空 Win32 窗口标题供任务栏、Alt+Tab 与任务管理器识别；原生顶栏文字仍由 WTNCA_NOCAPTION 隐藏。
	return runDesktopWebView(desktopWindowTitle(), apiSrv.LaunchURL(), startMinimized)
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
