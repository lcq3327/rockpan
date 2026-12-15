package xfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

// metaHashDriver 在 FakeDriver 之上注入或覆盖 Entry.Hash 与 ResolveLink 计数，用于验证零下载元数据/Hash 差异比对。
type metaHashDriver struct {
	*fakedriver.FakeDriver
	hashByPath       map[string]string
	resolveLinkCalls atomic.Int32
}

func (d *metaHashDriver) List(ctx context.Context, dirPath string) ([]driver.Entry, error) {
	entries, err := d.FakeDriver.List(ctx, dirPath)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		if h, ok := d.hashByPath[entries[i].Path]; ok {
			entries[i].Hash = h
		}
	}
	return entries, nil
}

func (d *metaHashDriver) Stat(ctx context.Context, p string) (driver.Entry, error) {
	ent, err := d.FakeDriver.Stat(ctx, p)
	if err != nil {
		return ent, err
	}
	if h, ok := d.hashByPath[ent.Path]; ok {
		ent.Hash = h
	}
	return ent, nil
}

func (d *metaHashDriver) ResolveLink(ctx context.Context, p string, h http.Header) (*driver.ResolvedLink, error) {
	d.resolveLinkCalls.Add(1)
	return d.FakeDriver.ResolveLink(ctx, p, h)
}

