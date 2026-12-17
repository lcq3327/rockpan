//go:build windows && (!cgo || winfsp)

package windows

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/winfsp/cgofuse/fuse"
)

type cgofuseHostAdapter struct {
	fuse.FileSystemBase
	core *VFSFileSystem
}

var _ fuse.FileSystemInterface = (*cgofuseHostAdapter)(nil)

func (a *cgofuseHostAdapter) Statfs(_ string, stat *fuse.Statfs_t) int {
	// 向 Windows 资源管理器报告充裕的 64 位虚拟容量（1 PiB），避免拷贝 >4GB 大文件前被容量预检拦截。
	const blockSize = 4096
	const totalBlocks = (1 << 50) / blockSize
	stat.Bsize = blockSize
	stat.Frsize = blockSize
	stat.Blocks = totalBlocks
	stat.Bfree = totalBlocks / 2
	stat.Bavail = totalBlocks / 2
	stat.Namemax = 255
	return fuseOK
}

func (a *cgofuseHostAdapter) Getattr(path string, stat *fuse.Stat_t, fh uint64) int {
	attr, rc := a.core.Getattr(path, fh)
	if rc != fuseOK {
		return rc
	}
	fillFuseStat(stat, attr)
	return fuseOK
}

func (a *cgofuseHostAdapter) Opendir(path string) (int, uint64) {
	attr, rc := a.core.Getattr(path, 0)
	if rc != fuseOK {
		return rc, ^uint64(0)
	}
	if !attr.IsDir {
		return fuseENOTDIR, ^uint64(0)
	}
	return fuseOK, 1
}

func (a *cgofuseHostAdapter) Readdir(path string, fill func(name string, stat *fuse.Stat_t, ofst int64) bool, _ int64, _ uint64) int {
	entries, rc := a.core.ReadDir(path)
	if rc != fuseOK {
		return rc
	}
	fill(".", nil, 0)
	fill("..", nil, 0)
	for _, ent := range entries {
		var st fuse.Stat_t
		fillFuseStat(&st, entryToAttr(ent, a.core.readOnly))
		if !fill(ent.Name, &st, 0) {
			break
		}
	}
	return fuseOK
}

func (a *cgofuseHostAdapter) Open(path string, flags int) (int, uint64) {
	if flags&(fuse.O_WRONLY|fuse.O_RDWR|fuse.O_CREAT|fuse.O_TRUNC) != 0 {
		fh, rc := a.core.Create(path)
		return rc, fh
	}
	fh, rc := a.core.Open(path)
	return rc, fh
}

func (a *cgofuseHostAdapter) Create(path string, _ int, _ uint32) (int, uint64) {
	fh, rc := a.core.Create(path)
	return rc, fh
}

func (a *cgofuseHostAdapter) Read(_ string, buff []byte, ofst int64, fh uint64) int {
	return a.core.ReadAt(fh, buff, ofst)
}

func (a *cgofuseHostAdapter) Write(_ string, buff []byte, ofst int64, fh uint64) int {
	return a.core.WriteAt(fh, buff, ofst)
}

func (a *cgofuseHostAdapter) Truncate(path string, size int64, fh uint64) int {
	return a.core.Truncate(path, size, fh)
}

func (a *cgofuseHostAdapter) Flush(_ string, _ uint64) int {
	return fuseOK
}

func (a *cgofuseHostAdapter) Release(_ string, fh uint64) int {
	return a.core.Release(fh)
}

func (a *cgofuseHostAdapter) Mkdir(path string, _ uint32) int {
	return a.core.Mkdir(path)
}

func (a *cgofuseHostAdapter) Unlink(path string) int {
	return a.core.Remove(path)
}

func (a *cgofuseHostAdapter) Rmdir(path string) int {
	return a.core.Remove(path)
}

func (a *cgofuseHostAdapter) Rename(oldpath string, newpath string) int {
	return a.core.Rename(oldpath, newpath)
}

func (a *cgofuseHostAdapter) Chmod(_ string, _ uint32) int { return fuseOK }
func (a *cgofuseHostAdapter) Chown(_ string, _ uint32, _ uint32) int {
	return fuseOK
}
func (a *cgofuseHostAdapter) Utimens(_ string, _ []fuse.Timespec) int { return fuseOK }

func fillFuseStat(dst *fuse.Stat_t, src NativeAttr) {
	dst.Mode = src.Mode
	dst.Size = src.Size
	ts := fuse.NewTimespec(src.ModTime)
	dst.Atim = ts
	dst.Mtim = ts
	dst.Ctim = ts
	dst.Birthtim = ts
	if src.IsDir {
		dst.Nlink = 2
	} else {
		dst.Nlink = 1
	}
}

// winfspCompiledIn 返回当前二进制是否已真正编入 WinFsp 运行后端。
func winfspCompiledIn() bool {
	return true
}

// startWinFspMount 在确认本机 winfsp-x64.dll 存在后启动 cgofuse.FileSystemHost 挂载本地盘符。
func startWinFspMount(ctx context.Context, letter string, req platform.MountRequest) (func() error, error) {
	// 安全红线：cgofuse 在缺少 winfsp DLL 时调用 Mount 会直接 ExitProcess，必须先由只读探测确认 DLL 存在！
	if ok, _ := detectWinFsp(); !ok {
		return nil, errs.WrapWithDetail(
			errs.ErrNotSupported,
			"windows",
			"mount_winfsp",
			"winfsp_not_installed",
			"当前系统未安装 WinFsp 驱动，无法启用 WinFsp 原生盘符后端",
			nil,
		)
	}
	if req.VFS == nil {
		return nil, errs.WrapWithDetail(errs.ErrNotSupported, "windows", "mount_winfsp", "missing_vfs", "缺少 VFS 实例", nil)
	}

	adapter := &cgofuseHostAdapter{
		core: NewVFSFileSystem(req.VFS, req.VFSPath, req.ReadOnly),
	}
	host := fuse.NewFileSystemHost(adapter)
	host.SetCapReaddirPlus(true)

	volName := strings.TrimSpace(req.VolumeName)
	if volName == "" {
		volName = "RockPan"
	}
	opts := []string{
		"-o", "uid=-1,gid=-1",
		"-o", "volname=" + volName,
		"--FileSystemName=RockPan",
	}
	if req.ReadOnly {
		opts = append(opts, "-o", "ro")
	}

	errCh := make(chan error, 1)
	go func() {
		if ok := host.Mount(letter, opts); !ok {
			errCh <- fmt.Errorf("WinFsp FileSystemHost.Mount(%s) 返回失败", letter)
		} else {
			errCh <- nil
		}
	}()

	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(80 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case err := <-errCh:
			if err != nil {
				return nil, errs.WrapWithDetail(errs.ErrNetwork, "windows", "mount_winfsp", "host_mount_failed", err.Error(), err)
			}
		case <-ctx.Done():
			_ = host.Unmount()
			return nil, ctx.Err()
		case <-deadline.C:
			_ = host.Unmount()
			return nil, errs.WrapWithDetail(errs.ErrNetwork, "windows", "mount_winfsp", "mount_timeout", "等待 WinFsp 盘符就绪超时", nil)
		case <-ticker.C:
			if _, statErr := os.Stat(letter + `\`); statErr == nil {
				return func() error {
					_ = host.Unmount()
					return nil
				}, nil
			}
		}
	}
}
