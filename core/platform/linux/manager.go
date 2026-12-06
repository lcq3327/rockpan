// Package linux 实现 Linux 平台环境预检（/dev/fuse 与 fusermount3）、/proc/mounts 崩溃残留挂载检测与自动卸载，
// 以及基于 cgofuse 的 >4GB 64 位原生 POSIX FUSE 挂载生命周期管理。
package linux

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	stdpath "path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/platform"
)

func init() {
	if runtime.GOOS == "linux" {
		platform.RegisterDefaultFactory(func() platform.Platform {
			return New()
		})
	}
}

// ProcMountEntry 表示从 /proc/mounts 解析出的单条系统挂载项。
type ProcMountEntry struct {
	Source     string
	MountPoint string
	FSType     string
	Options    string
}

// IsRockPanFUSE 判断该挂载记录是否由 RockPan 的 FUSE 后端创建。
func (e ProcMountEntry) IsRockPanFUSE() bool {
	if e.FSType == "fuse.rockpan" {
		return true
	}
	if strings.HasPrefix(e.FSType, "fuse") && (e.Source == "rockpan" || strings.HasPrefix(e.Source, "rockpan#")) {
		return true
	}
	return false
}

// Options 允许测试注入模拟路径与命令执行器，生产环境使用零值默认实现。
type Options struct {
	DevFusePath    string
	ProcMountsPath string
	LookPathFn     func(file string) (string, error)
	RunCmdFn       func(ctx context.Context, name string, args ...string) ([]byte, error)
	StatFn         func(path string) (os.FileInfo, error)
}

// Manager 管理 Linux 原生 FUSE 挂载生命周期与崩溃残留清理。
type Manager struct {
	opts       Options
	mu         sync.RWMutex
	active     map[string]platform.ActiveMount
	unmountFns map[string]func() error
}

// New 使用宿主机默认环境创建 Linux 挂载管理器。
func New() *Manager {
	return NewWithOptions(Options{})
}

// NewWithOptions 使用自定义探测参数创建 Linux 挂载管理器（便于跨平台单测）。
func NewWithOptions(opts Options) *Manager {
	if strings.TrimSpace(opts.DevFusePath) == "" {
		opts.DevFusePath = "/dev/fuse"
	}
	if strings.TrimSpace(opts.ProcMountsPath) == "" {
		opts.ProcMountsPath = "/proc/mounts"
	}
	if opts.LookPathFn == nil {
		opts.LookPathFn = exec.LookPath
	}
	if opts.RunCmdFn == nil {
		opts.RunCmdFn = defaultRunCmd
	}
	if opts.StatFn == nil {
		opts.StatFn = os.Stat
	}
	return &Manager{
		opts:       opts,
		active:     make(map[string]platform.ActiveMount),
		unmountFns: make(map[string]func() error),
	}
}

func defaultRunCmd(ctx context.Context, name string, args ...string) ([]byte, error) {
	runCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		runCtx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(runCtx, name, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.Bytes(), err
}

// ParseProcMounts 解析 Linux /proc/mounts 内容并还原八进制转义路径（如 \040 空格）。
func ParseProcMounts(content string) []ProcMountEntry {
	lines := strings.Split(content, "\n")
	out := make([]ProcMountEntry, 0, len(lines))
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		out = append(out, ProcMountEntry{
			Source:     unescapeMountField(fields[0]),
			MountPoint: cleanPosixAbs(unescapeMountField(fields[1])),
			FSType:     unescapeMountField(fields[2]),
			Options:    fields[3],
		})
	}
	return out
}

