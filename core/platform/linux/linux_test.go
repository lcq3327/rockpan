package linux

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

func TestParseProcMountsAndCleanupStale(t *testing.T) {
	tmpDir := t.TempDir()
	procFile := filepath.Join(tmpDir, "mounts")

	procContent := strings.Join([]string{
		"proc /proc proc rw,nosuid,nodev,noexec,relatime 0 0",
		"/dev/sda1 / ext4 rw,relatime 0 0",
		`rockpan /mnt/rockpan\040stale fuse.rockpan rw,nosuid,nodev,user_id=1000,group_id=1000 0 0`,
		"rockpan#baidu /mnt/rockpan_active fuse rw,nosuid,nodev 0 0",
		"otherfs /mnt/other fuse.sshfs rw,nosuid,nodev 0 0",
	}, "\n")
	if err := os.WriteFile(procFile, []byte(procContent), 0o644); err != nil {
		t.Fatalf("写入模拟 /proc/mounts 失败: %v", err)
	}

	parsed := ParseProcMounts(procContent)
	if len(parsed) != 5 {
		t.Fatalf("期望解析出 5 条挂载项，实际: %d", len(parsed))
	}
	if parsed[2].MountPoint != "/mnt/rockpan stale" || !parsed[2].IsRockPanFUSE() {
		t.Fatalf("八进制空格转义或 fuse.rockpan 识别失败: %+v", parsed[2])
	}
	if parsed[4].IsRockPanFUSE() {
		t.Fatalf("非 RockPan 的 fuse.sshfs 不应被识别为 RockPan 挂载项")
	}

	var unmounted []string
	mgr := NewWithOptions(Options{
		ProcMountsPath: procFile,
		LookPathFn: func(file string) (string, error) {
			if file == "fusermount3" {
				return "/usr/bin/fusermount3", nil
			}
			return "", errors.New("not found")
		},
		RunCmdFn: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name != "/usr/bin/fusermount3" || len(args) != 2 || args[0] != "-uz" {
				t.Fatalf("非预期的卸载命令调用: %s %v", name, args)
			}
			unmounted = append(unmounted, args[1])
			return nil, nil
		},
		StatFn: func(path string) (os.FileInfo, error) {
			if path == "/mnt/rockpan stale" {
				return nil, syscall.ENOTCONN
			}
			return nil, os.ErrNotExist
		},
	})

	// 标记 /mnt/rockpan_active 为当前进程内活动挂载，确保不会被误当成残留卸载。
	mgr.mu.Lock()
	mgr.active["/mnt/rockpan_active"] = platform.ActiveMount{
		MountID:    "m-active",
		Letter:     "/mnt/rockpan_active",
		MountPoint: "/mnt/rockpan_active",
		Backend:    platform.BackendFUSE,
	}
	mgr.mu.Unlock()

	cleaned, err := mgr.CleanupStaleMounts(context.Background())
	if err != nil {
		t.Fatalf("CleanupStaleMounts 失败: %v", err)
	}
	if len(cleaned) != 1 || cleaned[0] != "/mnt/rockpan stale" {
		t.Fatalf("期望仅清理 1 个崩溃残留挂载点 [/mnt/rockpan stale]，实际: %v (cmd=%v)", cleaned, unmounted)
	}
}

func TestNormalizeMountPointAndPreflight(t *testing.T) {
	for _, bad := range []string{"", "relative/path", "/", "/etc", "/proc", "/usr"} {
		if _, err := NormalizeMountPoint(bad); err == nil {
			t.Fatalf("危险或非法挂载路径 %q 必须被拦截", bad)
		}
	}
	got, err := NormalizeMountPoint("/mnt/rockpan/media/")
	if err != nil || got != "/mnt/rockpan/media" {
		t.Fatalf("NormalizeMountPoint 异常: got=%q err=%v", got, err)
	}

	tmpDir := t.TempDir()
	fakeDevFuse := filepath.Join(tmpDir, "fuse")
	if err := os.WriteFile(fakeDevFuse, []byte{}, 0o600); err != nil {
		t.Fatalf("创建模拟 /dev/fuse 失败: %v", err)
	}
	procFile := filepath.Join(tmpDir, "mounts")
	_ = os.WriteFile(procFile, []byte("rockpan /mnt/stale fuse.rockpan rw 0 0\n"), 0o644)

	mgr := NewWithOptions(Options{
		DevFusePath:    fakeDevFuse,
		ProcMountsPath: procFile,
		LookPathFn: func(file string) (string, error) {
			if file == "fusermount3" {
				return "/bin/fusermount3", nil
			}
			return "", errors.New("not found")
		},
		StatFn: func(p string) (os.FileInfo, error) {
			if p == fakeDevFuse {
				return os.Stat(fakeDevFuse)
			}
			if p == "/mnt/stale" {
				return nil, syscall.ENOTCONN
			}
			return nil, os.ErrNotExist
		},
	})

	rep, err := mgr.PreflightCheck(context.Background())
	if err != nil {
		t.Fatalf("PreflightCheck 失败: %v", err)
	}
	if !rep.Ready || rep.OS != "linux" || len(rep.Items) < 4 {
		t.Fatalf("PreflightReport 字段不符合预期: %+v", rep)
	}
}

