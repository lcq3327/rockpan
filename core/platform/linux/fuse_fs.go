package linux

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	stdpath "path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vfs"
)

// POSIX / FUSE 标准负错误码（与 Linux errno 及 cgofuse 常量严格对齐）。
const (
	fuseOK        = 0
	fuseEPERM     = -1
	fuseENOENT    = -2
	fuseEIO       = -5
	fuseEBADF     = -9
	fuseEACCES    = -13
	fuseEEXIST    = -17
	fuseENOTDIR   = -20
	fuseEISDIR    = -21
	fuseEINVAL    = -22
	fuseENOSPC    = -28
	fuseEROFS     = -30
	fuseENOSYS    = -38
	fuseModeDir   = 0o040000
	fuseModeReg   = 0o100000
	metaCallLimit = 30 * time.Second
)

// NativeAttr 表示与具体 cgo 类型解耦的 64 位 POSIX 文件属性（Size 为 int64，天然支持 >4GB 大文件）。
type NativeAttr struct {
	Mode    uint32
	UID     uint32
	GID     uint32
	Size    int64
	ModTime time.Time
	IsDir   bool
}

type openReadState struct {
	mu      sync.Mutex
	vfsPath string
	size    int64
	link    *driver.ResolvedLink
	stream  io.ReadCloser
	curOff  int64
	cancel  context.CancelFunc
}

func (r *openReadState) closeStreamLocked() {
	if r.stream != nil {
		_ = r.stream.Close()
		r.stream = nil
	}
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
}

type openWriteState struct {
	mu       sync.Mutex
	vfsPath  string
	seqW     *vfs.WriteHandle // 顺序流式直写句柄（单次落盘，零双份拷贝）
	wCancel  context.CancelFunc
	randFile *os.File // 仅在发生非顺序随机偏移写入或 Truncate 时启用的 64 位稀疏临时文件
	curSize  int64
	closed   bool
}

// VFSFileSystem 将 core/vfs.VFS 挂载路径映射为支持 >4GB 64 位顺序/随机读写的 POSIX 用户态文件系统。
type VFSFileSystem struct {
	vfs      *vfs.VFS
	rootPath string
	readOnly bool
	uid      uint32
	gid      uint32

	fhSeq atomic.Uint64

	mu     sync.RWMutex
	reads  map[uint64]*openReadState
	writes map[uint64]*openWriteState
}

// NewVFSFileSystem 创建面向单个挂载子目录或全局根的 Linux 64 位 FUSE 文件系统桥。
func NewVFSFileSystem(v *vfs.VFS, subRoot string, readOnly bool) *VFSFileSystem {
	uid := 0
	if u := os.Getuid(); u >= 0 {
		uid = u
	}
	gid := 0
	if g := os.Getgid(); g >= 0 {
		gid = g
	}
	fs := &VFSFileSystem{
		vfs:      v,
		rootPath: cleanMountSubPath(subRoot),
		readOnly: readOnly,
		uid:      uint32(uid),
		gid:      uint32(gid),
		reads:    make(map[uint64]*openReadState),
		writes:   make(map[uint64]*openWriteState),
	}
	fs.fhSeq.Store(100)
	return fs
}

func cleanMountSubPath(p string) string {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if s == "" || s == "/" {
		return "/"
	}
	return stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
}

func (fs *VFSFileSystem) fullVFSPath(rel string) string {
	cleanRel := cleanMountSubPath(rel)
	if fs.rootPath == "/" {
		return cleanRel
	}
	if cleanRel == "/" {
		return fs.rootPath
	}
	return stdpath.Join(fs.rootPath, strings.TrimPrefix(cleanRel, "/"))
}

