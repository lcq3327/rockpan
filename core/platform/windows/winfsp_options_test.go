//go:build windows

package windows

import (
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

func TestBuildWinFspMountOptions(t *testing.T) {
	// 1. 常规中文与只读标志。
	opts := buildWinFspMountOptions(platform.MountRequest{
		VolumeName: "天翼云盘 - 0D96",
		ReadOnly:   true,
	})
	joined := strings.Join(opts, "|")
	if !strings.Contains(joined, "-o|volname=天翼云盘 - 0D96") || !strings.Contains(joined, "-o|ro") {
		t.Fatalf("buildWinFspMountOptions 常规中文参数异常: %v", opts)
	}

	// 2. 英文逗号必须被转成全角逗号，防止 fuse_opt_parse 误拆选项。
	commaOpts := buildWinFspMountOptions(platform.MountRequest{
		VolumeName: "工作盘,备份,2026",
	})
	var volArg string
	for _, o := range commaOpts {
		if strings.HasPrefix(o, "volname=") {
			volArg = strings.TrimPrefix(o, "volname=")
		}
	}
	if volArg != "工作盘，备份，2026" || strings.Contains(volArg, ",") {
		t.Fatalf("WinFsp volname 逗号转义异常: %q (opts=%v)", volArg, commaOpts)
	}

	// 3. 超长 Emoji 代理对截断至 <= 32 UTF-16 码元且不产生损坏字符。
	longOpts := buildWinFspMountOptions(platform.MountRequest{
		VolumeName: strings.Repeat("云", 20) + strings.Repeat("📁", 10),
	})
	for _, o := range longOpts {
		if strings.HasPrefix(o, "volname=") {
			val := strings.TrimPrefix(o, "volname=")
			if !utf8.ValidString(val) || len(utf16.Encode([]rune(val))) > platform.MaxKernelVolumeLabelUTF16 {
				t.Fatalf("超长 WinFsp volname 截断异常: units=%d val=%q", len(utf16.Encode([]rune(val))), val)
			}
		}
	}

	// 4. 空串 / 非法字符 / GBK 传统字节流均可生成合法 volname。
	emptyOpts := buildWinFspMountOptions(platform.MountRequest{VolumeName: `\/:*?"<>|`})
	if !strings.Contains(strings.Join(emptyOpts, "|"), "volname=RockPan") {
		t.Fatalf("空/非法 volname 未回退 RockPan: %v", emptyOpts)
	}

	gbk := string([]byte{0xB0, 0xD9, 0xB6, 0xC8, 0xCD, 0xF8, 0xC5, 0xCC})
	gbkOpts := buildWinFspMountOptions(platform.MountRequest{VolumeName: gbk})
	if !strings.Contains(strings.Join(gbkOpts, "|"), "volname=百度网盘") {
		t.Fatalf("GBK volname 未无损还原: %v", gbkOpts)
	}

	// 5. 按挂载场景档调优 WinFsp 内核属性缓存 TTL。
	cases := []struct {
		prof         string
		a, e, n      int
		wantOptToken string
	}{
		{vfs.ProfileTransfer, 0, 0, 0, "attr_timeout=0,entry_timeout=0,negative_timeout=0"},
		{vfs.ProfileObsidian, 2, 2, 1, "attr_timeout=2,entry_timeout=2,negative_timeout=1"},
		{vfs.ProfileStream, 5, 5, 2, "attr_timeout=5,entry_timeout=5,negative_timeout=2"},
		{vfs.ProfileDocs, 10, 10, 2, "attr_timeout=10,entry_timeout=10,negative_timeout=2"},
		{vfs.ProfileBackup, 10, 10, 2, "attr_timeout=10,entry_timeout=10,negative_timeout=2"},
	}
	for _, tc := range cases {
		a, e, n := winFspCacheTimeoutsForProfile(tc.prof)
		if a != tc.a || e != tc.e || n != tc.n {
			t.Fatalf("profile=%s timeouts=(%d,%d,%d) want=(%d,%d,%d)", tc.prof, a, e, n, tc.a, tc.e, tc.n)
		}
		v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
		_ = v.Mount(store.Mount{ID: "m-" + tc.prof, AccountID: "acc", VFSPath: "/p", Profile: tc.prof}, fakedriver.New("acc", "Fake", nil))
		pOpts := buildWinFspMountOptions(platform.MountRequest{VFS: v, VFSPath: "/p", VolumeName: "Test"})
		if !strings.Contains(strings.Join(pOpts, "|"), tc.wantOptToken) {
			t.Fatalf("profile=%s missing %q in opts=%v", tc.prof, tc.wantOptToken, pOpts)
		}
	}
}
