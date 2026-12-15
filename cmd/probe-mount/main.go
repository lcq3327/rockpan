//go:build windows

// Package main 实现 S1-03 Windows 挂载探针：只读检测宿主机 WebClient 注册表与 WinFsp 环境，
// 并实测 DAV Class 2（含 LOCK）两段式文档保存、>4GB 虚拟大文件 Range 读取、10,000 小文件列目录与视频拖动指标。
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	stdpath "path"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/webdav"
	"golang.org/x/sys/windows/registry"
)

const (
	fiveGiB        int64 = 5 * 1024 * 1024 * 1024 // 5,368,709,120 bytes (> 4 GiB WebClient uint32 死限)
	tenThousandCnt       = 10000
)

type envCheckResult struct {
	WinFspInstalled         bool
	WinFspDLLPath           string
	BasicAuthLevel          uint64
	BasicAuthExists         bool
	FileSizeLimitInBytes    uint64
	FileSizeLimitExists     bool
	TimeoutSeconds          uint64
	TimeoutExists           bool
	EnableLinkedConnections uint64
	LinkedConnExists        bool
}

func inspectWindowsEnv() envCheckResult {
	var res envCheckResult
	if runtime.GOOS != "windows" {
		return res
	}
	for _, p := range []string{
		`C:\Program Files (x86)\WinFsp\bin\winfsp-x64.dll`,
		`C:\Program Files\WinFsp\bin\winfsp-x64.dll`,
	} {
		if _, err := os.Stat(p); err == nil {
			res.WinFspInstalled = true
			res.WinFspDLLPath = p
			break
		}
	}

	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\WebClient\Parameters`, registry.QUERY_VALUE); err == nil {
		defer k.Close()
		if v, _, err := k.GetIntegerValue("BasicAuthLevel"); err == nil {
			res.BasicAuthLevel, res.BasicAuthExists = v, true
		}
		if v, _, err := k.GetIntegerValue("FileSizeLimitInBytes"); err == nil {
			res.FileSizeLimitInBytes, res.FileSizeLimitExists = v, true
		}
		if v, _, err := k.GetIntegerValue("FileTransferSizeLimitInBytes"); err == nil && !res.FileSizeLimitExists {
			res.FileSizeLimitInBytes, res.FileSizeLimitExists = v, true
		}
		if v, _, err := k.GetIntegerValue("SendReceiveTimeoutInSec"); err == nil {
			res.TimeoutSeconds, res.TimeoutExists = v, true
		}
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`, registry.QUERY_VALUE); err == nil {
		defer k.Close()
		if v, _, err := k.GetIntegerValue("EnableLinkedConnections"); err == nil {
			res.EnableLinkedConnections, res.LinkedConnExists = v, true
		}
	}
	return res
}

// syntheticFS 构造同时包含可写文档目录、5GiB 稀疏虚拟视频与 10,000 项大目录的内存 WebDAV FileSystem。
type syntheticFS struct {
	mu       sync.RWMutex
	docs     map[string][]byte
	bigNames []os.FileInfo
}

func newSyntheticFS() *syntheticFS {
	now := time.Now()
	infos := make([]os.FileInfo, tenThousandCnt)
	for i := 0; i < tenThousandCnt; i++ {
		infos[i] = staticFileInfo{
			name:    fmt.Sprintf("note_%05d.md", i),
			size:    2048,
			modTime: now,
		}
	}
	return &syntheticFS{
		docs:     make(map[string][]byte),
		bigNames: infos,
	}
}

func (fs *syntheticFS) Mkdir(_ context.Context, _ string, _ os.FileMode) error  { return nil }
func (fs *syntheticFS) RemoveAll(_ context.Context, name string) error {
	fs.mu.Lock()
	delete(fs.docs, stdpath.Clean("/"+name))
	fs.mu.Unlock()
	return nil
}
func (fs *syntheticFS) Rename(_ context.Context, oldName, newName string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	oldK := stdpath.Clean("/" + oldName)
	newK := stdpath.Clean("/" + newName)
	if b, ok := fs.docs[oldK]; ok {
		fs.docs[newK] = b
		delete(fs.docs, oldK)
		return nil
	}
	return os.ErrNotExist
}

