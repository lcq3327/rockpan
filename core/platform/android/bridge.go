package android

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"os"
	stdpath "path"
	"path/filepath"
	"runtime"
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
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/logx"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
	uiassets "github.com/lcq3327/rockpan/ui"
)

// Android DocumentsContract 标准常量（与 Android SDK API 19+ 保持二进制位精确一致）。
const (
	SAFMimeTypeDir = "vnd.android.document/directory"

	DocFlagSupportsWrite  = 0x0002
	DocFlagSupportsDelete = 0x0004
	DocFlagDirSupportsNew = 0x0008
	DocFlagSupportsRename = 0x0040
	DocFlagSupportsMove   = 0x0100
	DocFlagSupportsRemove = 0x0400

	RootFlagSupportsCreate  = 0x0001
	RootFlagLocalOnly       = 0x0002
	RootFlagSupportsIsChild = 0x0010

	metaOpTimeout = 30 * time.Second
	listOpTimeout = 60 * time.Second
	streamIdleMax = 30 * time.Second
)

// BridgeResponse 为跨 JNI 边界的统一紧凑 JSON 响应信封。
type BridgeResponse struct {
	OK       bool   `json:"ok"`
	ErrClass string `json:"ec,omitempty"`
	Error    string `json:"err,omitempty"`
	Data     any    `json:"d,omitempty"`
}

// StartConfig 定义 Kotlin 宿主启动 Go 核心动态库时的配置参数。
type StartConfig struct {
	DataDir              string       `json:"data_dir"`
	CacheDir             string       `json:"cache_dir,omitempty"`
	ExternalDownloadsDir string       `json:"external_downloads_dir,omitempty"`
	KeystoreSeedB64      string       `json:"keystore_seed_b64,omitempty"`
	MasterPassphrase     string       `json:"master_passphrase,omitempty"`
	GatewayAddr          string       `json:"gw_addr,omitempty"`
	APIAddr              string       `json:"api_addr,omitempty"`
	Authority            string       `json:"authority,omitempty"`
	Hints                RuntimeHints `json:"hints,omitempty"`
	AutoRestoreMounts    *bool        `json:"auto_restore_mounts,omitempty"`
	vaultLockWaitTimeout time.Duration
	stopWaitTimeout      time.Duration
	activateMountHook    func(ctx context.Context, m store.Mount, next func(context.Context, store.Mount) error) error
}

// BridgeRequest 定义单次紧凑 JSON 调度请求。
type BridgeRequest struct {
	Op          string       `json:"op"`
	DocID       string       `json:"id,omitempty"`
	ParentID    string       `json:"pid,omitempty"`
	TargetDirID string       `json:"tid,omitempty"`
	Name        string       `json:"n,omitempty"`
	MIME        string       `json:"m,omitempty"`
	StageFile   string       `json:"sf,omitempty"`
	DeleteStage bool         `json:"ds,omitempty"`
	QRText      string       `json:"qr,omitempty"`
	HandleID    string       `json:"hid,omitempty"`
	NetworkType string       `json:"net,omitempty"`
	IsMetered   *bool        `json:"metered,omitempty"`
	Charging    *bool        `json:"charging,omitempty"`
	BatteryPct  *int         `json:"battery_pct,omitempty"`
	SourceDirs  []string     `json:"source_dirs,omitempty"`
	Hints       RuntimeHints `json:"hints,omitempty"`
	AllGuides   bool         `json:"all,omitempty"`
}

// SAFRoot 映射 Android DocumentsProvider.queryRoots 单行记录。
type SAFRoot struct {
	RootID   string `json:"rid"`
	DocID    string `json:"id"`
	Title    string `json:"t"`
	Summary  string `json:"s"`
	Profile  string `json:"pf"`
	ReadOnly bool   `json:"ro,omitempty"`
	Flags    int    `json:"fl"`
}

// SAFDoc 映射 Android DocumentsProvider.queryDocument / queryChildDocuments 紧凑字段。
type SAFDoc struct {
	DocID   string `json:"id"`
	Name    string `json:"n"`
	MIME    string `json:"m"`
	Size    int64  `json:"sz"`
	MTimeMs int64  `json:"mt"`
	IsDir   bool   `json:"dir,omitempty"`
	Flags   int    `json:"fl"`
}

// Runtime 持有 Android 进程内单例或可测多实例的核心组件图。
type Runtime struct {
	mu         sync.RWMutex
	started    bool
	startedAt  time.Time
	stageDir   string
	st         *store.Store
	vlt        *vault.Vault
	drvMgr     *driver.Manager
	vfsInst    *vfs.VFS
	xferEng    *xfer.Engine
	gwSrv      *gw.Server
	apiSrv     *api.Server
	platMgr    *Manager
	proxyFD    *ProxyFDManager
	powerMu    sync.RWMutex
	powerKnown bool
	charging   bool
	batteryPct int
	bgMu              sync.Mutex
	bgStopping        bool
	bgCancel          context.CancelFunc
	bgCancelAutoMount func(context.Context) error
	stopWaitTimeout   time.Duration
	bgWG              sync.WaitGroup
}

