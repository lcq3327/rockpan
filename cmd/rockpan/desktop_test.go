package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/store"
)

func TestSingleInstanceKeys(t *testing.T) {
	m1, w1 := singleInstanceKeys(`C:\Users\Alice\AppData\Local\RockPan\`)
	m2, w2 := singleInstanceKeys(`c:/users/alice/appdata/local/rockpan`)
	if m1 != m2 || w1 != w2 {
		t.Fatalf("expected identical keys across case/slash variants: (%q,%q) vs (%q,%q)", m1, w1, m2, w2)
	}
	if !strings.HasPrefix(m1, `Local\RockPanDesktopInstance_`) || !strings.HasPrefix(w1, "RockPanTray_") {
		t.Fatalf("unexpected key prefix: mutex=%q tray=%q", m1, w1)
	}
	m3, w3 := singleInstanceKeys(`C:\Users\Bob\AppData\Local\RockPan`)
	if m1 == m3 || w1 == w3 {
		t.Fatalf("expected distinct keys per data dir: (%q,%q) == (%q,%q)", m1, w1, m3, w3)
	}
}

func TestWindowBoundsRoundTripAndClamp(t *testing.T) {
	orig := windowBounds{
		X:         120,
		Y:         80,
		Width:     1360,
		Height:    840,
		HasPos:    true,
		Maximized: true,
	}
	raw := marshalWindowBounds(orig)
	parsed, ok := parseWindowBounds(raw)
	if !ok || parsed != orig {
		t.Fatalf("round-trip failed: ok=%v got=%+v want=%+v", ok, parsed, orig)
	}
	if _, ok := parseWindowBounds(`{"width":0,"height":500}`); ok {
		t.Fatalf("expected zero-width bounds to be rejected")
	}

	primary := rect32{Left: 0, Top: 0, Right: 1920, Bottom: 1040}

	// 离屏副屏坐标必须被夹回主屏工作区。
	offScreen := clampWindowBounds(windowBounds{X: 3000, Y: -500, Width: 1200, Height: 700, HasPos: true}, primary)
	if offScreen.X != 720 || offScreen.Y != 0 || offScreen.Width != 1200 || offScreen.Height != 700 {
		t.Fatalf("unexpected off-screen clamp: %+v", offScreen)
	}

	// 超大窗口必须受限于工作区尺寸。
	oversized := clampWindowBounds(windowBounds{X: 10, Y: 10, Width: 3000, Height: 2000, HasPos: true}, primary)
	if oversized.Width != 1920 || oversized.Height != 1040 || oversized.X != 0 || oversized.Y != 0 {
		t.Fatalf("unexpected oversized clamp: %+v", oversized)
	}

	// 无坐标时应在工作区居中。
	centered := clampWindowBounds(windowBounds{Width: 1240, Height: 760, HasPos: false}, primary)
	if !centered.HasPos || centered.X != 340 || centered.Y != 140 {
		t.Fatalf("unexpected centered bounds: %+v", centered)
	}

	// 极小分辨率屏下允许收缩至工作区尺寸。
	tiny := clampWindowBounds(windowBounds{Width: 1240, Height: 760, HasPos: false}, rect32{Left: 0, Top: 0, Right: 800, Bottom: 500})
	if tiny.Width != 800 || tiny.Height != 500 || tiny.X != 0 || tiny.Y != 0 {
		t.Fatalf("unexpected tiny screen clamp: %+v", tiny)
	}

	if got := scaleWindowDIP(860, 144); got != 1290 {
		t.Fatalf("scaleWindowDIP(860, 144) = %d, want 1290", got)
	}
	if got := scaleWindowDIP(860, 0); got != 860 {
		t.Fatalf("scaleWindowDIP(860, 0) = %d, want 860", got)
	}
}

func TestAutoStartHelpers(t *testing.T) {
	exe := filepath.Join("dir with space", "RockPan.exe")
	cmd := formatAutoStartCommand(exe)
	if !strings.HasPrefix(cmd, `"`) || !strings.HasSuffix(cmd, `" --minimized`) {
		t.Fatalf("unexpected autostart command: %q", cmd)
	}
	if !matchesAutoStartCommand(cmd, exe) {
		t.Fatalf("expected matching autostart command %q for %q", cmd, exe)
	}
	if !matchesAutoStartCommand(`"C:\Program Files\RockPan\RockPan.exe" --minimized`, `c:/program files/rockpan/rockpan.exe`) {
		t.Fatalf("expected case- and slash-insensitive match")
	}
	if matchesAutoStartCommand(`"C:\Old\RockPan.exe" --minimized`, `C:\New\RockPan.exe`) {
		t.Fatalf("expected moved exe path not to match")
	}
	if matchesAutoStartCommand("", exe) || extractCommandExePath("   ") != "" {
		t.Fatalf("expected empty command handling")
	}
}

func TestDesktopLabelsAndTooltip(t *testing.T) {
	if title := desktopWindowTitle(); title == "" || !strings.HasPrefix(title, "RockPan") {
		t.Fatalf("expected non-empty desktop title starting with RockPan, got %q", title)
	}
	if got := formatTrayTooltip("v2.7.2", 0); !strings.Contains(got, "v2.7.2") {
		t.Fatalf("unexpected idle tooltip: %q", got)
	}
	if got := formatTrayTooltip("v2.7.2", 3); !strings.Contains(got, "3 个盘符") {
		t.Fatalf("unexpected mounted tooltip: %q", got)
	}
	longVer := strings.Repeat("v", 200)
	if runes := []rune(formatTrayTooltip(longVer, 1)); len(runes) > 120 {
		t.Fatalf("tooltip exceeded 120 runes: %d", len(runes))
	}
	if got := formatTrayDriveMenuLabel(trayMountItem{Letter: "Z", Label: "百度网盘"}); got != "打开盘符 Z: (百度网盘)" {
		t.Fatalf("unexpected drive menu label: %q", got)
	}
	if got := formatTrayDriveMenuLabel(trayMountItem{Letter: "Y:\\"}); got != "打开盘符 Y:" {
		t.Fatalf("unexpected unlabeled drive menu label: %q", got)
	}
}

func TestRunParallelAutoMount(t *testing.T) {
	mounts := []store.Mount{
		{ID: "m1", Letter: "Z:", AutoMount: true},
		{ID: "m2", Letter: "Y:", AutoMount: false}, // must be skipped
		{ID: "m3", Letter: "X:", AutoMount: true},
		{ID: "m4", Letter: "W:", AutoMount: true},
		{ID: "m5", Letter: "V:", AutoMount: true},
		{ID: "m6", Letter: "U:", AutoMount: true},
		{ID: "m7", Letter: "T:", AutoMount: true},
	}

	var (
		inFlight atomic.Int64
		maxSeen  atomic.Int64
		skipped  atomic.Bool
	)
	updateMax := func(v int64) {
		for {
			cur := maxSeen.Load()
			if v <= cur || maxSeen.CompareAndSwap(cur, v) {
				return
			}
		}
	}

	okN, badN := runParallelAutoMount(context.Background(), mounts, 3, 2*time.Second, func(ctx context.Context, m store.Mount) error {
		if m.ID == "m2" {
			skipped.Store(true)
		}
		cur := inFlight.Add(1)
		updateMax(cur)
		defer inFlight.Add(-1)

		if m.ID == "m1" {
			time.Sleep(80 * time.Millisecond)
			return errors.New("offline drive")
		}
		time.Sleep(30 * time.Millisecond)
		return nil
	}, nil)

	if skipped.Load() {
		t.Fatalf("AutoMount=false entry must be skipped")
	}
	if okN != 5 || badN != 1 {
		t.Fatalf("unexpected counts: ok=%d bad=%d (want 5, 1)", okN, badN)
	}
	if maxSeen.Load() > 3 || maxSeen.Load() < 2 {
		t.Fatalf("expected bounded concurrency in [2,3], got %d", maxSeen.Load())
	}

	// 验证父上下文取消后立即停止派发剩余挂载。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	okC, badC := runParallelAutoMount(ctx, mounts, 2, time.Second, func(_ context.Context, _ store.Mount) error {
		return nil
	}, nil)
	if okC != 0 || badC != 0 {
		t.Fatalf("expected no mounts after canceled ctx, got ok=%d bad=%d", okC, badC)
	}
}

func TestWebView2EnvAndShellIntegrationHelpers(t *testing.T) {
	dir, args := resolveWebView2Env("/tmp/rockpan-data", "", "")
	if dir != filepath.Join("/tmp/rockpan-data", "webview2") {
		t.Fatalf("unexpected webview2 user data dir: %q", dir)
	}
	if !strings.Contains(args, "--disable-background-timer-throttling") {
		t.Fatalf("expected background throttling flag in default args, got %q", args)
	}

	dirOv, argsOv := resolveWebView2Env("/tmp/rockpan-data", "/custom/wv2", "--proxy-server=http://127.0.0.1:7890")
	if dirOv != "/custom/wv2" || argsOv != "--proxy-server=http://127.0.0.1:7890" {
		t.Fatalf("explicit env overrides must be preserved: (%q, %q)", dirOv, argsOv)
	}

	exe := `C:\Program Files\RockPan\RockPan.exe`
	cmd := formatShellUploadCommand(exe)
	if !strings.Contains(cmd, `--upload "%1"`) {
		t.Fatalf("unexpected shell upload cmd: %q", cmd)
	}
	if !matchesShellUploadCommand(cmd, exe) {
		t.Fatalf("expected shell upload command match")
	}
	if !matchesShellUploadCommand(`"c:/program files/rockpan/rockpan.exe" --upload "%1"`, exe) {
		t.Fatalf("expected case/slash-insensitive shell upload match")
	}
	if matchesShellUploadCommand(`"C:\Other\RockPan.exe" --upload "%1"`, exe) {
		t.Fatalf("expected moved exe not to match")
	}
	if matchesShellUploadCommand(formatAutoStartCommand(exe), exe) {
		t.Fatalf("autostart command without --upload must not match shell upload")
	}
}

func TestUploadIPCInboxAndTooltipStats(t *testing.T) {
	dataDir := t.TempDir()
	if err := enqueuePendingUploadPaths(dataDir, []string{"/a/one.txt", " ", "/a/one.txt", "/b/dir"}); err != nil {
		t.Fatalf("enqueue first batch failed: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := enqueuePendingUploadPaths(dataDir, []string{"/b/dir", "/c/two.mp4"}); err != nil {
		t.Fatalf("enqueue second batch failed: %v", err)
	}

	got := drainPendingUploadPaths(dataDir, 5*time.Minute)
	want := []string{"/a/one.txt", "/b/dir", "/c/two.mp4"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("drain mismatch: got=%v want=%v", got, want)
	}
	// 再次消费应为空（文件已清理）
	if again := drainPendingUploadPaths(dataDir, 5*time.Minute); len(again) != 0 {
		t.Fatalf("expected empty inbox after drain, got %v", again)
	}

	// 验证传输速率提示与 120 字符裁剪
	tip := formatTrayTooltipWithStats("v2.13.0", 2, trayTransferStats{
		ActiveCount: 3,
		DownloadBPS: 12 * 1024 * 1024,
		UploadBPS:   512 * 1024,
	})
	if !strings.Contains(tip, "2 盘") || !strings.Contains(tip, "传输(3)") || !strings.Contains(tip, "MB/s") {
		t.Fatalf("unexpected active tooltip: %q", tip)
	}
	if len([]rune(formatTrayTooltipWithStats(strings.Repeat("x", 200), 2, trayTransferStats{ActiveCount: 1, DownloadBPS: 2048}))) > 120 {
		t.Fatalf("tooltip with stats exceeded 120 runes")
	}
}

func TestWindowsSelfUpdateScriptAndHelpers(t *testing.T) {
	script := buildWindowsSelfUpdateScript(windowsSelfUpdateSpec{
		ParentPID:      4242,
		TargetExe:      `C:\Users\O'Brien\RockPan\RockPan.exe`,
		StagedExe:      `C:\Users\O'Brien\AppData\Local\RockPan\staging\updates\v2.16.0\RockPan.new.exe`,
		ExpectedSHA256: "ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789",
		BundleDir:      `C:\Users\O'Brien\AppData\Local\RockPan\staging\updates\v2.16.0\bundle`,
		StagedDir:      `C:\Users\O'Brien\AppData\Local\RockPan\staging\updates\v2.16.0`,
		RelaunchArgs:   buildSelfUpdateRelaunchArgs(`D:\CustomData`, `C:\DefaultData`),
	})
	for _, want := range []string{
		"$parentPid = 4242",
		"O''Brien",
		"abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
		"Get-FileHash",
		"Move-Item -LiteralPath $backupExe -Destination $targetExe -Force",
		"'--data-dir', 'D:\\CustomData'",
		"THIRD-PARTY-NOTICES.md",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("self-update script missing %q:\n%s", want, script)
		}
	}

	if args := buildSelfUpdateRelaunchArgs(`C:\Data`, `c:\data`); len(args) != 0 {
		t.Fatalf("expected empty relaunch args when using default data dir, got %v", args)
	}

	tmpDir := t.TempDir()
	if err := checkDirWritable(tmpDir); err != nil {
		t.Fatalf("expected temp dir writable: %v", err)
	}
	exeFile := filepath.Join(tmpDir, "RockPan.exe")
	bakFile := exeFile + ".bak"
	if err := os.WriteFile(bakFile, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	cleanupPreviousExeBackup(exeFile)
	if _, err := os.Stat(bakFile); !os.IsNotExist(err) {
		t.Fatalf("expected .bak cleanup to remove %s", bakFile)
	}
}

