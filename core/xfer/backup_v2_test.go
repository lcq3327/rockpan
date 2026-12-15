package xfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	stdpath "path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

func TestCronParseAndScheduleMatching(t *testing.T) {
	// 1. 标准字段与预设表达式解析
	validCases := []struct {
		expr    string
		matchAt time.Time
		missAt  time.Time
	}{
		{
			expr:    "* * * * *",
			matchAt: time.Date(2026, 12, 13, 14, 23, 0, 0, time.UTC),
			missAt:  time.Time{},
		},
		{
			expr:    "*/15 * * * *",
			matchAt: time.Date(2026, 12, 13, 8, 30, 0, 0, time.UTC),
			missAt:  time.Date(2026, 12, 13, 8, 31, 0, 0, time.UTC),
		},
		{
			expr:    "0 9-17/2 * * 1-5",
			matchAt: time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC), // 周一 11:00
			missAt:  time.Date(2026, 12, 13, 11, 0, 0, 0, time.UTC), // 周日不命中 1-5
		},
		{
			expr:    "5,25,45 12 1,15 */3 7",
			matchAt: time.Date(2026, 10, 18, 12, 25, 0, 0, time.UTC), // 10月命中 */3 (1,4,7,10)，2026-10-18 为周日(7->0) dom/dow OR 命中
			missAt:  time.Date(2026, 11, 15, 12, 25, 0, 0, time.UTC), // 11月不命中 */3 (1,4,7,10)
		},
		{
			expr:    "@hourly",
			matchAt: time.Date(2026, 12, 13, 21, 0, 0, 0, time.UTC),
			missAt:  time.Date(2026, 12, 13, 21, 1, 0, 0, time.UTC),
		},
		{
			expr:    "@DAILY",
			matchAt: time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC),
			missAt:  time.Date(2026, 12, 13, 1, 0, 0, 0, time.UTC),
		},
		{
			expr:    "@weekly",
			matchAt: time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC), // 2026-12-13 为周日
			missAt:  time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC),
		},
	}

	for _, tc := range validCases {
		sched, err := ParseCron(tc.expr)
		if err != nil {
			t.Fatalf("ParseCron(%q) 应合法，实际报错: %v", tc.expr, err)
		}
		if !sched.Matches(tc.matchAt) {
			t.Fatalf("Cron %q 应匹配 %v", tc.expr, tc.matchAt)
		}
		if !tc.missAt.IsZero() && sched.Matches(tc.missAt) {
			t.Fatalf("Cron %q 不应匹配 %v", tc.expr, tc.missAt)
		}
	}

	// 2. Next 与 IsDue 校验（含闰年 2/29 与无解 2/31 及同分钟防重）
	leapCron, err := ParseCron("30 6 29 2 *")
	if err != nil {
		t.Fatal(err)
	}
	nextLeap := leapCron.Next(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	wantLeap := time.Date(2028, 2, 29, 6, 30, 0, 0, time.UTC)
	if !nextLeap.Equal(wantLeap) {
		t.Fatalf("闰年 2/29 Next 计算异常: got=%v want=%v", nextLeap, wantLeap)
	}

	impossibleCron, err := ParseCron("0 0 31 2 *")
	if err != nil {
		t.Fatal(err)
	}
	if nxt := impossibleCron.Next(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)); !nxt.IsZero() {
		t.Fatalf("2月31日无解表达式应返回零值时间，实际=%v", nxt)
	}

	every15, _ := ParseCron("*/15 * * * *")
	last := time.Date(2026, 12, 13, 10, 0, 10, 0, time.UTC)
	if every15.IsDue(last, time.Date(2026, 12, 13, 10, 0, 55, 0, time.UTC)) {
		t.Fatal("同一分钟内不应重复触发 IsDue")
	}
	if every15.IsDue(last, time.Date(2026, 12, 13, 10, 14, 59, 0, time.UTC)) {
		t.Fatal("未到 10:15 不应提前触发")
	}
	if !every15.IsDue(last, time.Date(2026, 12, 13, 10, 15, 5, 0, time.UTC)) {
		t.Fatal("到达 10:15 应触发 IsDue")
	}
	if every15.IsDue(time.Time{}, time.Date(2026, 12, 13, 10, 14, 0, 0, time.UTC)) {
		t.Fatal("首次无历史执行记录且当前分钟不命中时不应对齐触发")
	}
	if !every15.IsDue(time.Time{}, time.Date(2026, 12, 13, 10, 15, 0, 0, time.UTC)) {
		t.Fatal("首次无历史执行记录且当前分钟命中时应触发")
	}

	// 3. 非法表达式严格报错
	invalidExprs := []string{
		"",
		"   ",
		"* * * *",
		"* * * * * *",
		"*/0 * * * *",
		"*/61 * * * *",
		"60 * * * *",
		"0 24 * * *",
		"0 0 0 * *",
		"0 0 * 13 *",
		"0 0 * * 8",
		"10-5 * * * *",
		"1,,2 * * * *",
		"@monthly",
		"abc * * * *",
	}
	for _, expr := range invalidExprs {
		if _, err := ParseCron(expr); err == nil {
			t.Fatalf("非法 Cron 表达式 %q 应返回错误", expr)
		}
	}
}

