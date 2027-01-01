package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/api"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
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

func TestDesktopAutoMountVaultLockLifecycleAndTimeout(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	const masterPwd = "Desktop-LockWait-2026!"

	st, err := store.Open(ctx, filepath.Join(dataDir, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	vl := vault.New(nil)
	env, err := vl.InitNew(masterPwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	}); err != nil {
		t.Fatal(err)
	}
	cipherBlob, nonce, err := vl.SealCredential("acc-desk-1", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-desk-1",
		Driver:        "Fake",
		Label:         "acc-desk-1",
		PrimaryDriver: "Fake",
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-desk-1",
		Cipher:    cipherBlob,
		Nonce:     nonce,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMount(ctx, store.Mount{
		ID:        "mnt-desk-1",
		AccountID: "acc-desk-1",
		VFSPath:   "/desk1",
		Profile:   vfs.ProfileDocs,
		AutoMount: true,
		LinkMode:  "proxy",
	}); err != nil {
		t.Fatal(err)
	}
	// 初始以锁定态启动，完整验证桌面端 解锁 -> 锁定(等待/超时) -> 再解锁 生命周期。
	vl.Lock()

	vfsInst := vfs.New(vfs.Config{StagingDir: filepath.Join(dataDir, "staging")})
	appCtx, appCancel := context.WithCancel(ctx)
	defer appCancel()

	var phase atomic.Int32
	phase.Store(1)

	entered1 := make(chan struct{}, 1)
	release1 := make(chan struct{})
	var release1Once sync.Once
	unblock1 := func() { release1Once.Do(func() { close(release1) }) }
	t.Cleanup(unblock1)
	var exited1 atomic.Bool

	entered2 := make(chan struct{}, 1)
	release2 := make(chan struct{})
	var release2Once sync.Once
	unblock2 := func() { release2Once.Do(func() { close(release2) }) }
	t.Cleanup(unblock2)

	var apiSrv *api.Server
	autoCoord := newDesktopAutoMountCoordinator(desktopAutoMountConfig{
		AppCtx:     appCtx,
		IsUnlocked: vl.IsUnlocked,
		ListMounts: st.ListMounts,
		OnSetInProgress: func(inProgress bool) {
			if apiSrv != nil {
				apiSrv.SetAutoMountInProgress(inProgress)
			}
		},
		ActivateMount: func(callCtx context.Context, m store.Mount) error {
			switch phase.Load() {
			case 1:
				select {
				case entered1 <- struct{}{}:
				default:
				}
				<-release1
				exited1.Store(true)
				return callCtx.Err()
			case 2:
				select {
				case entered2 <- struct{}{}:
				default:
				}
				<-release2
				return callCtx.Err()
			default:
				return vfsInst.Mount(m, fakedriver.New(m.AccountID, "Fake", nil))
			}
		},
	})
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = autoCoord.Stop(stopCtx)
		stopCancel()
	}()

	apiSrv, err = api.NewServer(api.Config{
		ListenAddr:           "127.0.0.1:0",
		Store:                st,
		Vault:                vl,
		VFS:                  vfsInst,
		VaultLockWaitTimeout: 180 * time.Millisecond,
		OnVaultUnlocked: func(_ context.Context) {
			autoCoord.StartUnlocked()
		},
		OnVaultLocked: func(waitCtx context.Context) error {
			return autoCoord.CancelAndWait(waitCtx)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := apiSrv.Start(); err != nil {
		t.Fatal(err)
	}
	defer apiSrv.Close(ctx)

	httpCli := &http.Client{Timeout: 10 * time.Second}
	postAPI := func(path, body string) (*http.Response, []byte) {
		t.Helper()
		req, rErr := http.NewRequest(http.MethodPost, apiSrv.BaseURL()+path, strings.NewReader(body))
		if rErr != nil {
			t.Fatal(rErr)
		}
		req.Header.Set("Authorization", "Bearer "+apiSrv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Content-Type", "application/json")
		resp, dErr := httpCli.Do(req)
		if dErr != nil {
			t.Fatal(dErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, raw
	}

	// (a) 首次解锁进入阻塞恢复；未退出前 /api/vault/lock 不得提前返回，释放后才锁定并清零进度。
	if resp, raw := postAPI("/api/vault/unlock", `{"password":"`+masterPwd+`"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("桌面端首次解锁失败: %d %s", resp.StatusCode, string(raw))
	}
	select {
	case <-entered1:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待桌面端阶段 1 进入激活钩子超时")
	}

	lockDone1 := make(chan int, 1)
	go func() {
		resp, _ := postAPI("/api/vault/lock", `{}`)
		lockDone1 <- resp.StatusCode
	}()
	select {
	case code := <-lockDone1:
		t.Fatalf("旧恢复未退出前 /api/vault/lock 不得提前返回，实际=%d", code)
	case <-time.After(70 * time.Millisecond):
	}
	unblock1()
	select {
	case code := <-lockDone1:
		if code != http.StatusOK {
			t.Fatalf("释放恢复后 /api/vault/lock 期望 200，实际=%d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("等待桌面端阶段 1 锁定完成超时")
	}
	if !exited1.Load() || vl.IsUnlocked() || apiSrv.IsAutoMountInProgress() {
		t.Fatalf("锁箱后状态异常: exited=%v unlocked=%v inProgress=%v", exited1.Load(), vl.IsUnlocked(), apiSrv.IsAutoMountInProgress())
	}

	// (b) 恢复卡死超出等待上限时返回 503 且保持未锁态（无假锁定）。
	phase.Store(2)
	if resp, raw := postAPI("/api/vault/unlock", `{"password":"`+masterPwd+`"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("桌面端阶段 2 解锁失败: %d %s", resp.StatusCode, string(raw))
	}
	select {
	case <-entered2:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待桌面端阶段 2 进入激活钩子超时")
	}
	if resp, raw := postAPI("/api/vault/lock", `{}`); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("桌面端等待超时时 /api/vault/lock 期望 503，实际=%d %s", resp.StatusCode, string(raw))
	}
	if !vl.IsUnlocked() {
		t.Fatalf("锁定超时中止后桌面端 Vault 必须保持未锁态")
	}
	// 首次 503 超时后立即再次锁定：旧恢复仍在途，必须继续等待并返回 503，绝不跳过在途挂载。
	if resp, raw := postAPI("/api/vault/lock", `{}`); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("首次 503 后旧恢复仍在途，立即再次 /api/vault/lock 期望仍返回 503，实际=%d %s", resp.StatusCode, string(raw))
	}
	if !vl.IsUnlocked() {
		t.Fatalf("二次 503 中止后桌面端 Vault 仍必须保持未锁态")
	}

	// (c) 503 超时后直接释放卡死且不先重试锁定，旧恢复协程退出必须主动将 autoMountInProgress 归零，随后再次锁定成功并正常再解锁。
	unblock2()
	inProgDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(inProgDeadline) && apiSrv.IsAutoMountInProgress() {
		time.Sleep(20 * time.Millisecond)
	}
	if apiSrv.IsAutoMountInProgress() {
		t.Fatalf("503 超时后释放旧恢复协程退出，未重试锁定前桌面端 autoMountInProgress 应回归 false")
	}
	if resp, raw := postAPI("/api/vault/lock", `{}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("解除卡死后再次锁定应返回 200，实际=%d %s", resp.StatusCode, string(raw))
	}
	if vl.IsUnlocked() {
		t.Fatalf("二次锁定后桌面端 Vault 应处于锁定态")
	}

	phase.Store(3)
	if resp, raw := postAPI("/api/vault/unlock", `{"password":"`+masterPwd+`"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("桌面端再解锁失败: %d %s", resp.StatusCode, string(raw))
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && (len(vfsInst.ListMounts()) == 0 || apiSrv.IsAutoMountInProgress()) {
		time.Sleep(30 * time.Millisecond)
	}
	var statusResp struct {
		Unlocked bool `json:"unlocked"`
	}
	req, _ := http.NewRequest(http.MethodGet, apiSrv.BaseURL()+"/api/vault/status", nil)
	req.Header.Set("Authorization", "Bearer "+apiSrv.AuthKey())
	req.Header.Set("X-RockPan-Client", "webview")
	stResp, err := httpCli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rawSt, _ := io.ReadAll(stResp.Body)
	_ = stResp.Body.Close()
	if stResp.StatusCode != http.StatusOK {
		t.Fatalf("查询保险箱状态失败: %d %s", stResp.StatusCode, string(rawSt))
	}
	_ = json.Unmarshal(rawSt, &statusResp)
	if !statusResp.Unlocked || len(vfsInst.ListMounts()) != 1 || apiSrv.IsAutoMountInProgress() {
		t.Fatalf("再解锁后期望已解锁且恢复 1 个挂载: unlocked=%v mounts=%d inProgress=%v", statusResp.Unlocked, len(vfsInst.ListMounts()), apiSrv.IsAutoMountInProgress())
	}
}
