//go:build windows

package windows

import (
	"context"
	"errors"
	"io"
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

	fallbackStatfsTotal uint64 = 1 << 50 // 1 PiB 兜底容量，避免 >4GB 写入被预检拦截
	fallbackStatfsFree  uint64 = 1 << 49
	statfsCacheTTL             = 60 * time.Second
	hydrateBufSize             = 2 * 1024 * 1024
)

// NativeAttr 表示与具体 cgo 类型解耦的 64 位文件元数据（Size 为 int64，天然支持 >4GB 超大文件）。
type NativeAttr struct {
	Mode    uint32
	Size    int64
	ModTime time.Time
	IsDir   bool
}

type openReadState struct {
	vfsPath string
	reader  *vfs.CachedFileReader
}

type openWriteState struct {
	mu           sync.Mutex
	vfsPath      string
	seqW         *vfs.WriteHandle // 顺序流式直写句柄（单次落盘，零双份拷贝）
	wCancel      context.CancelFunc
	randFile     *os.File              // 仅在非顺序随机偏移写入、读写修改或 Truncate 时启用
	reader       *vfs.CachedFileReader // 用于 O_RDWR 未写前惰性读取及首次写入前拉取原内容
	existingSize int64
	curSize      int64
	hydrated     bool
	dirty        bool
	appendMode   bool
	closed       bool
}

// VFSFileSystem 将 core/vfs.VFS 的指定子挂载点（如 "/baidu"）适配为支持 64 位 >4GB 随机/顺序读写的本地用户态文件系统。
type VFSFileSystem struct {
	vfs      *vfs.VFS
	rootPath string
	readOnly bool

	fhSeq atomic.Uint64

	quotaMu      sync.Mutex
	quotaTotal   uint64
	quotaFree    uint64
	quotaExpires time.Time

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

// Statfs 返回带 60s 缓存的真实网盘配额（字节），若驱动未提供配额则回退 1 PiB 虚拟容量。
func (fs *VFSFileSystem) Statfs() (totalBytes, freeBytes uint64) {
	now := time.Now()
	fs.quotaMu.Lock()
	if fs.quotaTotal > 0 && now.Before(fs.quotaExpires) {
		t, f := fs.quotaTotal, fs.quotaFree
		fs.quotaMu.Unlock()
		return t, f
	}
	fs.quotaMu.Unlock()

	if fs.vfs != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		q, err := fs.vfs.Quota(ctx, fs.rootPath)
		cancel()
		if err == nil && q.Total > 0 {
			total := uint64(q.Total)
			var free uint64
			if q.Used < q.Total {
				free = uint64(q.Total - max(int64(0), q.Used))
			}
			fs.quotaMu.Lock()
			fs.quotaTotal = total
			fs.quotaFree = free
			fs.quotaExpires = time.Now().Add(statfsCacheTTL)
			fs.quotaMu.Unlock()
			return total, free
		}
	}
	return fallbackStatfsTotal, fallbackStatfsFree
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

// OpenWithFlags 按真实 POSIX 标志位安全打开只读/只写/读写/追加句柄：
// 绝不在缺少 O_TRUNC 时误截断已有文件，且未产生写入的 O_RDWR 句柄关闭时不触发无意义上传。
func (fs *VFSFileSystem) OpenWithFlags(relPath string, writable, truncate, createIfMissing, appendMode bool) (uint64, int) {
	target := fs.fullVFSPath(relPath)

	if !writable && !truncate && !createIfMissing {
		ctx, cancel := context.WithTimeout(context.Background(), metaCallLimit)
		ent, err := fs.vfs.Stat(ctx, target)
		cancel()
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
			reader:  fs.vfs.NewCachedFileReader(target, ent),
		}
		fs.mu.Unlock()
		return fh, fuseOK
	}

	if fs.readOnly {
		return ^uint64(0), fuseEROFS
	}

	if truncate {
		return fs.openTruncatedWrite(target, appendMode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), metaCallLimit)
	ent, err := fs.vfs.Stat(ctx, target)
	cancel()
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) && createIfMissing {
			return fs.openTruncatedWrite(target, appendMode)
		}
		return ^uint64(0), mapVFSErrToErrno(err)
	}
	if ent.IsDir {
		return ^uint64(0), fuseEISDIR
	}

	fh := fs.fhSeq.Add(1)
	fs.mu.Lock()
	fs.writes[fh] = &openWriteState{
		vfsPath:      target,
		reader:       fs.vfs.NewCachedFileReader(target, ent),
		existingSize: ent.Size,
		curSize:      ent.Size,
		hydrated:     false,
		dirty:        false,
		appendMode:   appendMode,
	}
	fs.mu.Unlock()
	return fh, fuseOK
}