type huge5GiBFUSEMockDriver struct {
	*fakedriver.FakeDriver
	hugeSize int64
}

func (h *huge5GiBFUSEMockDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	if relPath == "/movie-5gb.mkv" {
		return driver.Entry{
			ID:      "huge-linux-1",
			Path:    "/movie-5gb.mkv",
			Name:    "movie-5gb.mkv",
			Size:    h.hugeSize,
			ModTime: time.Unix(1733500000, 0),
			IsDir:   false,
		}, nil
	}
	return h.FakeDriver.Stat(ctx, relPath)
}

func (h *huge5GiBFUSEMockDriver) ResolveLink(ctx context.Context, relPath string, hdr http.Header) (*driver.ResolvedLink, error) {
	if relPath == "/movie-5gb.mkv" {
		return &driver.ResolvedLink{
			Policy:        driver.LinkMustProxy,
			ContentLength: h.hugeSize,
			Header:        make(http.Header),
			OpenRange: func(_ context.Context, start, _ int64) (io.ReadCloser, error) {
				buf := make([]byte, 4096)
				for i := range buf {
					buf[i] = byte((start + int64(i)) % 251)
				}
				return io.NopCloser(bytes.NewReader(buf)), nil
			},
		}, nil
	}
	return h.FakeDriver.ResolveLink(ctx, relPath, hdr)
}

func TestLinuxFUSEFileSystemOver4GBSeekAndWrite(t *testing.T) {
	ctx := context.Background()
	const fiveGiBPlus = (int64(5) << 30) + 8192 // > 4 GiB

	drv := &huge5GiBFUSEMockDriver{
		FakeDriver: fakedriver.New("acc-linux-fuse", "Quark", nil),
		hugeSize:   fiveGiBPlus,
	}
	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	if err := v.Mount(store.Mount{
		ID:        "m-linux-1",
		AccountID: "acc-linux-fuse",
		VFSPath:   "/nas",
		Profile:   "media",
	}, drv); err != nil {
		t.Fatalf("VFS Mount 失败: %v", err)
	}

	fs := NewVFSFileSystem(v, "/nas", false)

	// 1. 验证 >4GB 64 位文件大小不被截断为 32 位。
	attr, rc := fs.Getattr("/movie-5gb.mkv", 0)
	if rc != fuseOK || attr.Size != fiveGiBPlus {
		t.Fatalf("64 位 Getattr 异常: rc=%d size=%d want=%d", rc, attr.Size, fiveGiBPlus)
	}

	// 2. 直接拖动到 4.5 GiB 偏移读取，验证 64 位 Range 寻址精确无误。
	fh, rc := fs.Open("/movie-5gb.mkv")
	if rc != fuseOK {
		t.Fatalf("Open 失败: rc=%d", rc)
	}
	seekOffset := (int64(4) << 30) + 512*1024*1024 + 137
	buf := make([]byte, 256)
	n := fs.ReadAt(fh, buf, seekOffset)
	if n != len(buf) {
		t.Fatalf("4.5GiB 处 ReadAt 返回字节数不匹配: got=%d want=%d", n, len(buf))
	}
	for i, b := range buf {
		want := byte((seekOffset + int64(i)) % 251)
		if b != want {
			t.Fatalf("4.5GiB 偏移字节校验失败 idx=%d got=%d want=%d", i, b, want)
		}
	}
	if relRC := fs.Release(fh); relRC != fuseOK {
		t.Fatalf("Release 读句柄失败: %d", relRC)
	}

	// 3. 验证目录创建、顺序写入零拷贝提交流程。
	if rc := fs.Mkdir("/docs"); rc != fuseOK {
		t.Fatalf("Mkdir 失败: %d", rc)
	}
	wfh, rc := fs.Create("/docs/seq-note.txt")
	if rc != fuseOK {
		t.Fatalf("Create 失败: %d", rc)
	}
	payload := []byte("hello linux native fuse 64bit")
	if wn := fs.WriteAt(wfh, payload, 0); wn != len(payload) {
		t.Fatalf("顺序 WriteAt 失败: %d", wn)
	}
	if relRC := fs.Release(wfh); relRC != fuseOK {
		t.Fatalf("Release 顺序写句柄失败: %d", relRC)
	}

	// 4. 验证乱序稀疏偏移写入自动升级缓冲并正确提交，以及重命名和读取回验。
	rfh, rc := fs.Create("/docs/sparse.bin")
	if rc != fuseOK {
		t.Fatalf("Create sparse 失败: %d", rc)
	}
	if wn := fs.WriteAt(rfh, []byte("TAIL"), 10); wn != 4 {
		t.Fatalf("非零偏移 WriteAt 失败: %d", wn)
	}
	if wn := fs.WriteAt(rfh, []byte("HEAD"), 0); wn != 4 {
		t.Fatalf("回填头部 WriteAt 失败: %d", wn)
	}
	if relRC := fs.Release(rfh); relRC != fuseOK {
		t.Fatalf("Release 稀疏写句柄失败: %d", relRC)
	}
	if rc := fs.Rename("/docs/seq-note.txt", "/docs/renamed-note.txt"); rc != fuseOK {
		t.Fatalf("Rename 失败: %d", rc)
	}
	entries, rc := fs.ReadDir("/docs")
	if rc != fuseOK || len(entries) != 2 {
		t.Fatalf("ReadDir /docs 期望 2 项，实际 rc=%d entries=%+v", rc, entries)
	}
	entSparse, err := v.Stat(ctx, "/nas/docs/sparse.bin")
	if err != nil || entSparse.Size != 14 {
		t.Fatalf("稀疏写回验大小异常: ent=%+v err=%v", entSparse, err)
	}

	// 5. 验证只读文件系统拒绝写入。
	roFS := NewVFSFileSystem(v, "/nas", true)
	if _, roRC := roFS.Create("/docs/denied.txt"); roRC != fuseEROFS {
		t.Fatalf("只读模式 Create 必须返回 EROFS (%d)，实际: %d", fuseEROFS, roRC)
	}
}

