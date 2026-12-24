//go:build windows

package windows

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/platform"
	xwindows "golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	errorMoreData = 234

	shcneUpdateItem = 0x00002000
	shcneUpdateDir  = 0x00001000
	shcnfIDList     = 0x0000
	shcnfPathW      = 0x0005
	shcnfFlush      = 0x1000
	csidlDrives     = 0x0011

	mountPoints2BasePath  = `Software\Microsoft\Windows\CurrentVersion\Explorer\MountPoints2`
	labelFromRegValueName = "_LabelFromReg"
)

var (
	procWNetGetConnectionW         = modMpr.NewProc("WNetGetConnectionW")
	modShell32                     = xwindows.NewLazySystemDLL("shell32.dll")
	procSHChangeNotify             = modShell32.NewProc("SHChangeNotify")
	procSHGetSpecialFolderLocation = modShell32.NewProc("SHGetSpecialFolderLocation")
	procILFree                     = modShell32.NewProc("ILFree")
)

var _ platform.VolumeRenamer = (*Manager)(nil)

type volumeLabelOps struct {
	wnetGetConnection func(letter string) (string, error)
	writeLabelReg     func(keyName, label string) error
	deleteLabelKey    func(keyName string) error
	notifyShell       func(letter string)
	driveExists       func(letter string) bool
}

