package gw

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	stdpath "path"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/version"
	"github.com/lcq3327/rockpan/core/vfs"
	"golang.org/x/net/webdav"
)

const (
	// SourceCodeFileName 为局域网 WebDAV 根目录暴露的 AGPL-3.0 §13 只读源码声明文件名。
	SourceCodeFileName = "SOURCE-CODE.txt"
	// SourceCodeVFSPath 为局域网 WebDAV 根目录下虚拟源码说明文件的规范路径。
	SourceCodeVFSPath = "/SOURCE-CODE.txt"

	defaultPropfindRetryBaseDelay = 150 * time.Millisecond
)

func buildSourceCodeText() []byte {
	info := version.Current()
	body := fmt.Sprintf(`RockPan — 统一网盘挂载客户端 (GNU AGPL-3.0 §13 源码声明)
====================================================================

本机正在通过局域网 WebDAV 向您提供网络服务。依据 GNU Affero General
Public License v3.0 (AGPL-3.0) 第 13 条规定，任何通过网络与本服务交互
的用户均有权免费获取本软件及修改后上游驱动层的完整对应源代码。

- 主项目源码仓库：https://github.com/lcq3327/rockpan
- 上游驱动 Fork：https://github.com/lcq3327/OpenList (branch: rockpan, base: v4.2.10)
- 许可证：GNU Affero General Public License v3.0 (AGPL-3.0)

当前运行构建信息：
- Version: %s
- Commit: %s
- BuildTime: %s
- Toolchain: %s (%s/%s)

此文件由 RockPan 局域网 WebDAV 网关动态生成并设为只读。
`, info.Version, info.Commit, info.BuildTime, info.GoVersion, info.OS, info.Arch)
	return []byte(body)
}

func isSourceCodePath(name string) bool {
	return strings.EqualFold(normalizeReqPath(name), SourceCodeVFSPath)
}

type propfindSnapshotKey struct{}

type propfindSnapshot struct {
	cleanPath      string
	info           davFileInfo
	hasEntries     bool
	entries        []driver.Entry
	childrenByPath map[string]davFileInfo
}

func withPropfindSnapshot(ctx context.Context, cleanPath string, info davFileInfo, entries []driver.Entry, hasEntries bool) context.Context {
	var childrenByPath map[string]davFileInfo
	if hasEntries && len(entries) > 0 {
		childrenByPath = make(map[string]davFileInfo, len(entries))
		for _, ch := range entries {
			if ch.Name == "" || strings.Contains(ch.Name, "/") {
				continue
			}
			childPath := normalizeReqPath(stdpath.Join(cleanPath, ch.Name))
			if _, exists := childrenByPath[childPath]; !exists {
				childrenByPath[childPath] = newDAVFileInfo(ch)
			}
		}
	}
	return context.WithValue(ctx, propfindSnapshotKey{}, propfindSnapshot{
		cleanPath:      cleanPath,
		info:           info,
		hasEntries:     hasEntries,
		entries:        entries,
		childrenByPath: childrenByPath,
	})
}

func getPropfindSnapshot(ctx context.Context, cleanPath string) (propfindSnapshot, bool) {
	snap, ok := ctx.Value(propfindSnapshotKey{}).(propfindSnapshot)
	if !ok || snap.cleanPath != cleanPath {
		return propfindSnapshot{}, false
	}
	return snap, true
}

func getPropfindChildInfo(ctx context.Context, cleanPath string) (davFileInfo, bool) {
	snap, ok := ctx.Value(propfindSnapshotKey{}).(propfindSnapshot)
	if !ok || !snap.hasEntries || len(snap.childrenByPath) == 0 {
		return davFileInfo{}, false
	}
	fi, ok := snap.childrenByPath[cleanPath]
	return fi, ok
}

type flightCall[T any] struct {
	done chan struct{}
	val  T
	err  error
}

type flightGroup[T any] struct {
	mu    sync.Mutex
	calls map[string]*flightCall[T]
}