func waitForQueueIdle(t *testing.T, eng *Engine, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		tasks, err := eng.st.ListXferTasks(context.Background(), 200)
		if err == nil {
			pending := false
			for _, tk := range tasks {
				if tk.Status == "queued" || tk.Status == "running" {
					pending = true
					break
				}
			}
			if !pending {
				return
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatal("等待云端异步迁移队列排空超时")
}

func TestCloudBackupInitialAndIncrementalZeroDownloadDiff(t *testing.T) {
	ctx := context.Background()
	srcHash := sha256.Sum256([]byte("ALPHA-PAYLOAD-123"))
	srcHashStr := "sha256:" + hex.EncodeToString(srcHash[:])

	srcDrv := &metaHashDriver{
		FakeDriver: fakedriver.New("acc-src", "BaiduNetdisk", nil),
		hashByPath: map[string]string{
			"/Photos/pic.jpg": srcHashStr,
		},
	}
	dstDrv := &metaHashDriver{
		FakeDriver: fakedriver.New("acc-dst", "Quark", nil),
		hashByPath: map[string]string{
			"/Backup/pic.jpg": srcHashStr,
		},
	}
	st, v, eng, _ := setupCloudTestEnv(t, srcDrv, dstDrv, 512*1024)

	_ = srcDrv.MakeDir(ctx, "/", "Photos")
	_ = srcDrv.Put(ctx, "/Photos", "pic.jpg", bytes.NewReader([]byte("ALPHA-PAYLOAD-123")), 17, time.Now().Add(-2*time.Hour))

	job := store.BackupJob{
		ID:              "bk-cloud-1",
		AccountID:       "acc-dst",
		Label:           "双盘照片冗余",
		RemoteVFSDir:    "/dst/Backup",
		SourceKind:      store.BackupSourceCloud,
		SourceAccountID: "acc-src",
		SourceVFSDir:    "/src/Photos",
		Enabled:         true,
		VerifyHash:      true,
	}
	if err := st.SaveBackupJob(ctx, job); err != nil {
		t.Fatal(err)
	}

	// 1. 首次扫描：入队并异步完成 cloud_copy
	rep1, err := eng.RunBackupJobV2(ctx, job.ID)
	if err != nil {
		t.Fatalf("首次云盘同步失败: %v", err)
	}
	if rep1.ScannedFiles != 1 || rep1.EnqueuedCount != 1 {
		t.Fatalf("首次云盘同步计数异常: %+v", rep1)
	}
	waitForQueueIdle(t, eng, 5*time.Second)
	eng.SyncBackupTaskStates(ctx)

	if got := string(readVFSAll(t, v, "/dst/Backup/pic.jpg")); got != "ALPHA-PAYLOAD-123" {
		t.Fatalf("同步后目标内容不一致: %q", got)
	}

	// 2. 二次扫描无变更：完全基于基线跳过且不触发下载/ResolveLink
	callsBefore := srcDrv.resolveLinkCalls.Load()
	rep2, err := eng.RunBackupJobV2(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rep2.EnqueuedCount != 0 || rep2.SkippedCount != 1 {
		t.Fatalf("二次无变更扫描应全部跳过: %+v", rep2)
	}
	if srcDrv.resolveLinkCalls.Load() != callsBefore {
		t.Fatalf("增量比对绝不应该触发源盘下载链接解析")
	}

	// 3. 源端仅更新 mtime 但内容与同算法 Hash 不变：零下载 Hash 命中跳过
	_ = srcDrv.Put(ctx, "/Photos", "pic.jpg", bytes.NewReader([]byte("ALPHA-PAYLOAD-123")), 17, time.Now().Add(1*time.Hour))
	callsBefore = srcDrv.resolveLinkCalls.Load()
	rep3, err := eng.RunBackupJobV2(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rep3.EnqueuedCount != 0 || rep3.HashSkippedCount != 1 {
		t.Fatalf("同算法 Hash 一致应零下载跳过: %+v", rep3)
	}
	if srcDrv.resolveLinkCalls.Load() != callsBefore {
		t.Fatalf("同算法 Hash 跳过阶段绝不应该触发下载源文")
	}

	// 4. 源端发生实质内容变更（新 Hash + 新内容）：触发重新覆盖同步
	newContent := []byte("BRAVO-PAYLOAD-999")
	newSum := sha256.Sum256(newContent)
	srcDrv.hashByPath["/Photos/pic.jpg"] = "sha256:" + hex.EncodeToString(newSum[:])
	_ = srcDrv.Put(ctx, "/Photos", "pic.jpg", bytes.NewReader(newContent), int64(len(newContent)), time.Now().Add(2*time.Hour))

	rep4, err := eng.RunBackupJobV2(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rep4.EnqueuedCount != 1 {
		t.Fatalf("源端 Hash 变化应触发重新同步: %+v", rep4)
	}
	waitForQueueIdle(t, eng, 5*time.Second)
	if got := string(readVFSAll(t, v, "/dst/Backup/pic.jpg")); got != "BRAVO-PAYLOAD-999" {
		t.Fatalf("更新同步后目标内容未刷新: %q", got)
	}
}

func TestCloudBackupDifferentHashAlgFallback(t *testing.T) {
	ctx := context.Background()
	srcDrv := &metaHashDriver{
		FakeDriver: fakedriver.New("acc-src", "BaiduNetdisk", nil),
		hashByPath: map[string]string{
			"/Docs/a.txt": "md5:0123456789abcdef0123456789abcdef",
		},
	}
	dstDrv := &metaHashDriver{
		FakeDriver: fakedriver.New("acc-dst", "Quark", nil),
		hashByPath: map[string]string{
			"/DocsBak/a.txt": "sha1:0123456789abcdef0123456789abcdef01234567",
		},
	}
	st, _, eng, _ := setupCloudTestEnv(t, srcDrv, dstDrv, 512*1024)

	tOld := time.Now().Add(-3 * time.Hour)
	_ = srcDrv.MakeDir(ctx, "/", "Docs")
	_ = srcDrv.Put(ctx, "/Docs", "a.txt", bytes.NewReader([]byte("SAME")), 4, tOld)
	_ = dstDrv.MakeDir(ctx, "/", "DocsBak")
	_ = dstDrv.Put(ctx, "/DocsBak", "a.txt", bytes.NewReader([]byte("SAME")), 4, time.Now().Add(-1*time.Hour))

	job := store.BackupJob{
		ID:              "bk-cloud-alg",
		AccountID:       "acc-dst",
		Label:           "异构摘要回退",
		RemoteVFSDir:    "/dst/DocsBak",
		SourceKind:      store.BackupSourceCloud,
		SourceAccountID: "acc-src",
		SourceVFSDir:    "/src/Docs",
		Enabled:         true,
		VerifyHash:      true,
	}
	if err := st.SaveBackupJob(ctx, job); err != nil {
		t.Fatal(err)
	}

	// 算法不同时绝不能把不同算法字符串当成“摘要不一致”，应回退 size+mtime 跳过。
	rep, err := eng.RunBackupJobV2(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rep.EnqueuedCount != 0 || rep.SkippedCount != 1 {
		t.Fatalf("异构算法且 size/mtime 未变时应安全跳过，实际: %+v", rep)
	}
}

func TestCloudBackupIgnoreRulesMirrorDeleteWifiAndFailures(t *testing.T) {
	ctx := context.Background()
	srcDrv := fakedriver.New("acc-src", "BaiduNetdisk", nil)
	dstFail := &failingPutDriver{FakeDriver: fakedriver.New("acc-dst", "Quark", nil)}
	st, v, eng, _ := setupCloudTestEnv(t, srcDrv, dstFail, 512*1024)

	_ = srcDrv.MakeDir(ctx, "/", "Repo")
	_ = srcDrv.MakeDir(ctx, "/Repo", "node_modules")
	_ = srcDrv.Put(ctx, "/Repo", "keep.md", bytes.NewReader([]byte("KEEP")), 4, time.Now().Add(-1*time.Hour))
	_ = srcDrv.Put(ctx, "/Repo", "scratch.tmp", bytes.NewReader([]byte("TMP")), 3, time.Now())
	_ = srcDrv.Put(ctx, "/Repo/node_modules", "pkg.js", bytes.NewReader([]byte("JS")), 2, time.Now())

	// 目标盘预置一个源盘已删文件 stale.md，以及一个与源盘同名的忽略文件 scratch.tmp
	_ = dstFail.MakeDir(ctx, "/", "RepoMirror")
	_ = dstFail.Put(ctx, "/RepoMirror", "stale.md", bytes.NewReader([]byte("STALE")), 5, time.Now().Add(-2*time.Hour))
	_ = dstFail.Put(ctx, "/RepoMirror", "scratch.tmp", bytes.NewReader([]byte("TMP")), 3, time.Now().Add(-2*time.Hour))

	job := store.BackupJob{
		ID:              "bk-cloud-mirror",
		AccountID:       "acc-dst",
		Label:           "镜像云同步",
		RemoteVFSDir:    "/dst/RepoMirror",
		SourceKind:      store.BackupSourceCloud,
		SourceAccountID: "acc-src",
		SourceVFSDir:    "/src/Repo",
		Enabled:         true,
		ScheduleCron:    "* * * * *",
		DeletePolicy:    store.BackupDeleteMirror,
		IgnoreRules:     "*.tmp\nnode_modules/\n",
		VerifyHash:      true,
		WifiOnly:        true,
	}
	if err := st.SaveBackupJob(ctx, job); err != nil {
		t.Fatal(err)
	}

	// 1. 开启仅 Wi-Fi 且网络切换为蜂窝时优雅跳过
	eng.SetNetworkState("cellular", true)
	repNet, err := eng.RunBackupJobV2(ctx, job.ID)
	if err != nil || !repNet.SkippedByNetwork {
		t.Fatalf("非 Wi-Fi 时应优雅跳过云盘同步: rep=%+v err=%v", repNet, err)
	}
	eng.SetNetworkState("wifi", false)

	// 2. 切回 Wi-Fi 执行：ignore 生效，mirror 仅删除 stale.md 而保护仍在源盘的 scratch.tmp
	rep, err := eng.RunBackupJobV2(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rep.EnqueuedCount != 1 || rep.IgnoredCount < 2 || rep.DeletedCount != 1 {
		t.Fatalf("忽略与镜像删除统计异常: %+v", rep)
	}
	waitForQueueIdle(t, eng, 5*time.Second)

	if _, err := v.Stat(ctx, "/dst/RepoMirror/stale.md"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("mirror 模式应清理源盘已删除文件 stale.md，实际: %v", err)
	}
	if _, err := v.Stat(ctx, "/dst/RepoMirror/scratch.tmp"); err != nil {
		t.Fatalf("仍存在于源盘的忽略文件 scratch.tmp 不应被误删: %v", err)
	}
	if _, err := v.Stat(ctx, "/dst/RepoMirror/keep.md"); err != nil {
		t.Fatalf("有效文件 keep.md 应同步到位: %v", err)
	}

	// 3. Cron 调度应可触发 cloud 类型 BackupJob
	_ = srcDrv.Put(ctx, "/Repo", "cron_added.txt", bytes.NewReader([]byte("CRON")), 4, time.Now().Add(1*time.Minute))
	dstFail.failPut.Store(true)
	eng.BackupScheduler().setScheduleTiming(time.Minute, time.Hour, 0, func() time.Time {
		return time.Now().Add(2 * time.Minute)
	})
	trig := eng.BackupScheduler().TickCron(ctx, time.Now().Add(2*time.Minute))
	if trig != 1 {
		t.Fatalf("TickCron 应触发 1 个云盘同步任务，实际=%d", trig)
	}

	// 等待失败重试耗尽并核验 backup_state 记录单文件失败明细（重试 3 次上限）
	deadline := time.Now().Add(8 * time.Second)
	var failures []store.BackupState
	for time.Now().Before(deadline) {
		eng.SyncBackupTaskStates(ctx)
		failures, _ = st.ListBackupFailures(ctx, job.ID)
		if len(failures) == 1 && failures[0].FailCount == 3 && !eng.BackupScheduler().IsPathPending(job.ID, "cron_added.txt") {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if len(failures) != 1 || failures[0].RelPath != "cron_added.txt" || failures[0].FailCount != 3 || failures[0].LastErr == "" {
		t.Fatalf("失败明细未正确记录到 backup_state: %+v", failures)
	}
}