// Getattr 查询文件或目录 64 位属性；若文件处于打开写入态则实时返回当前缓冲长度。
func (fs *VFSFileSystem) Getattr(relPath string, fh uint64) (NativeAttr, int) {
	if fh != 0 && fh != ^uint64(0) {
		fs.mu.RLock()
		ws, isW := fs.writes[fh]
		fs.mu.RUnlock()
		if isW {
			ws.mu.Lock()
			sz := ws.curSize
			ws.mu.Unlock()
			return NativeAttr{
				Mode:    fuseModeReg | 0o644,
				UID:     fs.uid,
				GID:     fs.gid,
				Size:    sz,
				ModTime: time.Now(),
				IsDir:   false,
			}, fuseOK
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), metaCallLimit)
	defer cancel()

	ent, err := fs.vfs.Stat(ctx, fs.fullVFSPath(relPath))
	if err != nil {
		return NativeAttr{}, mapVFSErrToErrno(err)
	}
	return fs.entryToAttr(ent), fuseOK
}

// ReadDir 列出目录下的全部子项。
func (fs *VFSFileSystem) ReadDir(relPath string) ([]driver.Entry, int) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	entries, err := fs.vfs.List(ctx, fs.fullVFSPath(relPath))
	if err != nil {
		return nil, mapVFSErrToErrno(err)
	}
	return entries, fuseOK
}

// Open 打开只读句柄（惰性延迟到首次 ReadAt 才请求远端直链/中继流）。
func (fs *VFSFileSystem) Open(relPath string) (uint64, int) {
	ctx, cancel := context.WithTimeout(context.Background(), metaCallLimit)
	defer cancel()

	target := fs.fullVFSPath(relPath)
	ent, err := fs.vfs.Stat(ctx, target)
	if err != nil {
		return ^uint64(0), mapVFSErrToErrno(err)
	}
	if ent.IsDir {
		return ^uint64(0), fuseEISDIR
	}

	fh := fs.fhSeq.Add(1)
	fs.mu.Lock()
	fs.reads[fh] = &openReadState{
		vfsPath: target,
		size:    ent.Size,
	}
	fs.mu.Unlock()
	return fh, fuseOK
}

// ReadAt 按 64 位偏移读取字节（支持 >4GB 超大视频任意位置拖动与连续顺序流复用）。
func (fs *VFSFileSystem) ReadAt(fh uint64, buf []byte, offset int64) int {
	if offset < 0 {
		return fuseEINVAL
	}
	if len(buf) == 0 {
		return 0
	}

	fs.mu.RLock()
	rs, ok := fs.reads[fh]
	fs.mu.RUnlock()
	if !ok {
		return fuseEBADF
	}

	rs.mu.Lock()
	defer rs.mu.Unlock()

	if offset >= rs.size {
		return 0
	}
	if rs.link == nil {
		metaCtx, metaCancel := context.WithTimeout(context.Background(), metaCallLimit)
		lk, _, err := fs.vfs.ResolveLink(metaCtx, rs.vfsPath, make(http.Header))
		metaCancel()
		if err != nil {
			return mapVFSErrToErrno(err)
		}
		rs.link = lk
		if lk.ContentLength > 0 {
			rs.size = lk.ContentLength
		}
	}

	if rs.stream == nil || rs.curOff != offset {
		rs.closeStreamLocked()
		streamCtx, streamCancel := context.WithCancel(context.Background())
		rc, err := rs.link.OpenRange(streamCtx, offset, -1)
		if err != nil {
			streamCancel()
			return mapVFSErrToErrno(err)
		}
		rs.stream = rc
		rs.cancel = streamCancel
		rs.curOff = offset
	}

	want := len(buf)
	if remain := rs.size - offset; int64(want) > remain {
		want = int(remain)
	}

	totalRead := 0
	for totalRead < want {
		n, err := rs.stream.Read(buf[totalRead:want])
		if n > 0 {
			totalRead += n
			rs.curOff += int64(n)
		}
		if err != nil {
			rs.closeStreamLocked()
			if errors.Is(err, io.EOF) {
				break
			}
			if totalRead > 0 {
				return totalRead
			}
			return fuseEIO
		}
	}
	return totalRead
}