func (g *flightGroup[T]) do(ctx context.Context, key string, fn func(context.Context) (T, error)) (T, error) {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[string]*flightCall[T])
	}
	if call, ok := g.calls[key]; ok {
		g.mu.Unlock()
		select {
		case <-call.done:
			return call.val, call.err
		case <-ctx.Done():
			var zero T
			return zero, ctx.Err()
		}
	}
	call := &flightCall[T]{done: make(chan struct{})}
	g.calls[key] = call
	g.mu.Unlock()

	workCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	defer cancel()

	var (
		val T
		err error
	)
	func() {
		defer func() {
			call.val = val
			call.err = err
			g.mu.Lock()
			delete(g.calls, key)
			g.mu.Unlock()
			close(call.done)
		}()
		val, err = fn(workCtx)
	}()

	select {
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	default:
		return val, err
	}
}

func retryOnRateLimit[T any](ctx context.Context, baseDelay time.Duration, fn func(context.Context) (T, error)) (T, error) {
	if baseDelay <= 0 {
		baseDelay = defaultPropfindRetryBaseDelay
	}
	const maxRetries = 2
	var zero T
	for attempt := 0; ; attempt++ {
		val, err := fn(ctx)
		if err == nil || !errors.Is(err, errs.ErrRateLimited) || attempt >= maxRetries {
			return val, err
		}
		wait := baseDelay << attempt
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return zero, ctx.Err()
		case <-timer.C:
		}
	}
}

// davFS 将 *vfs.VFS 适配为 golang.org/x/net/webdav.FileSystem。
type davFS struct {
	vfs              *vfs.VFS
	exposeSourceCode bool
	sourceContent    []byte
	sourceModTime    time.Time
	retryBaseDelay   time.Duration
	statFlights      flightGroup[davFileInfo]
	listFlights      flightGroup[[]driver.Entry]
}

func newDAVFS(v *vfs.VFS, exposeSourceCode bool, retryBaseDelay time.Duration) *davFS {
	var src []byte
	if exposeSourceCode {
		src = buildSourceCodeText()
	}
	if retryBaseDelay <= 0 {
		retryBaseDelay = defaultPropfindRetryBaseDelay
	}
	return &davFS{
		vfs:              v,
		exposeSourceCode: exposeSourceCode,
		sourceContent:    src,
		sourceModTime:    time.Now().UTC().Truncate(time.Second),
		retryBaseDelay:   retryBaseDelay,
	}
}

func (d *davFS) Mkdir(ctx context.Context, name string, _ os.FileMode) error {
	if d.exposeSourceCode && isSourceCodePath(name) {
		return os.ErrPermission
	}
	return toOSErr(d.vfs.MakeDir(ctx, name))
}

func (d *davFS) RemoveAll(ctx context.Context, name string) error {
	if d.exposeSourceCode && isSourceCodePath(name) {
		return os.ErrPermission
	}
	err := d.vfs.Remove(ctx, name)
	if errors.Is(err, errs.ErrNotFound) {
		return nil
	}
	return toOSErr(err)
}

func (d *davFS) Rename(ctx context.Context, oldName, newName string) error {
	if d.exposeSourceCode && (isSourceCodePath(oldName) || isSourceCodePath(newName)) {
		return os.ErrPermission
	}
	return toOSErr(d.vfs.MoveOrRename(ctx, oldName, newName))
}

func (d *davFS) statCoalesced(ctx context.Context, name string) (davFileInfo, error) {
	clean := normalizeReqPath(name)
	if d.exposeSourceCode && isSourceCodePath(clean) {
		return d.sourceFileInfo(), nil
	}
	return d.statFlights.do(ctx, clean, func(callCtx context.Context) (davFileInfo, error) {
		return retryOnRateLimit(callCtx, d.retryBaseDelay, func(attemptCtx context.Context) (davFileInfo, error) {
			ent, err := d.vfs.Stat(attemptCtx, clean)
			if err != nil {
				return davFileInfo{}, err
			}
			return newDAVFileInfo(ent), nil
		})
	})
}

