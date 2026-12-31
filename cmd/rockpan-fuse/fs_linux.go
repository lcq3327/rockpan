//go:build linux || android

package main

import (
	"context"
	"errors"
	"io"
	"os"
	stdpath "path"
	"sync"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

const virtualNoMediaName = ".nomedia"

type rockpanFSState struct {
	dav     *DAVClient
	stage   *StageManager
	noMedia bool
	uid     uint32
	gid     uint32
	attrTTL time.Duration
}

type rockpanNode struct {
	fs.Inode
	st      *rockpanFSState
	vfsPath string
	isRoot  bool
}

var (
	_ fs.NodeGetattrer = (*rockpanNode)(nil)
	_ fs.NodeLookuper  = (*rockpanNode)(nil)
	_ fs.NodeReaddirer = (*rockpanNode)(nil)
	_ fs.NodeOpener    = (*rockpanNode)(nil)
	_ fs.NodeCreater   = (*rockpanNode)(nil)
	_ fs.NodeMkdirer   = (*rockpanNode)(nil)
	_ fs.NodeUnlinker  = (*rockpanNode)(nil)
	_ fs.NodeRmdirer   = (*rockpanNode)(nil)
	_ fs.NodeRenamer   = (*rockpanNode)(nil)
	_ fs.NodeSetattrer = (*rockpanNode)(nil)
	_ fs.NodeStatfser  = (*rockpanNode)(nil)
)

func mapErrToErrno(err error) syscall.Errno {
	if err == nil {
		return fs.OK
	}
	switch {
	case errors.Is(err, errDAVNotFound), errors.Is(err, os.ErrNotExist):
		return syscall.ENOENT
	case errors.Is(err, errDAVPermission), errors.Is(err, os.ErrPermission):
		return syscall.EACCES
	case errors.Is(err, errDAVExists), errors.Is(err, os.ErrExist):
		return syscall.EEXIST
	case errors.Is(err, errDAVIsDir):
		return syscall.EISDIR
	default:
		return syscall.EIO
	}
}

func (n *rockpanNode) fillAttr(out *fuse.Attr, isDir bool, size int64, modTime time.Time) {
	if modTime.IsZero() {
		modTime = time.Now()
	}
	out.Uid = n.st.uid
	out.Gid = n.st.gid
	out.Size = uint64(size)
	if isDir {
		out.Mode = fuse.S_IFDIR | 0o777
		out.Nlink = 2
	} else {
		out.Mode = fuse.S_IFREG | 0o666
		out.Nlink = 1
	}
	sec := uint64(modTime.Unix())
	nsec := uint32(modTime.Nanosecond())
	out.Atime = sec
	out.Atimensec = nsec
	out.Mtime = sec
	out.Mtimensec = nsec
	out.Ctime = sec
	out.Ctimensec = nsec
}

func (n *rockpanNode) isVirtualNoMedia() bool {
	return n.st.noMedia && n.vfsPath == "/"+virtualNoMediaName
}

func (n *rockpanNode) Statfs(_ context.Context, out *fuse.StatfsOut) syscall.Errno {
	const blockSize = uint32(4096)
	const totalBlocks = uint64(1024 * 1024 * 1024) // 回报 4 TiB 虚拟空间避免文件管理器拦截大文件写入
	out.Bsize = blockSize
	out.Frsize = blockSize
	out.Blocks = totalBlocks
	out.Bfree = totalBlocks / 2
	out.Bavail = totalBlocks / 2
	out.NameLen = 255
	return fs.OK
}

func (n *rockpanNode) Getattr(ctx context.Context, fh fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	if n.isRoot {
		n.fillAttr(&out.Attr, true, 0, time.Now())
		out.SetTimeout(n.st.attrTTL)
		return fs.OK
	}
	if n.isVirtualNoMedia() {
		n.fillAttr(&out.Attr, false, 0, time.Now())
		out.Mode = fuse.S_IFREG | 0o444
		out.SetTimeout(n.st.attrTTL)
		return fs.OK
	}
	if wf, ok := fh.(*rockpanWriteHandle); ok {
		sz, mt := wf.statSize()
		n.fillAttr(&out.Attr, false, sz, mt)
		return fs.OK
	}
	if _, sz, mt, ok := n.st.stage.LookupOverlay(n.vfsPath); ok {
		n.fillAttr(&out.Attr, false, sz, mt)
		return fs.OK
	}
	ent, err := n.st.dav.Stat(ctx, n.vfsPath)
	if err != nil {
		return mapErrToErrno(err)
	}
	n.fillAttr(&out.Attr, ent.IsDir, ent.Size, ent.ModTime)
	out.SetTimeout(n.st.attrTTL)
	return fs.OK
}

func (n *rockpanNode) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	if n.isRoot && n.st.noMedia && name == virtualNoMediaName {
		child := &rockpanNode{st: n.st, vfsPath: "/" + virtualNoMediaName}
		n.fillAttr(&out.Attr, false, 0, time.Now())
		out.Mode = fuse.S_IFREG | 0o444
		out.SetEntryTimeout(n.st.attrTTL)
		out.SetAttrTimeout(n.st.attrTTL)
		return n.NewInode(ctx, child, fs.StableAttr{Mode: fuse.S_IFREG}), fs.OK
	}

	childPath := normalizeVFSPath(stdpath.Join(n.vfsPath, name))
	if _, sz, mt, ok := n.st.stage.LookupOverlay(childPath); ok {
		child := &rockpanNode{st: n.st, vfsPath: childPath}
		n.fillAttr(&out.Attr, false, sz, mt)
		return n.NewInode(ctx, child, fs.StableAttr{Mode: fuse.S_IFREG}), fs.OK
	}

	ent, err := n.st.dav.Stat(ctx, childPath)
	if err != nil {
		return nil, mapErrToErrno(err)
	}
	mode := uint32(fuse.S_IFREG)
	if ent.IsDir {
		mode = fuse.S_IFDIR
	}
	child := &rockpanNode{st: n.st, vfsPath: childPath}
	n.fillAttr(&out.Attr, ent.IsDir, ent.Size, ent.ModTime)
	out.SetEntryTimeout(n.st.attrTTL)
	out.SetAttrTimeout(n.st.attrTTL)
	return n.NewInode(ctx, child, fs.StableAttr{Mode: mode}), fs.OK
}