func TestTrayHealthTooltipAndMenuSummary(t *testing.T) {
	if got := formatTrayTooltipWithHealth("v2.26.0", 2, trayTransferStats{ActiveCount: 1, DownloadBPS: 2048}, trayHealthStats{VaultLocked: true}); !strings.Contains(got, "保险箱已锁定") {
		t.Fatalf("unexpected locked tooltip: %q", got)
	}
	if got := formatTrayTooltipWithHealth("v2.26.0", 0, trayTransferStats{}, trayHealthStats{TotalAccounts: 3}); !strings.Contains(got, "3 个网盘在线（未挂载盘符）") {
		t.Fatalf("unexpected unmounted online tooltip: %q", got)
	}
	if got := formatTrayTooltipWithHealth("v2.26.0", 2, trayTransferStats{}, trayHealthStats{TotalAccounts: 3, AlertCount: 1, NeedReloginCount: 1}); !strings.Contains(got, "挂载 2/3") || !strings.Contains(got, "1 盘需重登") {
		t.Fatalf("unexpected relogin tooltip: %q", got)
	}
	if got := formatTrayTooltipWithHealth("v2.26.0", 2, trayTransferStats{}, trayHealthStats{TotalAccounts: 3, AlertCount: 2, NeedReloginCount: 1, ExpiringSoonCount: 1}); !strings.Contains(got, "异常 2 / 到期 1") {
		t.Fatalf("unexpected alert+expiring tooltip: %q", got)
	}
	if got := formatTrayTooltipWithHealth("v2.26.0", 2, trayTransferStats{ActiveCount: 2, DownloadBPS: 5 * 1024 * 1024}, trayHealthStats{TotalAccounts: 3, ExpiringSoonCount: 1}); !strings.Contains(got, "传输(2)") || !strings.Contains(got, "1 盘快过期") {
		t.Fatalf("unexpected active+expiring tooltip: %q", got)
	}
	longTip := formatTrayTooltipWithHealth(strings.Repeat("v", 150), 3, trayTransferStats{ActiveCount: 4, DownloadBPS: 99 * 1024 * 1024}, trayHealthStats{TotalAccounts: 5, AlertCount: 2, ExpiringSoonCount: 1})
	if len([]rune(longTip)) > 120 {
		t.Fatalf("health tooltip exceeded 120 runes: %d", len([]rune(longTip)))
	}

	if got := formatTrayStatusMenuSummary(0, trayTransferStats{}, trayHealthStats{VaultLocked: true}); !strings.Contains(got, "保险箱已锁定") {
		t.Fatalf("unexpected locked menu summary: %q", got)
	}
	if got := formatTrayStatusMenuSummary(0, trayTransferStats{}, trayHealthStats{}); got != "状态：暂未添加网盘" {
		t.Fatalf("unexpected empty menu summary: %q", got)
	}
	if got := formatTrayStatusMenuSummary(2, trayTransferStats{}, trayHealthStats{TotalAccounts: 3}); !strings.Contains(got, "已挂载 2/3 盘") || !strings.Contains(got, "全部正常") {
		t.Fatalf("unexpected healthy menu summary: %q", got)
	}
	if got := formatTrayStatusMenuSummary(2, trayTransferStats{ActiveCount: 1, DownloadBPS: 4096}, trayHealthStats{TotalAccounts: 3, AlertCount: 2, NeedReloginCount: 1, ExpiringSoonCount: 1}); !strings.Contains(got, "2 异常(1 需重登)") || !strings.Contains(got, "1 快过期") || !strings.Contains(got, "传输(1)") {
		t.Fatalf("unexpected alert menu summary: %q", got)
	}
	if got := formatTrayHealMenuLabel(trayHealthStats{AlertCount: 2}); got != "一键全盘断线自愈 (2 异常)" {
		t.Fatalf("unexpected alert heal label: %q", got)
	}
	if got := formatTrayHealMenuLabel(trayHealthStats{}); got != "全盘连接自愈与巡检" {
		t.Fatalf("unexpected healthy heal label: %q", got)
	}
}
