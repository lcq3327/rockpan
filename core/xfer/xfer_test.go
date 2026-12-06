package xfer

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

type stalledMockDriver struct {
	*fakedriver.FakeDriver
}

func (s *stalledMockDriver) ResolveLink(_ context.Context, _ string, _ http.Header) (*driver.ResolvedLink, error) {
	return &driver.ResolvedLink{
		Policy:        driver.LinkMustProxy,
		ContentLength: 1024 * 1024,
		Header:        make(http.Header),
		OpenRange: func(ctx context.Context, _, _ int64) (io.ReadCloser, error) {
			pr, _ := io.Pipe() // 永不写入数据，模拟死连接触发空闲超时
			go func() {
				<-ctx.Done()
				_ = pr.Close()
			}()
			return pr, nil
		},
	}, nil
}

func setupTestEnv(t *testing.T, customDrv driver.FSDriver, idle time.Duration) (*store.Store, *vfs.VFS, *Engine, string) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "xfer_test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	accID := "acc-test-1"
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "139Yun",
		Label:         "测试盘",
		PrimaryDriver: "139Yun",
	}, store.Credential{
		AccountID: accID,
		Cipher:    []byte{1, 2, 3},
		Nonce:     []byte("123456789012"),
	}); err != nil {
		t.Fatal(err)
	}

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	drv := customDrv
	if drv == nil {
		drv = fakedriver.New(accID, "139Yun", nil)
	}
	if err := v.Mount(store.Mount{
		ID:        "mnt-1",
		AccountID: accID,
		VFSPath:   "/pan",
		Profile:   "docs",
	}, drv); err != nil {
		t.Fatal(err)
	}

	eng := NewEngine(Config{
		Store:         st,
		VFS:           v,
		MaxConcurrent: 2,
		IdleTimeout:   idle,
		ChunkSize:     256 * 1024,
	})
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)
	return st, v, eng, accID
}

func waitForStatus(t *testing.T, st *store.Store, taskID, want string, timeout time.Duration) store.XferTask {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		got, err := st.GetXferTask(context.Background(), taskID)
		if err == nil && got.Status == want {
			return got
		}
		time.Sleep(40 * time.Millisecond)
	}
	got, _ := st.GetXferTask(context.Background(), taskID)
	t.Fatalf("等待任务 %s 进入状态 %q 超时，当前状态: %+v", taskID, want, got)
	return store.XferTask{}
}

func TestResumableDownloadFromExistingPartFile(t *testing.T) {
	ctx := context.Background()
	var requestedStart atomic.Int64
	requestedStart.Store(-1)

	fullData := make([]byte, 600*1024)
	for i := range fullData {
		fullData[i] = byte(i % 251)
	}

	baseFake := fakedriver.New("acc-test-1", "139Yun", nil)
	_ = baseFake.Put(ctx, "/", "archive.bin", bytes.NewReader(fullData), int64(len(fullData)), time.Now())

	// 包装驱动以观测下载续传时的 Range 起点偏移
	spyDrv := &rangeSpyDriver{FakeDriver: baseFake, lastStart: &requestedStart, raw: fullData}
	st, _, eng, accID := setupTestEnv(t, spyDrv, 5*time.Second)

	dstFile := filepath.Join(t.TempDir(), "archive.bin")
	// 预先写入前 200KiB 作为上次暂停遗留的 `.part` 断点文件
	const partialLen = 200 * 1024
	if err := os.WriteFile(dstFile+".part", fullData[:partialLen], 0o600); err != nil {
		t.Fatal(err)
	}

	task, err := eng.Enqueue(ctx, accID, "download", dstFile, "/pan/archive.bin")
	if err != nil {
		t.Fatalf("Enqueue 下载失败: %v", err)
	}

	doneTask := waitForStatus(t, st, task.ID, "done", 5*time.Second)
	if requestedStart.Load() != partialLen {
		t.Fatalf("断点下载应从偏移 %d 发起 Range 请求，实际偏移=%d", partialLen, requestedStart.Load())
	}
	if doneTask.DoneBytes != int64(len(fullData)) {
		t.Fatalf("完成字节数不匹配: got=%d want=%d", doneTask.DoneBytes, len(fullData))
	}

	gotBytes, err := os.ReadFile(dstFile)
	if err != nil || !bytes.Equal(gotBytes, fullData) {
		t.Fatalf("断点合并后的完整文件内容校验不一致: err=%v len=%d", err, len(gotBytes))
	}
}

type rangeSpyDriver struct {
	*fakedriver.FakeDriver
	lastStart *atomic.Int64
	raw       []byte
}