func TestBackupIgnoreDefaultCustomAndGitignore(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	// 准备测试目录树与默认垃圾文件、根 .gitignore 与子目录 .gitignore
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite(".gitignore", "# root ignore\n*.log\n/dist/\n")
	mustWrite("src/.gitignore", "secret.txt\n!keep.log\n")

	// 默认垃圾模板全部 8 项
	mustWrite(".DS_Store", "x")
	mustWrite("sub/Thumbs.db", "x")
	mustWrite("sub/desktop.ini", "x")
	mustWrite("node_modules/pkg/index.js", "console.log(1)")
	mustWrite(".git/HEAD", "ref: refs/heads/main")
	mustWrite("download.part", "x")
	mustWrite("cache.tmp", "x")
	mustWrite("~$draft.docx", "x")

	// 规则叠加测试文件
	mustWrite("app.log", "ignored by root gitignore")
	mustWrite("dist/bundle.js", "ignored by root /dist/")
	mustWrite("src/secret.txt", "ignored by src/.gitignore")
	mustWrite("src/keep.log", "negated by src/.gitignore")
	mustWrite("important.tmp", "negated by job custom IgnoreRules")
	mustWrite("custom_out/data.bin", "ignored by custom rule")
	mustWrite("docs/readme.md", "included")
	mustWrite("src/main.go", "included")

	customRules := "!important.tmp\ncustom_out/\n"
	prev, err := PreviewBackupIgnore(ctx, root, customRules, 50)
	if err != nil {
		t.Fatalf("PreviewBackupIgnore 失败: %v", err)
	}
	// 应纳入: .gitignore, src/.gitignore, src/keep.log, important.tmp, docs/readme.md, src/main.go = 6
	if prev.IncludedCount != 6 {
		t.Fatalf("纳入文件数不符合预期: got=%d want=6 (sample=%v)", prev.IncludedCount, prev.IgnoredSample)
	}
	// 应忽略: .DS_Store, sub/Thumbs.db, sub/desktop.ini, node_modules/, .git/, download.part, cache.tmp, ~$draft.docx, app.log, dist/, src/secret.txt, custom_out/ = 12
	if prev.IgnoredCount != 12 {
		t.Fatalf("忽略项数不符合预期: got=%d want=12 (sample=%v)", prev.IgnoredCount, prev.IgnoredSample)
	}

	// 纯路径列表干跑预览
	memPrev := PreviewBackupIgnorePaths("*.bak\n!keep.bak\n", []string{
		"a.txt",
		"node_modules/",
		"foo.bak",
		"keep.bak",
		"~$temp.xlsx",
	}, 10)
	if memPrev.IncludedCount != 2 || memPrev.IgnoredCount != 3 {
		t.Fatalf("PreviewBackupIgnorePaths 统计异常: %+v", memPrev)
	}
}

type hashSpyDriver struct {
	*fakedriver.FakeDriver
	mu      sync.RWMutex
	hashes  map[string]string
	putHook func(target string) error
}

func newHashSpyDriver(accID, drvName string) *hashSpyDriver {
	return &hashSpyDriver{
		FakeDriver: fakedriver.New(accID, drvName, nil),
		hashes:     make(map[string]string),
	}
}

