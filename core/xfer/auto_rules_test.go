package xfer

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

func seedAutoRuleTestAccount(t *testing.T, st *store.Store, accID, drvName string) {
	t.Helper()
	if err := st.SaveAccountWithCredential(context.Background(), store.Account{
		ID:     accID,
		Driver: drvName,
		Label:  accID,
		Status: "ok",
	}, store.Credential{
		AccountID: accID,
		Cipher:    []byte("cred-" + accID),
		Nonce:     []byte("0123456789ab"),
	}); err != nil {
		t.Fatalf("SaveAccountWithCredential(%s) failed: %v", accID, err)
	}
}

func TestAutoRuleMinAgeStabilityAndDryRun(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	seedAutoRuleTestAccount(t, st, "acc-ar-dst", "Quark")
	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "vfs")})
	dstDrv := fakedriver.New("acc-ar-dst", "Quark", nil)
	if err := v.Mount(store.Mount{
		ID:        "mnt-ar-dst",
		AccountID: "acc-ar-dst",
		VFSPath:   "/quark",
		Profile:   vfs.ProfileDocs,
	}, dstDrv); err != nil {
		t.Fatal(err)
	}

	eng := NewEngine(Config{
		Store:         st,
		VFS:           v,
		MaxConcurrent: 1,
	})

	localInbox := filepath.Join(tmp, "inbox")
	if err := os.MkdirAll(localInbox, 0o700); err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1800000000, 0)
	// 1. 写入两个匹配的文件 + 一个正在下载的临时 .part 文件 + 一个超小不匹配文件
	oldFile := filepath.Join(localInbox, "report_2026.pdf")
	freshFile := filepath.Join(localInbox, "report_writing.pdf")
	partFile := filepath.Join(localInbox, "report_2026.pdf.part")
	tinyFile := filepath.Join(localInbox, "report_tiny.pdf")

	if err := os.WriteFile(oldFile, []byte("older-stable-content-123456"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(freshFile, []byte("fresh-unfinished-content-123"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(partFile, []byte("partial-temp-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tinyFile, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}

	// oldFile 修改时间设为 120s 前，freshFile 设为 10s 前（< MinAgeSec=60）
	_ = os.Chtimes(oldFile, now.Add(-120*time.Second), now.Add(-120*time.Second))
	_ = os.Chtimes(freshFile, now.Add(-10*time.Second), now.Add(-10*time.Second))
	_ = os.Chtimes(tinyFile, now.Add(-300*time.Second), now.Add(-300*time.Second))

	rule, err := st.CreateAutoRule(ctx, store.AutoRule{
		Name:            "本地 PDF 归档",
		SourceKind:      store.AutoRuleSourceLocal,
		SourceDir:       localInbox,
		TargetAccountID: "acc-ar-dst",
		TargetDir:       "/quark/Archive",
		Action:          store.AutoRuleActionCopy,
		MatchExtJSON:    `[".pdf"]`,
		MatchRegex:      `^report_`,
		MinBytes:        10,
		MinAgeSec:       60,
		ScheduleCron:    "*/30 * * * *",
		Enabled:         true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Dry-Run：必须命中 2 个，跳过 freshFile (min_age_not_reached)，不入队任何传输任务
	dryRes, err := EvaluateAutoRule(ctx, eng, rule, AutoRuleExecOptions{
		DryRun: true,
		Now:    now,
	})
	if err != nil {
		t.Fatalf("DryRun EvaluateAutoRule failed: %v", err)
	}
	if dryRes.MatchedCount != 2 || dryRes.SkippedCount != 1 || dryRes.QueuedCount != 0 {
		t.Fatalf("unexpected dry-run counts: %+v", dryRes)
	}
	for _, it := range dryRes.Items {
		if it.Name == "report_writing.pdf" {
			if !it.Skipped || it.SkipReason != "min_age_not_reached" || it.Queued {
				t.Fatalf("fresh file must be marked min_age_not_reached and never queued: %+v", it)
			}
		}
		if it.Name == "report_2026.pdf" {
			if it.Skipped || it.Queued {
				t.Fatalf("stable file in dry-run must not be skipped or queued: %+v", it)
			}
		}
	}
	tasksAfterDry, _ := st.ListXferTasks(ctx, 20)
	if len(tasksAfterDry) != 0 {
		t.Fatalf("dry-run must not enqueue any xfer_task, got %d", len(tasksAfterDry))
	}

	// Live Run：仍跳过 freshFile，仅将 oldFile 推入上传队列，并写 auto_rule_run 历史
	liveRes, err := EvaluateAutoRule(ctx, eng, rule, AutoRuleExecOptions{
		DryRun: false,
		Now:    now,
	})
	if err != nil {
		t.Fatalf("Live EvaluateAutoRule failed: %v", err)
	}
	if liveRes.MatchedCount != 2 || liveRes.QueuedCount != 1 || liveRes.SkippedCount != 1 || liveRes.Status != store.AutoRuleRunOK {
		t.Fatalf("unexpected live-run result: %+v", liveRes)
	}
	tasksAfterLive, _ := st.ListXferTasks(ctx, 20)
	if len(tasksAfterLive) != 1 || tasksAfterLive[0].VFSPath != "/quark/Archive/report_2026.pdf" {
		t.Fatalf("unexpected queued xfer tasks: %+v", tasksAfterLive)
	}
	runs, err := st.ListAutoRuleRuns(ctx, rule.ID, 10)
	if err != nil || len(runs) != 1 || runs[0].QueuedCount != 1 || runs[0].SkippedCount != 1 {
		t.Fatalf("unexpected auto_rule_run history: %+v err=%v", runs, err)
	}
}

func TestAutoRuleWifiOnlySkipAndMoveGateBlock(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	seedAutoRuleTestAccount(t, st, "acc-ar-src", "BaiduNetdisk")
	seedAutoRuleTestAccount(t, st, "acc-ar-dst2", "Quark")

	now := time.Unix(1800000000, 0)
	v := vfs.New(vfs.Config{
		StagingDir: filepath.Join(tmp, "vfs"),
		Now:        func() time.Time { return now },
	})
	srcDrv := fakedriver.New("acc-ar-src", "BaiduNetdisk", nil)
	dstDrv := fakedriver.New("acc-ar-dst2", "Quark", nil)
	_ = srcDrv.MakeDir(ctx, "/", "Inbox")
	_ = srcDrv.Put(ctx, "/Inbox", "doc.txt", bytes.NewReader([]byte("cloud-doc-bytes")), 15, now.Add(-180*time.Second))

	_ = v.Mount(store.Mount{ID: "mnt-src", AccountID: "acc-ar-src", VFSPath: "/src", Profile: vfs.ProfileDocs}, srcDrv)
	_ = v.Mount(store.Mount{ID: "mnt-dst", AccountID: "acc-ar-dst2", VFSPath: "/dst", Profile: vfs.ProfileDocs}, dstDrv)

	eng := NewEngine(Config{
		Store:         st,
		VFS:           v,
		MaxConcurrent: 1,
	})

	// 1. 仅 Wi-Fi 守卫拦截蜂窝网络执行并记录 skipped_network
	if err := eng.SetWifiOnly(ctx, true); err != nil {
		t.Fatal(err)
	}
	eng.SetNetworkState("cellular", true)

	rule, err := st.CreateAutoRule(ctx, store.AutoRule{
		Name:            "云盘跨盘移动归档",
		SourceKind:      store.AutoRuleSourceCloud,
		SourceAccountID: "acc-ar-src",
		SourceDir:       "/src/Inbox",
		TargetAccountID: "acc-ar-dst2",
		TargetDir:       "/dst/Sorted",
		Action:          store.AutoRuleActionMove,
		MinAgeSec:       60,
		ScheduleCron:    "0 * * * *",
		WifiOnly:        true,
		Enabled:         true,
	})
	if err != nil {
		t.Fatal(err)
	}

	skipRes, err := EvaluateAutoRule(ctx, eng, rule, AutoRuleExecOptions{
		DryRun:      false,
		AllowDelete: true,
		Now:         now,
	})
	if err != nil {
		t.Fatalf("wifi_only skip should return cleanly, got err=%v", err)
	}
	if skipRes.Status != store.AutoRuleRunSkippedNetwork || skipRes.QueuedCount != 0 {
		t.Fatalf("expected skipped_network with 0 queued, got %+v", skipRes)
	}
	runs, err := st.ListAutoRuleRuns(ctx, rule.ID, 10)
	if err != nil || len(runs) != 1 || runs[0].Status != store.AutoRuleRunSkippedNetwork {
		t.Fatalf("expected skipped_network run persisted, got %+v err=%v", runs, err)
	}

	// 2. 切回 Wi-Fi 后，AllowDelete=false 必须阻断 move_to 实盘执行（返回 ErrPermission）
	eng.SetNetworkState("wifi", false)
	if _, err := EvaluateAutoRule(ctx, eng, rule, AutoRuleExecOptions{
		DryRun:      false,
		AllowDelete: false,
		Now:         now,
	}); !errors.Is(err, errs.ErrPermission) {
		t.Fatalf("expected ErrPermission when AllowDelete=false for move_to, got %v", err)
	}

	// 3. 验证 ValidateAutoRule 对非法正则、非法 Cron 与上下限倒置的拦截
	badRule := rule
	badRule.ScheduleCron = "bad cron"
	if err := ValidateAutoRule(badRule); err == nil {
		t.Fatal("expected invalid cron rejected")
	}
	badRegex := rule
	badRegex.MatchRegex = "[unclosed"
	if err := ValidateAutoRule(badRegex); err == nil {
		t.Fatal("expected invalid regex rejected")
	}
	badSize := rule
	badSize.MinBytes = 500
	badSize.MaxBytes = 100
	if err := ValidateAutoRule(badSize); err == nil {
		t.Fatal("expected max_bytes < min_bytes rejected")
	}
}
