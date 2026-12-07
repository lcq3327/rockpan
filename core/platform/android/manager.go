// Package android 实现 Android 端系统适配层（SAF DocumentsProvider 根管理、国产 ROM 保活向导、局域网扫码配对与紧凑 JSON 核心桥）。
package android

import (
	"context"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/vault"
)

// DefaultAuthority 为 Android DocumentsProvider 的默认 ContentProvider Authority。
const DefaultAuthority = "io.rockpan.documents"

func init() {
	if runtime.GOOS == "android" {
		platform.RegisterDefaultFactory(func() platform.Platform {
			return NewManager(RuntimeHints{Authority: DefaultAuthority})
		})
	}
}

// RuntimeHints 由 Kotlin 宿主在启动或状态变更时同步给 Go 核心的设备运行态信息。
type RuntimeHints struct {
	Manufacturer        string `json:"manufacturer"`
	Brand               string `json:"brand"`
	SDKInt              int    `json:"sdk_int"`
	BatteryUnrestricted bool   `json:"battery_unrestricted"`
	ForegroundService   bool   `json:"foreground_service"`
	Authority           string `json:"authority"`
}

// Manager 管理 Android SAF DocumentsProvider 的活动挂载根与环境体检状态。
type Manager struct {
	mu     sync.RWMutex
	hints  RuntimeHints
	mounts map[string]platform.ActiveMount // key 为大写槽位符（如 "Z:"）或 MountID
}

// NewManager 创建 Android 平台挂载与体检管理器。
func NewManager(initial RuntimeHints) *Manager {
	if strings.TrimSpace(initial.Authority) == "" {
		initial.Authority = DefaultAuthority
	}
	return &Manager{
		hints:  initial,
		mounts: make(map[string]platform.ActiveMount),
	}
}

// UpdateHints 动态更新来自 Kotlin 壳层的设备品牌、省电白名单与前台服务常驻状态。
func (m *Manager) UpdateHints(h RuntimeHints) {
	m.mu.Lock()
	if strings.TrimSpace(h.Authority) == "" {
		h.Authority = m.hints.Authority
		if h.Authority == "" {
			h.Authority = DefaultAuthority
		}
	}
	m.hints = h
	m.mu.Unlock()
}

// Hints 返回当前生效的设备运行态快照。
func (m *Manager) Hints() RuntimeHints {
	m.mu.RLock()
	h := m.hints
	m.mu.RUnlock()
	return h
}

// PreflightCheck 执行 Android 环境只读预检（SAF 提供器、Keystore 硬件密钥、后台省电策略）。
func (m *Manager) PreflightCheck(_ context.Context) (platform.PreflightReport, error) {
	h := m.Hints()
	ksReady := vault.IsAndroidKeystoreReady()
	guide := LookupROMGuide(h.Manufacturer, h.Brand)

	ksItem := platform.PreflightItem{
		Key:         "android_keystore",
		Title:       "Android Keystore 硬件密钥保护",
		Status:      platform.StatusOK,
		Current:     "已就绪（TEE/StrongBox）",
		Recommended: "已就绪",
		Message:     "凭据保险箱根密钥已受 Android 硬件密钥库封装保护",
	}
	if !ksReady {
		ksItem.Status = platform.StatusWarn
		ksItem.Current = "等待宿主注入硬件密钥"
		ksItem.Message = "首次启动需由 Android 宿主解封 Keystore 根密钥后解锁保险箱"
	}

	batItem := platform.PreflightItem{
		Key:         "android_battery_keepalive",
		Title:       "后台省电白名单与常驻通知",
		Status:      platform.StatusOK,
		Current:     "已加入无限制白名单",
		Recommended: "无限制 + 前台服务常驻",
		Message:     "第三方 App（微信/WPS/剪映）息屏或切后台期间可稳定读写挂载文件",
	}
	if !h.BatteryUnrestricted {
		batItem.Status = platform.StatusWarn
		batItem.Current = "受系统后台省电限制"
		batItem.Message = guide.DisplayName + "：" + guide.Summary
	}

	safItem := platform.PreflightItem{
		Key:         "android_saf_provider",
		Title:       "系统级 DocumentsProvider 存储入口",
		Status:      platform.StatusOK,
		Current:     "content://" + h.Authority,
		Recommended: "已启用（Android 10+ 分区存储原生合规）",
		Message:     "已挂载网盘将自动出现在系统「文件」及第三方应用的打开/保存菜单中",
	}

	return platform.PreflightReport{
		OS:         "android",
		Ready:      true,
		Backend:    platform.BackendSAF,
		IsElevated: false,
		Items:      []platform.PreflightItem{safItem, ksItem, batItem},
	}, nil
}