func (n *rockpanNode) Readdir(ctx context.Context) (fs.DirStream, syscall.Errno) {
	ents, err := n.st.dav.ListDir(ctx, n.vfsPath)
	if err != nil {
		return nil, mapErrToErrno(err)
	}
	seen := make(map[string]bool, len(ents)+1)
	items := make([]fuse.DirEntry, 0, len(ents)+1)
	for _, e := range ents {
		if e.Name == "" || e.Name == "." || e.Name == ".." {
			continue
		}
		seen[e.Name] = true
		mode := uint32(fuse.S_IFREG)
		if e.IsDir {
			mode = fuse.S_IFDIR
		}
		items = append(items, fuse.DirEntry{Name: e.Name, Mode: mode})
	}
	if n.isRoot && n.st.noMedia && !seen[virtualNoMediaName] {
		items = append(items, fuse.DirEntry{Name: virtualNoMediaName, Mode: fuse.S_IFREG})
	}
	return fs.NewListDirStream(items), fs.OK
}

func (n *rockpanNode) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	if n.isVirtualNoMedia() {
		if flags&(syscall.O_WRONLY|syscall.O_RDWR|syscall.O_TRUNC) != 0 {
			return nil, 0, syscall.EACCES
		}
		return &rockpanMemReadHandle{}, fuse.FOPEN_KEEP_CACHE, fs.OK
	}

	accMode := flags & syscall.O_ACCMODE
	wantWrite := accMode == syscall.O_WRONLY || accMode == syscall.O_RDWR || flags&syscall.O_TRUNC != 0
	if wantWrite {
		truncate := flags&syscall.O_TRUNC != 0
		stagePath, f, existed, err := n.st.stage.OpenOverlayForWrite(n.vfsPath, truncate)
		if err != nil {
			return nil, 0, mapErrToErrno(err)
		}
		if !existed {
			stagePath, f, err = n.st.stage.CreateStageFile(n.vfsPath)
			if err != nil {
				return nil, 0, mapErrToErrno(err)
			}
			// 若非截断打开既有远端文件，先拉取旧内容至暂存文件以支持局部改写。
			if !truncate {
				if ent, sErr := n.st.dav.Stat(ctx, n.vfsPath); sErr == nil && !ent.IsDir && ent.Size > 0 {
					buf := make([]byte, 256*1024)
					var off int64
					for off < ent.Size {
						nr, rErr := n.st.dav.ReadAt(ctx, n.vfsPath, ent.Size, ent.ModTime, buf, off)
						if nr > 0 {
							if _, wErr := f.WriteAt(buf[:nr], off); wErr != nil {
								_ = f.Close()
								return nil, 0, syscall.EIO
							}
							off += int64(nr)
						}
						if rErr != nil {
							break
						}
					}
				}
			}
		}
		return &rockpanWriteHandle{st: n.st, vfsPath: n.vfsPath, stageFile: stagePath, f: f}, 0, fs.OK
	}

	if stagePath, _, _, ok := n.st.stage.LookupOverlay(n.vfsPath); ok {
		f, err := os.Open(stagePath)
		if err != nil {
			return nil, 0, mapErrToErrno(err)
		}
		return &rockpanLocalReadHandle{f: f}, fuse.FOPEN_DIRECT_IO, fs.OK
	}

	ent, err := n.st.dav.Stat(ctx, n.vfsPath)
	if err != nil {
		return nil, 0, mapErrToErrno(err)
	}
	return &rockpanDAVReadHandle{st: n.st, vfsPath: n.vfsPath, size: ent.Size, modTime: ent.ModTime}, 0, fs.OK
}