func (fs *syntheticFS) Stat(_ context.Context, name string) (os.FileInfo, error) {
	p := stdpath.Clean("/" + name)
	switch p {
	case "/", "/docs", "/ten_thousand":
		return staticFileInfo{name: stdpath.Base(p), isDir: true, modTime: time.Now()}, nil
	case "/movie_5gb.mkv":
		return staticFileInfo{name: "movie_5gb.mkv", size: fiveGiB, modTime: time.Now()}, nil
	}
	if strings.HasPrefix(p, "/docs/") {
		fs.mu.RLock()
		b, ok := fs.docs[p]
		fs.mu.RUnlock()
		if !ok {
			return nil, os.ErrNotExist
		}
		return staticFileInfo{name: stdpath.Base(p), size: int64(len(b)), modTime: time.Now()}, nil
	}
	if strings.HasPrefix(p, "/ten_thousand/") {
		return staticFileInfo{name: stdpath.Base(p), size: 2048, modTime: time.Now()}, nil
	}
	return nil, os.ErrNotExist
}

func (fs *syntheticFS) OpenFile(_ context.Context, name string, flag int, _ os.FileMode) (webdav.File, error) {
	p := stdpath.Clean("/" + name)
	switch p {
	case "/", "/docs":
		return &dirHandle{info: staticFileInfo{name: stdpath.Base(p), isDir: true, modTime: time.Now()}}, nil
	case "/ten_thousand":
		return &dirHandle{
			info:     staticFileInfo{name: "ten_thousand", isDir: true, modTime: time.Now()},
			children: fs.bigNames,
		}, nil
	case "/movie_5gb.mkv":
		return &virtual5GBFile{size: fiveGiB}, nil
	}
	if strings.HasPrefix(p, "/docs/") {
		if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC) != 0 {
			return &writableDocFile{fs: fs, key: p}, nil
		}
		fs.mu.RLock()
		b, ok := fs.docs[p]
		fs.mu.RUnlock()
		if !ok {
			return nil, os.ErrNotExist
		}
		cp := make([]byte, len(b))
		copy(cp, b)
		return &readOnlyDocFile{Reader: bytes.NewReader(cp), name: stdpath.Base(p), size: int64(len(cp))}, nil
	}
	if strings.HasPrefix(p, "/ten_thousand/") {
		bName := stdpath.Base(p)
		return &readOnlyDocFile{Reader: bytes.NewReader(nil), name: bName, size: 2048}, nil
	}
	return nil, os.ErrNotExist
}

type staticFileInfo struct {
	name    string
	size    int64
	isDir   bool
	modTime time.Time
}

func (s staticFileInfo) Name() string       { return s.name }
func (s staticFileInfo) Size() int64        { return s.size }
func (s staticFileInfo) Mode() os.FileMode  { if s.isDir { return os.ModeDir | 0o755 }; return 0o644 }
func (s staticFileInfo) ModTime() time.Time { return s.modTime }
func (s staticFileInfo) IsDir() bool        { return s.isDir }
func (s staticFileInfo) Sys() any           { return nil }

// 实现 webdav.ETager 与 webdav.ContentTyper，避免 x/net/webdav 在 PROPFIND Depth:1 时对每个子文件逐一调用 OpenFile 嗅探 MIME（消除 N+1 灾难）。
func (s staticFileInfo) ETag(_ context.Context) (string, error) {
	return fmt.Sprintf(`"%x-%x"`, s.modTime.UnixNano(), s.size), nil
}

func (s staticFileInfo) ContentType(_ context.Context) (string, error) {
	if s.isDir {
		return "httpd/unix-directory", nil
	}
	return "application/octet-stream", nil
}

type dirHandle struct {
	info     os.FileInfo
	children []os.FileInfo
	pos      int
}

func (d *dirHandle) Close() error                                 { return nil }
func (d *dirHandle) Read([]byte) (int, error)                     { return 0, io.EOF }
func (d *dirHandle) Seek(int64, int) (int64, error)               { return 0, nil }
func (d *dirHandle) Write([]byte) (int, error)                    { return 0, os.ErrPermission }
func (d *dirHandle) Stat() (os.FileInfo, error)                   { return d.info, nil }
func (d *dirHandle) Readdir(count int) ([]os.FileInfo, error) {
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

type virtual5GBFile struct {
	offset int64
	size   int64
}

func (v *virtual5GBFile) Close() error                       { return nil }
func (v *virtual5GBFile) Write([]byte) (int, error)          { return 0, os.ErrPermission }
func (v *virtual5GBFile) Stat() (os.FileInfo, error)         { return staticFileInfo{name: "movie_5gb.mkv", size: v.size, modTime: time.Now()}, nil }
func (v *virtual5GBFile) Readdir(int) ([]os.FileInfo, error) { return nil, os.ErrInvalid }
func (v *virtual5GBFile) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = v.offset + offset
	case io.SeekEnd:
		next = v.size + offset
	default:
		return 0, errors.New("invalid whence")
	}
	if next < 0 {
		return 0, errors.New("negative position")
	}
	v.offset = next
	return v.offset, nil
}
func (v *virtual5GBFile) Read(p []byte) (int, error) {
	if v.offset >= v.size {
		return 0, io.EOF
	}
	rem := v.size - v.offset
	n := int64(len(p))
	if n > rem {
		n = rem
	}
	for i := int64(0); i < n; i++ {
		p[i] = byte((v.offset + i) & 0xff)
	}
	v.offset += n
	return int(n), nil
}