func (r *rangeSpyDriver) ResolveLink(_ context.Context, _ string, _ http.Header) (*driver.ResolvedLink, error) {
	return &driver.ResolvedLink{
		Policy:        driver.LinkAuto,
		ContentLength: int64(len(r.raw)),
		Header:        make(http.Header),
		OpenRange: func(_ context.Context, start, _ int64) (io.ReadCloser, error) {
			r.lastStart.Store(start)
			return io.NopCloser(bytes.NewReader(r.raw[start:])), nil
		},
	}, nil
}

func TestOneWayIncrementalBackupSkipsUnchanged(t *testing.T) {
	ctx := context.Background()
	st, v, eng, accID := setupTestEnv(t, nil, 5*time.Second)

	srcDir := filepath.Join(t.TempDir(), "MyNotes")
	if err := os.MkdirAll(filepath.Join(srcDir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	baseTime := time.Now().Add(-10 * time.Minute).Truncate(time.Second)
	f1 := filepath.Join(srcDir, "a.md")
	f2 := filepath.Join(srcDir, "sub", "b.md")
	_ = os.WriteFile(f1, []byte("alpha"), 0o600)
	_ = os.WriteFile(f2, []byte("bravo"), 0o600)
	_ = os.Chtimes(f1, baseTime, baseTime)
	_ = os.Chtimes(f2, baseTime, baseTime)

	job := store.BackupJob{
		ID:           "bk-notes",
		AccountID:    accID,
		Label:        "笔记单向备份",
		LocalDir:     srcDir,
		RemoteVFSDir: "/pan/BackupNotes",
		Enabled:      true,
	}
	if err := st.SaveBackupJob(ctx, job); err != nil {
		t.Fatal(err)
	}

	// 第 1 次备份：2 个文件全部入队上传
	sum1, err := eng.RunBackupJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("首次单向备份失败: %v", err)
	}
	if sum1.EnqueuedCount != 2 || sum1.SkippedCount != 0 {
		t.Fatalf("首次备份统计异常: %+v", sum1)
	}

	tasks, _ := st.ListXferTasks(ctx, 10)
	for _, tk := range tasks {
		waitForStatus(t, st, tk.ID, "done", 5*time.Second)
	}

	// 在远端额外创建一个独有文件，验证 D-003 单向备份绝不删除远端独有文件
	wh, _ := v.OpenWrite(ctx, "/pan/BackupNotes/remote_only.txt")
	_, _ = wh.Write([]byte("keep-me"))
	_ = wh.Close()

	// 修改 f2 内容并新增 f3，f1 保持不变
	newTime := time.Now().Add(1 * time.Minute)
	_ = os.WriteFile(f2, []byte("bravo-updated-longer"), 0o600)
	_ = os.Chtimes(f2, newTime, newTime)
	f3 := filepath.Join(srcDir, "c.md")
	_ = os.WriteFile(f3, []byte("charlie"), 0o600)

	// 第 2 次备份：f1 跳过（Skipped=1），f2 与 f3 入队（Enqueued=2）
	sum2, err := eng.RunBackupJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("二次增量备份失败: %v", err)
	}
	if sum2.SkippedCount != 1 || sum2.EnqueuedCount != 2 {
		t.Fatalf("增量跳过统计不符: got=%+v (want skipped=1, enqueued=2)", sum2)
	}

	if _, err := v.Stat(ctx, "/pan/BackupNotes/remote_only.txt"); err != nil {
		t.Fatalf("D-003 违规：单向备份误删了远端独有文件: %v", err)
	}
}

func TestStreamIdleTimeoutInterruptsStalledTransfer(t *testing.T) {
	ctx := context.Background()
	baseFake := fakedriver.New("acc-test-1", "139Yun", nil)
	_ = baseFake.Put(ctx, "/", "stalled.bin", bytes.NewReader([]byte("1234")), 4, time.Now())
	stalled := &stalledMockDriver{FakeDriver: baseFake}

	st, _, eng, accID := setupTestEnv(t, stalled, 120*time.Millisecond)
	dst := filepath.Join(t.TempDir(), "stalled.bin")
	task, err := eng.Enqueue(ctx, accID, "download", dst, "/pan/stalled.bin")
	if err != nil {
		t.Fatal(err)
	}

	failed := waitForStatus(t, st, task.ID, "failed", 4*time.Second)
	if failed.ErrMsg == "" {
		t.Fatalf("空闲超时失败任务应记录明确错误说明: %+v", failed)
	}
}