func (d *davFS) listDirCoalesced(ctx context.Context, name string) ([]driver.Entry, error) {
	clean := normalizeReqPath(name)
	return d.listFlights.do(ctx, clean, func(callCtx context.Context) ([]driver.Entry, error) {
		return retryOnRateLimit(callCtx, d.retryBaseDelay, func(attemptCtx context.Context) ([]driver.Entry, error) {
			return d.vfs.List(attemptCtx, clean)
		})
	})
}

func (d *davFS) buildDirChildren(name string, entries []driver.Entry) []os.FileInfo {
	infos := make([]os.FileInfo, 0, len(entries)+1)
	hasSource := false
	for _, ch := range entries {
		if strings.EqualFold(ch.Name, SourceCodeFileName) {
			hasSource = true
		}
		infos = append(infos, newDAVFileInfo(ch))
	}
	if d.exposeSourceCode && normalizeReqPath(name) == "/" && !hasSource {
		infos = append(infos, d.sourceFileInfo())
	}
	return infos
}

func (d *davFS) Stat(ctx context.Context, name string) (os.FileInfo, error) {
	clean := normalizeReqPath(name)
	if snap, ok := getPropfindSnapshot(ctx, clean); ok {
		return snap.info, nil
	}
	if d.exposeSourceCode && isSourceCodePath(clean) {
		return d.sourceFileInfo(), nil
	}
	if childInfo, ok := getPropfindChildInfo(ctx, clean); ok {
		return childInfo, nil
	}
	ent, err := d.vfs.Stat(ctx, clean)
	if err != nil {
		return nil, toOSErr(err)
	}
	return newDAVFileInfo(ent), nil
}

func (d *davFS) sourceFileInfo() davFileInfo {
	return davFileInfo{
		name:    SourceCodeFileName,
		size:    int64(len(d.sourceContent)),
		modTime: d.sourceModTime,
		isDir:   false,
	}
}

func (d *davFS) OpenFile(ctx context.Context, name string, flag int, _ os.FileMode) (webdav.File, error) {
	if d.exposeSourceCode && isSourceCodePath(name) {
		if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC) != 0 {
			return nil, os.ErrPermission
		}
		return &davVirtualReadFile{
			info:   d.sourceFileInfo(),
			reader: bytes.NewReader(d.sourceContent),
		}, nil
	}

	if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC) != 0 {
		wh, err := d.vfs.OpenWrite(ctx, name)
		if err != nil {
			return nil, toOSErr(err)
		}
		return &davWriteFile{
			WriteHandle: wh,
			vfs:         d.vfs,
			path:        normalizeReqPath(name),
		}, nil
	}

	clean := normalizeReqPath(name)
	if snap, ok := getPropfindSnapshot(ctx, clean); ok {
		return d.openWithInfo(ctx, clean, snap.info, snap.entries, snap.hasEntries)
	}
	if childInfo, ok := getPropfindChildInfo(ctx, clean); ok {
		return d.openWithInfo(ctx, clean, childInfo, nil, false)
	}

	ent, err := d.vfs.Stat(ctx, clean)
	if err != nil {
		return nil, toOSErr(err)
	}
	return d.openWithInfo(ctx, clean, newDAVFileInfo(ent), nil, false)
}

func (d *davFS) openWithInfo(ctx context.Context, clean string, info davFileInfo, entries []driver.Entry, hasEntries bool) (webdav.File, error) {
	if info.isDir {
		if !hasEntries {
			var err error
			entries, err = d.listDirCoalesced(ctx, clean)
			if err != nil {
				return nil, toOSErr(err)
			}
		}
		return &davDirFile{info: info, children: d.buildDirChildren(clean, entries)}, nil
	}

	// 只读打开采用惰性流：PROPFIND / LOCK 等仅查属性的操作绝不触发底层 ResolveLink 网络请求。
	return &davLazyReadFile{
		ctx:  ctx,
		vfs:  d.vfs,
		path: clean,
		info: info,
	}, nil
}