type writableDocFile struct {
	fs  *syntheticFS
	key string
	buf bytes.Buffer
}

func (w *writableDocFile) Write(p []byte) (int, error)        { return w.buf.Write(p) }
func (w *writableDocFile) Read([]byte) (int, error)           { return 0, io.EOF }
func (w *writableDocFile) Seek(int64, int) (int64, error)     { return 0, nil }
func (w *writableDocFile) Readdir(int) ([]os.FileInfo, error) { return nil, os.ErrInvalid }
func (w *writableDocFile) Stat() (os.FileInfo, error) {
	return staticFileInfo{name: stdpath.Base(w.key), size: int64(w.buf.Len()), modTime: time.Now()}, nil
}
func (w *writableDocFile) Close() error {
	cp := make([]byte, w.buf.Len())
	copy(cp, w.buf.Bytes())
	w.fs.mu.Lock()
	w.fs.docs[w.key] = cp
	w.fs.mu.Unlock()
	return nil
}

type readOnlyDocFile struct {
	*bytes.Reader
	name string
	size int64
}

func (r *readOnlyDocFile) Close() error                       { return nil }
func (r *readOnlyDocFile) Write([]byte) (int, error)          { return 0, os.ErrPermission }
func (r *readOnlyDocFile) Readdir(int) ([]os.FileInfo, error) { return nil, os.ErrInvalid }
func (r *readOnlyDocFile) Stat() (os.FileInfo, error) {
	return staticFileInfo{name: r.name, size: r.size, modTime: time.Now()}, nil
}

type benchMetrics struct {
	OfficeTwoPhaseSaveMs float64
	LockConflictRejected bool
	LargeFile5GBTailMs   float64
	LargeFileTailBytes   int
	Propfind10kMs        float64
	Propfind10kBytes     int
	DirectReaddir10kMs   float64
	Video5SeeksAvgMs     float64
}