// NewRuntime 创建尚未启动的 Android 核心桥实例。
func NewRuntime() *Runtime {
	return &Runtime{}
}

// ensureProcessTempDir 在 Android 或当前 os.TempDir() 不可写时将 TMPDIR/SQLITE_TMPDIR 指向应用私有可写目录。
func ensureProcessTempDir(baseDir string, force bool) string {
	sqliteTmpDir := filepath.Join(baseDir, "sqlite-tmp")
	if err := os.MkdirAll(sqliteTmpDir, 0o700); err != nil {
		return ""
	}
	if force || !isWritableDir(os.TempDir()) {
		_ = os.Setenv("TMPDIR", sqliteTmpDir)
		_ = os.Setenv("SQLITE_TMPDIR", sqliteTmpDir)
		return sqliteTmpDir
	}
	return os.TempDir()
}

func isWritableDir(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	f, err := os.CreateTemp(dir, ".rockpan-tmp-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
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

// StartJSON 解析紧凑配置 JSON 并拉起 Vault、SQLite、VFS、回环网关与受保护 WebView API。
func (rt *Runtime) StartJSON(rawCfg string) string {
	rawBytes := []byte(rawCfg)
	defer vault.WipeBytes(rawBytes)

	var cfg StartConfig
	if err := json.Unmarshal(rawBytes, &cfg); err != nil {
		return marshalErr(errs.WrapWithDetail(errs.ErrNotSupported, "android", "start", "bad_config_json", "启动配置 JSON 解析失败", err))
	}
	res, err := rt.Start(cfg)
	if err != nil {
		return marshalErr(err)
	}
	return marshalOK(res)
}

// Start 启动 Android 核心运行栈（幂等：若已启动则直接返回当前运行端点快照）。
func (rt *Runtime) Start(cfg StartConfig) (map[string]any, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()

	if rt.started {
		return rt.endpointsSnapshotLocked(), nil
	}

	dataDir := strings.TrimSpace(cfg.DataDir)
	if dataDir == "" {
		return nil, errs.WrapWithDetail(errs.ErrNotSupported, "android", "start", "empty_data_dir", "data_dir 不能为空", nil)
	}
	stageDir := strings.TrimSpace(cfg.CacheDir)
	if stageDir == "" {
		stageDir = filepath.Join(dataDir, "staging")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		return nil, err
	}
	// 在打开 SQLite 前确保临时目录可写，避免 Android 沙盒下 modernc.org/sqlite 触发 SQLITE_IOERR_GETTEMPPATH (6410)。
	ensureProcessTempDir(stageDir, runtime.GOOS == "android")
	extDL := strings.TrimSpace(cfg.ExternalDownloadsDir)
	if extDL == "" {
		extDL = strings.TrimSpace(cfg.Hints.ExternalDownloadsDir)
	}
	if extDL != "" {
		extDL = filepath.Clean(extDL)
		_ = os.MkdirAll(extDL, 0o755)
		_ = os.Setenv("ROCKPAN_ANDROID_DOWNLOADS_DIR", extDL)
	}

	// 1. 注入由 Kotlin AndroidKeyStore 解封的 32B 硬件根密钥并擦除中转切片。
	if strings.TrimSpace(cfg.KeystoreSeedB64) != "" {
		seed, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(cfg.KeystoreSeedB64))
		if decErr != nil {
			return nil, errs.WrapWithDetail(errs.ErrPermission, "android", "start", "bad_keystore_b64", "keystore_seed_b64 Base64 解码失败", decErr)
		}
		setErr := vault.SetAndroidHardwareKEK(seed)
		vault.WipeBytes(seed)
		if setErr != nil {
			return nil, errs.Wrap(errs.ErrPermission, "android", "start", setErr)
		}
	}
	if !vault.IsAndroidKeystoreReady() {
		return nil, errs.WrapWithDetail(errs.ErrPermission, "android", "start", "keystore_not_ready", "尚未注入 Android Keystore 硬件根密钥，拒绝启动", vault.ErrAndroidKeystoreNotReady)
	}

	registerAllAdapters()
	logger := logx.NewLogger(io.Discard, slog.LevelInfo)

	bootCtx, bootCancel := context.WithTimeout(context.Background(), metaOpTimeout)
	defer bootCancel()

	st, err := store.Open(bootCtx, filepath.Join(dataDir, "rockpan.db"))
	if err != nil {
		return nil, err
	}

	v := vault.New(vault.NewAndroidKeystoreSealer())
	vm, err := st.GetVaultMeta(bootCtx)
	if errors.Is(err, errs.ErrNotFound) {
		env, initErr := v.InitNew(cfg.MasterPassphrase)
		if initErr != nil {
			_ = st.Close()
			return nil, initErr
		}
		if saveErr := st.SaveVaultMeta(bootCtx, store.VaultMeta{
			HasMasterPwd: env.HasMasterPwd,
			WrappedDEK:   env.WrappedDEK,
			Nonce:        env.Nonce,
			Salt:         env.Salt,
		}); saveErr != nil {
			_ = st.Close()
			return nil, saveErr
		}
	} else if err != nil {
		_ = st.Close()
		return nil, err
	} else if vm.HasMasterPwd && cfg.MasterPassphrase == "" {
		// D-017：启用主密码且未传入明文口令时以锁定态拉起核心，等待客户端通过 /api/vault/unlock 解锁。
		logger.Info("vault locked at startup; waiting for master password unlock")
	} else {
		if unlockErr := v.Unlock(vault.Envelope{
			HasMasterPwd: vm.HasMasterPwd,
			WrappedDEK:   vm.WrappedDEK,
			Nonce:        vm.Nonce,
			Salt:         vm.Salt,
		}, cfg.MasterPassphrase); unlockErr != nil {
			_ = st.Close()
			return nil, errs.WrapWithDetail(errs.ErrPermission, "android", "unlock_vault", "vault_unlock_failed", "凭据保险箱解锁失败（主密码错误或 Keystore 密钥不匹配）", unlockErr)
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
		_ = st.Close()
		return nil, err
	}

	vfsInst := vfs.New(vfs.Config{StagingDir: stageDir})
	xferEng := xfer.NewEngine(xfer.Config{
		Store: st,
		VFS:   vfsInst,
	})

	gwAddr := strings.TrimSpace(cfg.GatewayAddr)
	if gwAddr == "" {
		gwAddr = "127.0.0.1:0"
	}
	gwSrv, err := gw.NewServer(gw.Config{
		ListenAddr: gwAddr,
		VFS:        vfsInst,
	})
	if err != nil {
		xferEng.Close()
		_ = st.Close()
		return nil, err
	}
	if err := gwSrv.Start(); err != nil {
		xferEng.Close()
		_ = st.Close()
		return nil, err
	}

	hints := cfg.Hints
	if strings.TrimSpace(cfg.Authority) != "" {
		hints.Authority = strings.TrimSpace(cfg.Authority)
	}
	platMgr := NewManager(hints)

	bgCtx, bgCancel := context.WithCancel(context.Background())
	autoRestore := true
	if cfg.AutoRestoreMounts != nil {
		autoRestore = *cfg.AutoRestoreMounts
	}
	var (
		xferStartOnce sync.Once
		restoreGen    uint64
		restoreCancel context.CancelFunc
		restoreDone   chan struct{}
		apiSrv        *api.Server
	)
	cancelAndWaitAutoMount := func(waitCtx context.Context) error {
		rt.bgMu.Lock()
		// 推进解锁代际并取消在途自动挂载，在有界超时内等待恢复协程彻底退出后再由 handleVaultLock 卸载 VFS 与锁箱。
		restoreGen++
		cancel := restoreCancel
		done := restoreDone
		restoreCancel = nil
		rt.bgMu.Unlock()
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
		rt.bgMu.Lock()
		if restoreDone == nil && apiSrv != nil {
			apiSrv.SetAutoMountInProgress(false)
		}
		rt.bgMu.Unlock()
		return nil
	}
	startUnlockedRuntime := func() {
		rt.bgMu.Lock()
		if rt.bgStopping || bgCtx.Err() != nil || !v.IsUnlocked() {
			rt.bgMu.Unlock()
			return
		}
		xferStartOnce.Do(func() {
			_ = xferEng.Start(bgCtx)
		})
		if !autoRestore || restoreDone != nil {
			rt.bgMu.Unlock()
			return
		}
		restoreGen++
		gen := restoreGen
		runCtx, runCancel := context.WithCancel(bgCtx)
		done := make(chan struct{})
		restoreCancel = runCancel
		restoreDone = done
		apiSrv.SetAutoMountInProgress(true)
		rt.bgWG.Add(1)
		rt.bgMu.Unlock()
		go func() {
			defer func() {
				runCancel()
				rt.bgMu.Lock()
				if restoreGen == gen || restoreDone == done {
					apiSrv.SetAutoMountInProgress(false)
					restoreCancel = nil
					restoreDone = nil
				}
				rt.bgMu.Unlock()
				close(done)
				rt.bgWG.Done()
			}()
			shouldContinue := func() bool {
				if runCtx.Err() != nil || !v.IsUnlocked() {
					return false
				}
				rt.bgMu.Lock()
				ok := !rt.bgStopping && restoreGen == gen
				rt.bgMu.Unlock()
				return ok
			}
			if !shouldContinue() {
				return
			}
			autoCtx, cancel := context.WithTimeout(runCtx, listOpTimeout)
			defer cancel()
			if mounts, lErr := st.ListMounts(autoCtx); lErr == nil {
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
			if !shouldContinue() {
				return
			}
			apiSrv.RestorePairedPeerMounts(autoCtx)
		}()
	}

	distFS, _ := uiassets.DistFS()
	apiAddr := strings.TrimSpace(cfg.APIAddr)
	if apiAddr == "" {
		apiAddr = "127.0.0.1:0"
	}
	apiSrv, err = api.NewServer(api.Config{
		ListenAddr: apiAddr,
		Store:      st,
		Vault:      v,
		DriverMgr:  drvMgr,
		VFS:        vfsInst,
		Xfer:       xferEng,
		Gateway:    gwSrv,
		Platform:   platMgr,
		StaticFS:   distFS,
		OnVaultUnlocked: func(_ context.Context) {
			startUnlockedRuntime()
		},
		OnVaultLocked: func(waitCtx context.Context) error {
			return cancelAndWaitAutoMount(waitCtx)
		},
		VaultLockWaitTimeout: cfg.vaultLockWaitTimeout,
	})
	if err != nil {
		bgCancel()
		_ = gwSrv.Close(bootCtx)
		xferEng.Close()
		_ = st.Close()
		return nil, err
	}
	if err := apiSrv.Start(); err != nil {
		bgCancel()
		_ = gwSrv.Close(bootCtx)
		xferEng.Close()
		_ = st.Close()
		return nil, err
	}

	rt.started = true
	rt.startedAt = time.Now()
	rt.stageDir = stageDir
	rt.st = st
	rt.vlt = v
	rt.drvMgr = drvMgr
	rt.vfsInst = vfsInst
	rt.xferEng = xferEng
	rt.gwSrv = gwSrv
	rt.apiSrv = apiSrv
	rt.platMgr = platMgr
	rt.proxyFD = NewProxyFDManager(vfsInst, ProxyFDConfig{})

	rt.bgMu.Lock()
	rt.bgStopping = false
	rt.bgCancel = bgCancel
	rt.bgCancelAutoMount = cancelAndWaitAutoMount
	rt.stopWaitTimeout = cfg.stopWaitTimeout
	rt.bgMu.Unlock()

	if v.IsUnlocked() {
		startUnlockedRuntime()
	}

	return rt.endpointsSnapshotLocked(), nil
}

// StopJSON 优雅关闭全部后台任务、网关、数据库并擦除内存 DEK，返回紧凑 JSON。
func (rt *Runtime) StopJSON() string {
	if err := rt.Stop(); err != nil {
		return marshalErr(err)
	}
	return marshalOK(map[string]any{"stopped": true})
}

// Stop 释放核心运行期资源。
func (rt *Runtime) Stop() error {
	rt.mu.Lock()
	defer rt.mu.Unlock()

	if !rt.started {
		return nil
	}
	rt.bgMu.Lock()
	rt.bgStopping = true
	cancelBg := rt.bgCancel
	cancelAuto := rt.bgCancelAutoMount
	waitTimeout := rt.stopWaitTimeout
	rt.bgMu.Unlock()
	if cancelBg != nil {
		cancelBg()
	}
	if cancelAuto != nil {
		if waitTimeout <= 0 {
			waitTimeout = 5 * time.Second
		}
		stopWaitCtx, stopWaitCancel := context.WithTimeout(context.Background(), waitTimeout)
		waitErr := cancelAuto(stopWaitCtx)
		stopWaitCancel()
		if waitErr != nil {
			// 恢复协程尚未退出时严禁继续销毁运行期资源或清空引用，保留运行态供重试 Stop()。
			return fmt.Errorf("等待后台自动挂载恢复退出超时，已中止销毁核心，请重试 Stop: %w", waitErr)
		}
	}
	rt.bgWG.Wait()
	rt.bgMu.Lock()
	rt.bgCancel = nil
	rt.bgCancelAutoMount = nil
	rt.bgMu.Unlock()

	shutCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	if rt.xferEng != nil {
		rt.xferEng.Close()
	}
	if rt.proxyFD != nil {
		_ = rt.proxyFD.Close()
	}
	if rt.platMgr != nil {
		_ = rt.platMgr.UnmountAll(shutCtx)
	}
	if rt.apiSrv != nil {
		_ = rt.apiSrv.Close(shutCtx)
	}
	if rt.gwSrv != nil {
		_ = rt.gwSrv.Close(shutCtx)
	}
	if rt.vlt != nil {
		rt.vlt.Lock()
	}
	if rt.st != nil {
		_ = rt.st.Close()
	}

	rt.started = false
	rt.st = nil
	rt.vlt = nil
	rt.drvMgr = nil
	rt.vfsInst = nil
	rt.xferEng = nil
	rt.gwSrv = nil
	rt.apiSrv = nil
	rt.platMgr = nil
	rt.proxyFD = nil

	rt.powerMu.Lock()
	rt.powerKnown = false
	rt.charging = false
	rt.batteryPct = 0
	rt.powerMu.Unlock()
	return nil
}

// VFS 返回内部虚拟文件系统引用（供同进程集成单测挂载模拟网盘验证 DocumentsProvider 全链路）。
func (rt *Runtime) VFS() *vfs.VFS {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.vfsInst
}

// Store 返回内部 SQLite 仓储引用（供同进程集成单测使用）。
func (rt *Runtime) Store() *store.Store {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.st
}

// PlatformManager 返回内部 Android 平台管理器引用。
func (rt *Runtime) PlatformManager() *Manager {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.platMgr
}

// CallJSON 执行单次紧凑 JSON 桥接指令（DocumentsProvider 文件树读写、健康自愈探针、ROM 保活向导、扫码配对）。
func (rt *Runtime) CallJSON(rawReq string) string {
	var req BridgeRequest
	if err := json.Unmarshal([]byte(rawReq), &req); err != nil {
		return marshalErr(errs.WrapWithDetail(errs.ErrNotSupported, "android", "call", "bad_req_json", "请求 JSON 解析失败", err))
	}

	op := strings.ToLower(strings.TrimSpace(req.Op))
	// 允许在核心尚未启动前调用纯静态辅助指令（机型保活指引与配对码安全校验）。
	switch op {
	case "rom_guide":
		return marshalOK(rt.handleROMGuide(req))
	case "parse_pair_qr":
		paired, err := ParsePairingInput(req.QRText, time.Now())
		if err != nil {
			return marshalErr(err)
		}
		return marshalOK(paired)
	}

	rt.mu.RLock()
	started := rt.started
	vfsInst := rt.vfsInst
	st := rt.st
	gwSrv := rt.gwSrv
	platMgr := rt.platMgr
	proxyFD := rt.proxyFD
	xferEng := rt.xferEng
	vlt := rt.vlt
	startedAt := rt.startedAt
	snap := rt.endpointsSnapshotLocked()
	rt.mu.RUnlock()

	if !started || vfsInst == nil {
		return marshalErr(errs.WrapWithDetail(errs.ErrNotSupported, "android", op, "core_not_started", "RockPan 核心尚未启动", nil))
	}

	switch op {
	case "ping", "health":
		snap["alive"] = true
		snap["uptime_s"] = int64(time.Since(startedAt).Seconds())
		snap["vault_unlocked"] = vlt != nil && vlt.IsUnlocked()
		snap["active_mounts"] = len(vfsInst.ListMounts())
		snap["local_dav_enabled"] = gwSrv != nil && gwSrv.LocalDAVStatus().Enabled
		snap["lan_dav_enabled"] = gwSrv != nil && gwSrv.LANStatus().Enabled
		return marshalOK(snap)

	case "update_hints":
		platMgr.UpdateHints(req.Hints)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		rep, _ := platMgr.PreflightCheck(ctx)
		guide := LookupROMGuide(req.Hints.Manufacturer, req.Hints.Brand)
		return marshalOK(map[string]any{
			"preflight": rep,
			"rom_guide": guide,
		})

	case "roots":
		return marshalOK(map[string]any{
			"roots": buildSAFRoots(st, vfsInst),
		})

	case "is_child":
		return marshalOK(map[string]any{
			"is_child": checkIsChildDoc(req.ParentID, req.DocID),
		})

	case "stat":
		ctx, cancel := context.WithTimeout(context.Background(), metaOpTimeout)
		defer cancel()
		doc, err := statSAFDoc(ctx, st, vfsInst, req.DocID)
		if err != nil {
			return marshalErr(err)
		}
		return marshalOK(doc)

	case "list":
		ctx, cancel := context.WithTimeout(context.Background(), listOpTimeout)
		defer cancel()
		docs, err := listSAFChildren(ctx, vfsInst, req.DocID)
		if err != nil {
			return marshalErr(err)
		}
		return marshalOK(map[string]any{"items": docs})

	case "create":
		ctx, cancel := context.WithTimeout(context.Background(), metaOpTimeout)
		defer cancel()
		doc, err := createSAFDoc(ctx, st, vfsInst, req.ParentID, req.MIME, req.Name)
		if err != nil {
			return marshalErr(err)
		}
		return marshalOK(doc)

	case "rename":
		ctx, cancel := context.WithTimeout(context.Background(), metaOpTimeout)
		defer cancel()
		doc, err := renameSAFDoc(ctx, st, vfsInst, req.DocID, req.Name)
		if err != nil {
			return marshalErr(err)
		}
		return marshalOK(doc)

	case "move":
		ctx, cancel := context.WithTimeout(context.Background(), metaOpTimeout)
		defer cancel()
		doc, err := moveSAFDoc(ctx, st, vfsInst, req.DocID, req.TargetDirID)
		if err != nil {
			return marshalErr(err)
		}
		return marshalOK(doc)

	case "remove":
		ctx, cancel := context.WithTimeout(context.Background(), metaOpTimeout)
		defer cancel()
		if err := vfsInst.Remove(ctx, req.DocID); err != nil {
			return marshalErr(err)
		}
		return marshalOK(map[string]any{"removed": normalizeDocPath(req.DocID)})

	case "open_read":
		ctx, cancel := context.WithTimeout(context.Background(), metaOpTimeout)
		defer cancel()
		cleanID := normalizeDocPath(req.DocID)
		ent, err := vfsInst.Stat(ctx, cleanID)
		if err != nil {
			return marshalErr(err)
		}
		if ent.IsDir {
			return marshalErr(errs.Wrap(errs.ErrIsDir, "android", "open_read", nil))
		}
		streamURL := gwSrv.SignStreamURL(cleanID, 6*time.Hour)
		return marshalOK(map[string]any{
			"id":         cleanID,
			"n":          ent.Name,
			"m":          detectFileMIME(ent.Name),
			"sz":         ent.Size,
			"mt":         ent.ModTime.UnixMilli(),
			"stream_url": streamURL,
		})

	case "commit_write":
		doc, err := commitStagedWrite(st, vfsInst, req.DocID, req.StageFile, req.DeleteStage)
		if err != nil {
			return marshalErr(err)
		}
		return marshalOK(doc)

	case "proxy_open":
		return handleProxyOpenBridge(proxyFD, req)

	case "proxy_release":
		return handleProxyReleaseBridge(proxyFD, req)

	case "proxy_stats":
		return handleProxyStatsBridge(proxyFD)

	case "set_network":
		return handleSetNetworkBridge(xferEng, req)

	case "set_power":
		return handleSetPowerBridge(rt, req)

	case "photo_backup_tick":
		return handlePhotoBackupTickBridge(rt, req)

	case "photo_backup_config":
		return handlePhotoBackupConfigBridge(st)

	case "unmount_all":
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if gwSrv != nil {
			_ = gwSrv.DisableLocalDAV(shutCtx)
			_ = gwSrv.DisableLAN(shutCtx)
		}
		if platMgr != nil {
			_ = platMgr.UnmountAll(shutCtx)
		}
		if vfsInst != nil {
			for _, b := range vfsInst.ListMounts() {
				vfsInst.Unmount(b.Mount.VFSPath)
			}
		}
		return marshalOK(map[string]any{"unmounted": true})

	default:
		return marshalErr(errs.WrapWithDetail(errs.ErrNotSupported, "android", "call", "unknown_op", fmt.Sprintf("未知桥接指令: %q", req.Op), nil))
	}
}

func (rt *Runtime) endpointsSnapshotLocked() map[string]any {
	out := make(map[string]any, 5)
	if rt.apiSrv != nil {
		out["api_base_url"] = rt.apiSrv.BaseURL()
		out["launch_url"] = rt.apiSrv.LaunchURL()
		// 仅在进程内存中回传给 Kotlin 原生 HTTP 客户端使用，严禁落盘或入日志（见 D-024）。
		out["api_token"] = rt.apiSrv.AuthKey()
	}
	if rt.gwSrv != nil {
		out["gw_base_url"] = rt.gwSrv.BaseURL()
	}
	if rt.platMgr != nil {
		out["authority"] = rt.platMgr.Hints().Authority
	}
	return out
}

func (rt *Runtime) handleROMGuide(req BridgeRequest) any {
	mfr := strings.TrimSpace(req.Hints.Manufacturer)
	brand := strings.TrimSpace(req.Hints.Brand)
	if mfr == "" && brand == "" {
		rt.mu.RLock()
		if rt.platMgr != nil {
			h := rt.platMgr.Hints()
			mfr = h.Manufacturer
			brand = h.Brand
		}
		rt.mu.RUnlock()
	}
	guide := LookupROMGuide(mfr, brand)
	if req.AllGuides {
		return map[string]any{
			"matched": guide,
			"guides":  AllROMGuides(),
		}
	}
	return guide
}

func loadPairedPeerLabels(ctx context.Context, st *store.Store) map[string]string {
	out := make(map[string]string)
	if st == nil {
		return out
	}
	raw, err := st.GetPref(ctx, "mobile_paired_peers_v1")
	if err != nil || strings.TrimSpace(raw) == "" {
		return out
	}
	var peers []struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	}
	if json.Unmarshal([]byte(raw), &peers) == nil {
		for _, p := range peers {
			if p.ID != "" && strings.TrimSpace(p.Label) != "" {
				out[p.ID] = strings.TrimSpace(p.Label)
			}
		}
	}
	return out
}

func buildSAFRoots(st *store.Store, vfsInst *vfs.VFS) []SAFRoot {
	accMap := make(map[string]store.Account)
	peerLabels := make(map[string]string)
	if st != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if accs, err := st.ListAccounts(ctx); err == nil {
			for _, a := range accs {
				accMap[a.ID] = a
			}
		}
		peerLabels = loadPairedPeerLabels(ctx, st)
		cancel()
	}

	bindings := vfsInst.ListMounts()
	roots := make([]SAFRoot, 0, len(bindings))
	for _, b := range bindings {
		m := b.Mount
		acc := accMap[m.AccountID]
		title := strings.TrimSpace(acc.Label)
		if title == "" {
			title = peerLabels[m.AccountID]
		}
		if title == "" {
			title = b.Driver.DriverName()
		}
		spec := vfs.LookupProfile(m.Profile)
		summary := fmt.Sprintf("%s · %s", b.Driver.DriverName(), spec.Title)
		flags := RootFlagLocalOnly | RootFlagSupportsIsChild
		if !m.ReadOnly {
			flags |= RootFlagSupportsCreate
		}
		rootID := m.ID
		if rootID == "" {
			rootID = strings.TrimPrefix(m.VFSPath, "/")
		}
		roots = append(roots, SAFRoot{
			RootID:   rootID,
			DocID:    m.VFSPath,
			Title:    "RockPan · " + title,
			Summary:  summary,
			Profile:  spec.Name,
			ReadOnly: m.ReadOnly,
			Flags:    flags,
		})
	}
	return roots
}

func statSAFDoc(ctx context.Context, st *store.Store, vfsInst *vfs.VFS, rawDocID string) (SAFDoc, error) {
	cleanID := normalizeDocPath(rawDocID)
	if cleanID == "/" {
		return SAFDoc{
			DocID:   "/",
			Name:    "RockPan",
			MIME:    SAFMimeTypeDir,
			MTimeMs: time.Now().UnixMilli(),
			IsDir:   true,
			Flags:   0,
		}, nil
	}
	binding, _, err := vfsInst.Resolve(cleanID)
	if err != nil {
		return SAFDoc{}, err
	}
	ent, err := vfsInst.Stat(ctx, cleanID)
	if err != nil {
		return SAFDoc{}, err
	}
	isMountRoot := cleanID == binding.Mount.VFSPath
	displayName := ent.Name
	if isMountRoot && st != nil {
		if acc, aErr := st.GetAccount(ctx, binding.Mount.AccountID); aErr == nil && acc.Label != "" {
			displayName = acc.Label
		} else if lbl := loadPairedPeerLabels(ctx, st)[binding.Mount.AccountID]; lbl != "" {
			displayName = lbl
		}
	}
	doc := toSAFDoc(cleanID, ent, binding.Mount.ReadOnly, isMountRoot)
	doc.Name = displayName
	return doc, nil
}

func listSAFChildren(ctx context.Context, vfsInst *vfs.VFS, rawParentID string) ([]SAFDoc, error) {
	cleanParent := normalizeDocPath(rawParentID)
	readOnly := true
	if cleanParent != "/" {
		binding, _, err := vfsInst.Resolve(cleanParent)
		if err != nil {
			return nil, err
		}
		readOnly = binding.Mount.ReadOnly
	}
	entries, err := vfsInst.List(ctx, cleanParent)
	if err != nil {
		return nil, err
	}
	out := make([]SAFDoc, len(entries))
	for i, e := range entries {
		childID := stdpath.Join(cleanParent, e.Name)
		isRootEntry := cleanParent == "/"
		out[i] = toSAFDoc(childID, e, readOnly, isRootEntry)
	}
	return out, nil
}

func createSAFDoc(ctx context.Context, st *store.Store, vfsInst *vfs.VFS, parentDocID, mimeType, displayName string) (SAFDoc, error) {
	cleanParent := normalizeDocPath(parentDocID)
	safeName := vfs.ToWindowsName(strings.TrimSpace(displayName))
	if safeName == "" || strings.Contains(safeName, "/") {
		return SAFDoc{}, errs.WrapWithDetail(errs.ErrNotSupported, "android", "create", "invalid_name", "新建文件或文件夹名称非法", nil)
	}
	targetID := stdpath.Join(cleanParent, safeName)

	if strings.EqualFold(strings.TrimSpace(mimeType), SAFMimeTypeDir) {
		if err := vfsInst.MakeDir(ctx, targetID); err != nil {
			return SAFDoc{}, err
		}
		return statSAFDoc(ctx, st, vfsInst, targetID)
	}

	wh, err := vfsInst.OpenWrite(ctx, targetID)
	if err != nil {
		return SAFDoc{}, err
	}
	if err := wh.Close(); err != nil {
		return SAFDoc{}, err
	}
	return statSAFDoc(ctx, st, vfsInst, targetID)
}

func renameSAFDoc(ctx context.Context, st *store.Store, vfsInst *vfs.VFS, rawDocID, newDisplayName string) (SAFDoc, error) {
	cleanOld := normalizeDocPath(rawDocID)
	safeName := vfs.ToWindowsName(strings.TrimSpace(newDisplayName))
	if safeName == "" || strings.Contains(safeName, "/") {
		return SAFDoc{}, errs.WrapWithDetail(errs.ErrNotSupported, "android", "rename", "invalid_name", "重命名目标名称非法", nil)
	}
	newID := stdpath.Join(stdpath.Dir(cleanOld), safeName)
	if err := vfsInst.MoveOrRename(ctx, cleanOld, newID); err != nil {
		return SAFDoc{}, err
	}
	return statSAFDoc(ctx, st, vfsInst, newID)
}

func moveSAFDoc(ctx context.Context, st *store.Store, vfsInst *vfs.VFS, srcDocID, targetDirDocID string) (SAFDoc, error) {
	cleanSrc := normalizeDocPath(srcDocID)
	cleanDstDir := normalizeDocPath(targetDirDocID)
	newID := stdpath.Join(cleanDstDir, stdpath.Base(cleanSrc))
	if err := vfsInst.MoveOrRename(ctx, cleanSrc, newID); err != nil {
		return SAFDoc{}, err
	}
	return statSAFDoc(ctx, st, vfsInst, newID)
}

// commitStagedWrite 将 Kotlin 端落入私有缓存目录的写入文件流式上传到 VFS（使用 D-013 30s 空闲超时，支持 >4GB 大文件）。
func commitStagedWrite(st *store.Store, vfsInst *vfs.VFS, rawDocID, stageFilePath string, deleteStage bool) (SAFDoc, error) {
	cleanID := normalizeDocPath(rawDocID)
	cleanStage := strings.TrimSpace(stageFilePath)
	if cleanStage == "" {
		return SAFDoc{}, errs.WrapWithDetail(errs.ErrNotSupported, "android", "commit_write", "empty_stage_file", "stage_file 路径不能为空", nil)
	}
	f, err := os.Open(cleanStage)
	if err != nil {
		return SAFDoc{}, errs.WrapWithDetail(errs.ErrNotFound, "android", "commit_write", "open_stage_failed", "无法读取暂存写入文件", err)
	}
	defer func() {
		_ = f.Close()
		if deleteStage {
			_ = os.Remove(cleanStage)
		}
	}()

	streamCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	wh, err := vfsInst.OpenWrite(streamCtx, cleanID)
	if err != nil {
		return SAFDoc{}, err
	}
	idleR := guard.NewIdleTimeoutReadCloser(io.NopCloser(f), cancel, "android_saf", streamIdleMax)
	defer idleR.Close()

	buf := make([]byte, 256*1024)
	if _, cpErr := io.CopyBuffer(wh, idleR, buf); cpErr != nil {
		_ = wh.Close()
		return SAFDoc{}, cpErr
	}
	if err := wh.Close(); err != nil {
		return SAFDoc{}, err
	}

	statCtx, statCancel := context.WithTimeout(context.Background(), metaOpTimeout)
	defer statCancel()
	return statSAFDoc(statCtx, st, vfsInst, cleanID)
}

func toSAFDoc(cleanID string, ent driver.Entry, readOnly, isMountRoot bool) SAFDoc {
	mimeType := detectFileMIME(ent.Name)
	if ent.IsDir {
		mimeType = SAFMimeTypeDir
	}
	flags := 0
	if !readOnly {
		if ent.IsDir {
			flags |= DocFlagDirSupportsNew
			if !isMountRoot {
				flags |= DocFlagSupportsDelete | DocFlagSupportsRename | DocFlagSupportsMove | DocFlagSupportsRemove
			}
		} else {
			flags |= DocFlagSupportsWrite | DocFlagSupportsDelete | DocFlagSupportsRename | DocFlagSupportsMove | DocFlagSupportsRemove
		}
	}
	return SAFDoc{
		DocID:   cleanID,
		Name:    ent.Name,
		MIME:    mimeType,
		Size:    ent.Size,
		MTimeMs: ent.ModTime.UnixMilli(),
		IsDir:   ent.IsDir,
		Flags:   flags,
	}
}

func checkIsChildDoc(parentDocID, childDocID string) bool {
	p := normalizeDocPath(parentDocID)
	c := normalizeDocPath(childDocID)
	if p == "/" {
		return c != "/"
	}
	return c == p || strings.HasPrefix(c, p+"/")
}

func normalizeDocPath(raw string) string {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if s == "" || s == "/" {
		return "/"
	}
	return stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
}

func detectFileMIME(name string) string {
	ext := stdpath.Ext(name)
	if ext != "" {
		if ct := mime.TypeByExtension(ext); ct != "" {
			if semi := strings.IndexByte(ct, ';'); semi > 0 {
				return strings.TrimSpace(ct[:semi])
			}
			return ct
		}
	}
	return "application/octet-stream"
}

func marshalOK(data any) string {
	b, _ := json.Marshal(BridgeResponse{
		OK:   true,
		Data: data,
	})
	return string(b)
}

func marshalErr(err error) string {
	if err == nil {
		return marshalOK(nil)
	}
	b, _ := json.Marshal(BridgeResponse{
		OK:       false,
		ErrClass: errs.Class(err),
		Error:    vault.Redact(err.Error()),
	})
	return string(b)
}

var defaultProcessRuntime = NewRuntime()

// ProcessStartJSON 供 cmd/rockpan-android c-shared 导出层调用进程级单例启动。
func ProcessStartJSON(rawCfg string) string {
	return defaultProcessRuntime.StartJSON(rawCfg)
}

// ProcessCallJSON 供 cmd/rockpan-android c-shared 导出层执行紧凑 JSON 请求。
func ProcessCallJSON(rawReq string) string {
	return defaultProcessRuntime.CallJSON(rawReq)
}

// ProcessStopJSON 供 cmd/rockpan-android c-shared 导出层优雅停止单例运行时。
func ProcessStopJSON() string {
	return defaultProcessRuntime.StopJSON()
}