// davFileInfo 同时实现 os.FileInfo、webdav.ETager 与 webdav.ContentTyper，
// 彻底阻断 x/net/webdav 在 PROPFIND Depth:1 时逐文件调用 OpenFile 读取前 512B 的 N+1 陷阱。
type davFileInfo struct {
	name    string
	size    int64
	modTime time.Time
	isDir   bool
	hash    string
}

func newDAVFileInfo(e driver.Entry) davFileInfo {
	name := e.Name
	if name == "" {
		name = "/"
	}
	return davFileInfo{
		name:    name,
		size:    e.Size,
		modTime: e.ModTime,
		isDir:   e.IsDir,
		hash:    e.Hash,
	}
}

func (fi davFileInfo) Name() string { return fi.name }
func (fi davFileInfo) Size() int64  { return fi.size }
func (fi davFileInfo) Mode() os.FileMode {
	if fi.isDir {
		return os.ModeDir | 0o755
	}
	return 0o644
}
func (fi davFileInfo) ModTime() time.Time { return fi.modTime }
func (fi davFileInfo) IsDir() bool        { return fi.isDir }
func (fi davFileInfo) Sys() any           { return nil }

func sanitizeETagHash(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if (r >= '0' && r <= '9') ||
			(r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			r == ':' || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func computeETag(modTime time.Time, size int64) string {
	return fmt.Sprintf(`"%x-%x"`, modTime.UTC().UnixNano(), size)
}

// computeETagWithHash 优先使用网盘原生内容 Hash 生成强 ETag，无 Hash 时安全回退 size+mtime。
func computeETagWithHash(nativeHash string, modTime time.Time, size int64) string {
	if clean := sanitizeETagHash(nativeHash); clean != "" {
		return fmt.Sprintf(`"h-%s"`, clean)
	}
	return computeETag(modTime, size)
}

func computeEntryETag(ent driver.Entry) string {
	if ent.IsDir {
		return computeETag(ent.ModTime, ent.Size)
	}
	return computeETagWithHash(ent.Hash, ent.ModTime, ent.Size)
}

func (fi davFileInfo) ETag(_ context.Context) (string, error) {
	if fi.isDir {
		return computeETag(fi.modTime, fi.size), nil
	}
	return computeETagWithHash(fi.hash, fi.modTime, fi.size), nil
}

// davWriteFile 包装 *vfs.WriteHandle，在 PUT 关闭提交后通过 Stat() 返回的 ETager 回查云端最新 ETag。
type davWriteFile struct {
	*vfs.WriteHandle
	vfs  *vfs.VFS
	path string
}

func (w *davWriteFile) Stat() (os.FileInfo, error) {
	fi, err := w.WriteHandle.Stat()
	if err != nil {
		return nil, err
	}
	return davWriteFileInfo{
		FileInfo: fi,
		vfs:      w.vfs,
		path:     w.path,
	}, nil
}

type davWriteFileInfo struct {
	os.FileInfo
	vfs  *vfs.VFS
	path string
}

func (fi davWriteFileInfo) ETag(ctx context.Context) (string, error) {
	if fi.vfs != nil {
		if ent, err := fi.vfs.Stat(ctx, fi.path); err == nil {
			return computeEntryETag(ent), nil
		}
	}
	return computeETag(fi.ModTime(), fi.Size()), nil
}

func (fi davWriteFileInfo) ContentType(_ context.Context) (string, error) {
	return detectStaticMIME(fi.Name()), nil
}

func (fi davFileInfo) ContentType(_ context.Context) (string, error) {
	if fi.isDir {
		return "httpd/unix-directory", nil
	}
	return detectStaticMIME(fi.name), nil
}

func detectStaticMIME(filename string) string {
	ext := strings.ToLower(stdpath.Ext(strings.TrimSpace(filename)))
	switch ext {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	case ".mkv":
		return "video/x-matroska"
	case ".ogv":
		return "video/ogg"
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	case ".flac":
		return "audio/flac"
	case ".ogg":
		return "audio/ogg"
	case ".opus":
		return "audio/opus"
	case ".wav":
		return "audio/wav"
	case ".aac":
		return "audio/aac"
	case ".pdf":
		return "application/pdf"
	}
	if ext != "" {
		if ct := mime.TypeByExtension(ext); ct != "" {
			return ct
		}
	}
	return "application/octet-stream"
}

type davDirFile struct {
	info     davFileInfo
	children []os.FileInfo
	pos      int
}

func (d *davDirFile) Close() error                   { return nil }
func (d *davDirFile) Read([]byte) (int, error)       { return 0, io.EOF }
func (d *davDirFile) Seek(int64, int) (int64, error) { return 0, nil }
func (d *davDirFile) Write([]byte) (int, error)      { return 0, os.ErrPermission }
func (d *davDirFile) Stat() (os.FileInfo, error)     { return d.info, nil }
func (d *davDirFile) Readdir(count int) ([]os.FileInfo, error) {
	if count <= 0 {
		out := d.children[d.pos:]
		d.pos = len(d.children)
		return out, nil
	}
	if d.pos >= len(d.children) {
		return nil, io.EOF
	}
	end := d.pos + count
	if end > len(d.children) {
		end = len(d.children)
	}
	out := d.children[d.pos:end]
	d.pos = end
	return out, nil
}

type davLazyReadFile struct {
	ctx    context.Context
	vfs    *vfs.VFS
	path   string
	info   davFileInfo
	offset int64
	reader *vfs.CachedFileReader
}

func (f *davLazyReadFile) Stat() (os.FileInfo, error)         { return f.info, nil }
func (f *davLazyReadFile) Write([]byte) (int, error)          { return 0, os.ErrPermission }
func (f *davLazyReadFile) Readdir(int) ([]os.FileInfo, error) { return nil, os.ErrInvalid }

func (f *davLazyReadFile) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = f.offset + offset
	case io.SeekEnd:
		next = f.info.size + offset
	default:
		return 0, os.ErrInvalid
	}
	if next < 0 {
		return 0, os.ErrInvalid
	}
	f.offset = next
	return f.offset, nil
}