func runSelfBench() (*benchMetrics, error) {
	sfs := newSyntheticFS()
	tokenBytes := make([]byte, 16)
	_, _ = rand.Read(tokenBytes)
	pass := hex.EncodeToString(tokenBytes)
	user := "rockpan"

	dav := &webdav.Handler{
		FileSystem: sfs,
		LockSystem: webdav.NewMemLS(),
	}
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || subtle.ConstantTimeCompare([]byte(u), []byte(user)) != 1 || subtle.ConstantTimeCompare([]byte(p), []byte(pass)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="RockPan Probe"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		dav.ServeHTTP(w, r)
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer ln.Close()
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	baseURL := "http://" + ln.Addr().String()
	cli := &http.Client{Timeout: 30 * time.Second}
	doReq := func(method, path, body string, hdr map[string]string) (*http.Response, []byte, error) {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, baseURL+path, r)
		if err != nil {
			return nil, nil, err
		}
		req.SetBasicAuth(user, pass)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := cli.Do(req)
		if err != nil {
			return nil, nil, err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return resp, b, err
	}

	var m benchMetrics

	// 指标 1：模拟 Office/WPS 两段式保存（0B 创建 -> LOCK -> 无锁 PUT 被 423 拒绝 -> 持锁 PUT 成功 -> UNLOCK）。
	t0 := time.Now()
	if resp, _, err := doReq(http.MethodPut, "/docs/report.docx", "", nil); err != nil || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("step 0B PUT failed: %v status=%v", err, resp)
	}
	lockXML := `<?xml version="1.0" encoding="utf-8" ?><D:lockinfo xmlns:D='DAV:'><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype><D:owner><D:href>WPS</D:href></D:owner></D:lockinfo>`
	lockResp, _, err := doReq("LOCK", "/docs/report.docx", lockXML, map[string]string{"Timeout": "Second-600"})
	if err != nil || lockResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("LOCK failed: %v status=%v", err, lockResp)
	}
	lockToken := lockResp.Header.Get("Lock-Token")

	// 未携带 Lock-Token 的并发写入必须被 423 Locked 拦截。
	conflictResp, _, err := doReq(http.MethodPut, "/docs/report.docx", "unauth-write", nil)
	if err != nil {
		return nil, err
	}
	m.LockConflictRejected = conflictResp.StatusCode == http.StatusLocked

	// 携带 If: (<lockToken>) 写入正式内容并 UNLOCK。
	if resp, _, err := doReq(http.MethodPut, "/docs/report.docx", "final-office-content-v1", map[string]string{"If": "(" + lockToken + ")"}); err != nil || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("locked PUT failed: %v", err)
	}
	if resp, _, err := doReq("UNLOCK", "/docs/report.docx", "", map[string]string{"Lock-Token": lockToken}); err != nil || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("UNLOCK failed: %v", err)
	}
	m.OfficeTwoPhaseSaveMs = float64(time.Since(t0).Microseconds()) / 1000.0

	// 指标 2：>4GB 虚拟文件（5GiB）读取末尾 1MiB Range（验证服务端 64 位支持）。
	t1 := time.Now()
	tailStart := fiveGiB - 1024*1024
	rangeHdr := fmt.Sprintf("bytes=%d-%d", tailStart, fiveGiB-1)
	rResp, tailBytes, err := doReq(http.MethodGet, "/movie_5gb.mkv", "", map[string]string{"Range": rangeHdr})
	if err != nil || rResp.StatusCode != http.StatusPartialContent {
		return nil, fmt.Errorf("5GB Range GET failed: %v status=%v", err, rResp)
	}
	m.LargeFile5GBTailMs = float64(time.Since(t1).Microseconds()) / 1000.0
	m.LargeFileTailBytes = len(tailBytes)

	// 指标 3：10,000 小文件目录 PROPFIND Depth:1 XML 序列化耗时 vs 进程内直接 Readdir 耗时。
	t2 := time.Now()
	pfResp, pfBody, err := doReq("PROPFIND", "/ten_thousand/", "", map[string]string{"Depth": "1"})
	if err != nil || pfResp.StatusCode != http.StatusMultiStatus {
		return nil, fmt.Errorf("PROPFIND 10k failed: %v status=%v", err, pfResp)
	}
	m.Propfind10kMs = float64(time.Since(t2).Microseconds()) / 1000.0
	m.Propfind10kBytes = len(pfBody)

	t3 := time.Now()
	dh, _ := sfs.OpenFile(context.Background(), "/ten_thousand", os.O_RDONLY, 0)
	_, _ = dh.Readdir(-1)
	_ = dh.Close()
	m.DirectReaddir10kMs = float64(time.Since(t3).Microseconds()) / 1000.0

	// 指标 4：模拟播放器在 5GiB 视频流上连续随机拖动 5 次（每次取 256KiB 关键帧窗口）。
	offsets := []int64{0, 1 << 30, 2<<30 + 512<<20, 3<<30 + 128<<20, 4<<30 + 700<<20}
	t4 := time.Now()
	for _, off := range offsets {
		rh := fmt.Sprintf("bytes=%d-%d", off, off+256*1024-1)
		sResp, _, err := doReq(http.MethodGet, "/movie_5gb.mkv", "", map[string]string{"Range": rh})
		if err != nil || sResp.StatusCode != http.StatusPartialContent {
			return nil, fmt.Errorf("video seek at %d failed: %v", off, err)
		}
	}
	m.Video5SeeksAvgMs = (float64(time.Since(t4).Microseconds()) / 1000.0) / float64(len(offsets))

	return &m, nil
}

func main() {
	selfBench := flag.Bool("self-bench", true, "运行四项挂载基准与宿主机环境只读体检")
	flag.Parse()

	env := inspectWindowsEnv()
	fmt.Printf("WinFspInstalled=%v Path=%q\n", env.WinFspInstalled, env.WinFspDLLPath)
	fmt.Printf("WebClient BasicAuthLevel=%d (exists=%v) FileSizeLimitInBytes=%d (exists=%v) Timeout=%d (exists=%v) EnableLinkedConnections=%d (exists=%v)\n",
		env.BasicAuthLevel, env.BasicAuthExists,
		env.FileSizeLimitInBytes, env.FileSizeLimitExists,
		env.TimeoutSeconds, env.TimeoutExists,
		env.EnableLinkedConnections, env.LinkedConnExists,
	)

	if *selfBench {
		m, err := runSelfBench()
		if err != nil {
			fmt.Fprintf(os.Stderr, "self-bench failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("OfficeTwoPhaseSaveMs=%.2f LockConflictRejected=%v\n", m.OfficeTwoPhaseSaveMs, m.LockConflictRejected)
		fmt.Printf("LargeFile5GBTailMs=%.2f TailBytes=%d\n", m.LargeFile5GBTailMs, m.LargeFileTailBytes)
		fmt.Printf("Propfind10kMs=%.2f XMLBytes=%d DirectReaddir10kMs=%.3f\n", m.Propfind10kMs, m.Propfind10kBytes, m.DirectReaddir10kMs)
		fmt.Printf("Video5SeeksAvgMs=%.2f\n", m.Video5SeeksAvgMs)
	}
}
