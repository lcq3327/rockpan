package vfs

import (
	"errors"
	"io"
	"os"
	"sync"
	"time"
)

// FileHashes 保留写入暂存回调的摘要结构签名（向后兼容调用方，VFS 暂存默认跳过冗余三重哈希计算）。
type FileHashes struct {
	MD5    string
	SHA1   string
	SHA256 string
}

// CommitFunc 在本地 .part 暂存文件写完关闭时触发，将完整数据流提交到远端网盘驱动。
type CommitFunc func(r io.Reader, size int64, hashes FileHashes, modTime time.Time) error

// WriteHandle 将随机或顺序写入先落盘到受控临时目录的 .part 文件，Close 时一次性提交给驱动并清理临时文件。
type WriteHandle struct {
	mu       sync.Mutex
	file     *os.File
	partPath string
	name     string
	modTime  time.Time
	size     int64
	commitFn CommitFunc
	closed   bool
}

func newWriteHandle(stagingDir, displayName string, commitFn CommitFunc) (*WriteHandle, error) {
	if err := os.MkdirAll(stagingDir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(stagingDir, "rockpan-stage-*.part")
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(f.Name(), 0o600)

	return &WriteHandle{
		file:     f,
		partPath: f.Name(),
		name:     displayName,
		modTime:  time.Now(),
		commitFn: commitFn,
	}, nil
}

func (w *WriteHandle) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *WriteHandle) Read([]byte) (int, error) {
	return 0, io.EOF
}

func (w *WriteHandle) Seek(offset int64, whence int) (int64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	// WebDAV PUT 仅在起始位置归零写入；允许定位到当前位置或文件头重算。
	if offset == 0 && whence == io.SeekStart && w.size == 0 {
		return 0, nil
	}
	if offset == 0 && whence == io.SeekCurrent {
		return w.size, nil
	}
	if offset == 0 && whence == io.SeekEnd {
		return w.size, nil
	}
	return 0, errors.New("vfs: write staging handle only supports sequential stream writes")
}

func (w *WriteHandle) Readdir(int) ([]os.FileInfo, error) {
	return nil, os.ErrInvalid
}

func (w *WriteHandle) Stat() (os.FileInfo, error) {
	w.mu.Lock()
	sz := w.size
	mt := w.modTime
	nm := w.name
	w.mu.Unlock()
	return &EntryFileInfo{
		NameVal:    nm,
		SizeVal:    sz,
		ModTimeVal: mt,
		IsDirVal:   false,
	}, nil
}

// Abort 幂等中止本次暂存写入，关闭并删除本地 .part 文件且绝不触发远端上传回调。
func (w *WriteHandle) Abort() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	f := w.file
	partPath := w.partPath
	w.file = nil
	w.commitFn = nil
	w.mu.Unlock()

	var closeErr error
	if f != nil {
		closeErr = f.Close()
	}
	if partPath != "" {
		_ = os.Remove(partPath)
	}
	return closeErr
}

// DetachToFile 在 O(1) 时间内将已写入的本地 .part 文件句柄与长度移交调用方管理，不复制字节也不触发上传回调。
func (w *WriteHandle) DetachToFile() (*os.File, int64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed || w.file == nil {
		return nil, 0, os.ErrClosed
	}
	w.closed = true
	f := w.file
	sz := w.size
	w.file = nil
	w.partPath = ""
	w.commitFn = nil
	return f, sz, nil
}

// Close 将 .part 文件回绕到头部流式上传至网盘，无论成败均删除本地 .part 临时文件。
func (w *WriteHandle) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	f := w.file
	partPath := w.partPath
	sz := w.size
	mt := w.modTime
	commitFn := w.commitFn
	w.file = nil
	w.commitFn = nil
	w.mu.Unlock()

	defer func() {
		if f != nil {
			_ = f.Close()
		}
		if partPath != "" {
			_ = os.Remove(partPath)
		}
	}()

	if f == nil {
		return nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if commitFn != nil {
		return commitFn(f, sz, FileHashes{}, mt)
	}
	return nil
}

// EntryFileInfo 实现标准 os.FileInfo，供 WriteHandle.Stat 与上层网关复用。
type EntryFileInfo struct {
	NameVal    string
	SizeVal    int64
	ModTimeVal time.Time
	IsDirVal   bool
}

func (e *EntryFileInfo) Name() string { return e.NameVal }
func (e *EntryFileInfo) Size() int64  { return e.SizeVal }
func (e *EntryFileInfo) Mode() os.FileMode {
	if e.IsDirVal {
		return os.ModeDir | 0o755
	}
	return 0o644
}
func (e *EntryFileInfo) ModTime() time.Time { return e.ModTimeVal }
func (e *EntryFileInfo) IsDir() bool        { return e.IsDirVal }
func (e *EntryFileInfo) Sys() any           { return nil }
