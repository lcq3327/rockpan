//go:build windows

// Package windows 实现 Windows 平台只读环境预检（WebClient 四项注册表 + 服务状态 + 提权隔离告警 + WinFsp 检测）
// 及基于 Win32 WNetAddConnection2W / WNetCancelConnection2W 的无命令行凭据暴露盘符挂载与自动卸载。
package windows

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/platform"
	xwindows "golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func init() {
	platform.RegisterDefaultFactory(func() platform.Platform {
		return New()
	})
}

const (
	resourceTypeDisk             = 0x00000001
	errorAlreadyAssigned         = 85
	errorDeviceAlreadyRemembered = 1202
	errorNoNetOrBadPath          = 1203
	errorBadNetName              = 67
	errorWorkstationNotStarted   = 2138
)

var (
	modMpr                  = xwindows.NewLazySystemDLL("mpr.dll")
	procWNetAddConnection2W = modMpr.NewProc("WNetAddConnection2W")
	procWNetCancelConn2W    = modMpr.NewProc("WNetCancelConnection2W")
)

type netResourceW struct {
	Scope       uint32
	Type        uint32
	DisplayType uint32
	Usage       uint32
	LocalName   *uint16
	RemoteName  *uint16
	Comment     *uint16
	Provider    *uint16
}

// Manager 管理当前进程生命周期内挂载的所有 Windows 盘符，支持 WinFsp 原生后端优先与 WebDAV 自动回退及一键干净卸载。
type Manager struct {
	mu         sync.RWMutex
	active     map[string]platform.ActiveMount
	unmountFns map[string]func() error
	rawRemotes map[string]string
	labelOps   *volumeLabelOps
}

// New 创建 Windows 平台挂载管理器。
func New() *Manager {
	return &Manager{
		active:     make(map[string]platform.ActiveMount),
		unmountFns: make(map[string]func() error),
		rawRemotes: make(map[string]string),
	}
}

// AvailableDriveLetters 通过 Win32 GetLogicalDrives 位掩码与 HKCU\Network 已记忆连接双重过滤，
// 瞬时计算 D:～Z: 中真正空闲且不冲突的可用盘符（按 Z:->D: 逆序）。
func (m *Manager) AvailableDriveLetters() ([]string, error) {
	mask, err := xwindows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	var free []string
	for ch := byte('Z'); ch >= 'D'; ch-- {
		bit := uint32(1) << (ch - 'A')
		if mask&bit != 0 {
			continue
		}
		if hasRememberedNetworkDrive(ch) {
			continue
		}
		free = append(free, string(ch)+":")
	}
	return free, nil
}

func hasRememberedNetworkDrive(letterChar byte) bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Network\`+string(letterChar), registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	_ = k.Close()
	return true
}

// PreflightCheck 执行纯只读系统环境体检，绝不静默修改注册表或触发 UAC 弹窗。
func (m *Manager) PreflightCheck(_ context.Context) (platform.PreflightReport, error) {
	elevated := xwindows.GetCurrentProcessToken().IsElevated()
	winfspDLL, winfspPath := detectWinFsp()
	winfspCompiled := winfspCompiledIn()
	snap := collectPreflightEnvSnapshot()
	return buildPreflightReport(elevated, winfspDLL, winfspPath, winfspCompiled, snap), nil
}

type preflightEnvSnapshot struct {
	WebClientExists       bool
	WebClientRunning      bool
	WebClientStartType    uint64
	MRxDAVExists          bool
	MRxDAVStartType       uint64
	BasicAuthLevel        uint64
	BasicAuthOK           bool
	FileSizeLimitInBytes  uint64
	FileSizeLimitOK       bool
	TimeoutSec            uint64
	TimeoutOK             bool
	LinkedConnections     uint64
	LinkedConnectionsOK   bool
	ProxyLoopbackConflict bool
	ProxyServer           string
}

func collectPreflightEnvSnapshot() preflightEnvSnapshot {
	wcExists, wcRunning, wcStartType := queryWebClientStatus()
	mrxdavExists, mrxdavStart := queryMRxDAVStatus()
	basicAuthVal, basicAuthOK := readRegDWORD(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\WebClient\Parameters`, "BasicAuthLevel")
	sizeLimitVal, sizeLimitOK := readRegDWORD(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\WebClient\Parameters`, "FileSizeLimitInBytes")
	timeoutVal, timeoutOK := readRegDWORD(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\WebClient\Parameters`, "SendReceiveTimeoutInSec")
	if !timeoutOK {
		timeoutVal, timeoutOK = readRegDWORD(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\WebClient\Parameters`, "TimeoutSeconds")
	}
	linkedConnVal, linkedConnOK := readRegDWORD(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`, "EnableLinkedConnections")
	proxyConflict, proxyServer := querySystemLoopbackProxyConflict()
	return preflightEnvSnapshot{
		WebClientExists:       wcExists,
		WebClientRunning:      wcRunning,
		WebClientStartType:    wcStartType,
		MRxDAVExists:          mrxdavExists,
		MRxDAVStartType:       mrxdavStart,
		BasicAuthLevel:        basicAuthVal,
		BasicAuthOK:           basicAuthOK,
		FileSizeLimitInBytes:  sizeLimitVal,
		FileSizeLimitOK:       sizeLimitOK,
		TimeoutSec:            timeoutVal,
		TimeoutOK:             timeoutOK,
		LinkedConnections:     linkedConnVal,
		LinkedConnectionsOK:   linkedConnOK,
		ProxyLoopbackConflict: proxyConflict,
		ProxyServer:           proxyServer,
	}
}