// Create 创建或截断打开一个可写文件句柄（支持 >4GB 大文件流式写入）。
func (fs *VFSFileSystem) Create(relPath string) (uint64, int) {
	if fs.readOnly {
		return ^uint64(0), fuseEROFS
	}
	// VFS.OpenWrite 在 Release()->Close() 时执行最终网盘上传，ctx 必须存活至句柄关闭。
	writeCtx, writeCancel := context.WithCancel(context.Background())

	target := fs.fullVFSPath(relPath)
	wh, err := fs.vfs.OpenWrite(writeCtx, target)
	if err != nil {
		writeCancel()
		return ^uint64(0), mapVFSErrToErrno(err)
	}

	fh := fs.fhSeq.Add(1)
	fs.mu.Lock()
	fs.writes[fh] = &openWriteState{
		vfsPath: target,
		seqW:    wh,
		wCancel: writeCancel,
	}
	fs.mu.Unlock()
	return fh, fuseOK
}

// WriteAt 在 64 位偏移写入字节：顺序写直通 VFS.WriteHandle，非顺序写自动切换本地 64 位稀疏文件缓冲。
func (fs *VFSFileSystem) WriteAt(fh uint64, data []byte, offset int64) int {
	if fs.readOnly {
		return fuseEROFS
	}
	if offset < 0 {
		return fuseEINVAL
	}
	if len(data) == 0 {
		return 0
	}

	fs.mu.RLock()
	ws, ok := fs.writes[fh]
	fs.mu.RUnlock()
	if !ok {
		return fuseEBADF
	}

	ws.mu.Lock()
	defer ws.mu.Unlock()
	if ws.closed {
		return fuseEBADF
	}

	if ws.randFile == nil && offset == ws.curSize {
		n, err := ws.seqW.Write(data)
		ws.curSize += int64(n)
		if err != nil {
			return fuseEIO
		}
		return n
	}

	if err := fs.promoteToRandomFileLocked(ws); err != nil {
		return fuseEIO
	}
	n, err := ws.randFile.WriteAt(data, offset)
	if end := offset + int64(n); end > ws.curSize {
		ws.curSize = end
	}
	if err != nil {
		return fuseEIO
	}
	return n
}

// Truncate 调整文件 64 位长度。
func (fs *VFSFileSystem) Truncate(relPath string, size int64, fh uint64) int {
	if fs.readOnly {
		return fuseEROFS
	}
	if size < 0 {
		return fuseEINVAL
	}

	if fh != 0 && fh != ^uint64(0) {
		fs.mu.RLock()
		ws, ok := fs.writes[fh]
		fs.mu.RUnlock()
		if ok {
			ws.mu.Lock()
			defer ws.mu.Unlock()
			if size == 0 && ws.curSize == 0 && ws.randFile == nil {
				return fuseOK
			}
			if err := fs.promoteToRandomFileLocked(ws); err != nil {
				return fuseEIO
			}
			if err := ws.randFile.Truncate(size); err != nil {
				return fuseEIO
			}
			ws.curSize = size
			return fuseOK
		}
	}

	if size == 0 {
		newFH, rc := fs.Create(relPath)
		if rc != fuseOK {
			return rc
		}
		return fs.Release(newFH)
	}
	return fuseENOSYS
}

func (fs *VFSFileSystem) promoteToRandomFileLocked(ws *openWriteState) error {
	defer func() {
		if ws.wCancel != nil {
			ws.wCancel()
			ws.wCancel = nil
		}
	}()

	if ws.randFile != nil {
		return nil
	}
	if ws.curSize > 0 {
		return errors.New("cannot switch non-empty sequential stream without re-buffering")
	}
	if ws.seqW != nil {
		if ws.wCancel != nil {
			ws.wCancel()
			ws.wCancel = nil
		}
		_ = ws.seqW.Close()
		ws.seqW = nil
	}
	rf, err := os.CreateTemp("", "rockpan-fuse-rand-*.part")
	if err != nil {
		return err
	}
	ws.randFile = rf
	return nil
}