func (n *rockpanNode) Create(ctx context.Context, name string, flags uint32, _ uint32, out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	if n.isRoot && n.st.noMedia && name == virtualNoMediaName {
		return nil, nil, 0, syscall.EACCES
	}
	childPath := normalizeVFSPath(stdpath.Join(n.vfsPath, name))
	stagePath, f, err := n.st.stage.CreateStageFile(childPath)
	if err != nil {
		return nil, nil, 0, mapErrToErrno(err)
	}
	child := &rockpanNode{st: n.st, vfsPath: childPath}
	n.fillAttr(&out.Attr, false, 0, time.Now())
	inode := n.NewInode(ctx, child, fs.StableAttr{Mode: fuse.S_IFREG})
	return inode, &rockpanWriteHandle{st: n.st, vfsPath: childPath, stageFile: stagePath, f: f}, 0, fs.OK
}

func (n *rockpanNode) Mkdir(ctx context.Context, name string, _ uint32, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	if n.isRoot && n.st.noMedia && name == virtualNoMediaName {
		return nil, syscall.EACCES
	}
	childPath := normalizeVFSPath(stdpath.Join(n.vfsPath, name))
	if err := n.st.dav.Mkdir(ctx, childPath); err != nil {
		return nil, mapErrToErrno(err)
	}
	child := &rockpanNode{st: n.st, vfsPath: childPath}
	n.fillAttr(&out.Attr, true, 0, time.Now())
	return n.NewInode(ctx, child, fs.StableAttr{Mode: fuse.S_IFDIR}), fs.OK
}

func (n *rockpanNode) Unlink(ctx context.Context, name string) syscall.Errno {
	if n.isRoot && n.st.noMedia && name == virtualNoMediaName {
		return syscall.EACCES
	}
	childPath := normalizeVFSPath(stdpath.Join(n.vfsPath, name))
	_, _, _, hasOverlay := n.st.stage.LookupOverlay(childPath)
	n.st.stage.RemoveOverlay(childPath)
	err := n.st.dav.Remove(ctx, childPath)
	if errors.Is(err, errDAVNotFound) && hasOverlay {
		return fs.OK
	}
	return mapErrToErrno(err)
}

func (n *rockpanNode) Rmdir(ctx context.Context, name string) syscall.Errno {
	childPath := normalizeVFSPath(stdpath.Join(n.vfsPath, name))
	return mapErrToErrno(n.st.dav.Remove(ctx, childPath))
}

func (n *rockpanNode) Rename(ctx context.Context, name string, newParent fs.InodeEmbedder, newName string, _ uint32) syscall.Errno {
	if n.isRoot && n.st.noMedia && (name == virtualNoMediaName || newName == virtualNoMediaName) {
		return syscall.EACCES
	}
	dstNode, ok := newParent.(*rockpanNode)
	if !ok {
		return syscall.EINVAL
	}
	oldPath := normalizeVFSPath(stdpath.Join(n.vfsPath, name))
	newPath := normalizeVFSPath(stdpath.Join(dstNode.vfsPath, newName))
	if _, _, _, hasOverlay := n.st.stage.LookupOverlay(oldPath); hasOverlay {
		n.st.stage.RenameOverlay(oldPath, newPath)
		err := n.st.dav.Rename(ctx, oldPath, newPath)
		if errors.Is(err, errDAVNotFound) {
			return fs.OK
		}
		return mapErrToErrno(err)
	}
	return mapErrToErrno(n.st.dav.Rename(ctx, oldPath, newPath))
}

func (n *rockpanNode) Setattr(_ context.Context, fh fs.FileHandle, in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	if n.isVirtualNoMedia() {
		return syscall.EACCES
	}
	if sz, ok := in.GetSize(); ok {
		if wf, wOK := fh.(*rockpanWriteHandle); wOK {
			if errno := wf.truncate(int64(sz)); errno != fs.OK {
				return errno
			}
			curSz, curMt := wf.statSize()
			n.fillAttr(&out.Attr, false, curSz, curMt)
			return fs.OK
		}
		if stagePath, _, _, ovOK := n.st.stage.LookupOverlay(n.vfsPath); ovOK {
			if err := os.Truncate(stagePath, int64(sz)); err != nil {
				return mapErrToErrno(err)
			}
			n.fillAttr(&out.Attr, false, int64(sz), time.Now())
			return fs.OK
		}
	}
	n.fillAttr(&out.Attr, n.isRoot, 0, time.Now())
	return fs.OK
}