func buildPreflightReport(elevated, winfspDLL bool, winfspPath string, winfspCompiled bool, snap preflightEnvSnapshot) platform.PreflightReport {
	winfspReady := winfspDLL && winfspCompiled
	items := make([]platform.PreflightItem, 0, 8)
	ready := true

	// 1. WebClient 服务可用性（区分缺失、已禁用 Disabled=4、按需触发与运行中）。
	svcStatus := platform.StatusOK
	svcCur := "按需触发就绪"
	svcMsg := "Windows WebClient 服务可由盘符挂载自动唤醒"
	svcFix := `Set-Service -Name WebClient -StartupType Manual; Restart-Service -Name WebClient -Force`
	if !snap.WebClientExists {
		svcStatus = platform.StatusErr
		svcCur = "缺失或未安装"
		svcMsg = "系统未检测到 WebClient 服务（Win11 精简镜像或组件缺失），请安装 WinFsp 驱动或执行系统文件修复后重试"
		svcFix = `DISM /Online /Cleanup-Image /RestoreHealth; sfc /scannow`
		ready = false
	} else if snap.WebClientStartType == 4 {
		svcStatus = platform.StatusErr
		svcCur = "已禁用 (Disabled)"
		svcMsg = "WebClient 服务已被禁用，无法映射本地盘符"
		ready = false
	} else if snap.WebClientRunning {
		svcCur = "运行中 (Running)"
		svcMsg = "Windows WebClient 服务已在运行，可执行本地盘符映射"
	}
	items = append(items, platform.PreflightItem{
		Key:           "webclient_service",
		Title:         "WebClient 系统服务",
		Status:        svcStatus,
		Current:       svcCur,
		Recommended:   "Manual 或 Automatic 且未禁用",
		Message:       svcMsg,
		FixPowerShell: svcFix,
	})

	// 1b. MRxDAV 内核重定向驱动可用性（仅检测到且被禁用时报错）。
	if snap.MRxDAVExists && snap.MRxDAVStartType == 4 {
		ready = false
		items = append(items, platform.PreflightItem{
			Key:           "mrxdav_driver",
			Title:         "WebDAV 重定向内核驱动 (MRxDAV)",
			Status:        platform.StatusErr,
			Current:       "已禁用 (Disabled)",
			Recommended:   "Manual 或 Automatic",
			Message:       "WebClient 底层依赖驱动 MRxDAV 已被禁用，将导致挂载失败（错误 67/1203）",
			FixPowerShell: `Set-Service -Name MRxDAV -StartupType Manual; Start-Service -Name MRxDAV; Restart-Service -Name WebClient -Force`,
		})
	}

	// 2. BasicAuthLevel（本机回环已默认采用无 BasicAuth 会话能力令牌，无需再将 < 2 视为阻断错误）。
	baStatus := platform.StatusOK
	baCur := fmt.Sprintf("%d", snap.BasicAuthLevel)
	baMsg := "允许本机回环 BasicAuth 鉴权"
	if !snap.BasicAuthOK || snap.BasicAuthLevel < 2 {
		baStatus = platform.StatusInfo
		if !snap.BasicAuthOK {
			baCur = "未配置(默认 1)"
		}
		baMsg = "RockPan 本机挂盘已使用随机能力令牌免改注册表直连；仅第三方 BasicAuth 工具访问时才需调整为 2 并重启 WebClient"
	}
	items = append(items, platform.PreflightItem{
		Key:           "basic_auth_level",
		Title:         "本机鉴权支持 (BasicAuthLevel)",
		Status:        baStatus,
		Current:       baCur,
		Recommended:   "本机挂载已免改（第三方工具建议 2）",
		Message:       baMsg,
		FixPowerShell: `Set-ItemProperty "HKLM:\SYSTEM\CurrentControlSet\Services\WebClient\Parameters" -Name BasicAuthLevel -Value 2 -Type DWord; Restart-Service -Name WebClient -Force`,
	})

	// 3. FileSizeLimitInBytes（默认 50MB -> 建议 4GB-1）。
	szStatus := platform.StatusOK
	szCur := fmt.Sprintf("%d bytes", snap.FileSizeLimitInBytes)
	szMsg := "已解除默认 50MB 单文件限制（最高 4GiB-1；>4GiB 视频可用内置直连流播放）"
	if !snap.FileSizeLimitOK || snap.FileSizeLimitInBytes < 0xFFFFFFFF {
		szStatus = platform.StatusWarn
		if !snap.FileSizeLimitOK {
			szCur = "未配置(默认 50MB)"
		}
		szMsg = "超过 50MB 的文件复制或播放会被资源管理器阻断，建议调至 4GiB-1 并重启 WebClient"
	}
	items = append(items, platform.PreflightItem{
		Key:           "file_size_limit",
		Title:         "单文件传输上限 (FileSizeLimitInBytes)",
		Status:        szStatus,
		Current:       szCur,
		Recommended:   "4294967295 (0xFFFFFFFF)",
		Message:       szMsg,
		FixPowerShell: `Set-ItemProperty "HKLM:\SYSTEM\CurrentControlSet\Services\WebClient\Parameters" -Name FileSizeLimitInBytes -Value 0xFFFFFFFF -Type DWord; Restart-Service -Name WebClient -Force`,
	})

	// 4. SendReceiveTimeoutInSec >= 1800。
	toStatus := platform.StatusOK
	toCur := fmt.Sprintf("%d 秒", snap.TimeoutSec)
	toMsg := "长耗时大文件上传不会因 60s 默认超时中断"
	if !snap.TimeoutOK || snap.TimeoutSec < 1800 {
		toStatus = platform.StatusWarn
		if !snap.TimeoutOK {
			toCur = "未配置(默认 60 秒)"
		}
		toMsg = "上传大文件耗时长于 60 秒时资源管理器可能误判断开（修改后需重启 WebClient 生效）"
	}
	items = append(items, platform.PreflightItem{
		Key:           "send_receive_timeout",
		Title:         "读写超时阈值 (SendReceiveTimeoutInSec)",
		Status:        toStatus,
		Current:       toCur,
		Recommended:   "1800～3600 秒",
		Message:       toMsg,
		FixPowerShell: `Set-ItemProperty "HKLM:\SYSTEM\CurrentControlSet\Services\WebClient\Parameters" -Name SendReceiveTimeoutInSec -Value 3600 -Type DWord; Restart-Service -Name WebClient -Force`,
	})

	// 4b. 系统代理回环拦截检查（ProxyEnable=1 且未绕过 <local> 或 127.0.0.1）。
	if snap.ProxyLoopbackConflict {
		items = append(items, platform.PreflightItem{
			Key:         "system_proxy_loopback",
			Title:       "系统代理回环例外 (ProxyOverride)",
			Status:      platform.StatusWarn,
			Current:     fmt.Sprintf("已开启代理 (%s) 且未放行本机", snap.ProxyServer),
			Recommended: "例外列表包含 <local>;127.0.0.1;localhost",
			Message:     "系统代理未跳过本机回环地址，可能阻断 WebClient 挂载 127.0.0.1；请在代理软件中启用“绕过局域网/本地地址”或安装 WinFsp",
		})
	}

	// 5. EnableLinkedConnections 与管理员会话隔离检查。
	lcStatus := platform.StatusOK
	lcCur := fmt.Sprintf("%d", snap.LinkedConnections)
	lcMsg := "跨权限会话盘符共享已开启"
	if !snap.LinkedConnectionsOK || snap.LinkedConnections != 1 {
		if elevated {
			lcStatus = platform.StatusWarn
			lcMsg = "当前以管理员权限运行且未开启 EnableLinkedConnections，挂载的盘符在普通资源管理器中可能不可见！请以普通用户权限启动 RockPan"
		} else {
			lcStatus = platform.StatusInfo
			lcMsg = "当前以普通用户身份运行，资源管理器可直接看到盘符（管理员窗口不可见属正常现象）"
		}
		if !snap.LinkedConnectionsOK {
			lcCur = "未配置(0)"
		}
	}
	items = append(items, platform.PreflightItem{
		Key:           "linked_connections",
		Title:         "跨权限盘符可见性 (EnableLinkedConnections)",
		Status:        lcStatus,
		Current:       lcCur,
		Recommended:   "以普通用户运行应用，或设 EnableLinkedConnections=1",
		Message:       lcMsg,
		FixPowerShell: `Set-ItemProperty "HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System" -Name EnableLinkedConnections -Value 1 -Type DWord`,
	})

	// 6. 可选 WinFsp 检测（真实校验本机 DLL 与二进制是否编入 WinFsp 支持，绝不误报假支持）。
	wfStatus := platform.StatusInfo
	wfCur := "未安装（当前自动使用内置 WebDAV 后端）"
	wfMsg := "未安装 WinFsp 时内置 WebDAV 零外部依赖即用；安装 WinFsp 后可突破 4GB 单文件上传限制并脱离 WebClient 依赖"
	wfFix := `winget install --id WinFsp.WinFsp -e`
	activeBackend := "webdav-wnet"
	switch {
	case winfspReady:
		wfStatus = platform.StatusOK
		wfCur = "已就绪 (" + winfspPath + ")"
		wfMsg = "已检测到 WinFsp 且当前版本已启用原生编译支持，可进行 64 位 >4GB 原生盘符读写"
		wfFix = ""
		activeBackend = "winfsp+webdav"
	case winfspDLL && !winfspCompiled:
		wfStatus = platform.StatusWarn
		wfCur = "已安装 DLL，但当前版本未编入 WinFsp 支持"
		wfMsg = "本机存在 " + winfspPath + "，但当前桌面二进制构建未启用 -tags winfsp，已自动回退内置 WebDAV；请升级启用 WinFsp 的正式发布包"
		wfFix = ""
	}
	items = append(items, platform.PreflightItem{
		Key:           "winfsp_optional",
		Title:         "WinFsp 用户态文件系统驱动（>4GB 增强后端）",
		Status:        wfStatus,
		Current:       wfCur,
		Recommended:   "推荐安装（脱离 WebClient 依赖并支持 >4GB 单文件）",
		Message:       wfMsg,
		FixPowerShell: wfFix,
	})

	return platform.PreflightReport{
		OS:              "windows",
		Ready:           ready || winfspReady,
		Backend:         activeBackend,
		WinFspInstalled: winfspReady,
		WinFspCompiled:  winfspCompiled,
		IsElevated:      elevated,
		Items:           items,
	}
}

