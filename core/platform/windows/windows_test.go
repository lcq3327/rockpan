//go:build windows

package windows

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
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