func (f *davLazyReadFile) Read(p []byte) (int, error) {
	if f.offset >= f.info.size {
		return 0, io.EOF
	}
	if f.reader == nil {
		f.reader = f.vfs.NewCachedFileReader(f.path, driver.Entry{
			Name:    f.info.name,
			Size:    f.info.size,
			ModTime: f.info.modTime,
			Hash:    f.info.hash,
		})
	}
	n, err := f.reader.ReadAt(f.ctx, p, f.offset)
	f.offset += int64(n)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return n, io.EOF
		}
		return n, toOSErr(err)
	}
	return n, nil
}

func (f *davLazyReadFile) Close() error {
	if f.reader != nil {
		err := f.reader.Close()
		f.reader = nil
		return err
	}
	return nil
}

type davVirtualReadFile struct {
	info   davFileInfo
	reader *bytes.Reader
}

func (f *davVirtualReadFile) Stat() (os.FileInfo, error)         { return f.info, nil }
func (f *davVirtualReadFile) Write([]byte) (int, error)          { return 0, os.ErrPermission }
func (f *davVirtualReadFile) Readdir(int) ([]os.FileInfo, error) { return nil, os.ErrInvalid }
func (f *davVirtualReadFile) Close() error                       { return nil }
func (f *davVirtualReadFile) Read(p []byte) (int, error)         { return f.reader.Read(p) }
func (f *davVirtualReadFile) Seek(offset int64, whence int) (int64, error) {
	return f.reader.Seek(offset, whence)
}

func toOSErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, errs.ErrNotFound):
		return os.ErrNotExist
	case errors.Is(err, errs.ErrAlreadyExists):
		return os.ErrExist
	case errors.Is(err, errs.ErrPermission):
		return os.ErrPermission
	default:
		return err
	}
}