// Mount 优先按策略尝试可插拔 WinFsp 64 位原生盘符后端（突破 WebClient 4GB 写入死限）；
// 当宿主机未安装 WinFsp 或处于 auto 模式回退时，无缝调用 Win32 WNetAddConnection2W 映射本机鉴权 WebDAV 网关。
func (m *Manager) Mount(ctx context.Context, req platform.MountRequest) (platform.ActiveMount, error) {
	letter, err := platform.NormalizeDriveLetter(req.Letter)
	if err != nil {
		return platform.ActiveMount{}, err
	}

	pref := strings.ToLower(strings.TrimSpace(req.PreferredBackend))
	if pref == "" {
		pref = platform.BackendAuto
	}

	// 1. 尝试 WinFsp 原生后端（显式要求 winfsp，或 auto 且本机已检测到 WinFsp 且当前二进制已启用 WinFsp 支持）。
	if pref == platform.BackendWinFsp || (pref == platform.BackendAuto && req.VFS != nil) {
		winfspOK, _ := detectWinFsp()
		if pref == platform.BackendWinFsp || (winfspOK && winfspCompiledIn()) {
			unmountFn, wfErr := startWinFspMount(ctx, letter, req)
			if wfErr == nil {
				act := platform.ActiveMount{
					MountID:   req.MountID,
					Letter:    letter,
					Backend:   platform.BackendWinFsp,
					RemoteUNC: "winfsp://" + strings.TrimPrefix(req.VFSPath, "/"),
					VFSPath:   req.VFSPath,
					MountedAt: time.Now().Unix(),
				}
				m.mu.Lock()
				m.active[letter] = act
				m.unmountFns[letter] = unmountFn
				delete(m.rawRemotes, letter)
				m.mu.Unlock()
				m.applyInitialVolumeLabel(ctx, letter, req.VolumeName, act, "")
				return act, nil
			}
			// 若调用方强制指定仅使用 WinFsp，则直接返回明确原因；auto 模式继续无缝回退 WebDAV。
			if pref == platform.BackendWinFsp {
				return platform.ActiveMount{}, wfErr
			}
		}
	}

	// 2. 默认/回退路径：优先走回环会话能力令牌路径（免 BasicAuthLevel=2），失败时按需回退 BasicAuth。
	uncTarget, httpTarget, err := buildWebDAVTargets(req.GatewayURL, req.VFSPath)
	if err != nil {
		return platform.ActiveMount{}, err
	}

	_ = wnetDisconnect(letter)

	var (
		connectErr      error
		firstHTTPErr    error
		lastUNCErr      error
		usedRawRemote   string
		usedSafeRemote  string
		usedCapToken    bool
		preWrittenToken string
	)

	tok := strings.TrimSpace(req.MountToken)
	if tok != "" {
		if tokUNC, tokHTTP, tErr := buildTokenWebDAVTargets(req.GatewayURL, tok, req.VFSPath); tErr == nil {
			usedCapToken = true
			preWrittenToken = tokHTTP
			m.preApplyWebDAVVolumeLabel(ctx, req.VolumeName, tokHTTP)
			firstHTTPErr = wnetConnect(letter, tokHTTP, "", "")
			if firstHTTPErr == nil {
				usedRawRemote = tokHTTP
				usedSafeRemote = httpTarget
			} else {
				lastUNCErr = wnetConnect(letter, tokUNC, "", "")
				if lastUNCErr == nil {
					usedRawRemote = tokUNC
					usedSafeRemote = uncTarget
				} else {
					connectErr = lastUNCErr
				}
			}
		}
	}

	if usedRawRemote == "" && (tok == "" || (req.Username != "" && req.AuthKey != "")) {
		if tok == "" {
			m.preApplyWebDAVVolumeLabel(ctx, req.VolumeName, httpTarget)
		}
		bHTTPErr := wnetConnect(letter, httpTarget, req.Username, req.AuthKey)
		if firstHTTPErr == nil {
			firstHTTPErr = bHTTPErr
		}
		if bHTTPErr == nil {
			connectErr = nil
			usedRawRemote = httpTarget
			usedSafeRemote = httpTarget
		} else {
			bUNCErr := wnetConnect(letter, uncTarget, req.Username, req.AuthKey)
			lastUNCErr = bUNCErr
			if bUNCErr == nil {
				connectErr = nil
				usedRawRemote = uncTarget
				usedSafeRemote = uncTarget
			} else {
				connectErr = bUNCErr
			}
		}
	}

	if usedRawRemote == "" {
		if preWrittenToken != "" {
			m.cleanupEphemeralTokenLabelKeys(preWrittenToken)
		}
		if connectErr == nil {
			connectErr = firstHTTPErr
		}
		snap := collectWNetDiagSnapshot(usedCapToken)
		return platform.ActiveMount{}, diagnoseWNetError(letter, firstHTTPErr, lastUNCErr, snap)
	}

	act := platform.ActiveMount{
		MountID:   req.MountID,
		Letter:    letter,
		Backend:   platform.BackendWebDAV,
		RemoteUNC: usedSafeRemote,
		VFSPath:   req.VFSPath,
		MountedAt: time.Now().Unix(),
	}
	m.mu.Lock()
	m.active[letter] = act
	delete(m.unmountFns, letter)
	if m.rawRemotes == nil {
		m.rawRemotes = make(map[string]string)
	}
	m.rawRemotes[letter] = usedRawRemote
	m.mu.Unlock()
	m.applyInitialVolumeLabel(ctx, letter, req.VolumeName, act, usedRawRemote)
	return act, nil
}