func unescapeMountField(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			oct := s[i+1 : i+4]
			if v, err := strconv.ParseUint(oct, 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		if s[i] == '\\' && i+1 < len(s) && s[i+1] == '\\' {
			b.WriteByte('\\')
			i++
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// DetectStaleMounts 扫描 /proc/mounts 中不属于当前活动会话且处于僵尸或遗留状态的 RockPan FUSE 挂载点。
func (m *Manager) DetectStaleMounts() ([]string, error) {
	data, err := os.ReadFile(m.opts.ProcMountsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	entries := ParseProcMounts(string(data))

	m.mu.RLock()
	activeSet := make(map[string]struct{}, len(m.active))
	for mp := range m.active {
		activeSet[mp] = struct{}{}
	}
	m.mu.RUnlock()

	var stale []string
	seen := make(map[string]struct{})
	for _, e := range entries {
		if !e.IsRockPanFUSE() {
			continue
		}
		if _, isActive := activeSet[e.MountPoint]; isActive {
			continue
		}
		if _, dup := seen[e.MountPoint]; dup {
			continue
		}
		// 若 Stat 报 ENOTCONN（Transport endpoint is not connected）或不属于当前唯一守护进程活动表，标记为残留。
		_, statErr := m.opts.StatFn(e.MountPoint)
		if statErr == nil || isENOTCONN(statErr) || errors.Is(statErr, os.ErrPermission) {
			seen[e.MountPoint] = struct{}{}
			stale = append(stale, e.MountPoint)
		}
	}
	sort.Strings(stale)
	return stale, nil
}

func isENOTCONN(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ENOTCONN) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "transport endpoint is not connected") || strings.Contains(msg, "socket is not connected")
}

// CleanupStaleMounts 自动对检测到的崩溃残留 RockPan FUSE 挂载点执行惰性强制卸载（fusermount3 -uz）。
func (m *Manager) CleanupStaleMounts(ctx context.Context) ([]string, error) {
	stale, err := m.DetectStaleMounts()
	if err != nil {
		return nil, err
	}
	var cleaned []string
	var firstErr error
	for _, mp := range stale {
		if uErr := m.lazyForceUnmount(ctx, mp); uErr != nil {
			if firstErr == nil {
				firstErr = uErr
			}
			continue
		}
		cleaned = append(cleaned, mp)
	}
	return cleaned, firstErr
}

func (m *Manager) resolveFusermountBin() (string, bool) {
	for _, candidate := range []string{"fusermount3", "fusermount"} {
		if p, err := m.opts.LookPathFn(candidate); err == nil && p != "" {
			return p, true
		}
	}
	return "", false
}

func (m *Manager) lazyForceUnmount(ctx context.Context, mountPoint string) error {
	if bin, ok := m.resolveFusermountBin(); ok {
		if out, err := m.opts.RunCmdFn(ctx, bin, "-uz", mountPoint); err == nil {
			return nil
		} else if !strings.Contains(strings.ToLower(string(out)), "not found") && !strings.Contains(strings.ToLower(string(out)), "not mounted") {
			// 若 fusermount 失败且非“已卸载”，继续尝试 umount -l 兜底。
			if umountBin, uErr := m.opts.LookPathFn("umount"); uErr == nil && umountBin != "" {
				if _, runErr := m.opts.RunCmdFn(ctx, umountBin, "-l", mountPoint); runErr == nil {
					return nil
				}
			}
			return fmt.Errorf("卸载残留挂载点 %s 失败: %w (%s)", mountPoint, err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	if umountBin, uErr := m.opts.LookPathFn("umount"); uErr == nil && umountBin != "" {
		if out, err := m.opts.RunCmdFn(ctx, umountBin, "-l", mountPoint); err != nil {
			return fmt.Errorf("umount -l %s 失败: %w (%s)", mountPoint, err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	return errs.WrapWithDetail(errs.ErrNotSupported, "linux", "unmount", "missing_fusermount", "系统未找到 fusermount3 / fusermount / umount 工具", nil)
}

// PreflightCheck 执行只读 Linux 环境诊断（/dev/fuse、fusermount3、cgo 原生后端就绪度与残留挂载检测）。
func (m *Manager) PreflightCheck(_ context.Context) (platform.PreflightReport, error) {
	items := make([]platform.PreflightItem, 0, 4)

	// 1. /dev/fuse 设备检测
	devFuseOK := false
	if st, err := m.opts.StatFn(m.opts.DevFusePath); err == nil && !st.IsDir() {
		devFuseOK = true
		items = append(items, platform.PreflightItem{
			Key:         "dev_fuse",
			Title:       "/dev/fuse 内核设备",
			Status:      platform.StatusOK,
			Current:     m.opts.DevFusePath + " 已就绪",
			Recommended: "字符设备存在且可访问",
			Message:     "内核 FUSE 设备可用（容器环境需映射 --device /dev/fuse --cap-add SYS_ADMIN）",
		})
	} else {
		items = append(items, platform.PreflightItem{
			Key:         "dev_fuse",
			Title:       "/dev/fuse 内核设备",
			Status:      platform.StatusWarn,
			Current:     "未检测到 " + m.opts.DevFusePath,
			Recommended: "加载 fuse 内核模块或映射 /dev/fuse",
			Message:     "未检测到 /dev/fuse，仍可直接使用内置本机鉴权 WebDAV 网关（127.0.0.1:8730）",
		})
	}

	// 2. fusermount3 / fusermount 用户态工具检测
	fuserBin, fuserOK := m.resolveFusermountBin()
	if fuserOK {
		items = append(items, platform.PreflightItem{
			Key:         "fusermount",
			Title:       "FUSE 用户态挂载工具",
			Status:      platform.StatusOK,
			Current:     fuserBin,
			Recommended: "fusermount3 或 fusermount",
			Message:     "已检测到用户态卸载与挂载辅助工具",
		})
	} else {
		items = append(items, platform.PreflightItem{
			Key:         "fusermount",
			Title:       "FUSE 用户态挂载工具",
			Status:      platform.StatusWarn,
			Current:     "未安装",
			Recommended: "apt install fuse3 / apk add fuse3",
			Message:     "未安装 fuse3 工具包，建议安装以支持非特权 FUSE 挂载与崩溃残留清理",
		})
	}

	// 3. 二进制原生 FUSE 编译能力检查
	cgoFuseOK := nativeFUSESupported()
	if cgoFuseOK {
		items = append(items, platform.PreflightItem{
			Key:         "fuse_driver_build",
			Title:       "原生 FUSE >4GB 桥接引擎",
			Status:      platform.StatusOK,
			Current:     "cgo + fuse 已启用",
			Recommended: "启用原生 64 位 FUSE",
			Message:     "支持 >4GB 大文件流式直写与任意偏移拖动播放",
		})
	} else {
		items = append(items, platform.PreflightItem{
			Key:         "fuse_driver_build",
			Title:       "原生 FUSE >4GB 桥接引擎",
			Status:      platform.StatusInfo,
			Current:     "CGO_ENABLED=0 纯静态模式",
			Recommended: "WebDAV 网关就绪（需原生挂载可编译 -tags fuse）",
			Message:     "当前为纯静态可移植构建，内置鉴权 WebDAV 网关可立即可用；如需直挂 /dev/fuse 请使用 CGO_ENABLED=1 -tags fuse 构建",
		})
	}

	// 4. 崩溃残留挂载点检查
	if stale, err := m.DetectStaleMounts(); err == nil && len(stale) > 0 {
		items = append(items, platform.PreflightItem{
			Key:         "stale_mounts",
			Title:       "异常退出残留挂载点",
			Status:      platform.StatusWarn,
			Current:     strings.Join(stale, ", "),
			Recommended: "无残留挂载",
			Message:     "检测到上次异常退出遗留的 FUSE 挂载点，可传 --cleanup-stale 或执行 fusermount3 -uz 自动清理",
		})
	}

	fuseReady := devFuseOK && fuserOK && cgoFuseOK
	backend := platform.BackendWebDAV
	if fuseReady {
		backend = platform.BackendFUSE
	}

	return platform.PreflightReport{
		OS:         "linux",
		Ready:      true,
		Backend:    backend,
		FUSEReady:  fuseReady,
		IsElevated: os.Geteuid() == 0,
		Items:      items,
	}, nil
}

// AvailableDriveLetters 在 Linux 下返回推荐的本地挂载目录候选路径。
func (m *Manager) AvailableDriveLetters() ([]string, error) {
	candidates := []string{"/mnt/rockpan"}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" && home != "/" {
		candidates = append([]string{filepath.ToSlash(filepath.Join(home, "RockPan"))}, candidates...)
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(candidates))
	for _, c := range candidates {
		if _, busy := m.active[c]; !busy {
			out = append(out, c)
		}
	}
	return out, nil
}

// NormalizeMountPoint 校验并规范化 Linux 挂载目录绝对路径，拦截危险系统根目录。
func NormalizeMountPoint(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, "linux", "normalize_mountpoint", "empty_mountpoint", "Linux 挂载目录路径不能为空（例如 /mnt/rockpan）", nil)
	}
	if !strings.HasPrefix(trimmed, "/") {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, "linux", "normalize_mountpoint", "relative_mountpoint", "Linux 挂载目录必须是以 / 开头的绝对路径", nil)
	}
	clean := cleanPosixAbs(trimmed)
	forbidden := map[string]bool{
		"/": true, "/bin": true, "/boot": true, "/dev": true, "/etc": true,
		"/lib": true, "/lib64": true, "/proc": true, "/root": true, "/run": true,
		"/sbin": true, "/sys": true, "/tmp": true, "/usr": true, "/var": true,
	}
	if forbidden[clean] {
		return "", errs.WrapWithDetail(errs.ErrPermission, "linux", "normalize_mountpoint", "forbidden_system_dir", fmt.Sprintf("禁止直接挂载在系统关键目录 %s，请使用子目录（如 /mnt/rockpan）", clean), nil)
	}
	return clean, nil
}

func cleanPosixAbs(p string) string {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if s == "" || s == "/" {
		return "/"
	}
	return stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
}

// Mount 将 VFS 路径挂载到指定 Linux 本地目录（原生 FUSE）。
func (m *Manager) Mount(ctx context.Context, req platform.MountRequest) (platform.ActiveMount, error) {
	rawTarget := strings.TrimSpace(req.MountPoint)
	if rawTarget == "" {
		rawTarget = strings.TrimSpace(req.Letter)
	}
	mp, err := NormalizeMountPoint(rawTarget)
	if err != nil {
		return platform.ActiveMount{}, err
	}

	m.mu.RLock()
	_, already := m.active[mp]
	m.mu.RUnlock()
	if already {
		return platform.ActiveMount{}, errs.WrapWithDetail(errs.ErrAlreadyExists, "linux", "mount", "mountpoint_in_use", fmt.Sprintf("挂载目录 %s 已处于活动挂载中", mp), nil)
	}

	if req.PreferredBackend == platform.BackendWebDAV {
		return platform.ActiveMount{}, errs.WrapWithDetail(errs.ErrNotSupported, "linux", "mount", "webdav_manual_mount", "Linux WebDAV 模式请直接通过 davfs2 / 文件管理器访问网关地址", nil)
	}

	// 若目标目录存在上次崩溃残留的 ENOTCONN 僵尸态，先自动卸载恢复再创建目录。
	if _, statErr := m.opts.StatFn(mp); isENOTCONN(statErr) {
		_ = m.lazyForceUnmount(ctx, mp)
	}
	if runtime.GOOS == "linux" {
		if mkErr := os.MkdirAll(mp, 0o755); mkErr != nil {
			return platform.ActiveMount{}, errs.WrapWithDetail(errs.ErrPermission, "linux", "mount", "mkdir_failed", fmt.Sprintf("创建挂载点目录 %s 失败", mp), mkErr)
		}
	}

	unmountFn, err := startFUSEMount(ctx, m, mp, req)
	if err != nil {
		return platform.ActiveMount{}, err
	}

	vfsSub := cleanMountSubPath(req.VFSPath)
	act := platform.ActiveMount{
		MountID:    req.MountID,
		Letter:     mp,
		MountPoint: mp,
		Backend:    platform.BackendFUSE,
		RemoteUNC:  "fuse.rockpan:" + vfsSub,
		VFSPath:    vfsSub,
		MountedAt:  time.Now().Unix(),
	}
	m.mu.Lock()
	m.active[mp] = act
	m.unmountFns[mp] = unmountFn
	m.mu.Unlock()
	return act, nil
}

// Unmount 卸载指定 Linux 挂载目录；若进程内宿主卸载失败则自动使用 fusermount3 -uz 兜底。
func (m *Manager) Unmount(ctx context.Context, rawTarget string) error {
	mp, err := NormalizeMountPoint(rawTarget)
	if err != nil {
		return err
	}
	m.mu.Lock()
	unmountFn := m.unmountFns[mp]
	delete(m.unmountFns, mp)
	delete(m.active, mp)
	m.mu.Unlock()

	if unmountFn != nil {
		if uErr := unmountFn(); uErr == nil {
			return nil
		}
	}
	return m.lazyForceUnmount(ctx, mp)
}

// UnmountAll 在收到退出信号时干净卸载本进程创建的全部 FUSE 挂载点。
func (m *Manager) UnmountAll(ctx context.Context) error {
	m.mu.RLock()
	targets := make([]string, 0, len(m.active))
	for mp := range m.active {
		targets = append(targets, mp)
	}
	m.mu.RUnlock()

	var firstErr error
	for _, mp := range targets {
		if err := m.Unmount(ctx, mp); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// ListActiveMounts 返回按挂载路径字典序排列的活动挂载项。
func (m *Manager) ListActiveMounts() []platform.ActiveMount {
	m.mu.RLock()
	out := make([]platform.ActiveMount, 0, len(m.active))
	for _, a := range m.active {
		out = append(out, a)
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].MountPoint < out[j].MountPoint })
	return out
}