func (h *hashSpyDriver) Put(ctx context.Context, dstDirPath, name string, r io.Reader, size int64, modTime time.Time) error {
	cleanDst := "/" + strings.Trim(strings.ReplaceAll(dstDirPath, "\\", "/"), "/")
	if cleanDst == "/" {
		cleanDst = ""
	}
	target := cleanDst + "/" + name
	if h.putHook != nil {
		if err := h.putHook(target); err != nil {
			return err
		}
	}
	raw, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	h.mu.Lock()
	h.hashes[target] = "sha256:" + hex.EncodeToString(sum[:])
	h.mu.Unlock()
	return h.FakeDriver.Put(ctx, dstDirPath, name, bytes.NewReader(raw), int64(len(raw)), modTime)
}

func (h *hashSpyDriver) List(ctx context.Context, dirPath string) ([]driver.Entry, error) {
	items, err := h.FakeDriver.List(ctx, dirPath)
	if err != nil {
		return nil, err
	}
	h.mu.RLock()
	for i := range items {
		if !items[i].IsDir {
			if hv, ok := h.hashes[items[i].Path]; ok {
				items[i].Hash = hv
			}
		}
	}
	h.mu.RUnlock()
	return items, nil
}

func (h *hashSpyDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	ent, err := h.FakeDriver.Stat(ctx, relPath)
	if err != nil {
		return ent, err
	}
	h.mu.RLock()
	if hv, ok := h.hashes[ent.Path]; ok {
		ent.Hash = hv
	}
	h.mu.RUnlock()
	return ent, nil
}

func TestBackupV2HashSkipAndStateBaseline(t *testing.T) {
	ctx := context.Background()
	drv := newHashSpyDriver("acc-test-1", "139Yun")
	st, _, eng, accID := setupTestEnv(t, drv, 5*time.Second)

	srcDir := filepath.Join(t.TempDir(), "HashVault")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatal(err)
	}
	docPath := filepath.Join(srcDir, "doc.txt")
	baseTime := time.Now().Add(-30 * time.Minute).Truncate(time.Second)
	_ = os.WriteFile(docPath, []byte("same-content-v1"), 0o600)
	_ = os.Chtimes(docPath, baseTime, baseTime)

	job := store.BackupJob{
		ID:           "bk-hash-1",
		AccountID:    accID,
		Label:        "Hash校验备份",
		LocalDir:     srcDir,
		RemoteVFSDir: "/pan/HashBackup",
		Enabled:      true,
		VerifyHash:   true,
	}
	if err := st.SaveBackupJob(ctx, job); err != nil {
		t.Fatal(err)
	}

	// 1. 首次备份上传并写入 backup_state（含 sha256）
	rep1, err := eng.RunBackupJobV2(ctx, job.ID)
	if err != nil {
		t.Fatalf("首次备份失败: %v", err)
	}
	if rep1.EnqueuedCount != 1 {
		t.Fatalf("首次应入队 1 个文件，实际=%+v", rep1)
	}
	tasks, _ := st.ListXferTasks(ctx, 10)
	for _, tk := range tasks {
		waitForStatus(t, st, tk.ID, "done", 5*time.Second)
	}
	eng.SyncBackupTaskStates(ctx)

	bs1, err := st.GetBackupState(ctx, job.ID, "doc.txt")
	if err != nil || !strings.HasPrefix(bs1.Hash, "sha256:") || bs1.FailCount != 0 {
		t.Fatalf("首次同步后 backup_state 状态异常: got=%+v err=%v", bs1, err)
	}

	// 2. 仅变更本地修改时间，内容完全不变 -> 触发流式 SHA-256 比对云端 Entry.Hash 直接跳过
	newTime := time.Now().Add(10 * time.Minute).Truncate(time.Second)
	_ = os.Chtimes(docPath, newTime, newTime)
	rep2, err := eng.RunBackupJobV2(ctx, job.ID)
	if err != nil {
		t.Fatalf("二次备份失败: %v", err)
	}
	if rep2.EnqueuedCount != 0 || rep2.SkippedCount != 1 || rep2.HashSkippedCount != 1 {
		t.Fatalf("mtime 变动但内容一致应命中 Hash 跳过: got=%+v", rep2)
	}
	bs2, err := st.GetBackupState(ctx, job.ID, "doc.txt")
	if err != nil || bs2.MTime != newTime.Unix() {
		t.Fatalf("Hash 跳过后应更新本地 mtime 基线: got=%+v wantMTime=%d err=%v", bs2, newTime.Unix(), err)
	}

	// 3. 等长字节修改内容（15 字节） -> Hash 不匹配，必须重新入队上传
	_ = os.WriteFile(docPath, []byte("diff-content-v1"), 0o600)
	_ = os.Chtimes(docPath, newTime.Add(time.Minute), newTime.Add(time.Minute))
	rep3, err := eng.RunBackupJobV2(ctx, job.ID)
	if err != nil {
		t.Fatalf("三次备份失败: %v", err)
	}
	if rep3.EnqueuedCount != 1 || rep3.HashSkippedCount != 0 {
		t.Fatalf("内容实质变更后必须重新入队: got=%+v", rep3)
	}
}