func (fs *VFSFileSystem) openTruncatedWrite(target string, appendMode bool) (uint64, int) {
	// 注意：VFS.OpenWrite 的上传回调在 Release()->Close() 时执行，因此 ctx 生命周期必须延续至 Release 完成。
	writeCtx, writeCancel := context.WithCancel(context.Background())
	wh, err := fs.vfs.OpenWrite(writeCtx, target)
	if err != nil {
		writeCancel()
		return ^uint64(0), mapVFSErrToErrno(err)
	}
	fh := fs.fhSeq.Add(1)
	fs.mu.Lock()
	fs.writes[fh] = &openWriteState{
		vfsPath:    target,
		seqW:       wh,
		wCancel:    writeCancel,
		hydrated:   true,
		dirty:      true,
		appendMode: appendMode,
	}
	fs.mu.Unlock()
	return fh, fuseOK
}

// Open 打开只读文件句柄（惰性延迟到首次 ReadAt 才请求远端下载流，避免 Explorer 探测属性时引发无效下载）。
func (fs *VFSFileSystem) Open(relPath string) (uint64, int) {
	return fs.OpenWithFlags(relPath, false, false, false, false)
}

// ReadAt 按 64 位偏移读取文件字节（共享 2 MiB 分块 LRU 缓存、singleflight 去重与自动直链续期）。
func (fs *VFSFileSystem) ReadAt(fh uint64, buf []byte, offset int64) int {
	if offset < 0 {
		return fuseEINVAL
	}
	if len(buf) == 0 {
		return 0
	}

	fs.mu.RLock()
	rs, isR := fs.reads[fh]
	ws, isW := fs.writes[fh]
	fs.mu.RUnlock()

	if isR && rs != nil {
		n, err := rs.reader.ReadAt(context.Background(), buf, offset)
		if n > 0 {
			return n
		}
		if errors.Is(err, io.EOF) {
			return 0
		}
		return mapVFSErrToErrno(err)
	}

	if !isW || ws == nil {
		return fuseEBADF
	}

	ws.mu.Lock()
	defer ws.mu.Unlock()
	if ws.closed {
		return fuseEBADF
	}
	if offset >= ws.curSize {
		return 0
	}
	want := len(buf)
	if remain := ws.curSize - offset; int64(want) > remain {
		want = int(remain)
	}

	if !ws.dirty && ws.reader != nil {
		n, err := ws.reader.ReadAt(context.Background(), buf[:want], offset)
		if n > 0 {
			return n
		}
		if errors.Is(err, io.EOF) {
			return 0
		}
		return mapVFSErrToErrno(err)
	}
	if ws.randFile != nil {
		n, err := ws.randFile.ReadAt(buf[:want], offset)
		if n > 0 || errors.Is(err, io.EOF) {
			return n
		}
		return fuseEIO
	}
	if ws.seqW != nil {
		if ws.curSize == 0 {
			return 0
		}
		if err := fs.promoteToRandomFileLocked(ws); err != nil {
			return fuseEIO
		}
		n, err := ws.randFile.ReadAt(buf[:want], offset)
		if n > 0 || errors.Is(err, io.EOF) {
			return n
		}
		return fuseEIO
	}
	return 0
}

// Create 新建或截断打开一个可写文件句柄（支持 >4GB 大文件写入，不受 WebDAV 4GB 头限制）。
func (fs *VFSFileSystem) Create(relPath string) (uint64, int) {
	return fs.OpenWithFlags(relPath, true, true, true, false)
}

// WriteAt 在 64 位偏移处写入数据：顺序写零额外拷贝直通 VFS.WriteHandle；随机偏移/改写自动切换本地 64 位稀疏文件缓冲。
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
	if ws.appendMode {
		offset = ws.curSize
	}

	// 快速路径：顺序追加写入直接送入 VFS.WriteHandle（无冗余哈希开销，支持 >4GB 流）。
	if ws.randFile == nil && ws.seqW != nil && offset == ws.curSize {
		n, err := ws.seqW.Write(data)
		ws.curSize += int64(n)
		ws.dirty = true
		if err != nil {
			return fuseEIO
		}
		return n
	}

	// 若出现乱序偏移写入或基于已有文件修改，切换至本地随机读写临时文件。
	if err := fs.promoteToRandomFileLocked(ws); err != nil {
		return fuseEIO
	}
	ws.dirty = true
	n, err := ws.randFile.WriteAt(data, offset)
	if end := offset + int64(n); end > ws.curSize {
		ws.curSize = end
	}
	if err != nil {
		return fuseEIO
	}
	return n
}