type quotaMockDriver struct {
	*fakedriver.FakeDriver
	total int64
	used  int64
}

func (q *quotaMockDriver) Quota(_ context.Context) (driver.QuotaInfo, error) {
	return driver.QuotaInfo{Total: q.total, Used: q.used}, nil
}

func TestLinuxFUSEOpenWithFlagsSafetyPromoteAndStatfs(t *testing.T) {
	ctx := context.Background()
	var putCount int
	qDrv := &quotaMockDriver{
		FakeDriver: fakedriver.New("acc-rw", "Fake", nil),
		total:      100 << 30,
		used:       25 << 30,
	}
	_ = qDrv.Put(ctx, "/", "orig.txt", bytes.NewReader([]byte("0123456789")), 10, time.Now())
	qDrv.SetFaultHook(func(op, _ string) error {
		if op == "put" {
			putCount++
		}
		return nil
	})

	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	if err := v.Mount(store.Mount{
		ID:        "m-rw",
		AccountID: "acc-rw",
		VFSPath:   "/rw",
		Profile:   vfs.ProfileDocs,
	}, qDrv); err != nil {
		t.Fatal(err)
	}
	fs := NewVFSFileSystem(v, "/rw", false)

	// 1. O_RDWR 无 O_TRUNC 打开后仅读取并关闭：不得清空文件，也不得触发无效上传。
	fh, rc := fs.OpenWithFlags("/orig.txt", true, false, false, false)
	if rc != fuseOK {
		t.Fatalf("O_RDWR open failed: %d", rc)
	}
	buf := make([]byte, 10)
	if n := fs.ReadAt(fh, buf, 0); n != 10 || string(buf) != "0123456789" {
		t.Fatalf("O_RDWR read mismatch: n=%d got=%q", n, string(buf))
	}
	if rc := fs.Release(fh); rc != fuseOK {
		t.Fatalf("O_RDWR release failed: %d", rc)
	}
	if putCount != 0 {
		t.Fatalf("untouched O_RDWR handle must not upload, putCount=%d", putCount)
	}

	// 2. O_RDWR 无 O_TRUNC 局部改写中间字节 + 同句柄回读 + Release 保留前后缀。
	fh, rc = fs.OpenWithFlags("/orig.txt", true, false, false, false)
	if rc != fuseOK {
		t.Fatalf("O_RDWR patch open failed: %d", rc)
	}
	if n := fs.WriteAt(fh, []byte("ABCD"), 3); n != 4 {
		t.Fatalf("middle patch WriteAt failed: %d", n)
	}
	check := make([]byte, 10)
	if n := fs.ReadAt(fh, check, 0); n != 10 || string(check) != "012ABCD789" {
		t.Fatalf("same-handle read-after-write mismatch: n=%d got=%q", n, string(check))
	}
	if rc := fs.Release(fh); rc != fuseOK {
		t.Fatalf("O_RDWR patch release failed: %d", rc)
	}
	rfh, rc := fs.Open("/orig.txt")
	if rc != fuseOK {
		t.Fatalf("reopen failed: %d", rc)
	}
	if n := fs.ReadAt(rfh, check, 0); n != 10 || string(check) != "012ABCD789" {
		t.Fatalf("persisted patched content mismatch: n=%d got=%q", n, string(check))
	}
	_ = fs.Release(rfh)

	// 3. O_APPEND 追加写到文件末尾。
	afh, rc := fs.OpenWithFlags("/orig.txt", true, false, false, true)
	if rc != fuseOK {
		t.Fatalf("O_APPEND open failed: %d", rc)
	}
	if n := fs.WriteAt(afh, []byte("XYZ"), 0); n != 3 {
		t.Fatalf("O_APPEND write failed: %d", n)
	}
	if rc := fs.Release(afh); rc != fuseOK {
		t.Fatalf("O_APPEND release failed: %d", rc)
	}
	entApp, err := v.Stat(ctx, "/rw/orig.txt")
	if err != nil || entApp.Size != 13 {
		t.Fatalf("O_APPEND size mismatch: ent=%+v err=%v", entApp, err)
	}

	// 4. 顺序写 curSize > 0 后回跳偏移 0 修补文件头（Office/ZIP/MP4 关键场景）。
	zfh, rc := fs.Create("/archive.zip")
	if rc != fuseOK {
		t.Fatalf("Create archive.zip failed: %d", rc)
	}
	if n := fs.WriteAt(zfh, []byte("XXXX_PAYLOAD"), 0); n != 12 {
		t.Fatalf("initial seq write failed: %d", n)
	}
	if n := fs.WriteAt(zfh, []byte("PK03"), 0); n != 4 {
		t.Fatalf("header patch after seq write (curSize>0) failed: %d", n)
	}
	if rc := fs.Release(zfh); rc != fuseOK {
		t.Fatalf("Release patched archive.zip failed: %d", rc)
	}
	zrfh, _ := fs.Open("/archive.zip")
	zbuf := make([]byte, 12)
	if n := fs.ReadAt(zrfh, zbuf, 0); n != 12 || string(zbuf) != "PK03_PAYLOAD" {
		t.Fatalf("patched archive.zip content mismatch: n=%d got=%q", n, string(zbuf))
	}
	_ = fs.Release(zrfh)

	// 5. 路径级 Truncate(size > 0) 截断已有文件。
	if rc := fs.Truncate("/archive.zip", 4, 0); rc != fuseOK {
		t.Fatalf("path-based Truncate(4) failed: %d", rc)
	}
	tEnt, err := v.Stat(ctx, "/rw/archive.zip")
	if err != nil || tEnt.Size != 4 {
		t.Fatalf("truncated size mismatch: ent=%+v err=%v", tEnt, err)
	}

	// 6. Statfs 优先报告驱动真实配额，无配额时回退 1 PiB 虚拟容量。
	total, free := fs.Statfs()
	if total != uint64(100<<30) || free != uint64(75<<30) {
		t.Fatalf("expected real quota (100GiB, 75GiB), got (%d, %d)", total, free)
	}
	noQDrv := &quotaMockDriver{
		FakeDriver: fakedriver.New("acc-noq", "Fake", nil),
		total:      0,
		used:       0,
	}
	vNoQ := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	_ = vNoQ.Mount(store.Mount{ID: "m-noq", AccountID: "acc-noq", VFSPath: "/noq", Profile: vfs.ProfileStream}, noQDrv)
	totalFB, freeFB := NewVFSFileSystem(vNoQ, "/noq", false).Statfs()
	if totalFB != fallbackStatfsTotal || freeFB != fallbackStatfsFree {
		t.Fatalf("expected fallback 1PiB quota, got (%d, %d)", totalFB, freeFB)
	}
}