func TestBackupV2WifiOnlyGracefulSkip(t *testing.T) {
	ctx := context.Background()
	st, _, eng, accID := setupTestEnv(t, nil, 5*time.Second)

	srcDir := filepath.Join(t.TempDir(), "WifiSrc")
	_ = os.MkdirAll(srcDir, 0o700)
	_ = os.WriteFile(filepath.Join(srcDir, "photo.jpg"), []byte("jpeg-bytes"), 0o600)

	job := store.BackupJob{
		ID:           "bk-wifi-1",
		AccountID:    accID,
		Label:        "仅WiFi相册备份",
		LocalDir:     srcDir,
		RemoteVFSDir: "/pan/WifiBackup",
		Enabled:      true,
		WifiOnly:     true,
		VerifyHash:   true,
	}
	if err := st.SaveBackupJob(ctx, job); err != nil {
		t.Fatal(err)
	}

	eng.SetNetworkState("cellular", true)
	repSkipped, err := eng.RunBackupJobV2(ctx, job.ID)
	if err != nil {
		t.Fatalf("仅 Wi-Fi 跳过不应报错: %v", err)
	}
	if !repSkipped.SkippedByNetwork || repSkipped.EnqueuedCount != 0 || repSkipped.ScannedFiles != 0 {
		t.Fatalf("蜂窝网络下 wifi_only 规则应优雅跳过: got=%+v", repSkipped)
	}

	eng.SetNetworkState("wifi", false)
	repRun, err := eng.RunBackupJobV2(ctx, job.ID)
	if err != nil {
		t.Fatalf("切回 Wi-Fi 后运行备份失败: %v", err)
	}
	if repRun.SkippedByNetwork || repRun.EnqueuedCount != 1 {
		t.Fatalf("切回 Wi-Fi 后应正常扫描入队: got=%+v", repRun)
	}
}

