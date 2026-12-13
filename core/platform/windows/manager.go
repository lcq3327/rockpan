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
	resourceTypeDisk              = 0x00000001
	errorAlreadyAssigned          = 85
	errorDeviceAlreadyRemembered  = 1202
	errorNoNetOrBadPath           = 1203
	errorBadNetName               = 67
	errorWorkstationNotStarted    = 2138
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
	labelOps   *volumeLabelOps
}

// New 创建 Windows 平台挂载管理器。
func New() *Manager {
	return &Manager{
		active:     make(map[string]platform.ActiveMount),
		unmountFns: make(map[string]func() error),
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
	winfspOK, winfspPath := detectWinFsp()
	svcRunning, svcStartType := queryWebClientService()

	var (
		basicAuthVal, basicAuthOK   = readRegDWORD(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\WebClient\Parameters`, "BasicAuthLevel")
		sizeLimitVal, sizeLimitOK   = readRegDWORD(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\WebClient\Parameters`, "FileSizeLimitInBytes")
		timeoutVal, timeoutOK       = readRegDWORD(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\WebClient\Parameters`, "SendReceiveTimeoutInSec")
		linkedConnVal, linkedConnOK = readRegDWORD(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`, "EnableLinkedConnections")
	)
	if !timeoutOK {
		timeoutVal, timeoutOK = readRegDWORD(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\WebClient\Parameters`, "TimeoutSeconds")
	}

	items := make([]platform.PreflightItem, 0, 7)
	ready := true

	// 1. WebClient 服务可用性（Windows 10/11 默认按需触发启动 Manual/Trigger，仅当 Disabled=4 时会阻断挂载）。
	svcStatus := platform.StatusOK
	svcCur := "按需触发就绪"
	svcMsg := "Windows WebClient 服务可由盘符挂载自动唤醒"
	if svcRunning {
		svcCur = "运行中 (Running)"
	} else if svcStartType == 4 {
		svcStatus = platform.StatusErr
		svcCur = "已禁用 (Disabled)"
		svcMsg = "WebClient 服务已被禁用，无法映射本地盘符"
		ready = false
	}
	items = append(items, platform.PreflightItem{
		Key:           "webclient_service",
		Title:         "WebClient 系统服务",
		Status:        svcStatus,
		Current:       svcCur,
		Recommended:   "Manual 或 Automatic 且未禁用",
		Message:       svcMsg,
		FixPowerShell: `Set-Service -Name WebClient -StartupType Manual; Start-Service -Name WebClient`,
	})

	// 2. BasicAuthLevel >= 2（允许向 127.0.0.1 发送随机 BasicAuth 鉴权头）。
	baStatus := platform.StatusOK
	baCur := fmt.Sprintf("%d", basicAuthVal)
	baMsg := "允许本机回环 BasicAuth 鉴权"
	if !basicAuthOK || basicAuthVal < 2 {
		baStatus = platform.StatusErr
		if !basicAuthOK {
			baCur = "未配置(默认 1)"
		}
		baMsg = "默认仅允许 HTTPS BasicAuth，会导致 127.0.0.1 盘符挂载报拒绝访问"
		ready = false
	}
	items = append(items, platform.PreflightItem{
		Key:           "basic_auth_level",
		Title:         "本机鉴权支持 (BasicAuthLevel)",
		Status:        baStatus,
		Current:       baCur,
		Recommended:   "2",
		Message:       baMsg,
		FixPowerShell: `Set-ItemProperty "HKLM:\SYSTEM\CurrentControlSet\Services\WebClient\Parameters" -Name BasicAuthLevel -Value 2 -Type DWord`,
	})

	// 3. FileSizeLimitInBytes（默认 50MB -> 建议 4GB-1）。
	szStatus := platform.StatusOK
	szCur := fmt.Sprintf("%d bytes", sizeLimitVal)
	szMsg := "已解除默认 50MB 单文件限制（最高 4GiB-1；>4GiB 视频可用内置直连流播放）"
	if !sizeLimitOK || sizeLimitVal < 0xFFFFFFFF {
		szStatus = platform.StatusWarn
		if !sizeLimitOK {
			szCur = "未配置(默认 50MB)"
		}
		szMsg = "超过 50MB 的文件复制或播放会被资源管理器阻断，建议调至 4GiB-1"
	}
	items = append(items, platform.PreflightItem{
		Key:           "file_size_limit",
		Title:         "单文件传输上限 (FileSizeLimitInBytes)",
		Status:        szStatus,
		Current:       szCur,
		Recommended:   "4294967295 (0xFFFFFFFF)",
		Message:       szMsg,
		FixPowerShell: `Set-ItemProperty "HKLM:\SYSTEM\CurrentControlSet\Services\WebClient\Parameters" -Name FileSizeLimitInBytes -Value 0xFFFFFFFF -Type DWord`,
	})

	// 4. SendReceiveTimeoutInSec >= 1800。
	toStatus := platform.StatusOK
	toCur := fmt.Sprintf("%d 秒", timeoutVal)
	toMsg := "长耗时大文件上传不会因 60s 默认超时中断"
	if !timeoutOK || timeoutVal < 1800 {
		toStatus = platform.StatusWarn
		if !timeoutOK {
			toCur = "未配置(默认 60 秒)"
		}
		toMsg = "上传大文件耗时长于 60 秒时资源管理器可能误判断开"
	}
	items = append(items, platform.PreflightItem{
		Key:           "send_receive_timeout",
		Title:         "读写超时阈值 (SendReceiveTimeoutInSec)",
		Status:        toStatus,
		Current:       toCur,
		Recommended:   "1800～3600 秒",
		Message:       toMsg,
		FixPowerShell: `Set-ItemProperty "HKLM:\SYSTEM\CurrentControlSet\Services\WebClient\Parameters" -Name SendReceiveTimeoutInSec -Value 3600 -Type DWord`,
	})

	// 5. EnableLinkedConnections 与管理员会话隔离检查。
	lcStatus := platform.StatusOK
	lcCur := fmt.Sprintf("%d", linkedConnVal)
	lcMsg := "跨权限会话盘符共享已开启"
	if !linkedConnOK || linkedConnVal != 1 {
		if elevated {
			lcStatus = platform.StatusWarn
			lcMsg = "当前以管理员权限运行且未开启 EnableLinkedConnections，挂载的盘符在普通资源管理器中可能不可见！请以普通用户权限启动 RockPan"
		} else {
			lcStatus = platform.StatusInfo
			lcMsg = "当前以普通用户身份运行，资源管理器可直接看到盘符（管理员窗口不可见属正常现象）"
		}
		if !linkedConnOK {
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

	// 6. 可选 WinFsp 检测（切片 2 >4GB 原生盘符增强后端）。
	wfCur := "未安装（当前自动使用内置 WebDAV 后端）"
	wfMsg := "未安装 WinFsp 时内置 WebDAV 零外部依赖即用；安装 WinFsp 后可突破 4GB 单文件上传限制"
	activeBackend := "webdav-wnet"
	if winfspOK {
		wfCur = "已就绪 (" + winfspPath + ")"
		wfMsg = "已检测到 WinFsp，支持 64 位 >4GB 原生盘符读写"
		activeBackend = "winfsp+webdav"
	}
	items = append(items, platform.PreflightItem{
		Key:         "winfsp_optional",
		Title:       "WinFsp 用户态文件系统驱动（>4GB 增强后端）",
		Status:      platform.StatusInfo,
		Current:     wfCur,
		Recommended: "可选安装（需要直传 >4GB 单文件时推荐安装）",
		Message:     wfMsg,
	})

	return platform.PreflightReport{
		OS:              "windows",
		Ready:           ready || winfspOK,
		Backend:         activeBackend,
		WinFspInstalled: winfspOK,
		IsElevated:      elevated,
		Items:           items,
	}, nil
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

	// 1. 尝试 WinFsp 原生后端（显式要求 winfsp，或 auto 且本机已检测到 WinFsp 且提供了 VFS 实例）。
	if pref == platform.BackendWinFsp || (pref == platform.BackendAuto && req.VFS != nil) {
		winfspOK, _ := detectWinFsp()
		if pref == platform.BackendWinFsp || winfspOK {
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

	// 2. 默认/回退路径：内置鉴权 DAV Class 2 + Win32 WNetAddConnection2W。
	uncTarget, httpTarget, err := buildWebDAVTargets(req.GatewayURL, req.VFSPath)
	if err != nil {
		return platform.ActiveMount{}, err
	}

	_ = wnetDisconnect(letter)

	err = wnetConnect(letter, httpTarget, req.Username, req.AuthKey)
	usedRemote := httpTarget
	if err != nil {
		if uncErr := wnetConnect(letter, uncTarget, req.Username, req.AuthKey); uncErr == nil {
			err = nil
			usedRemote = uncTarget
		}
	}
	if err != nil {
		return platform.ActiveMount{}, mapWNetError(letter, err)
	}

	act := platform.ActiveMount{
		MountID:   req.MountID,
		Letter:    letter,
		Backend:   platform.BackendWebDAV,
		RemoteUNC: usedRemote,
		VFSPath:   req.VFSPath,
		MountedAt: time.Now().Unix(),
	}
	m.mu.Lock()
	m.active[letter] = act
	delete(m.unmountFns, letter)
	m.mu.Unlock()
	m.applyInitialVolumeLabel(ctx, letter, req.VolumeName, act, uncTarget)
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
	delete(m.unmountFns, letter)
	delete(m.active, letter)
	m.mu.Unlock()

	if unmountFn != nil {
		return unmountFn()
	}
	return wnetDisconnect(letter)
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

func mapWNetError(letter string, err error) error {
	var errno syscall.Errno
	if ok := asErrno(err, &errno); ok {
		code := uint32(errno)
		switch code {
		case errorAlreadyAssigned, errorDeviceAlreadyRemembered:
			return errs.WrapWithDetail(errs.ErrAlreadyExists, "windows", "mount", "letter_in_use", fmt.Sprintf("盘符 %s 已被占用，请更换其他空闲盘符", letter), err)
		case errorNoNetOrBadPath, errorBadNetName, errorWorkstationNotStarted:
			return errs.WrapWithDetail(errs.ErrNetwork, "windows", "mount", "webclient_unavailable", "Windows WebClient 服务尚未就绪或未启动，请先在管理员终端执行 Start-Service WebClient", err)
		}
	}
	return errs.WrapWithDetail(errs.ErrNetwork, "windows", "mount", "wnet_failed", fmt.Sprintf("挂载盘符 %s 失败: %v", letter, err), err)
}

func asErrno(err error, target *syscall.Errno) bool {
	if e, ok := err.(syscall.Errno); ok {
		*target = e
		return true
	}
	return false
}

func detectWinFsp() (bool, string) {
	for _, p := range []string{
		`C:\Program Files (x86)\WinFsp\bin\winfsp-x64.dll`,
		`C:\Program Files\WinFsp\bin\winfsp-x64.dll`,
	} {
		if _, err := os.Stat(p); err == nil {
			return true, p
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

func queryWebClientService() (running bool, startType uint64) {
	startVal, ok := readRegDWORD(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\WebClient`, "Start")
	if !ok {
		startVal = 3
	}
	scm, err := xwindows.OpenSCManager(nil, nil, xwindows.SC_MANAGER_CONNECT)
	if err != nil {
		return false, startVal
	}
	defer xwindows.CloseServiceHandle(scm)

	svcName, _ := syscall.UTF16PtrFromString("WebClient")
	svc, err := xwindows.OpenService(scm, svcName, xwindows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false, startVal
	}
	defer xwindows.CloseServiceHandle(svc)

	var status xwindows.SERVICE_STATUS
	if err := xwindows.QueryServiceStatus(svc, &status); err == nil {
		running = status.CurrentState == xwindows.SERVICE_RUNNING
	}
	return running, startVal
}
