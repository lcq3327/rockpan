//go:build windows

package windows

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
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

func TestExpandMountPoints2KeysAndPercentDecoding(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "token_webdav_unc_strips_davwwwroot_first",
			in:   `\\127.0.0.1@8730\DavWWWRoot\dav\f757b5636246e7ba734de43053e27724\t-55dd`,
			want: []string{
				`##127.0.0.1@8730#dav#f757b5636246e7ba734de43053e27724#t-55dd`,
				`##127.0.0.1@8730#DavWWWRoot#dav#f757b5636246e7ba734de43053e27724#t-55dd`,
			},
		},
		{
			name: "http_url_strips_davwwwroot_first",
			in:   `http://127.0.0.1:8730/drive-a`,
			want: []string{
				`##127.0.0.1@8730#drive-a`,
				`##127.0.0.1@8730#DavWWWRoot#drive-a`,
			},
		},
		{
			name: "https_ssl_non_ascii_url",
			in:   `https://dav.example.com:8443/%E6%96%87%E6%A1%A3/team`,
			want: []string{
				`##dav.example.com@SSL@8443#文档#team`,
				`##dav.example.com@SSL@8443#DavWWWRoot#文档#team`,
			},
		},
		{
			name: "mixed_case_davwwwroot",
			in:   `\\127.0.0.1@8730\davwwwroot\u-0f00`,
			want: []string{
				`##127.0.0.1@8730#u-0f00`,
				`##127.0.0.1@8730#davwwwroot#u-0f00`,
			},
		},
		{
			name: "root_davwwwroot_no_strip",
			in:   `\\127.0.0.1@8730\DavWWWRoot\`,
			want: []string{
				`##127.0.0.1@8730#DavWWWRoot`,
			},
		},
		{
			name: "smb_unc_unchanged",
			in:   `\\fileserver\share\`,
			want: []string{
				`##fileserver#share`,
			},
		},
	}
	for _, tc := range cases {
		got := expandMountPoints2Keys(tc.in)
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s: expandMountPoints2Keys(%q) = %v, want %v", tc.name, tc.in, got, tc.want)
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
	for _, want := range []string{"我的项目盘", "한글·日本語_📁"} {
		if err := writeLabelToRegistryPath(registry.CURRENT_USER, testBase, keyName, want); err != nil {
			t.Fatalf("覆盖更新隔离 HKCU 卷标(%q)失败: %v", want, err)
		}
		k, err := registry.OpenKey(registry.CURRENT_USER, testBase+`\`+keyName, registry.QUERY_VALUE)
		if err != nil {
			t.Fatalf("读回隔离注册表键失败: %v", err)
		}
		got, _, err := k.GetStringValue(labelFromRegValueName)
		_ = k.Close()
		if err != nil || got != want {
			t.Fatalf("读回 %s 异常: got=%q want=%q err=%v", labelFromRegValueName, got, want, err)
		}
	}
	if err := deleteLabelKeyFromRegistryPath(registry.CURRENT_USER, testBase, keyName); err != nil {
		t.Fatalf("删除隔离注册表键失败: %v", err)
	}
	if err := deleteLabelKeyFromRegistryPath(registry.CURRENT_USER, testBase, keyName); err != nil {
		t.Fatalf("幂等删除不存在键不应报错: %v", err)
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
		deleted  []string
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
		deleteLabelKey: func(keyName string) error {
			mu.Lock()
			defer mu.Unlock()
			deleted = append(deleted, keyName)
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

	// 1. WebDAV WNetGetConnectionW 命中：必须同时写入无 #DavWWWRoot# 主键与含 #DavWWWRoot# 兼容键。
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
	wantWrites := []regWrite{
		{key: "##127.0.0.1@8730#drive-z", label: "百度云盘 - F1A2"},
		{key: "##127.0.0.1@8730#DavWWWRoot#drive-z", label: "百度云盘 - F1A2"},
	}
	if !reflect.DeepEqual(writes, wantWrites) {
		t.Fatalf("WebDAV 卷标写入记录异常: got=%+v want=%+v", writes, wantWrites)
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
	wantFallback := []regWrite{
		{key: "##127.0.0.1@8730#drive-z", label: "归档工作盘"},
		{key: "##127.0.0.1@8730#DavWWWRoot#drive-z", label: "归档工作盘"},
	}
	if !reflect.DeepEqual(writes, wantFallback) {
		t.Fatalf("回退 RemoteUNC 写入键异常: got=%+v want=%+v", writes, wantFallback)
	}

	// 3. WinFsp 挂载写入 MountPoints2\<LetterChar> 并测试异常初始卷标自动清洗不丢弃。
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
	mgr.applyInitialVolumeLabel(ctx, "Y:", "", wfAct, "")
	mgr.applyInitialVolumeLabel(ctx, "Y:", "盘:名/测试\u200B", wfAct, "")
	mgr.applyInitialVolumeLabel(ctx, "Y:", strings.Repeat("云", 80), wfAct, "")
	gbk := string([]byte{0xB0, 0xD9, 0xB6, 0xC8, 0xCD, 0xF8, 0xC5, 0xCC})
	mgr.applyInitialVolumeLabel(ctx, "Y:", gbk, wfAct, "")
	wantWF := []regWrite{
		{key: "Y", label: "RockPan"},
		{key: "Y", label: "盘 名 测试"},
		{key: "Y", label: strings.Repeat("云", 64)},
		{key: "Y", label: "百度网盘"},
	}
	if !reflect.DeepEqual(writes, wantWF) {
		t.Fatalf("WinFsp 异常初始卷标清洗结果异常: got=%+v want=%+v", writes, wantWF)
	}

	// 4. 预写 WebDAV 卷标与一次性令牌临时键清理（绝不删除固定路径键）。
	writes = nil
	tokURL := "http://127.0.0.1:8730/dav/abcdef0123456789/t-55dd"
	mgr.preApplyWebDAVVolumeLabel(ctx, "联通云盘 - 2BC4", tokURL)
	wantPre := []regWrite{
		{key: "##127.0.0.1@8730#dav#abcdef0123456789#t-55dd", label: "联通云盘 - 2BC4"},
		{key: "##127.0.0.1@8730#DavWWWRoot#dav#abcdef0123456789#t-55dd", label: "联通云盘 - 2BC4"},
	}
	if !reflect.DeepEqual(writes, wantPre) {
		t.Fatalf("preApplyWebDAVVolumeLabel 异常: got=%+v want=%+v", writes, wantPre)
	}
	mgr.cleanupEphemeralTokenLabelKeys("http://127.0.0.1:8730/drive-z")
	if len(deleted) != 0 {
		t.Fatalf("非令牌键绝不应被删除: %v", deleted)
	}
	mgr.cleanupEphemeralTokenLabelKeys(tokURL)
	wantDel := []string{
		"##127.0.0.1@8730#dav#abcdef0123456789#t-55dd",
		"##127.0.0.1@8730#DavWWWRoot#dav#abcdef0123456789#t-55dd",
	}
	if !reflect.DeepEqual(deleted, wantDel) {
		t.Fatalf("cleanupEphemeralTokenLabelKeys 异常: got=%v want=%v", deleted, wantDel)
	}

	// 5. 严格改名输入校验（非法系统盘、空串、非法符、零宽符、无效 UTF-8、未挂载盘符）。
	if err := mgr.RenameVolume(ctx, "C:", "非法系统盘"); err == nil {
		t.Fatalf("系统盘 C: 应拒绝改名")
	}
	for _, bad := range []string{"", "bad/name", "零宽\u200B盘", string([]byte{0xB0, 0xD9})} {
		if err := mgr.RenameVolume(ctx, "Z:", bad); err == nil {
			t.Fatalf("非法卷标 %q 应被拒绝", bad)
		}
	}
	if err := mgr.RenameVolume(ctx, "X:", "未挂载盘"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("未挂载盘符期望返回 ErrNotFound，实际=%v", err)
	}

	// 6. 并发 -race 压测。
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
