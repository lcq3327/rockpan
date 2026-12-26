//go:build linux && cgo && fuse

package linux

import (
	"context"
	"fmt"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/winfsp/cgofuse/fuse"
)

func nativeFUSESupported() bool {
	return true
}

type cgofuseHostAdapter struct {
	fuse.FileSystemBase
	core *VFSFileSystem
}

var _ fuse.FileSystemInterface = (*cgofuseHostAdapter)(nil)

func (a *cgofuseHostAdapter) Statfs(_ string, stat *fuse.Statfs_t) int {
	const blockSize = 4096
	totalBytes, freeBytes := a.core.Statfs()
	blocks := totalBytes / blockSize
	if blocks == 0 {
		blocks = 1
	}
	freeBlocks := freeBytes / blockSize
	if freeBlocks > blocks {
		freeBlocks = blocks
	}
	stat.Bsize = blockSize
	stat.Frsize = blockSize
	stat.Blocks = blocks
	stat.Bfree = freeBlocks
	stat.Bavail = freeBlocks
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
		fillFuseStat(&st, a.core.entryToAttr(ent))
		if !fill(ent.Name, &st, 0) {
			break
		}
	}
	return fuseOK
}

func (a *cgofuseHostAdapter) Open(path string, flags int) (int, uint64) {
	accMode := flags & fuse.O_ACCMODE
	writable := accMode == fuse.O_WRONLY || accMode == fuse.O_RDWR
	truncate := flags&fuse.O_TRUNC != 0
	create := flags&fuse.O_CREAT != 0
	appendMode := flags&fuse.O_APPEND != 0
	fh, rc := a.core.OpenWithFlags(path, writable, truncate, create, appendMode)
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

func (a *cgofuseHostAdapter) Chmod(_ string, _ uint32) int            { return fuseOK }
func (a *cgofuseHostAdapter) Chown(_ string, _ uint32, _ uint32) int  { return fuseOK }
func (a *cgofuseHostAdapter) Utimens(_ string, _ []fuse.Timespec) int { return fuseOK }

func fillFuseStat(dst *fuse.Stat_t, src NativeAttr) {
	dst.Mode = src.Mode
	dst.Uid = src.UID
	dst.Gid = src.GID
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

func startFUSEMount(ctx context.Context, m *Manager, mountPoint string, req platform.MountRequest) (func() error, error) {
	if st, err := m.opts.StatFn(m.opts.DevFusePath); err != nil || st.IsDir() {
		return nil, errs.WrapWithDetail(
			errs.ErrNotSupported,
			"linux",
			"mount_fuse",
			"dev_fuse_missing",
			"未检测到 /dev/fuse 设备，无法启动原生 FUSE 挂载（Docker 请加 --device /dev/fuse --cap-add SYS_ADMIN）",
			err,
		)
	}
	if req.VFS == nil {
		return nil, errs.WrapWithDetail(errs.ErrNotSupported, "linux", "mount_fuse", "missing_vfs", "缺少 VFS 实例", nil)
	}

	adapter := &cgofuseHostAdapter{
		core: NewVFSFileSystem(req.VFS, req.VFSPath, req.ReadOnly),
	}
	host := fuse.NewFileSystemHost(adapter)
	host.SetCapReaddirPlus(true)

	opts := []string{
		"-o", "fsname=rockpan",
		"-o", "subtype=rockpan",
	}
	if req.ReadOnly {
		opts = append(opts, "-o", "ro")
	}

	errCh := make(chan error, 1)
	go func() {
		if ok := host.Mount(mountPoint, opts); !ok {
			errCh <- fmt.Errorf("FUSE FileSystemHost.Mount(%s) 返回失败", mountPoint)
		} else {
			errCh <- nil
		}
	}()

	readyTimer := time.NewTimer(300 * time.Millisecond)
	defer readyTimer.Stop()

	select {
	case err := <-errCh:
		if err != nil {
			return nil, errs.WrapWithDetail(errs.ErrNetwork, "linux", "mount_fuse", "host_mount_failed", err.Error(), err)
		}
	case <-ctx.Done():
		_ = host.Unmount()
		return nil, ctx.Err()
	case <-readyTimer.C:
	}

	return func() error {
		if ok := host.Unmount(); !ok {
			return m.lazyForceUnmount(context.Background(), mountPoint)
		}
		return nil
	}, nil
}