// AvailableDriveLetters 返回尚未被占用的虚拟挂载槽位（兼容 core/api 统一自动挂盘逻辑）。
func (m *Manager) AvailableDriveLetters() ([]string, error) {
	m.mu.RLock()
	used := make(map[string]bool, len(m.mounts))
	for k, am := range m.mounts {
		used[strings.ToUpper(k)] = true
		if am.Letter != "" {
			used[strings.ToUpper(am.Letter)] = true
		}
	}
	m.mu.RUnlock()

	var free []string
	for ch := byte('Z'); ch >= 'D'; ch-- {
		slot := string(ch) + ":"
		if !used[slot] {
			free = append(free, slot)
		}
	}
	return free, nil
}

// Mount 注册一个激活的 SAF DocumentsProvider 存储根（无需内核 root 或 FUSE 权限）。
func (m *Manager) Mount(_ context.Context, req platform.MountRequest) (platform.ActiveMount, error) {
	vfsPath := strings.TrimSpace(req.VFSPath)
	if vfsPath == "" {
		return platform.ActiveMount{}, errs.WrapWithDetail(errs.ErrNotSupported, "android", "mount", "empty_vfs_path", "挂载 VFS 路径不能为空", nil)
	}
	var normSlot string
	if strings.TrimSpace(req.Letter) != "" {
		var err error
		normSlot, err = platform.NormalizeDriveLetter(req.Letter)
		if err != nil {
			return platform.ActiveMount{}, err
		}
	}
	mntID := strings.TrimSpace(req.MountID)
	if mntID == "" {
		mntID = strings.TrimPrefix(vfsPath, "/")
	}
	mapKey := normSlot
	if mapKey == "" {
		mapKey = mntID
	}

	m.mu.Lock()
	auth := m.hints.Authority
	if auth == "" {
		auth = DefaultAuthority
	}
	contentURI := "content://" + auth + "/root/" + mntID
	am := platform.ActiveMount{
		MountID:    mntID,
		Letter:     normSlot,
		MountPoint: contentURI,
		Backend:    platform.BackendSAF,
		RemoteUNC:  contentURI,
		VFSPath:    vfsPath,
		MountedAt:  time.Now().Unix(),
	}
	m.mounts[strings.ToUpper(mapKey)] = am
	m.mu.Unlock()
	return am, nil
}

// Unmount 按槽位符或挂载 ID 取消暴露指定的 SAF 存储根。
func (m *Manager) Unmount(_ context.Context, letterOrID string) error {
	target := strings.TrimSpace(letterOrID)
	if target == "" {
		return nil
	}
	norm, err := platform.NormalizeDriveLetter(target)
	if err == nil {
		target = norm
	}

	m.mu.Lock()
	delete(m.mounts, strings.ToUpper(target))
	for k, am := range m.mounts {
		if strings.EqualFold(am.MountID, letterOrID) || strings.EqualFold(am.VFSPath, letterOrID) {
			delete(m.mounts, k)
		}
	}
	m.mu.Unlock()
	return nil
}

// UnmountAll 清空全部已暴露的 SAF 存储根。
func (m *Manager) UnmountAll(_ context.Context) error {
	m.mu.Lock()
	clear(m.mounts)
	m.mu.Unlock()
	return nil
}

// ListActiveMounts 返回当前激活的全部 SAF 存储根列表。
func (m *Manager) ListActiveMounts() []platform.ActiveMount {
	m.mu.RLock()
	out := make([]platform.ActiveMount, 0, len(m.mounts))
	for _, am := range m.mounts {
		out = append(out, am)
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Letter != out[j].Letter {
			return out[i].Letter < out[j].Letter
		}
		return out[i].MountID < out[j].MountID
	})
	return out
}
