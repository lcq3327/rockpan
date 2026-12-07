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

// davFS 将 *vfs.VFS 适配为 golang.org/x/net/webdav.FileSystem。
type davFS struct {
	vfs              *vfs.VFS
	exposeSourceCode bool
	sourceContent    []byte
	sourceModTime    time.Time
}

func newDAVFS(v *vfs.VFS, exposeSourceCode bool) *davFS {
	var src []byte
	if exposeSourceCode {
		src = buildSourceCodeText()
	}
	return &davFS{
		vfs:              v,
		exposeSourceCode: exposeSourceCode,
		sourceContent:    src,
		sourceModTime:    time.Now().UTC().Truncate(time.Second),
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

func (d *davFS) Stat(ctx context.Context, name string) (os.FileInfo, error) {
	if d.exposeSourceCode && isSourceCodePath(name) {
		return d.sourceFileInfo(), nil
	}
	ent, err := d.vfs.Stat(ctx, name)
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
		return wh, nil
	}

	ent, err := d.vfs.Stat(ctx, name)
	if err != nil {
		return nil, toOSErr(err)
	}
	info := newDAVFileInfo(ent)
	if ent.IsDir {
		entries, err := d.vfs.List(ctx, name)
		if err != nil {
			return nil, toOSErr(err)
		}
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
		return &davDirFile{info: info, children: infos}, nil
	}

	// 只读打开采用惰性流：PROPFIND / LOCK 等仅查属性的操作绝不触发底层 ResolveLink 网络请求。
	return &davLazyReadFile{
		ctx:  ctx,
		vfs:  d.vfs,
		path: name,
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

func computeETag(modTime time.Time, size int64) string {
	return fmt.Sprintf(`"%x-%x"`, modTime.UTC().UnixNano(), size)
}

func (fi davFileInfo) ETag(_ context.Context) (string, error) {
	return computeETag(fi.modTime, fi.size), nil
}

func (fi davFileInfo) ContentType(_ context.Context) (string, error) {
	if fi.isDir {
		return "httpd/unix-directory", nil
	}
	return detectStaticMIME(fi.name), nil
}

func detectStaticMIME(filename string) string {
	ext := stdpath.Ext(filename)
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
	rc     io.ReadCloser
}

func (f *davLazyReadFile) Stat() (os.FileInfo, error)     { return f.info, nil }
func (f *davLazyReadFile) Write([]byte) (int, error)      { return 0, os.ErrPermission }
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
	if next != f.offset {
		if f.rc != nil {
			_ = f.rc.Close()
			f.rc = nil
		}
		f.offset = next
	}
	return f.offset, nil
}

func (f *davLazyReadFile) Read(p []byte) (int, error) {
	if f.offset >= f.info.size {
		return 0, io.EOF
	}
	if f.rc == nil {
		lk, _, err := f.vfs.ResolveLink(f.ctx, f.path, nil)
		if err != nil {
			return 0, toOSErr(err)
		}
		rc, err := lk.OpenRange(f.ctx, f.offset, -1)
		if err != nil {
			return 0, toOSErr(err)
		}
		f.rc = rc
	}
	n, err := f.rc.Read(p)
	f.offset += int64(n)
	return n, err
}

func (f *davLazyReadFile) Close() error {
	if f.rc != nil {
		err := f.rc.Close()
		f.rc = nil
		return err
	}
	return nil
}

type davVirtualReadFile struct {
	info   davFileInfo
	reader *bytes.Reader
}

func (f *davVirtualReadFile) Stat() (os.FileInfo, error)     { return f.info, nil }
func (f *davVirtualReadFile) Write([]byte) (int, error)      { return 0, os.ErrPermission }
func (f *davVirtualReadFile) Readdir(int) ([]os.FileInfo, error) { return nil, os.ErrInvalid }
func (f *davVirtualReadFile) Close() error                   { return nil }
func (f *davVirtualReadFile) Read(p []byte) (int, error)     { return f.reader.Read(p) }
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
