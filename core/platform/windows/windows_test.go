//go:build windows

package windows

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

func TestPreflightAndDriveLetters(t *testing.T) {
	mgr := New()
	rep, err := mgr.PreflightCheck(context.Background())
	if err != nil {
		t.Fatalf("PreflightCheck 失败: %v", err)
	}
	if rep.OS != "windows" || len(rep.Items) < 5 {
		t.Fatalf("预检报告异常: %+v", rep)
	}
	t.Logf("Preflight Ready=%v Elevated=%v WinFsp=%v Items=%d", rep.Ready, rep.IsElevated, rep.WinFspInstalled, len(rep.Items))

	free, err := mgr.AvailableDriveLetters()
	if err != nil || len(free) == 0 {
		t.Fatalf("AvailableDriveLetters 异常: free=%v err=%v", free, err)
	}
	if _, err := platform.NormalizeDriveLetter("C:"); err == nil {
		t.Fatalf("系统盘 C: 应被拒绝作为挂载目标")
	}
}

// TestLiveDriveMountReadAndUnmount 在宿主机真实挂载空闲盘符，读取虚拟网盘文件并干净卸载。
func TestLiveDriveMountReadAndUnmount(t *testing.T) {
	ctx := context.Background()
	mgr := New()
	rep, err := mgr.PreflightCheck(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Ready {
		t.Skipf("当前宿主机 WebClient 预检未就绪，跳过实盘挂载测试: %+v", rep)
	}
	free, err := mgr.AvailableDriveLetters()
	if err != nil || len(free) == 0 {
		t.Skip("无空闲盘符可供测试")
	}
	letter := free[0]

	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	fake := fakedriver.New("acc-win", "139Yun", nil)
	now := time.Now()
	_ = fake.Put(ctx, "/", "hello_rockpan.txt", bytes.NewReader([]byte("mounted-ok")), 10, now)
	_ = fake.Put(ctx, "/", "文档:测试?.md", bytes.NewReader([]byte("# note")), 6, now)

	if err := v.Mount(store.Mount{
		ID:        "m-win",
		AccountID: "acc-win",
		VFSPath:   "/yun139",
		Letter:    letter,
		Profile:   "stream",
	}, fake); err != nil {
		t.Fatal(err)
	}

	srv, err := gw.NewServer(gw.Config{
		ListenAddr: "127.0.0.1:0",
		VFS:        v,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	user, key := srv.Credentials()
	act, err := mgr.Mount(ctx, platform.MountRequest{
		MountID:    "m-win",
		Letter:     letter,
		GatewayURL: srv.BaseURL(),
		VFSPath:    "/yun139",
		Username:   user,
		AuthKey:    key,
	})
	if err != nil {
		// 若宿主机 WebClient 服务尚未由管理员首次启动，记录原因并跳过硬挂接断言。
		t.Skipf("宿主机 WNet 盘符映射未唤醒 WebClient 服务（%v）", err)
	}
	defer func() {
		_ = mgr.UnmountAll(ctx)
	}()

	t.Logf("已成功挂载盘符 %s -> %s", act.Letter, act.RemoteUNC)

	entries, err := os.ReadDir(act.Letter + `\`)
	if err != nil {
		t.Fatalf("通过系统盘符 %s 读取目录失败: %v", act.Letter, err)
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if n == "." || n == ".." {
			continue
		}
		names = append(names, n)
	}
	t.Logf("盘符 %s os.ReadDir 有效条目: %v", act.Letter, names)
	if len(names) != 2 {
		t.Fatalf("期望盘符下列出 2 个文件，实际=%d (%v)", len(names), names)
	}

	psOut, err := exec.Command("powershell.exe", "-NoProfile", "-Command", `Get-ChildItem -LiteralPath "`+act.Letter+`\" | Select-Object -ExpandProperty Name`).CombinedOutput()
	if err != nil {
		t.Fatalf("Get-ChildItem %s 失败: %v out=%s", act.Letter, err, string(psOut))
	}
	t.Logf("Get-ChildItem %s 输出:\n%s", act.Letter, strings.TrimSpace(string(psOut)))
	content, err := os.ReadFile(filepath.Join(act.Letter+`\`, "hello_rockpan.txt"))
	if err != nil || string(content) != "mounted-ok" {
		t.Fatalf("通过系统盘符读取文件内容异常: got=%q err=%v", string(content), err)
	}

	if err := mgr.Unmount(ctx, letter); err != nil {
		t.Fatalf("卸载盘符 %s 失败: %v", letter, err)
	}
	if _, statErr := os.Stat(act.Letter + `\`); statErr == nil {
		t.Fatalf("卸载后盘符 %s 仍可访问，未干净消失", act.Letter)
	}
}

type huge5GiBMockDriver struct {
	*fakedriver.FakeDriver
	hugeSize int64
}

func (h *huge5GiBMockDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	if relPath == "/movie_5gib.mkv" {
		return driver.Entry{
			ID:      "huge-1",
			Path:    "/movie_5gib.mkv",
			Name:    "movie_5gib.mkv",
			Size:    h.hugeSize,
			ModTime: time.Unix(1733500000, 0),
			IsDir:   false,
		}, nil
	}
	return h.FakeDriver.Stat(ctx, relPath)
}

func (h *huge5GiBMockDriver) ResolveLink(ctx context.Context, relPath string, hdr http.Header) (*driver.ResolvedLink, error) {
	if relPath == "/movie_5gib.mkv" {
		return &driver.ResolvedLink{
			Policy:        driver.LinkMustProxy,
			ContentLength: h.hugeSize,
			Header:        make(http.Header),
			OpenRange: func(_ context.Context, start, _ int64) (io.ReadCloser, error) {
				// 确定性生成从 64 位偏移 start 开始的数据字节（无需占用 5GiB 内存即可验证 >4GB 寻址）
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

func TestWinFspFS64BitLargeOffsetAndWriteOps(t *testing.T) {
	ctx := context.Background()
	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	const fiveGiB = int64(5) << 30 // 5,368,709,120 字节（突破 32 位 4GB 上限）

	mockDrv := &huge5GiBMockDriver{
		FakeDriver: fakedriver.New("acc-wf", "Quark", nil),
		hugeSize:   fiveGiB,
	}
	if err := v.Mount(store.Mount{
		ID:        "m-wf",
		AccountID: "acc-wf",
		VFSPath:   "/quark",
		Profile:   "docs",
	}, mockDrv); err != nil {
		t.Fatal(err)
	}

	fsBridge := NewVFSFileSystem(v, "/quark", false)

	// 1. 验证 >4GB (5GiB) 64 位 Getattr 与高偏移随机拖动读取（4.5 GiB 处）
	attr, rc := fsBridge.Getattr("/movie_5gib.mkv", 0)
	if rc != fuseOK || attr.Size != fiveGiB {
		t.Fatalf("期望 5GiB 大小 (%d)，实际 attr=%+v rc=%d", fiveGiB, attr, rc)
	}
	rFH, rc := fsBridge.Open("/movie_5gib.mkv")
	if rc != fuseOK {
		t.Fatalf("Open 5GiB 文件失败: rc=%d", rc)
	}
	seekOff := (int64(4) << 30) + 512*1024*1024 + 137 // ~4.5 GiB + 137B
	readBuf := make([]byte, 128)
	n := fsBridge.ReadAt(rFH, readBuf, seekOff)
	if n != len(readBuf) {
		t.Fatalf("4.5GiB 高偏移读取长度异常: got=%d want=%d", n, len(readBuf))
	}
	for i, b := range readBuf {
		wantB := byte((seekOff + int64(i)) % 251)
		if b != wantB {
			t.Fatalf("4.5GiB 偏移字节校验不匹配 idx=%d got=%d want=%d", i, b, wantB)
		}
	}
	_ = fsBridge.Release(rFH)

	// 2. 验证目录创建、顺序写入提交、乱序随机偏移写入、重命名与删除
	if rc := fsBridge.Mkdir("/docs"); rc != fuseOK {
		t.Fatalf("Mkdir 失败: rc=%d", rc)
	}
	wFH, rc := fsBridge.Create("/docs/report.txt")
	if rc != fuseOK {
		t.Fatalf("Create 失败: rc=%d", rc)
	}
	payload := []byte("winfsp-native-write-ok")
	if wn := fsBridge.WriteAt(wFH, payload, 0); wn != len(payload) {
		t.Fatalf("WriteAt 异常: wn=%d", wn)
	}
	if rc := fsBridge.Release(wFH); rc != fuseOK {
		t.Fatalf("Release 提交失败: rc=%d", rc)
	}

	// 乱序偏移写入验证（先写偏移 5，再写偏移 0）
	randFH, rc := fsBridge.Create("/docs/random.bin")
	if rc != fuseOK {
		t.Fatalf("Create random.bin 失败: rc=%d", rc)
	}
	_ = fsBridge.WriteAt(randFH, []byte("WORLD"), 5)
	_ = fsBridge.WriteAt(randFH, []byte("HELLO"), 0)
	if rc := fsBridge.Release(randFH); rc != fuseOK {
		t.Fatalf("Release random.bin 失败: rc=%d", rc)
	}

	if rc := fsBridge.Rename("/docs/report.txt", "/docs/renamed.txt"); rc != fuseOK {
		t.Fatalf("Rename 失败: rc=%d", rc)
	}
	listEntries, rc := fsBridge.ReadDir("/docs")
	if rc != fuseOK || len(listEntries) != 2 {
		t.Fatalf("ReadDir 期望 2 项，实际 rc=%d entries=%+v", rc, listEntries)
	}
	if rc := fsBridge.Remove("/docs/renamed.txt"); rc != fuseOK {
		t.Fatalf("Remove 失败: rc=%d", rc)
	}

	// 3. 验证显式要求 BackendWinFsp 且宿主机未装 WinFsp 时返回清晰的 ErrNotSupported（不触发进程退出）
	mgr := New()
	if installed, _ := detectWinFsp(); !installed {
		_, mErr := mgr.Mount(ctx, platform.MountRequest{
			MountID:          "m-force-wf",
			Letter:           "Z:",
			VFSPath:          "/quark",
			PreferredBackend: platform.BackendWinFsp,
			VFS:              v,
		})
		if !errors.Is(mErr, errs.ErrNotSupported) {
			t.Fatalf("未装 WinFsp 时显式指定 BackendWinFsp 应返回 ErrNotSupported，实际: %v", mErr)
		}
	}
}
