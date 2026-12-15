//go:build windows

package windows

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/platform"
	"golang.org/x/sys/windows/registry"
)

func TestEscapeMountPoints2Key(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{
			in:   `\\127.0.0.1@8730\DavWWWRoot\drive-a`,
			want: `##127.0.0.1@8730#DavWWWRoot#drive-a`,
		},
		{
			in:   `\\127.0.0.1@8730\DavWWWRoot\`,
			want: `##127.0.0.1@8730#DavWWWRoot`,
		},
		{
			in:   `http://127.0.0.1:8730/drive-a`,
			want: `##127.0.0.1@8730#DavWWWRoot#drive-a`,
		},
		{
			in:   `http://127.0.0.1:80/`,
			want: `##127.0.0.1#DavWWWRoot`,
		},
		{
			in:   `https://dav.example.com:8443/docs/team`,
			want: `##dav.example.com@SSL@8443#DavWWWRoot#docs#team`,
		},
		{
			in:   `\\fileserver\share\`,
			want: `##fileserver#share`,
		},
		{
			in:   "",
			want: "",
		},
	}
	for _, tc := range cases {
		if got := escapeMountPoints2Key(tc.in); got != tc.want {
			t.Fatalf("escapeMountPoints2Key(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func deleteTestRegistryTree(root registry.Key, subKey string) {
	k, err := registry.OpenKey(root, subKey, registry.ENUMERATE_SUB_KEYS)
	if err == nil {
		names, _ := k.ReadSubKeyNames(-1)
		_ = k.Close()
		for _, n := range names {
			deleteTestRegistryTree(root, subKey+`\`+n)
		}
	}
	_ = registry.DeleteKey(root, subKey)
}

func TestWriteLabelToIsolatedHKCURegistry(t *testing.T) {
	testBase := fmt.Sprintf(`Software\RockPanTest\MountPoints2_%d`, time.Now().UnixNano())
	t.Cleanup(func() {
		deleteTestRegistryTree(registry.CURRENT_USER, testBase)
		_ = registry.DeleteKey(registry.CURRENT_USER, `Software\RockPanTest`)
	})

	keyName := escapeMountPoints2Key(`\\127.0.0.1@8730\DavWWWRoot\drive-test`)
	if err := writeLabelToRegistryPath(registry.CURRENT_USER, testBase, keyName, "天翼云盘 - A3F9"); err != nil {
		t.Fatalf("写入隔离 HKCU 卷标失败: %v", err)
	}
	if err := writeLabelToRegistryPath(registry.CURRENT_USER, testBase, keyName, "我的项目盘"); err != nil {
		t.Fatalf("覆盖更新隔离 HKCU 卷标失败: %v", err)
	}

	k, err := registry.OpenKey(registry.CURRENT_USER, testBase+`\`+keyName, registry.QUERY_VALUE)
	if err != nil {
		t.Fatalf("读回隔离注册表键失败: %v", err)
	}
	defer k.Close()
	got, _, err := k.GetStringValue(labelFromRegValueName)
	if err != nil || got != "我的项目盘" {
		t.Fatalf("读回 %s 异常: got=%q err=%v", labelFromRegValueName, got, err)
	}
}

func TestRenameVolumeAndInitialLabelWithMockOps(t *testing.T) {
	ctx := context.Background()

	type regWrite struct {
		key   string
		label string
	}
	var (
		mu       sync.Mutex
		writes   []regWrite
		notified []string
		wnetResp string
		wnetErr  error
		exists   bool
	)

	mgr := New()
	mgr.labelOps = &volumeLabelOps{
		wnetGetConnection: func(letter string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			return wnetResp, wnetErr
		},
		writeLabelReg: func(keyName, label string) error {
			mu.Lock()
			defer mu.Unlock()
			writes = append(writes, regWrite{key: keyName, label: label})
			return nil
		},
		notifyShell: func(letter string) {
			mu.Lock()
			defer mu.Unlock()
			notified = append(notified, letter)
		},
		driveExists: func(letter string) bool {
			mu.Lock()
			defer mu.Unlock()
			return exists
		},
	}

	// 1. WebDAV WNetGetConnectionW 命中 + 回退去重测试：写入一次 HKCU 键并触发 SHChangeNotify，不断开 active。
	mgr.mu.Lock()
	mgr.active["Z:"] = platform.ActiveMount{
		MountID:   "mnt-1",
		Letter:    "Z:",
		Backend:   platform.BackendWebDAV,
		RemoteUNC: "http://127.0.0.1:8730/drive-z",
		VFSPath:   "/drive-z",
	}
	mgr.mu.Unlock()
	wnetResp = `\\127.0.0.1@8730\DavWWWRoot\drive-z`

	if err := mgr.RenameVolume(ctx, "z", "百度云盘 - F1A2"); err != nil {
		t.Fatalf("RenameVolume 失败: %v", err)
	}
	if len(writes) != 1 || writes[0].key != "##127.0.0.1@8730#DavWWWRoot#drive-z" || writes[0].label != "百度云盘 - F1A2" {
		t.Fatalf("WebDAV 卷标写入记录异常: %+v", writes)
	}
	if len(notified) != 1 || notified[0] != "Z:" {
		t.Fatalf("Explorer 刷新通知异常: %+v", notified)
	}
	if active := mgr.ListActiveMounts(); len(active) != 1 || active[0].Letter != "Z:" {
		t.Fatalf("RenameVolume 不应卸载或移除活动挂载: %+v", active)
	}

	// 2. WNetGetConnectionW 失败时自动回退 ActiveMount.RemoteUNC。
	writes = nil
	notified = nil
	wnetResp = ""
	wnetErr = errors.New("not connected")
	if err := mgr.RenameVolume(ctx, "Z:", "归档工作盘"); err != nil {
		t.Fatalf("WNet 回退 RemoteUNC 改名失败: %v", err)
	}
	if len(writes) != 1 || writes[0].key != "##127.0.0.1@8730#DavWWWRoot#drive-z" || writes[0].label != "归档工作盘" {
		t.Fatalf("回退 RemoteUNC 写入键异常: %+v", writes)
	}

	// 3. WinFsp 挂载写入 MountPoints2\<LetterChar> 并测试 Mount 初始卷标应用。
	writes = nil
	notified = nil
	wfAct := platform.ActiveMount{
		MountID:   "mnt-wf",
		Letter:    "Y:",
		Backend:   platform.BackendWinFsp,
		RemoteUNC: "winfsp://quark",
		VFSPath:   "/quark",
	}
	mgr.mu.Lock()
	mgr.active["Y:"] = wfAct
	mgr.mu.Unlock()
	mgr.applyInitialVolumeLabel(ctx, "Y:", "夸克网盘 - 9B2C", wfAct, "")
	if len(writes) != 1 || writes[0].key != "Y" || writes[0].label != "夸克网盘 - 9B2C" {
		t.Fatalf("WinFsp 初始卷标写入异常: %+v", writes)
	}

	// 4. 错误输入与未挂载盘符校验。
	if err := mgr.RenameVolume(ctx, "C:", "非法系统盘"); err == nil {
		t.Fatalf("系统盘 C: 应拒绝改名")
	}
	if err := mgr.RenameVolume(ctx, "Z:", ""); err == nil {
		t.Fatalf("空卷标应被拒绝")
	}
	if err := mgr.RenameVolume(ctx, "Z:", "bad/name"); err == nil {
		t.Fatalf("含路径分隔符的卷标应被拒绝")
	}
	if err := mgr.RenameVolume(ctx, "X:", "未挂载盘"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("未挂载盘符期望返回 ErrNotFound，实际=%v", err)
	}

	// 5. 并发 -race 压测。
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_ = mgr.RenameVolume(ctx, "Z:", fmt.Sprintf("并发卷标-%d", idx))
			_ = mgr.RenameVolume(ctx, "Y:", fmt.Sprintf("WinFsp-%d", idx))
		}(i)
	}
	wg.Wait()
}
