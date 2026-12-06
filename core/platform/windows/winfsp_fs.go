//go:build windows

package windows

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

// POSIX / FUSE 标准负错误码（与 cgofuse.ENOENT 等常量数值严格一致）。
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

// NativeAttr 表示与具体 cgo 类型解耦的 64 位文件元数据（Size 为 int64，天然支持 >4GB 超大文件）。
type NativeAttr struct {
	Mode    uint32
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
	randFile *os.File // 仅在发生非顺序随机偏移写入或 Truncate 时降级启用的稀疏临时文件
	curSize  int64
	closed   bool
}

// VFSFileSystem 将 core/vfs.VFS 的指定子挂载点（如 "/baidu"）适配为支持 64 位 >4GB 随机/顺序读写的本地用户态文件系统。
type VFSFileSystem struct {
	vfs      *vfs.VFS
	rootPath string
	readOnly bool

	fhSeq atomic.Uint64

	mu     sync.RWMutex
	reads  map[uint64]*openReadState
	writes map[uint64]*openWriteState
}

// NewVFSFileSystem 创建面向单个挂载子目录或全局根的原生 64 位文件系统桥。
func NewVFSFileSystem(v *vfs.VFS, subRoot string, readOnly bool) *VFSFileSystem {
	cleanRoot := cleanMountSubPath(subRoot)
	fs := &VFSFileSystem{
		vfs:      v,
		rootPath: cleanRoot,
		readOnly: readOnly,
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

// Getattr 查询文件或目录 64 位大小与权限位（若正在写入句柄中则返回实时缓冲大小）。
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
	return entryToAttr(ent, fs.readOnly), fuseOK
}

// ReadDir 列出目录下的全部子项及其 64 位属性。
func (fs *VFSFileSystem) ReadDir(relPath string) ([]driver.Entry, int) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	entries, err := fs.vfs.List(ctx, fs.fullVFSPath(relPath))
	if err != nil {
		return nil, mapVFSErrToErrno(err)
	}
	return entries, fuseOK
}

// Open 打开只读文件句柄（惰性延迟到首次 ReadAt 才请求远端下载流，避免 Explorer 探测属性时引发无效下载）。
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

// ReadAt 按 64 位偏移读取文件字节（完美支持 >4GB 视频拖动与顺序流复用）。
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

	// 若当前偏移与已打开流位置不连续（例如播放器直接拖动到 4.5GiB 处），立即关闭旧流并按新 64 位 Range 起点重开。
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
			if errors.Is(err, io.EOF) {
				rs.closeStreamLocked()
				break
			}
			rs.closeStreamLocked()
			if totalRead > 0 {
				return totalRead
			}
			return fuseEIO
		}
	}
	return totalRead
}

// Create 新建或截断打开一个可写文件句柄（支持 >4GB 大文件写入，不受 WebDAV 4GB 头限制）。
func (fs *VFSFileSystem) Create(relPath string) (uint64, int) {
	if fs.readOnly {
		return ^uint64(0), fuseEROFS
	}
	// 注意：VFS.OpenWrite 的上传回调在 Release()->Close() 时执行，因此 ctx 生命周期必须延续至 Release 完成。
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

// WriteAt 在 64 位偏移处写入数据：顺序写零额外拷贝直通 VFS.WriteHandle；随机偏移写自动切换本地 64 位稀疏文件缓冲。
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

	// 快速路径：顺序追加写入直接送入 VFS.WriteHandle（边写边算 MD5/SHA1/SHA256，支持 >4GB 流）。
	if ws.randFile == nil && offset == ws.curSize {
		n, err := ws.seqW.Write(data)
		ws.curSize += int64(n)
		if err != nil {
			return fuseEIO
		}
		return n
	}

	// 若出现乱序偏移写入，将已有顺序流取消并切换至随机读写临时文件。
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

// Truncate 调整文件 64 位长度（如大文件预分配空间 SetEndOfFile >4GB）。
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
		// 取消尚未写入数据的空顺序句柄并释放临时 .part 文件，改在 Release 时统一创建新句柄提交。
		if ws.wCancel != nil {
			ws.wCancel()
			ws.wCancel = nil
		}
		_ = ws.seqW.Close()
		ws.seqW = nil
	}
	rf, err := os.CreateTemp("", "rockpan-winfsp-rand-*.part")
	if err != nil {
		return err
	}
	ws.randFile = rf
	return nil
}

// Release 关闭文件句柄；若是写句柄则将完整数据流提交至远端网盘驱动。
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

// Rename 同挂载点内重命名或移动文件/目录。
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

func entryToAttr(ent driver.Entry, readOnly bool) NativeAttr {
	var mode uint32
	if ent.IsDir {
		if readOnly {
			mode = fuseModeDir | 0o555
		} else {
			mode = fuseModeDir | 0o755
		}
	} else {
		if readOnly {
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