// Truncate 调整文件 64 位长度（如大文件预分配空间 SetEndOfFile >4GB 或裁剪已有文件）。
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
			if ws.closed {
				return fuseEBADF
			}
			if size == 0 && ws.randFile == nil && ws.seqW == nil {
				// 截断已有文件至 0 字节时无需拉取原文件内容。
				rf, err := fs.createRandomTempFile()
				if err != nil {
					return fuseEIO
				}
				ws.randFile = rf
				ws.hydrated = true
				ws.curSize = 0
				ws.dirty = true
				return fuseOK
			}
			if size == 0 && ws.curSize == 0 && ws.seqW != nil && ws.randFile == nil {
				ws.dirty = true
				return fuseOK
			}
			if err := fs.promoteToRandomFileLocked(ws); err != nil {
				return fuseEIO
			}
			if err := ws.randFile.Truncate(size); err != nil {
				return fuseEIO
			}
			ws.curSize = size
			ws.dirty = true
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
	tmpFH, rc := fs.OpenWithFlags(relPath, true, false, false, false)
	if rc != fuseOK {
		return rc
	}
	trc := fs.Truncate(relPath, size, tmpFH)
	rrc := fs.Release(tmpFH)
	if trc != fuseOK {
		return trc
	}
	return rrc
}

func (fs *VFSFileSystem) createRandomTempFile() (*os.File, error) {
	stageDir := ""
	if fs.vfs != nil {
		stageDir = fs.vfs.StagingDir()
	}
	if stageDir != "" {
		if err := os.MkdirAll(stageDir, 0o700); err != nil {
			stageDir = ""
		}
	}
	rf, err := os.CreateTemp(stageDir, "rockpan-winfsp-rand-*.part")
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(rf.Name(), 0o600)
	return rf, nil
}

func (fs *VFSFileSystem) promoteToRandomFileLocked(ws *openWriteState) error {
	if ws.randFile != nil {
		return nil
	}
	// 已有顺序 .part 句柄时直接 O(1) 移交底层文件句柄，支持任意 curSize > 0 回写文件头（Office/ZIP/MP4）。
	if ws.seqW != nil {
		f, sz, err := ws.seqW.DetachToFile()
		if ws.wCancel != nil {
			ws.wCancel()
			ws.wCancel = nil
		}
		ws.seqW = nil
		if err != nil {
			return err
		}
		ws.randFile = f
		ws.curSize = sz
		ws.hydrated = true
		return nil
	}

	rf, err := fs.createRandomTempFile()
	if err != nil {
		return err
	}
	if !ws.hydrated && ws.existingSize > 0 && ws.reader != nil {
		buf := make([]byte, hydrateBufSize)
		var off int64
		for off < ws.existingSize {
			want := len(buf)
			if rem := ws.existingSize - off; int64(want) > rem {
				want = int(rem)
			}
			n, rErr := ws.reader.ReadAt(context.Background(), buf[:want], off)
			if n > 0 {
				if _, wErr := rf.WriteAt(buf[:n], off); wErr != nil {
					rfPath := rf.Name()
					_ = rf.Close()
					_ = os.Remove(rfPath)
					return wErr
				}
				off += int64(n)
			}
			if rErr != nil {
				if errors.Is(rErr, io.EOF) {
					break
				}
				rfPath := rf.Name()
				_ = rf.Close()
				_ = os.Remove(rfPath)
				return rErr
			}
			if n == 0 {
				break
			}
		}
		if off > ws.curSize {
			ws.curSize = off
		}
	}
	ws.randFile = rf
	ws.hydrated = true
	return nil
}

// Release 关闭文件句柄；若是已修改的写句柄则通过 PutStream 直接流式提交至远端网盘驱动（零二次拷贝）。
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
		if rs.reader != nil {
			_ = rs.reader.Close()
		}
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

	if ws.reader != nil {
		_ = ws.reader.Close()
		ws.reader = nil
	}
	defer func() {
		if ws.wCancel != nil {
			ws.wCancel()
			ws.wCancel = nil
		}
	}()

	if !ws.dirty {
		if ws.seqW != nil {
			_ = ws.seqW.Abort()
			ws.seqW = nil
		}
		if ws.randFile != nil {
			rfPath := ws.randFile.Name()
			_ = ws.randFile.Close()
			_ = os.Remove(rfPath)
			ws.randFile = nil
		}
		return fuseOK
	}

	if ws.randFile != nil {
		rf := ws.randFile
		rfPath := rf.Name()
		ws.randFile = nil
		defer func() {
			_ = rf.Close()
			_ = os.Remove(rfPath)
		}()
		if _, err := rf.Seek(0, io.SeekStart); err != nil {
			return fuseEIO
		}
		if err := fs.vfs.PutStream(
			context.Background(),
			ws.vfsPath,
			io.LimitReader(rf, ws.curSize),
			ws.curSize,
			time.Now(),
			true,
		); err != nil {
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
