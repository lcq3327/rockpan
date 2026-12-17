// Package platform 定义跨平台系统挂载、卸载与运行环境只读预检抽象接口（Windows WebDAV/WinFsp、Linux FUSE、Android SAF）。
package platform

import (
	"context"
	"strings"
	"sync"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	BackendAuto   = "auto"
	BackendWinFsp = "winfsp"
	BackendFUSE   = "fuse"
	BackendSAF    = "saf"
	BackendWebDAV = "webdav"
)

// CheckStatus 表示单项环境预检结果等级。
type CheckStatus string

const (
	StatusOK   CheckStatus = "ok"
	StatusWarn CheckStatus = "warn"
	StatusErr  CheckStatus = "error"
	StatusInfo CheckStatus = "info"
)

// PreflightItem 描述一项具体的系统环境检查结果与可选修复指引（绝不静默提权修改系统）。
type PreflightItem struct {
	Key           string      `json:"key"`
	Title         string      `json:"title"`
	Status        CheckStatus `json:"status"`
	Current       string      `json:"current"`
	Recommended   string      `json:"recommended"`
	Message       string      `json:"message"`
	FixPowerShell string      `json:"fix_powershell,omitempty"`
}

// PreflightReport 汇总当前宿主机的挂载就绪度与诊断清单。
type PreflightReport struct {
	OS              string          `json:"os"`
	Ready           bool            `json:"ready"`
	Backend         string          `json:"backend"`
	WinFspInstalled bool            `json:"winfsp_installed"`
	WinFspCompiled  bool            `json:"winfsp_compiled,omitempty"`
	FUSEReady       bool            `json:"fuse_ready,omitempty"`
	IsElevated      bool            `json:"is_elevated"`
	Items           []PreflightItem `json:"items"`
}

// MountRequest 描述将网关上的某个 VFS 路径映射为系统本地盘符或目录的请求参数。
type MountRequest struct {
	MountID          string
	Letter           string // Windows 盘符（如 "Z:"）
	MountPoint       string // Linux 挂载目录路径（如 "/mnt/rockpan"）
	GatewayURL       string // 例如 "http://127.0.0.1:8730"
	VFSPath          string // 例如 "/baidu" 或 "/"
	Username         string
	AuthKey          string
	MountToken       string // 本机回环网关随机能力令牌（空串时回退 BasicAuth）
	ReadOnly         bool
	PreferredBackend string   // "auto"（默认）| "winfsp" | "fuse" | "webdav"
	VolumeName       string   // 可选卷标名
	VFS              *vfs.VFS // 供 WinFsp / FUSE 原生后端直连调用，绕开 WebDAV 4GB 限制
}

// ActiveMount 记录已成功挂载到操作系统的活动映射项。
type ActiveMount struct {
	MountID    string `json:"mount_id"`
	Letter     string `json:"letter"`
	MountPoint string `json:"mount_point,omitempty"`
	Backend    string `json:"backend,omitempty"`
	RemoteUNC  string `json:"remote_unc"`
	VFSPath    string `json:"vfs_path"`
	MountedAt  int64  `json:"mounted_at"`
}

// Platform 抽象三端系统层盘符/挂载生命周期管理。
type Platform interface {
	PreflightCheck(ctx context.Context) (PreflightReport, error)
	AvailableDriveLetters() ([]string, error)
	Mount(ctx context.Context, req MountRequest) (ActiveMount, error)
	Unmount(ctx context.Context, letter string) error
	UnmountAll(ctx context.Context) error
	ListActiveMounts() []ActiveMount
}

// VolumeRenamer 为支持无需卸载重挂、实时修改本地挂载盘显示名称的平台可选扩展接口（S8-01 Windows MountPoints2 + SHChangeNotify）。
type VolumeRenamer interface {
	RenameVolume(ctx context.Context, letter, newLabel string) error
}

// NormalizeDriveLetter 将 "z"、"Z"、"Z:"、"Z:\" 统一规范为大写 "Z:"，非法盘符返回错误。
func NormalizeDriveLetter(raw string) (string, error) {
	s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(raw), `\`), `/`))
	s = strings.TrimSuffix(s, ":")
	if len(s) != 1 {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, "platform", "normalize_letter", "invalid_letter", "盘符格式必须为单个英文字母（D～Z）", nil)
	}
	ch := s[0]
	if ch >= 'a' && ch <= 'z' {
		ch = ch - 'a' + 'A'
	}
	if ch < 'D' || ch > 'Z' {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, "platform", "normalize_letter", "reserved_letter", "仅允许使用 D:～Z: 作为网盘挂载盘符（避开系统盘 A:～C:）", nil)
	}
	return string(ch) + ":", nil
}

var (
	factoryMu      sync.RWMutex
	defaultFactory func() Platform
)

// RegisterDefaultFactory 由各平台实现包在 init 中注册。
func RegisterDefaultFactory(fn func() Platform) {
	factoryMu.Lock()
	defaultFactory = fn
	factoryMu.Unlock()
}

// NewDefault 创建当前操作系统对应的默认 Platform 实例。
func NewDefault() Platform {
	factoryMu.RLock()
	fn := defaultFactory
	factoryMu.RUnlock()
	if fn != nil {
		return fn()
	}
	return nil
}