type rockpanMemReadHandle struct{}

func (h *rockpanMemReadHandle) Read(_ context.Context, _ []byte, _ int64) (fuse.ReadResult, syscall.Errno) {
	return fuse.ReadResultData(nil), fs.OK
}

type rockpanLocalReadHandle struct {
	f *os.File
}

func (h *rockpanLocalReadHandle) Read(_ context.Context, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	n, err := h.f.ReadAt(dest, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, syscall.EIO
	}
	return fuse.ReadResultData(dest[:n]), fs.OK
}

func (h *rockpanLocalReadHandle) Release(_ context.Context) syscall.Errno {
	_ = h.f.Close()
	return fs.OK
}

type rockpanDAVReadHandle struct {
	st      *rockpanFSState
	vfsPath string
	size    int64
	modTime time.Time
}

func (h *rockpanDAVReadHandle) Read(ctx context.Context, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	n, err := h.st.dav.ReadAt(ctx, h.vfsPath, h.size, h.modTime, dest, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, mapErrToErrno(err)
	}
	return fuse.ReadResultData(dest[:n]), fs.OK
}

type rockpanWriteHandle struct {
	st        *rockpanFSState
	vfsPath   string
	stageFile string

	mu        sync.Mutex
	f         *os.File
	dirty     bool
	committed bool
}

func (h *rockpanWriteHandle) statSize() (int64, time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.f != nil {
		if fi, err := h.f.Stat(); err == nil {
			return fi.Size(), fi.ModTime()
		}
	}
	if fi, err := os.Stat(h.stageFile); err == nil {
		return fi.Size(), fi.ModTime()
	}
	return 0, time.Now()
}

func (h *rockpanWriteHandle) Read(_ context.Context, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.f == nil {
		return nil, syscall.EBADF
	}
	n, err := h.f.ReadAt(dest, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, syscall.EIO
	}
	return fuse.ReadResultData(dest[:n]), fs.OK
}

func (h *rockpanWriteHandle) Write(_ context.Context, data []byte, off int64) (uint32, syscall.Errno) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.f == nil {
		return 0, syscall.EBADF
	}
	n, err := h.f.WriteAt(data, off)
	if err != nil {
		return 0, syscall.EIO
	}
	h.dirty = true
	h.committed = false
	return uint32(n), fs.OK
}

func (h *rockpanWriteHandle) truncate(size int64) syscall.Errno {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.f == nil {
		return syscall.EBADF
	}
	if err := h.f.Truncate(size); err != nil {
		return syscall.EIO
	}
	h.dirty = true
	h.committed = false
	return fs.OK
}

func (h *rockpanWriteHandle) Fsync(_ context.Context, _ uint32) syscall.Errno {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.f != nil {
		_ = h.f.Sync()
	}
	return fs.OK
}

func (h *rockpanWriteHandle) Flush(ctx context.Context) syscall.Errno {
	return h.commitIfNeeded(ctx)
}

func (h *rockpanWriteHandle) Release(ctx context.Context) syscall.Errno {
	rc := h.commitIfNeeded(ctx)
	h.mu.Lock()
	if h.f != nil {
		_ = h.f.Close()
		h.f = nil
	}
	h.mu.Unlock()
	return rc
}

func (h *rockpanWriteHandle) commitIfNeeded(ctx context.Context) syscall.Errno {
	h.mu.Lock()
	if h.committed {
		h.mu.Unlock()
		return fs.OK
	}
	if h.f != nil {
		_ = h.f.Sync()
	}
	h.committed = true
	h.mu.Unlock()

	_, err := h.st.stage.CommitOnClose(ctx, h.vfsPath, h.stageFile)
	if err != nil {
		return syscall.EIO
	}
	return fs.OK
}

func runFuseMount(cfg DaemonConfig, dav *DAVClient, stage *StageManager, sigCh <-chan os.Signal) error {
	if err := os.MkdirAll(cfg.MountPoint, 0o777); err != nil {
		return err
	}
	st := &rockpanFSState{
		dav:     dav,
		stage:   stage,
		noMedia: cfg.NoMedia,
		uid:     cfg.UID,
		gid:     cfg.GID,
		attrTTL: time.Duration(cfg.AttrTTLSec) * time.Second,
	}
	root := &rockpanNode{st: st, vfsPath: "/", isRoot: true}
	opts := &fs.Options{
		MountOptions: fuse.MountOptions{
			AllowOther:  true,
			DirectMount: true,
			FsName:      "rockpan",
			Name:        "rockpan",
			Options:     []string{"default_permissions"},
		},
	}
	srv, err := fs.Mount(cfg.MountPoint, root, opts)
	if err != nil {
		return err
	}
	go func() {
		<-sigCh
		_ = srv.Unmount()
	}()
	srv.Wait()
	stage.WaitAsync()
	return nil
}