// Release 关闭句柄并在写句柄结束时提交完整数据流到远端驱动。
func (fs *VFSFileSystem) Release(fh uint64) int {
	fs.mu.Lock()
	rs, isR := fs.reads[fh]
	if isR {
		delete(fs.reads, fh)
	}
	ws, isW := fs.writes[fh]
	if isW {
		delete(fs.writes, fh)
	}
	fs.mu.Unlock()

	if isR && rs != nil {
		rs.mu.Lock()
		rs.closeStreamLocked()
		rs.mu.Unlock()
		return fuseOK
	}
	if !isW || ws == nil {
		return fuseOK
	}

	ws.mu.Lock()
	defer ws.mu.Unlock()
	if ws.closed {
		return fuseOK
	}
	ws.closed = true

	defer func() {
		if ws.wCancel != nil {
			ws.wCancel()
			ws.wCancel = nil
		}
	}()

	if ws.randFile != nil {
		rfPath := ws.randFile.Name()
		defer func() {
			_ = ws.randFile.Close()
			_ = os.Remove(rfPath)
		}()
		if _, err := ws.randFile.Seek(0, io.SeekStart); err != nil {
			return fuseEIO
		}
		wh, err := fs.vfs.OpenWrite(context.Background(), ws.vfsPath)
		if err != nil {
			return mapVFSErrToErrno(err)
		}
		if _, err := io.Copy(wh, io.LimitReader(ws.randFile, ws.curSize)); err != nil {
			_ = wh.Close()
			return fuseEIO
		}
		if err := wh.Close(); err != nil {
			return mapVFSErrToErrno(err)
		}
		return fuseOK
	}

	if ws.seqW != nil {
		if err := ws.seqW.Close(); err != nil {
			return mapVFSErrToErrno(err)
		}
	}
	return fuseOK
}

// Mkdir 创建目录。
func (fs *VFSFileSystem) Mkdir(relPath string) int {
	if fs.readOnly {
		return fuseEROFS
	}
	ctx, cancel := context.WithTimeout(context.Background(), metaCallLimit)
	defer cancel()
	if err := fs.vfs.MakeDir(ctx, fs.fullVFSPath(relPath)); err != nil {
		return mapVFSErrToErrno(err)
	}
	return fuseOK
}

// Remove 删除文件或空目录。
func (fs *VFSFileSystem) Remove(relPath string) int {
	if fs.readOnly {
		return fuseEROFS
	}
	ctx, cancel := context.WithTimeout(context.Background(), metaCallLimit)
	defer cancel()
	if err := fs.vfs.Remove(ctx, fs.fullVFSPath(relPath)); err != nil {
		return mapVFSErrToErrno(err)
	}
	return fuseOK
}

// Rename 在挂载点内重命名或移动文件/目录。
func (fs *VFSFileSystem) Rename(oldRel, newRel string) int {
	if fs.readOnly {
		return fuseEROFS
	}
	ctx, cancel := context.WithTimeout(context.Background(), metaCallLimit)
	defer cancel()
	if err := fs.vfs.MoveOrRename(ctx, fs.fullVFSPath(oldRel), fs.fullVFSPath(newRel)); err != nil {
		return mapVFSErrToErrno(err)
	}
	return fuseOK
}

func (fs *VFSFileSystem) entryToAttr(ent driver.Entry) NativeAttr {
	var mode uint32
	if ent.IsDir {
		if fs.readOnly {
			mode = fuseModeDir | 0o555
		} else {
			mode = fuseModeDir | 0o755
		}
	} else {
		if fs.readOnly {
			mode = fuseModeReg | 0o444
		} else {
			mode = fuseModeReg | 0o644
		}
	}
	mt := ent.ModTime
	if mt.IsZero() {
		mt = time.Now()
	}
	return NativeAttr{
		Mode:    mode,
		UID:     fs.uid,
		GID:     fs.gid,
		Size:    ent.Size,
		ModTime: mt,
		IsDir:   ent.IsDir,
	}
}

func mapVFSErrToErrno(err error) int {
	if err == nil {
		return fuseOK
	}
	switch {
	case errors.Is(err, errs.ErrNotFound):
		return fuseENOENT
	case errors.Is(err, errs.ErrAlreadyExists):
		return fuseEEXIST
	case errors.Is(err, errs.ErrPermission):
		return fuseEACCES
	case errors.Is(err, errs.ErrIsDir):
		return fuseEISDIR
	case errors.Is(err, errs.ErrNotDir):
		return fuseENOTDIR
	case errors.Is(err, errs.ErrQuotaExceeded):
		return fuseENOSPC
	case errors.Is(err, errs.ErrNotSupported):
		return fuseENOSYS
	default:
		return fuseEIO
	}
}