func defaultVolumeLabelOps() volumeLabelOps {
	return volumeLabelOps{
		wnetGetConnection: wnetGetConnectionW,
		writeLabelReg: func(keyName, label string) error {
			return writeLabelToRegistryPath(registry.CURRENT_USER, mountPoints2BasePath, keyName, label)
		},
		deleteLabelKey: func(keyName string) error {
			return deleteLabelKeyFromRegistryPath(registry.CURRENT_USER, mountPoints2BasePath, keyName)
		},
		notifyShell: notifyExplorerVolumeLabelChanged,
		driveExists: func(letter string) bool {
			norm, err := platform.NormalizeDriveLetter(letter)
			if err != nil {
				return false
			}
			mask, mErr := xwindows.GetLogicalDrives()
			if mErr == nil {
				bit := uint32(1) << (norm[0] - 'A')
				if mask&bit != 0 {
					return true
				}
			}
			_, stErr := os.Stat(norm + `\`)
			return stErr == nil
		},
	}
}

func (m *Manager) effectiveLabelOps() volumeLabelOps {
	ops := defaultVolumeLabelOps()
	if m != nil && m.labelOps != nil {
		if m.labelOps.wnetGetConnection != nil {
			ops.wnetGetConnection = m.labelOps.wnetGetConnection
		}
		if m.labelOps.writeLabelReg != nil {
			ops.writeLabelReg = m.labelOps.writeLabelReg
		}
		if m.labelOps.deleteLabelKey != nil {
			ops.deleteLabelKey = m.labelOps.deleteLabelKey
		}
		if m.labelOps.notifyShell != nil {
			ops.notifyShell = m.labelOps.notifyShell
		}
		if m.labelOps.driveExists != nil {
			ops.driveExists = m.labelOps.driveExists
		}
	}
	return ops
}

// RenameVolume 在不卸载盘符、不断开连接且无需管理员权限的情况下，
// 写入当前用户 HKCU\...\MountPoints2\<key>\_LabelFromReg 并通过 SHChangeNotify 实时刷新资源管理器盘符名称。
func (m *Manager) RenameVolume(ctx context.Context, rawLetter, newLabel string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return errs.Wrap(errs.ErrCanceled, "windows", "rename_volume", err)
		}
	}
	letter, err := platform.NormalizeDriveLetter(rawLetter)
	if err != nil {
		return err
	}
	label, err := validateVolumeLabel(newLabel)
	if err != nil {
		return err
	}

	var (
		act       platform.ActiveMount
		hasAct    bool
		rawRemote string
	)
	if m != nil {
		m.mu.RLock()
		act, hasAct = m.active[letter]
		rawRemote = m.rawRemotes[letter]
		m.mu.RUnlock()
	}

	ops := m.effectiveLabelOps()
	keys := collectMountPoints2Keys(ops, letter, act, hasAct, rawRemote)
	if len(keys) == 0 {
		return errs.WrapWithDetail(errs.ErrNotFound, "windows", "rename_volume", "not_mounted", fmt.Sprintf("盘符 %s 当前未挂载，无法修改实时显示名称", letter), nil)
	}

	for _, keyName := range keys {
		if err := ops.writeLabelReg(keyName, label); err != nil {
			return err
		}
	}
	if ops.notifyShell != nil {
		ops.notifyShell(letter)
	}
	return nil
}

func (m *Manager) applyInitialVolumeLabel(ctx context.Context, letter, volumeName string, act platform.ActiveMount, fallbackUNC string) {
	if m == nil || (ctx != nil && ctx.Err() != nil) {
		return
	}
	label := platform.SanitizeMountVolumeName(volumeName, platform.DefaultFallbackVolumeName)
	ops := m.effectiveLabelOps()
	keys := collectMountPoints2Keys(ops, letter, act, true, fallbackUNC)
	if len(keys) == 0 {
		return
	}
	for _, keyName := range keys {
		_ = ops.writeLabelReg(keyName, label)
	}
	if ops.notifyShell != nil {
		ops.notifyShell(letter)
	}
}

// preApplyWebDAVVolumeLabel 在发起 WNetAddConnection2W 前预写无 #DavWWWRoot# 主键及兼容键，
// 避免资源管理器收到首次 SHCNE_DRIVEADD 广播时尚未读取到中文 _LabelFromReg 而显示原始路径。
func (m *Manager) preApplyWebDAVVolumeLabel(ctx context.Context, volumeName string, targets ...string) {
	if m == nil || (ctx != nil && ctx.Err() != nil) {
		return
	}
	label := platform.SanitizeMountVolumeName(volumeName, platform.DefaultFallbackVolumeName)
	ops := m.effectiveLabelOps()
	seen := make(map[string]bool)
	for _, raw := range targets {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(strings.ToLower(trimmed), "winfsp://") {
			continue
		}
		for _, k := range expandMountPoints2Keys(trimmed) {
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			_ = ops.writeLabelReg(k, label)
		}
	}
}

func isEphemeralTokenRemote(rawRemote string) bool {
	s := strings.ToLower(strings.TrimSpace(rawRemote))
	return strings.Contains(s, "/dav/") || strings.Contains(s, `\dav\`) || strings.Contains(s, "#dav#")
}

// cleanupEphemeralTokenLabelKeys 在卸载或挂载失败回滚后，仅清理包含一次性会话能力令牌 /dav/<token>/ 的临时注册表键。
func (m *Manager) cleanupEphemeralTokenLabelKeys(rawRemote string) {
	if m == nil || !isEphemeralTokenRemote(rawRemote) {
		return
	}
	ops := m.effectiveLabelOps()
	if ops.deleteLabelKey == nil {
		return
	}
	for _, k := range expandMountPoints2Keys(rawRemote) {
		if isEphemeralTokenRemote(k) {
			_ = ops.deleteLabelKey(k)
		}
	}
}

func collectMountPoints2Keys(ops volumeLabelOps, letter string, act platform.ActiveMount, hasAct bool, extraFallback string) []string {
	var keys []string
	seen := make(map[string]bool)
	addKey := func(k string) {
		k = strings.Trim(strings.TrimSpace(k), `\`)
		if k == "" || seen[k] {
			return
		}
		seen[k] = true
		keys = append(keys, k)
	}
	addRemote := func(remote string) {
		for _, k := range expandMountPoints2Keys(remote) {
			addKey(k)
		}
	}

	if ops.wnetGetConnection != nil {
		if remote, err := ops.wnetGetConnection(letter); err == nil && strings.TrimSpace(remote) != "" {
			addRemote(remote)
		}
	}

	if hasAct {
		if act.Backend == platform.BackendWinFsp {
			addKey(strings.TrimSuffix(letter, ":"))
		}
		if strings.TrimSpace(act.RemoteUNC) != "" && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(act.RemoteUNC)), "winfsp://") {
			addRemote(act.RemoteUNC)
		}
	}

	if strings.TrimSpace(extraFallback) != "" && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(extraFallback)), "winfsp://") {
		addRemote(extraFallback)
	}

	if len(keys) == 0 && ops.driveExists != nil && ops.driveExists(letter) {
		addKey(strings.TrimSuffix(letter, ":"))
	}
	return keys
}

func validateVolumeLabel(raw string) (string, error) {
	cleaned, err := platform.ValidateVolumeName(raw)
	if err != nil {
		detail := "invalid_label"
		if errors.Is(err, errs.ErrNotSupported) {
			var re *errs.RockError
			if errors.As(err, &re) && re.Code != "" {
				detail = re.Code
			}
		}
		msg := err.Error()
		if idx := strings.Index(msg, ": "); idx >= 0 && idx+2 < len(msg) {
			msg = msg[idx+2:]
		}
		return "", errs.WrapWithDetail(errs.ErrNotSupported, "windows", "rename_volume", detail, msg, nil)
	}
	return cleaned, nil
}

// escapeMountPoints2Key 将网络映射路径（UNC 或 WebDAV HTTP URL）规范化为 HKCU\...\MountPoints2 的 "#" 转义子键名。
func escapeMountPoints2Key(remote string) string {
	s := strings.TrimSpace(remote)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
			host := u.Hostname()
			port := u.Port()
			server := host
			if u.Scheme == "https" {
				if port == "" || port == "443" {
					server = host + "@SSL"
				} else {
					server = host + "@SSL@" + port
				}
			} else if port != "" && port != "80" {
				server = host + "@" + port
			}
			// u.Path 已自动将非 ASCII 百分号转义段解码为 UTF-8，确保中文共享路径与资源管理器子键名一致。
			sub := strings.Trim(strings.ReplaceAll(u.Path, "/", `\`), `\`)
			if sub == "" {
				s = `\\` + server + `\DavWWWRoot`
			} else {
				s = `\\` + server + `\DavWWWRoot\` + sub
			}
		}
	}

	s = strings.ReplaceAll(s, "/", `\`)
	for len(s) > 2 && strings.HasSuffix(s, `\`) {
		s = strings.TrimSuffix(s, `\`)
	}
	return strings.ReplaceAll(s, `\`, "#")
}

// stripDavWWWRootFromMountPoints2Key 将 ##server#DavWWWRoot#sub 规范化为 Windows 10/11 资源管理器实际读取的 ##server#sub 主键。
func stripDavWWWRootFromMountPoints2Key(key string) string {
	if !strings.HasPrefix(key, "##") {
		return ""
	}
	rest := key[2:]
	sep := strings.IndexByte(rest, '#')
	if sep <= 0 || sep+1 >= len(rest) {
		return ""
	}
	server := rest[:sep]
	afterServer := rest[sep+1:]
	const marker = "davwwwroot#"
	if len(afterServer) <= len(marker) || !strings.EqualFold(afterServer[:len(marker)], marker) {
		return ""
	}
	sub := strings.Trim(afterServer[len(marker):], "#")
	if sub == "" {
		return ""
	}
	return "##" + server + "#" + sub
}

// expandMountPoints2Keys 返回资源管理器实际读取的无 #DavWWWRoot# 主键（若存在）及保留的兼容键。
func expandMountPoints2Keys(remote string) []string {
	escaped := escapeMountPoints2Key(remote)
	if escaped == "" {
		return nil
	}
	if stripped := stripDavWWWRootFromMountPoints2Key(escaped); stripped != "" && stripped != escaped {
		return []string{stripped, escaped}
	}
	return []string{escaped}
}

func wnetGetConnectionW(letter string) (string, error) {
	norm, err := platform.NormalizeDriveLetter(letter)
	if err != nil {
		return "", err
	}
	if err := procWNetGetConnectionW.Find(); err != nil {
		return "", err
	}
	localPtr, err := syscall.UTF16PtrFromString(norm)
	if err != nil {
		return "", err
	}

	buf := make([]uint16, 512)
	nLen := uint32(len(buf))
	ret, _, _ := procWNetGetConnectionW.Call(
		uintptr(unsafe.Pointer(localPtr)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&nLen)),
	)
	if ret == errorMoreData && nLen > uint32(len(buf)) && nLen <= 32768 {
		buf = make([]uint16, nLen)
		ret, _, _ = procWNetGetConnectionW.Call(
			uintptr(unsafe.Pointer(localPtr)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&nLen)),
		)
	}
	if ret != 0 {
		return "", syscall.Errno(ret)
	}
	return xwindows.UTF16ToString(buf), nil
}

func writeLabelToRegistryPath(root registry.Key, basePath, keyName, label string) error {
	cleanKey := strings.Trim(strings.TrimSpace(keyName), `\`)
	if cleanKey == "" {
		return errs.WrapWithDetail(errs.ErrNotSupported, "windows", "rename_volume", "empty_reg_key", "挂载点注册表键名不能为空", nil)
	}
	fullPath := strings.TrimSuffix(basePath, `\`) + `\` + cleanKey
	k, _, err := registry.CreateKey(root, fullPath, registry.SET_VALUE)
	if err != nil {
		return errs.WrapWithDetail(errs.ErrPermission, "windows", "rename_volume", "reg_open_failed", "打开当前用户 HKCU MountPoints2 注册表键失败", err)
	}
	defer k.Close()

	if err := k.SetStringValue(labelFromRegValueName, label); err != nil {
		return errs.WrapWithDetail(errs.ErrPermission, "windows", "rename_volume", "reg_set_failed", "写入 _LabelFromReg 盘符名称失败", err)
	}
	return nil
}

func deleteLabelKeyFromRegistryPath(root registry.Key, basePath, keyName string) error {
	cleanKey := strings.Trim(strings.TrimSpace(keyName), `\`)
	if cleanKey == "" {
		return nil
	}
	fullPath := strings.TrimSuffix(basePath, `\`) + `\` + cleanKey
	err := registry.DeleteKey(root, fullPath)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

func notifyExplorerVolumeLabelChanged(letter string) {
	if procSHChangeNotify.Find() != nil {
		return
	}
	rootPath := letter + `\`
	if pRoot, err := syscall.UTF16PtrFromString(rootPath); err == nil {
		_, _, _ = procSHChangeNotify.Call(
			uintptr(shcneUpdateItem),
			uintptr(shcnfPathW|shcnfFlush),
			uintptr(unsafe.Pointer(pRoot)),
			0,
		)
	}

	if procSHGetSpecialFolderLocation.Find() == nil {
		var pidl uintptr
		hr, _, _ := procSHGetSpecialFolderLocation.Call(0, uintptr(csidlDrives), uintptr(unsafe.Pointer(&pidl)))
		if hr == 0 && pidl != 0 {
			_, _, _ = procSHChangeNotify.Call(
				uintptr(shcneUpdateDir),
				uintptr(shcnfIDList|shcnfFlush),
				pidl,
				0,
			)
			if procILFree.Find() == nil {
				_, _, _ = procILFree.Call(pidl)
			}
		}
	}
}