// Unmount 卸载指定盘符（自动区分 WinFsp 宿主卸载与 WNet 断开）。
func (m *Manager) Unmount(_ context.Context, rawLetter string) error {
	letter, err := platform.NormalizeDriveLetter(rawLetter)
	if err != nil {
		return err
	}
	m.mu.Lock()
	unmountFn := m.unmountFns[letter]
	rawRemote := m.rawRemotes[letter]
	delete(m.unmountFns, letter)
	delete(m.active, letter)
	delete(m.rawRemotes, letter)
	m.mu.Unlock()

	if unmountFn != nil {
		err = unmountFn()
	} else {
		err = wnetDisconnect(letter)
	}
	if rawRemote != "" {
		m.cleanupEphemeralTokenLabelKeys(rawRemote)
	}
	return err
}

// UnmountAll 在应用退出时自动卸载本进程已挂载的全部盘符，不留僵尸盘符。
func (m *Manager) UnmountAll(ctx context.Context) error {
	m.mu.RLock()
	letters := make([]string, 0, len(m.active))
	for l := range m.active {
		letters = append(letters, l)
	}
	m.mu.RUnlock()

	var firstErr error
	for _, l := range letters {
		if err := m.Unmount(ctx, l); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// ListActiveMounts 列出当前进程内已挂载的活动盘符。
func (m *Manager) ListActiveMounts() []platform.ActiveMount {
	m.mu.RLock()
	out := make([]platform.ActiveMount, 0, len(m.active))
	for _, a := range m.active {
		out = append(out, a)
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Letter < out[j].Letter })
	return out
}

func buildWebDAVTargets(gatewayURL, vfsPath string) (uncPath string, httpURL string, err error) {
	u, parseErr := url.Parse(strings.TrimSpace(gatewayURL))
	if parseErr != nil || u.Host == "" {
		return "", "", errs.WrapWithDetail(errs.ErrNotSupported, "windows", "build_target", "invalid_gateway_url", "网关地址非法", parseErr)
	}
	host, port, splitErr := net.SplitHostPort(u.Host)
	if splitErr != nil {
		host = u.Hostname()
		port = "80"
	}
	cleanSub := strings.Trim(strings.ReplaceAll(strings.TrimSpace(vfsPath), "/", `\`), `\`)
	cleanHTTPSub := "/" + strings.Trim(strings.ReplaceAll(strings.TrimSpace(vfsPath), `\`, "/"), "/")
	if cleanHTTPSub == "/" {
		httpURL = fmt.Sprintf("http://%s:%s/", host, port)
		uncPath = fmt.Sprintf(`\\%s@%s\DavWWWRoot`, host, port)
	} else {
		httpURL = fmt.Sprintf("http://%s:%s%s", host, port, cleanHTTPSub)
		uncPath = fmt.Sprintf(`\\%s@%s\DavWWWRoot\%s`, host, port, cleanSub)
	}
	return uncPath, httpURL, nil
}

func buildTokenWebDAVTargets(gatewayURL, mountToken, vfsPath string) (uncPath string, httpURL string, err error) {
	tok := strings.Trim(strings.TrimSpace(mountToken), `/\`)
	if tok == "" {
		return "", "", errs.WrapWithDetail(errs.ErrNotSupported, "windows", "build_token_target", "empty_mount_token", "回环挂载能力令牌为空", nil)
	}
	u, parseErr := url.Parse(strings.TrimSpace(gatewayURL))
	if parseErr != nil || u.Host == "" {
		return "", "", errs.WrapWithDetail(errs.ErrNotSupported, "windows", "build_token_target", "invalid_gateway_url", "网关地址非法", parseErr)
	}
	host, port, splitErr := net.SplitHostPort(u.Host)
	if splitErr != nil {
		host = u.Hostname()
		port = "80"
	}
	cleanSub := strings.Trim(strings.ReplaceAll(strings.TrimSpace(vfsPath), "/", `\`), `\`)
	cleanHTTPSub := "/" + strings.Trim(strings.ReplaceAll(strings.TrimSpace(vfsPath), `\`, "/"), "/")
	if cleanHTTPSub == "/" {
		httpURL = fmt.Sprintf("http://%s:%s/dav/%s/", host, port, tok)
		uncPath = fmt.Sprintf(`\\%s@%s\DavWWWRoot\dav\%s`, host, port, tok)
	} else {
		httpURL = fmt.Sprintf("http://%s:%s/dav/%s%s", host, port, tok, cleanHTTPSub)
		uncPath = fmt.Sprintf(`\\%s@%s\DavWWWRoot\dav\%s\%s`, host, port, tok, cleanSub)
	}
	return uncPath, httpURL, nil
}

func wnetConnect(letter, remote, username, authKey string) error {
	localPtr, err := syscall.UTF16PtrFromString(letter)
	if err != nil {
		return err
	}
	remotePtr, err := syscall.UTF16PtrFromString(remote)
	if err != nil {
		return err
	}
	var userPtr, keyPtr *uint16
	if username != "" {
		userPtr, err = syscall.UTF16PtrFromString(username)
		if err != nil {
			return err
		}
	}
	if authKey != "" {
		keySlice, convErr := syscall.UTF16FromString(authKey)
		if convErr != nil {
			return convErr
		}
		defer func() {
			for i := range keySlice {
				keySlice[i] = 0
			}
		}()
		keyPtr = &keySlice[0]
	}

	nr := netResourceW{
		Type:       resourceTypeDisk,
		LocalName:  localPtr,
		RemoteName: remotePtr,
	}
	ret, _, _ := procWNetAddConnection2W.Call(
		uintptr(unsafe.Pointer(&nr)),
		uintptr(unsafe.Pointer(keyPtr)),
		uintptr(unsafe.Pointer(userPtr)),
		0, // CONNECT_TEMPORARY：不在系统注册表持久化明文映射，随会话或退出干净释放
	)
	if ret != 0 {
		return syscall.Errno(ret)
	}
	return nil
}

func wnetDisconnect(letter string) error {
	localPtr, err := syscall.UTF16PtrFromString(letter)
	if err != nil {
		return err
	}
	ret, _, _ := procWNetCancelConn2W.Call(
		uintptr(unsafe.Pointer(localPtr)),
		0,
		1, // fForce = TRUE
	)
	if ret != 0 {
		// ERROR_NOT_CONNECTED (2250) 视为已卸载幂等成功。
		if ret == 2250 {
			return nil
		}
		return syscall.Errno(ret)
	}
	return nil
}

type wnetDiagSnapshot struct {
	WebClientExists       bool
	WebClientRunning      bool
	WebClientStartType    uint64
	MRxDAVExists          bool
	MRxDAVStartType       uint64
	BasicAuthOK           bool
	BasicAuthLevel        uint64
	ProxyLoopbackConflict bool
	ProxyServer           string
	UsedCapabilityToken   bool
}

func collectWNetDiagSnapshot(usedCapToken bool) wnetDiagSnapshot {
	snap := collectPreflightEnvSnapshot()
	return wnetDiagSnapshot{
		WebClientExists:       snap.WebClientExists,
		WebClientRunning:      snap.WebClientRunning,
		WebClientStartType:    snap.WebClientStartType,
		MRxDAVExists:          snap.MRxDAVExists,
		MRxDAVStartType:       snap.MRxDAVStartType,
		BasicAuthOK:           snap.BasicAuthOK,
		BasicAuthLevel:        snap.BasicAuthLevel,
		ProxyLoopbackConflict: snap.ProxyLoopbackConflict,
		ProxyServer:           snap.ProxyServer,
		UsedCapabilityToken:   usedCapToken,
	}
}

func isLetterInUseErrno(err error) bool {
	var errno syscall.Errno
	if !asErrno(err, &errno) {
		return false
	}
	code := uint32(errno)
	return code == errorAlreadyAssigned || code == errorDeviceAlreadyRemembered
}

func isWebClientNetErrno(err error) bool {
	var errno syscall.Errno
	if !asErrno(err, &errno) {
		return false
	}
	code := uint32(errno)
	return code == errorNoNetOrBadPath || code == errorBadNetName || code == errorWorkstationNotStarted
}

func formatWNetErrPair(httpErr, uncErr error) string {
	switch {
	case httpErr != nil && uncErr != nil:
		return fmt.Sprintf("http=%v, unc=%v", httpErr, uncErr)
	case uncErr != nil:
		return uncErr.Error()
	case httpErr != nil:
		return httpErr.Error()
	default:
		return "unknown error"
	}
}

func diagnoseWNetError(letter string, httpErr, uncErr error, env wnetDiagSnapshot) error {
	primaryErr := uncErr
	if primaryErr == nil {
		primaryErr = httpErr
	}
	if isLetterInUseErrno(httpErr) || isLetterInUseErrno(uncErr) {
		cause := httpErr
		if !isLetterInUseErrno(cause) {
			cause = uncErr
		}
		return errs.WrapWithDetail(errs.ErrAlreadyExists, "windows", "mount", "letter_in_use", fmt.Sprintf("盘符 %s 已被占用，请更换其他空闲盘符", letter), cause)
	}

	if isWebClientNetErrno(httpErr) || isWebClientNetErrno(uncErr) {
		detailErrs := formatWNetErrPair(httpErr, uncErr)
		switch {
		case !env.WebClientExists:
			return errs.WrapWithDetail(errs.ErrNetwork, "windows", "mount", "webclient_missing", fmt.Sprintf("系统未检测到 WebClient 服务，无法挂载 WebDAV 盘符 %s（建议安装 WinFsp 驱动；详情: %s）", letter, detailErrs), primaryErr)
		case env.WebClientStartType == 4:
			return errs.WrapWithDetail(errs.ErrNetwork, "windows", "mount", "webclient_disabled", fmt.Sprintf("Windows WebClient 服务已被禁用，请在管理员终端执行: Set-Service -Name WebClient -StartupType Manual; Start-Service -Name WebClient（详情: %s）", detailErrs), primaryErr)
		case env.MRxDAVExists && env.MRxDAVStartType == 4:
			return errs.WrapWithDetail(errs.ErrNetwork, "windows", "mount", "mrxdav_disabled", fmt.Sprintf("WebClient 依赖驱动 MRxDAV 已被禁用，请在管理员终端执行: Set-Service -Name MRxDAV -StartupType Manual; Start-Service -Name MRxDAV; Restart-Service -Name WebClient -Force（详情: %s）", detailErrs), primaryErr)
		case !env.WebClientRunning:
			return errs.WrapWithDetail(errs.ErrNetwork, "windows", "mount", "webclient_stopped", fmt.Sprintf("Windows WebClient 服务未启动或按需唤醒失败，请在管理员终端执行: Set-Service -Name WebClient -StartupType Manual; Start-Service -Name WebClient（详情: %s）", detailErrs), primaryErr)
		case env.ProxyLoopbackConflict:
			return errs.WrapWithDetail(errs.ErrNetwork, "windows", "mount", "webclient_proxy_conflict", fmt.Sprintf("检测到系统代理 (%s) 未绕过本机 127.0.0.1，导致 WebClient 挂载 %s 失败；请在代理例外加入 127.0.0.1;localhost;<local> 或安装 WinFsp（详情: %s）", env.ProxyServer, letter, detailErrs), primaryErr)
		case !env.UsedCapabilityToken && (!env.BasicAuthOK || env.BasicAuthLevel < 2):
			return errs.WrapWithDetail(errs.ErrNetwork, "windows", "mount", "webclient_basic_auth", fmt.Sprintf("系统 BasicAuthLevel 为 %d（禁止 HTTP Basic 鉴权），请在管理员终端执行: Set-ItemProperty \"HKLM:\\SYSTEM\\CurrentControlSet\\Services\\WebClient\\Parameters\" -Name BasicAuthLevel -Value 2 -Type DWord; Restart-Service -Name WebClient -Force（详情: %s）", env.BasicAuthLevel, detailErrs), primaryErr)
		default:
			return errs.WrapWithDetail(errs.ErrNetwork, "windows", "mount", "webclient_restart_or_winfsp", fmt.Sprintf("WebClient 服务已在运行但挂载 %s 仍失败（常见原因：修改注册表后未重启 WebClient 或系统战略拦截）。请先在管理员终端执行 Restart-Service -Name WebClient -Force 后重试，或安装 WinFsp 彻底绕开 WebClient（详情: %s）", letter, detailErrs), primaryErr)
		}
	}

	return errs.WrapWithDetail(errs.ErrNetwork, "windows", "mount", "wnet_failed", fmt.Sprintf("挂载盘符 %s 失败 (%s)", letter, formatWNetErrPair(httpErr, uncErr)), primaryErr)
}

func asErrno(err error, target *syscall.Errno) bool {
	if e, ok := err.(syscall.Errno); ok {
		*target = e
		return true
	}
	return false
}

func detectWinFsp() (bool, string) {
	var dirs []string
	for _, keyPath := range []string{
		`SOFTWARE\WinFsp`,
		`SOFTWARE\WOW6432Node\WinFsp`,
	} {
		if installDir, ok := readRegString(registry.LOCAL_MACHINE, keyPath, "InstallDir"); ok {
			if trimmed := strings.TrimSpace(installDir); trimmed != "" {
				dirs = append(dirs, trimmed)
			}
		}
	}
	dirs = append(dirs,
		`C:\Program Files (x86)\WinFsp`,
		`C:\Program Files\WinFsp`,
	)
	return detectWinFspFrom(dirs, runtime.GOARCH, os.Stat)
}

func detectWinFspFrom(installDirs []string, goarch string, statFn func(string) (os.FileInfo, error)) (bool, string) {
	if statFn == nil {
		statFn = os.Stat
	}
	var dlls []string
	switch strings.ToLower(strings.TrimSpace(goarch)) {
	case "arm64":
		dlls = []string{"winfsp-a64.dll", "winfsp-x64.dll"}
	case "386":
		dlls = []string{"winfsp-x86.dll"}
	default:
		dlls = []string{"winfsp-x64.dll"}
	}
	seen := make(map[string]bool, len(installDirs))
	for _, rawDir := range installDirs {
		dir := strings.TrimRight(strings.TrimSpace(rawDir), `\/`)
		if dir == "" {
			continue
		}
		key := strings.ToLower(dir)
		if seen[key] {
			continue
		}
		seen[key] = true
		for _, dll := range dlls {
			candidate := filepath.Join(dir, "bin", dll)
			if fi, err := statFn(candidate); err == nil && (fi == nil || !fi.IsDir()) {
				return true, candidate
			}
		}
	}
	return false, ""
}

func readRegDWORD(root registry.Key, subKey, valueName string) (uint64, bool) {
	k, err := registry.OpenKey(root, subKey, registry.QUERY_VALUE)
	if err != nil {
		return 0, false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue(valueName)
	if err != nil {
		return 0, false
	}
	return v, true
}

func readRegString(root registry.Key, subKey, valueName string) (string, bool) {
	k, err := registry.OpenKey(root, subKey, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(valueName)
	if err != nil {
		return "", false
	}
	return v, true
}

func queryWebClientStatus() (exists bool, running bool, startType uint64) {
	startVal, hasReg := readRegDWORD(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\WebClient`, "Start")
	if hasReg {
		exists = true
		startType = startVal
	} else {
		startType = 3
	}

	scm, err := xwindows.OpenSCManager(nil, nil, xwindows.SC_MANAGER_CONNECT)
	if err != nil {
		return exists, false, startType
	}
	defer xwindows.CloseServiceHandle(scm)

	svcName, _ := syscall.UTF16PtrFromString("WebClient")
	svc, err := xwindows.OpenService(scm, svcName, xwindows.SERVICE_QUERY_STATUS)
	if err != nil {
		if !hasReg {
			return false, false, 4
		}
		return true, false, startType
	}
	defer xwindows.CloseServiceHandle(svc)

	exists = true
	var status xwindows.SERVICE_STATUS
	if err := xwindows.QueryServiceStatus(svc, &status); err == nil {
		running = status.CurrentState == xwindows.SERVICE_RUNNING
	}
	return exists, running, startType
}

func queryMRxDAVStatus() (exists bool, startType uint64) {
	startVal, ok := readRegDWORD(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\MRxDAV`, "Start")
	if !ok {
		return false, 0
	}
	return true, startVal
}

func hasLoopbackProxyConflict(enabled bool, proxyServer, proxyOverride string) bool {
	if !enabled || strings.TrimSpace(proxyServer) == "" {
		return false
	}
	lower := strings.ToLower(proxyOverride)
	return !strings.Contains(lower, "<local>") && !strings.Contains(lower, "127.0.0.1")
}

func querySystemLoopbackProxyConflict() (conflict bool, proxyServer string) {
	const internetSettingsPath = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	proxyEnable, ok := readRegDWORD(registry.CURRENT_USER, internetSettingsPath, "ProxyEnable")
	if !ok || proxyEnable != 1 {
		return false, ""
	}
	proxyServer, _ = readRegString(registry.CURRENT_USER, internetSettingsPath, "ProxyServer")
	proxyOverride, _ := readRegString(registry.CURRENT_USER, internetSettingsPath, "ProxyOverride")
	if !hasLoopbackProxyConflict(true, proxyServer, proxyOverride) {
		return false, strings.TrimSpace(proxyServer)
	}
	return true, strings.TrimSpace(proxyServer)
}