func TestBackupV2DeletePolicyKeepVsMirrorAndOpLog(t *testing.T) {
	ctx := context.Background()
	st, v, eng, accID := setupTestEnv(t, nil, 5*time.Second)

	srcDir := filepath.Join(t.TempDir(), "MirrorSrc")
	_ = os.MkdirAll(srcDir, 0o700)
	_ = os.WriteFile(filepath.Join(srcDir, "keep.txt"), []byte("keep-body"), 0o600)
	_ = os.WriteFile(filepath.Join(srcDir, "gone.txt"), []byte("to-delete"), 0o600)
	_ = os.WriteFile(filepath.Join(srcDir, "local_ignored.tmp"), []byte("ignore-me"), 0o600)

	job := store.BackupJob{
		ID:           "bk-mirror-1",
		AccountID:    accID,
		Label:        "镜像策略测试",
		LocalDir:     srcDir,
		RemoteVFSDir: "/pan/MirrorBackup",
		Enabled:      true,
		DeletePolicy: store.BackupDeleteKeep,
		VerifyHash:   true,
	}
	if err := st.SaveBackupJob(ctx, job); err != nil {
		t.Fatal(err)
	}

	rep1, err := eng.RunBackupJobV2(ctx, job.ID)
	if err != nil || rep1.EnqueuedCount != 2 {
		t.Fatalf("初始备份异常: rep=%+v err=%v", rep1, err)
	}
	tasks, _ := st.ListXferTasks(ctx, 10)
	for _, tk := range tasks {
		waitForStatus(t, st, tk.ID, "done", 5*time.Second)
	}
	eng.SyncBackupTaskStates(ctx)

	// 在云端模拟存在被忽略但本地仍保留的文件，以及一个本地从未存在的子目录远端旧文件
	_ = v.MakeDir(ctx, "/pan/MirrorBackup/old_dir")
	putRemote := func(p, body string) {
		wh, err := v.OpenWrite(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = wh.Write([]byte(body))
		if err := wh.Close(); err != nil {
			t.Fatal(err)
		}
	}
	putRemote("/pan/MirrorBackup/local_ignored.tmp", "remote-copy-of-ignored")
	putRemote("/pan/MirrorBackup/old_dir/stale.txt", "stale-data")

	// 本地删除 gone.txt，保留 keep.txt 和被忽略的 local_ignored.tmp
	if err := os.Remove(filepath.Join(srcDir, "gone.txt")); err != nil {
		t.Fatal(err)
	}

	// 1. keep 策略：绝不删除任何云端独有或已删文件
	repKeep, err := eng.RunBackupJobV2(ctx, job.ID)
	if err != nil {
		t.Fatalf("keep 策略运行失败: %v", err)
	}
	if repKeep.DeletedCount != 0 {
		t.Fatalf("keep 策略不应删除远端文件: %+v", repKeep)
	}
	if _, err := v.Stat(ctx, "/pan/MirrorBackup/gone.txt"); err != nil {
		t.Fatalf("keep 策略误删 gone.txt: %v", err)
	}

	// 2. mirror 策略：仅删除本地已删除的 gone.txt 与 old_dir/stale.txt，保留 keep.txt 与本地仍存在的 local_ignored.tmp
	job.DeletePolicy = store.BackupDeleteMirror
	if err := st.SaveBackupJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	repMirror, err := eng.RunBackupJobV2(ctx, job.ID)
	if err != nil {
		t.Fatalf("mirror 策略运行失败: %v", err)
	}
	if repMirror.DeletedCount != 2 {
		t.Fatalf("mirror 策略应删除 2 个远端失效文件: got=%+v", repMirror)
	}
	if _, err := v.Stat(ctx, "/pan/MirrorBackup/gone.txt"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("mirror 策略应已删除 gone.txt: err=%v", err)
	}
	if _, err := v.Stat(ctx, "/pan/MirrorBackup/old_dir/stale.txt"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("mirror 策略应已删除 old_dir/stale.txt: err=%v", err)
	}
	if _, err := v.Stat(ctx, "/pan/MirrorBackup/keep.txt"); err != nil {
		t.Fatalf("mirror 策略不应删除有效文件 keep.txt: %v", err)
	}
	if _, err := v.Stat(ctx, "/pan/MirrorBackup/local_ignored.tmp"); err != nil {
		t.Fatalf("mirror 策略不应删除本地仍存在但被忽略的文件 local_ignored.tmp: %v", err)
	}

	if _, err := st.GetBackupState(ctx, job.ID, "gone.txt"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("mirror 删除后 backup_state 应同步清理 gone.txt: err=%v", err)
	}
	opLogs, err := st.ListBackupOpLogs(ctx, "", 20)
	if err != nil || len(opLogs) != 2 {
		t.Fatalf("mirror 删除应写入 2 条 op_log: len=%d logs=%+v err=%v", len(opLogs), opLogs, err)
	}
	for _, lg := range opLogs {
		if lg.OpType != "backup" || lg.Status != store.OpLogStatusOK {
			t.Fatalf("op_log 类型或状态异常: %+v", lg)
		}
	}
}

func TestBackupV2PerFileRetry3AndNonBlockingBatch(t *testing.T) {
	ctx := context.Background()
	drv := newHashSpyDriver("acc-test-1", "139Yun")
	var badPutCalls atomic.Int32
	drv.putHook = func(target string) error {
		if strings.HasSuffix(target, "/bad.txt") {
			badPutCalls.Add(1)
			return errs.WrapWithDetail(errs.ErrNetwork, "139Yun", "put", "injected_net_err", "模拟单文件上传失败", nil)
		}
		return nil
	}

	st, v, eng, accID := setupTestEnv(t, drv, 5*time.Second)

	srcDir := filepath.Join(t.TempDir(), "RetrySrc")
	_ = os.MkdirAll(srcDir, 0o700)
	_ = os.WriteFile(filepath.Join(srcDir, "good1.txt"), []byte("good-1"), 0o600)
	_ = os.WriteFile(filepath.Join(srcDir, "bad.txt"), []byte("bad-payload"), 0o600)
	_ = os.WriteFile(filepath.Join(srcDir, "good2.txt"), []byte("good-2"), 0o600)

	job := store.BackupJob{
		ID:           "bk-retry-1",
		AccountID:    accID,
		Label:        "单文件重试3次验证",
		LocalDir:     srcDir,
		RemoteVFSDir: "/pan/RetryBackup",
		Enabled:      true,
		VerifyHash:   true,
	}
	if err := st.SaveBackupJob(ctx, job); err != nil {
		t.Fatal(err)
	}

	rep, err := eng.RunBackupJobV2(ctx, job.ID)
	if err != nil {
		t.Fatalf("单文件失败不应导致整体备份报错中断: %v", err)
	}
	if rep.EnqueuedCount != 3 {
		t.Fatalf("3 个文件均应正常入队: got=%+v", rep)
	}

	// 轮询等待调度器将 bad.txt 补足 3 次重试并落盘 FailCount=3，同时 good1/good2 均已成功。
	deadline := time.Now().Add(6 * time.Second)
	var failures []store.BackupState
	for time.Now().Before(deadline) {
		eng.SyncBackupTaskStates(ctx)
		failures, _ = st.ListBackupFailures(ctx, job.ID)
		if len(failures) == 1 && failures[0].FailCount == 3 && !eng.BackupScheduler().IsPathPending(job.ID, "bad.txt") {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if len(failures) != 1 || failures[0].RelPath != "bad.txt" || failures[0].FailCount != 3 || failures[0].LastErr == "" {
		t.Fatalf("期望 bad.txt 记录 3 次失败明细，实际: %+v", failures)
	}
	if gotCalls := badPutCalls.Load(); gotCalls != 3 {
		t.Fatalf("bad.txt 上传应恰好重试总计 3 次，实际 put 次数=%d", gotCalls)
	}

	// 确认同批两个正常文件已全部落盘云端并记录 FailCount=0。
	if _, err := v.Stat(ctx, "/pan/RetryBackup/good1.txt"); err != nil {
		t.Fatalf("同批健康文件 good1.txt 被阻塞或丢失: %v", err)
	}
	if _, err := v.Stat(ctx, "/pan/RetryBackup/good2.txt"); err != nil {
		t.Fatalf("同批健康文件 good2.txt 被阻塞或丢失: %v", err)
	}
	g1State, err := st.GetBackupState(ctx, job.ID, "good1.txt")
	if err != nil || g1State.FailCount != 0 {
		t.Fatalf("good1.txt backup_state 异常: %+v err=%v", g1State, err)
	}
}

func TestBackupSchedulerCronPruneAndCleanStop(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "sched.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	accID := "acc-sched-1"
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "139Yun",
		Label:         "调度测试盘",
		PrimaryDriver: "139Yun",
	}, store.Credential{
		AccountID: accID,
		Cipher:    []byte{1, 2, 3},
		Nonce:     []byte("123456789012"),
	}); err != nil {
		t.Fatal(err)
	}

	fixedNow := time.Date(2026, 12, 13, 15, 0, 5, 0, time.UTC)
	// 预置超期和未超期日志，验证启动即清理 30/90 天历史日志
	_ = st.AppendProbeLog(ctx, store.ProbeLog{
		AccountID: accID,
		TS:        fixedNow.Add(-31 * 24 * time.Hour).Unix(),
		OK:        true,
		LatencyMs: 10,
	})
	_ = st.AppendProbeLog(ctx, store.ProbeLog{
		AccountID: accID,
		TS:        fixedNow.Add(-24 * time.Hour).Unix(),
		OK:        true,
		LatencyMs: 12,
	})
	_, _ = st.RecordBackupOpLog(ctx, store.OpLog{
		BatchID: "b-old",
		OpType:  "backup",
		SrcPath: "/pan/old.txt",
		Status:  store.OpLogStatusOK,
		TS:      fixedNow.Add(-91 * 24 * time.Hour).Unix(),
	})
	_, _ = st.RecordBackupOpLog(ctx, store.OpLog{
		BatchID: "b-new",
		OpType:  "backup",
		SrcPath: "/pan/new.txt",
		Status:  store.OpLogStatusOK,
		TS:      fixedNow.Add(-24 * time.Hour).Unix(),
	})

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	drv := fakedriver.New(accID, "139Yun", nil)
	if err := v.Mount(store.Mount{ID: "mnt-sched", AccountID: accID, VFSPath: "/pan", Profile: "docs"}, drv); err != nil {
		t.Fatal(err)
	}

	srcDir := filepath.Join(tmp, "CronSrc")
	_ = os.MkdirAll(srcDir, 0o700)
	_ = os.WriteFile(filepath.Join(srcDir, "cron.txt"), []byte("cron-payload"), 0o600)

	job := store.BackupJob{
		ID:           "bk-cron-1",
		AccountID:    accID,
		Label:        "Cron自动备份",
		LocalDir:     srcDir,
		RemoteVFSDir: "/pan/CronBackup",
		Enabled:      true,
		ScheduleCron: "* * * * *",
		VerifyHash:   true,
	}
	if err := st.SaveBackupJob(ctx, job); err != nil {
		t.Fatal(err)
	}

	eng := NewEngine(Config{Store: st, VFS: v, MaxConcurrent: 2, IdleTimeout: 5 * time.Second})
	sched := eng.BackupScheduler()
	sched.setScheduleTiming(25*time.Millisecond, 24*time.Hour, 0, func() time.Time { return fixedNow })

	// 模拟 cmd/rockpan-core / android bridge 传入短超时启动 ctx 并立即 cancel
	bootCtx, bootCancel := context.WithTimeout(ctx, 5*time.Second)
	if err := eng.Start(bootCtx); err != nil {
		t.Fatal(err)
	}
	bootCancel()

	// 1. 等待启动自动清理完成且至少触发 1 次 Cron 到期备份，同时文件上传至云端
	deadline := time.Now().Add(5 * time.Second)
	var pruned store.PruneResult
	var uploaded bool
	for time.Now().Before(deadline) {
		pruned, _ = sched.LastPruneStats()
		if _, statErr := v.Stat(ctx, "/pan/CronBackup/cron.txt"); statErr == nil {
			uploaded = true
		}
		if pruned.ProbeLogsDeleted == 1 && pruned.OpLogsDeleted == 1 && uploaded {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if pruned.ProbeLogsDeleted != 1 || pruned.OpLogsDeleted != 1 {
		t.Fatalf("启动后 30/90 天日志自动清理计数异常: %+v", pruned)
	}
	if !uploaded {
		t.Fatal("到期 Cron 备份任务应在 bootCtx 取消后仍正常调度完成文件上传")
	}

	// 同分钟内二次 TickCron 不重复触发
	if again := sched.TickCron(ctx, fixedNow.Add(15*time.Second)); again != 0 {
		t.Fatalf("同分钟内不应重复触发 Cron 任务，实际触发=%d", again)
	}

	// 2. 验证 Stop() 快速退出且幂等
	stopStart := time.Now()
	eng.Close()
	sched.Stop()
	if time.Since(stopStart) > time.Second {
		t.Fatalf("Engine.Close / BackupScheduler.Stop 耗时过长: %v", time.Since(stopStart))
	}
	if sched.IsRunning() {
		t.Fatal("Stop() 后调度器应处于未运行状态")
	}

	// 确认各保留 1 条近期日志
	recentProbes, _ := st.ListRecentProbes(ctx, accID, 10)
	recentOps, _ := st.ListBackupOpLogs(ctx, "", 10)
	if len(recentProbes) != 1 || len(recentOps) != 1 {
		t.Fatalf("清理后应各剩 1 条近期日志: probes=%d ops=%d", len(recentProbes), len(recentOps))
	}
	_ = stdpath.Clean("/")
}
