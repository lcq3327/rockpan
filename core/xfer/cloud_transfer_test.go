package xfer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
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

type failingPutDriver struct {
	*fakedriver.FakeDriver
	failPut atomic.Bool
}

func (d *failingPutDriver) Put(ctx context.Context, parentPath, name string, r io.Reader, size int64, modTime time.Time) error {
	if d.failPut.Load() {
		return errs.WrapWithDetail(errs.ErrNetwork, "fake", "put", "injected_fail", "模拟目标写入失败", nil)
	}
	return d.FakeDriver.Put(ctx, parentPath, name, r, size, modTime)
}

type slowDownloadDriver struct {
	*fakedriver.FakeDriver
	delayNanos   atomic.Int64
	chunkStarted chan struct{}
	once         atomic.Bool
}

func (d *slowDownloadDriver) ResolveLink(ctx context.Context, path string, h http.Header) (*driver.ResolvedLink, error) {
	lk, err := d.FakeDriver.ResolveLink(ctx, path, h)
	if err != nil {
		return nil, err
	}
	origOpen := lk.OpenRange
	lk.OpenRange = func(rCtx context.Context, offset, length int64) (io.ReadCloser, error) {
		if d.chunkStarted != nil && d.once.CompareAndSwap(false, true) {
			close(d.chunkStarted)
		}
		if delay := time.Duration(d.delayNanos.Load()); delay > 0 {
			select {
			case <-rCtx.Done():
				return nil, rCtx.Err()
			case <-time.After(delay):
			}
		}
		return origOpen(rCtx, offset, length)
	}
	return lk, nil
}

func setupCloudTestEnv(t *testing.T, srcCustom, dstCustom driver.FSDriver, stageThresh int64) (*store.Store, *vfs.VFS, *Engine, string) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "cloud_xfer.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	for _, acc := range []store.Account{
		{ID: "acc-src", Driver: "BaiduNetdisk", Label: "源盘", PrimaryDriver: "BaiduNetdisk"},
		{ID: "acc-dst", Driver: "Quark", Label: "目标盘", PrimaryDriver: "Quark"},
	} {
		if err := st.SaveAccountWithCredential(ctx, acc, store.Credential{
			AccountID: acc.ID,
			Cipher:    []byte{1, 2, 3},
			Nonce:     []byte("123456789012"),
		}); err != nil {
			t.Fatal(err)
		}
	}

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "vfs-staging")})
	if srcCustom == nil {
		srcCustom = fakedriver.New("acc-src", "BaiduNetdisk", nil)
	}
	if dstCustom == nil {
		dstCustom = fakedriver.New("acc-dst", "Quark", nil)
	}
	if err := v.Mount(store.Mount{ID: "mnt-src", AccountID: "acc-src", VFSPath: "/src", Profile: "docs"}, srcCustom); err != nil {
		t.Fatal(err)
	}
	if err := v.Mount(store.Mount{ID: "mnt-dst", AccountID: "acc-dst", VFSPath: "/dst", Profile: "docs"}, dstCustom); err != nil {
		t.Fatal(err)
	}

	cloudStageDir := filepath.Join(tmp, "cloud-staging")
	eng := NewEngine(Config{
		Store:               st,
		VFS:                 v,
		MaxConcurrent:       2,
		IdleTimeout:         5 * time.Second,
		ChunkSize:           64 * 1024,
		MultiChunkThreshold: 128 * 1024,
		CloudStageThreshold: stageThresh,
		CloudStagingDir:     cloudStageDir,
	})
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)
	return st, v, eng, cloudStageDir
}

func readVFSAll(t *testing.T, v *vfs.VFS, vfsPath string) []byte {
	t.Helper()
	ctx := context.Background()
	lk, _, err := v.ResolveLink(ctx, vfsPath, make(http.Header))
	if err != nil {
		t.Fatalf("ResolveLink(%s) 失败: %v", vfsPath, err)
	}
	rc, err := lk.OpenRange(ctx, 0, -1)
	if err != nil {
		t.Fatalf("OpenRange(%s) 失败: %v", vfsPath, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("ReadAll(%s) 失败: %v", vfsPath, err)
	}
	return data
}

func TestCloudTransferSmallFileMemoryStreamingZeroDisk(t *testing.T) {
	ctx := context.Background()
	srcDrv := fakedriver.New("acc-src", "BaiduNetdisk", nil)
	dstDrv := fakedriver.New("acc-dst", "Quark", nil)
	st, v, eng, cloudStageDir := setupCloudTestEnv(t, srcDrv, dstDrv, 512*1024)

	payload := bytes.Repeat([]byte("SMALL-STREAM-"), 1024) // ~13 KiB < 512 KiB
	if err := srcDrv.Put(ctx, "/", "notes.txt", bytes.NewReader(payload), int64(len(payload)), time.Now()); err != nil {
		t.Fatal(err)
	}

	res, err := eng.EnqueueCloudBatch(ctx, CloudBatchOptions{
		SrcPaths:       []string{"/src/notes.txt"},
		DstDir:         "/dst",
		Move:           false,
		ConflictPolicy: "rename",
	})
	if err != nil {
		t.Fatalf("EnqueueCloudBatch 失败: %v", err)
	}
	if res.EnqueuedCount != 1 || len(res.Tasks) != 1 || res.Tasks[0].LocalPath != "" {
		t.Fatalf("小文件直通应零落盘且 LocalPath 为空: %+v", res)
	}

	done := waitForStatus(t, st, res.Tasks[0].ID, "done", 5*time.Second)
	if done.DoneBytes != int64(len(payload)) {
		t.Fatalf("完成字节数异常: got=%d want=%d", done.DoneBytes, len(payload))
	}
	if got := readVFSAll(t, v, "/dst/notes.txt"); !bytes.Equal(got, payload) {
		t.Fatalf("目标文件内容不一致: len=%d", len(got))
	}
	// 验证云端暂存目录未落任何临时文件
	if ents, err := os.ReadDir(cloudStageDir); err == nil && len(ents) > 0 {
		t.Fatalf("小文件直通不应写入暂存目录: %+v", ents)
	}
	// 复制操作必须保留源文件
	if _, err := v.Stat(ctx, "/src/notes.txt"); err != nil {
		t.Fatalf("cloud_copy 不应删除源文件: %v", err)
	}
}

func TestCloudTransferLargeFileStagedPauseResumeAndCleanup(t *testing.T) {
	ctx := context.Background()
	srcBase := fakedriver.New("acc-src", "BaiduNetdisk", nil)
	slowSrc := &slowDownloadDriver{
		FakeDriver:   srcBase,
		chunkStarted: make(chan struct{}),
	}
	slowSrc.delayNanos.Store(int64(80 * time.Millisecond))
	dstDrv := fakedriver.New("acc-dst", "Quark", nil)
	st, v, eng, cloudStageDir := setupCloudTestEnv(t, slowSrc, dstDrv, 100*1024)

	largePayload := make([]byte, 320*1024) // 320 KiB >= 100 KiB 触发 .part 暂存
	for i := range largePayload {
		largePayload[i] = byte((i*7 + 3) % 251)
	}
	if err := srcBase.Put(ctx, "/", "movie.bin", bytes.NewReader(largePayload), int64(len(largePayload)), time.Now()); err != nil {
		t.Fatal(err)
	}

	res, err := eng.EnqueueCloudBatch(ctx, CloudBatchOptions{
		SrcPaths:       []string{"/src/movie.bin"},
		DstDir:         "/dst",
		Move:           false,
		ConflictPolicy: "rename",
	})
	if err != nil {
		t.Fatal(err)
	}
	task := res.Tasks[0]
	if task.LocalPath == "" {
		t.Fatalf("大文件应分配本地暂存路径")
	}

	// 等待开始拉取分片后执行暂停
	select {
	case <-slowSrc.chunkStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("等待大文件暂存下载启动超时")
	}
	if err := eng.Pause(ctx, task.ID); err != nil {
		t.Fatalf("Pause 失败: %v", err)
	}
	waitForStatus(t, st, task.ID, "paused", 3*time.Second)

	// 取消人工慢速并恢复任务，验证从断点完成并清理临时文件
	slowSrc.delayNanos.Store(0)
	if err := eng.Resume(ctx, task.ID); err != nil {
		t.Fatalf("Resume 失败: %v", err)
	}
	waitForStatus(t, st, task.ID, "done", 8*time.Second)

	if got := readVFSAll(t, v, "/dst/movie.bin"); !bytes.Equal(got, largePayload) {
		t.Fatalf("恢复后目标文件校验失败: len=%d", len(got))
	}
	if _, err := os.Stat(task.LocalPath); !os.IsNotExist(err) {
		t.Fatalf("大文件完成上传后应清理 staged 文件: %v", err)
	}
	if _, err := os.Stat(task.LocalPath + ".part"); !os.IsNotExist(err) {
		t.Fatalf("大文件完成上传后应清理 .part 临时文件: %v", err)
	}
	if ents, err := os.ReadDir(cloudStageDir); err == nil && len(ents) > 0 {
		t.Fatalf("完成后暂存目录应无残留: %+v", ents)
	}
}

// assertPauseStateConsistent 在 statusMu->mu 下原子核验内存暂停集合与 SQLite 状态严格一致。
func assertPauseStateConsistent(t *testing.T, eng *Engine, st *store.Store, taskID string) store.XferTask {
	t.Helper()
	ctx := context.Background()
	eng.statusMu.Lock()
	eng.mu.Lock()
	_, inManual := eng.manualPaused[taskID]
	_, inNet := eng.netPausedTasks[taskID]
	_, inRunning := eng.running[taskID]
	eng.mu.Unlock()
	tk, err := st.GetXferTask(ctx, taskID)
	eng.statusMu.Unlock()
	if err != nil {
		t.Fatalf("读取任务状态失败(%s): %v", taskID, err)
	}
	if !inRunning {
		if inManual && tk.Status == "queued" {
			t.Fatalf("检测到僵尸 queued 状态：任务 %s 仍滞留 manualPaused 但 DB=queued", taskID)
		}
		if !inManual && !inNet && tk.Status == "paused" {
			t.Fatalf("检测到卡死 paused 状态：任务 %s 未在暂停集合中但 DB=paused", taskID)
		}
		if inManual && tk.Status == "done" {
			t.Fatalf("检测到暂停标记泄漏：任务 %s 已 done 但仍滞留 manualPaused", taskID)
		}
	}
	return tk
}

func TestPauseResumeRapidLoopNeverSticksPaused(t *testing.T) {
	ctx := context.Background()
	srcBase := fakedriver.New("acc-src", "BaiduNetdisk", nil)
	slowSrc := &slowDownloadDriver{FakeDriver: srcBase}
	dstDrv := fakedriver.New("acc-dst", "Quark", nil)
	st, v, eng, cloudStageDir := setupCloudTestEnv(t, slowSrc, dstDrv, 100*1024)

	const rounds = 12
	payload := make([]byte, 320*1024)
	for i := range payload {
		payload[i] = byte((i*13 + 5) % 251)
	}

	for i := 0; i < rounds; i++ {
		srcName := "rapid_" + string(rune('a'+i)) + ".bin"
		if err := srcBase.Put(ctx, "/", srcName, bytes.NewReader(payload), int64(len(payload)), time.Now()); err != nil {
			t.Fatal(err)
		}
		slowSrc.delayNanos.Store(int64(40 * time.Millisecond))

		res, err := eng.EnqueueCloudBatch(ctx, CloudBatchOptions{
			SrcPaths:       []string{"/src/" + srcName},
			DstDir:         "/dst",
			Move:           false,
			ConflictPolicy: "rename",
		})
		if err != nil {
			t.Fatal(err)
		}
		taskID := res.Tasks[0].ID

		// 交替测试：偶数轮等待 Pause 返回后立即 Resume；奇数轮并发 Pause 与 Resume。
		if i%2 == 0 {
			time.Sleep(time.Duration(i%5) * 5 * time.Millisecond)
			if err := eng.Pause(ctx, taskID); err != nil {
				t.Fatalf("round %d Pause 失败: %v", i, err)
			}
			slowSrc.delayNanos.Store(0)
			if err := eng.Resume(ctx, taskID); err != nil {
				t.Fatalf("round %d Resume 失败: %v", i, err)
			}
		} else {
			donePause := make(chan error, 1)
			go func() {
				donePause <- eng.Pause(ctx, taskID)
			}()
			time.Sleep(2 * time.Millisecond)
			slowSrc.delayNanos.Store(0)
			if err := eng.Resume(ctx, taskID); err != nil {
				t.Fatalf("round %d 并发 Resume 失败: %v", i, err)
			}
			if pErr := <-donePause; pErr != nil {
				t.Fatalf("round %d 并发 Pause 失败: %v", i, pErr)
			}
			// 奇数轮下若调度器恰好让 Pause 合法线性化在 Resume 之后，核验状态一致后补发 Resume 驱动完成。
			tk := assertPauseStateConsistent(t, eng, st, taskID)
			if tk.Status == "paused" {
				if err := eng.Resume(ctx, taskID); err != nil {
					t.Fatalf("round %d 补发 Resume 失败: %v", i, err)
				}
			}
		}

		assertPauseStateConsistent(t, eng, st, taskID)
		waitForStatus(t, st, taskID, "done", 15*time.Second)
		if got := readVFSAll(t, v, "/dst/"+srcName); !bytes.Equal(got, payload) {
			t.Fatalf("round %d 目标文件内容不一致: len=%d", i, len(got))
		}
	}
	if ents, err := os.ReadDir(cloudStageDir); err == nil && len(ents) > 0 {
		t.Fatalf("全部压测完成后暂存目录不应有残留: %+v", ents)
	}
}

func TestConcurrentPauseResumeNeverZombiesQueued(t *testing.T) {
	ctx := context.Background()
	srcBase := fakedriver.New("acc-src", "BaiduNetdisk", nil)
	slowSrc := &slowDownloadDriver{FakeDriver: srcBase}
	dstDrv := fakedriver.New("acc-dst", "Quark", nil)
	st, v, eng, cloudStageDir := setupCloudTestEnv(t, slowSrc, dstDrv, 100*1024)

	const rounds = 30
	payload := make([]byte, 256*1024)
	for i := range payload {
		payload[i] = byte((i*17 + 11) % 251)
	}

	var lastDoneID string
	for i := 0; i < rounds; i++ {
		srcName := fmt.Sprintf("barrier_%02d.bin", i)
		if err := srcBase.Put(ctx, "/", srcName, bytes.NewReader(payload), int64(len(payload)), time.Now()); err != nil {
			t.Fatal(err)
		}
		slowSrc.delayNanos.Store(int64(30 * time.Millisecond))

		res, err := eng.EnqueueCloudBatch(ctx, CloudBatchOptions{
			SrcPaths:       []string{"/src/" + srcName},
			DstDir:         "/dst",
			Move:           false,
			ConflictPolicy: "rename",
		})
		if err != nil {
			t.Fatal(err)
		}
		taskID := res.Tasks[0].ID

		// 一半轮次立即触发零间隔并发争抢，另一半稍等 worker 切入 running 后再触发并发争抢。
		if i%2 == 1 {
			time.Sleep(time.Duration((i%4)+1) * 5 * time.Millisecond)
		}

		gate := make(chan struct{})
		var pErr, rErr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-gate
			pErr = eng.Pause(ctx, taskID)
		}()
		go func() {
			defer wg.Done()
			<-gate
			rErr = eng.Resume(ctx, taskID)
		}()
		close(gate)
		wg.Wait()

		if pErr != nil || rErr != nil {
			t.Fatalf("round %d 并发 Pause/Resume 报错: pause=%v resume=%v", i, pErr, rErr)
		}

		slowSrc.delayNanos.Store(0)
		tk := assertPauseStateConsistent(t, eng, st, taskID)
		if tk.Status == "paused" {
			if err := eng.Resume(ctx, taskID); err != nil {
				t.Fatalf("round %d 恢复已暂停任务失败: %v", i, err)
			}
		}
		assertPauseStateConsistent(t, eng, st, taskID)
		waitForStatus(t, st, taskID, "done", 15*time.Second)
		if got := readVFSAll(t, v, "/dst/"+srcName); !bytes.Equal(got, payload) {
			t.Fatalf("round %d 目标文件内容不一致: len=%d", i, len(got))
		}
		lastDoneID = taskID
	}

	// 对已完成任务调用 Pause，绝不可将 done 覆写回 paused 或泄漏 manualPaused。
	if err := eng.Pause(ctx, lastDoneID); err != nil {
		t.Fatalf("对已完成任务调用 Pause 失败: %v", err)
	}
	tk := assertPauseStateConsistent(t, eng, st, lastDoneID)
	if tk.Status != "done" {
		t.Fatalf("已完成任务被 Pause 误改写: status=%s", tk.Status)
	}
	if ents, err := os.ReadDir(cloudStageDir); err == nil && len(ents) > 0 {
		t.Fatalf("压测完成后暂存目录不应有残留: %+v", ents)
	}
}

func TestCloudMovePreservesSourceOnFailureAndDeletesAfterSuccess(t *testing.T) {
	ctx := context.Background()
	srcDrv := fakedriver.New("acc-src", "BaiduNetdisk", nil)
	dstFailDrv := &failingPutDriver{FakeDriver: fakedriver.New("acc-dst", "Quark", nil)}
	dstFailDrv.failPut.Store(true)
	st, v, eng, _ := setupCloudTestEnv(t, srcDrv, dstFailDrv, 512*1024)

	data := []byte("important-cloud-move-payload")
	if err := srcDrv.Put(ctx, "/", "secret.dat", bytes.NewReader(data), int64(len(data)), time.Now()); err != nil {
		t.Fatal(err)
	}

	// 1. 删除保护关闭时必须直接拒绝入队
	if _, err := eng.EnqueueCloudBatch(ctx, CloudBatchOptions{
		SrcPaths:    []string{"/src/secret.dat"},
		DstDir:      "/dst",
		Move:        true,
		AllowDelete: false,
	}); !errors.Is(err, errs.ErrPermission) {
		t.Fatalf("删除开关关闭时应拒绝跨盘移动: got=%v", err)
	}

	// 2. 开启删除保护并写入目标失败：源文件绝不能被删除
	if err := st.SetPref(ctx, prefVFSAllowDelete, "1"); err != nil {
		t.Fatal(err)
	}
	res, err := eng.EnqueueCloudBatch(ctx, CloudBatchOptions{
		SrcPaths:    []string{"/src/secret.dat"},
		DstDir:      "/dst",
		Move:        true,
		AllowDelete: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	failedTask := waitForStatus(t, st, res.Tasks[0].ID, "failed", 5*time.Second)
	if !strings.Contains(failedTask.ErrMsg, "模拟目标写入失败") {
		t.Fatalf("失败信息异常: %+v", failedTask)
	}
	if _, err := v.Stat(ctx, "/src/secret.dat"); err != nil {
		t.Fatalf("目标写入失败时源文件绝不能被删除: %v", err)
	}

	// 3. 修复目标驱动写入故障并重试：确认目标写入成功后安全删除源文件
	dstFailDrv.failPut.Store(false)
	if err := eng.Resume(ctx, failedTask.ID); err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, st, failedTask.ID, "done", 5*time.Second)
	if got := readVFSAll(t, v, "/dst/secret.dat"); !bytes.Equal(got, data) {
		t.Fatalf("移动后目标文件内容不一致: %q", string(got))
	}
	if _, err := v.Stat(ctx, "/src/secret.dat"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("移动成功后源文件应被删除，实际: %v", err)
	}
}

func TestCloudConflictPoliciesAndRecursiveBatch(t *testing.T) {
	ctx := context.Background()
	srcDrv := fakedriver.New("acc-src", "BaiduNetdisk", nil)
	dstDrv := fakedriver.New("acc-dst", "Quark", nil)
	st, v, eng, cloudStageDir := setupCloudTestEnv(t, srcDrv, dstDrv, 1024*1024)

	_ = srcDrv.Put(ctx, "/", "dup.txt", bytes.NewReader([]byte("NEW-CONTENT")), 11, time.Now())
	_ = dstDrv.Put(ctx, "/", "dup.txt", bytes.NewReader([]byte("OLD-CONTENT")), 11, time.Now())

	// rename 策略：自动重命名为 dup (1).txt 并回写任务目标路径
	rRename, err := eng.EnqueueCloudBatch(ctx, CloudBatchOptions{
		SrcPaths:       []string{"/src/dup.txt"},
		DstDir:         "/dst",
		ConflictPolicy: "rename",
	})
	if err != nil {
		t.Fatal(err)
	}
	doneRename := waitForStatus(t, st, rRename.Tasks[0].ID, "done", 5*time.Second)
	if doneRename.VFSPath != "/dst/dup (1).txt" {
		t.Fatalf("rename 后应更新任务 VFSPath，实际: %s", doneRename.VFSPath)
	}
	if string(readVFSAll(t, v, "/dst/dup (1).txt")) != "NEW-CONTENT" || string(readVFSAll(t, v, "/dst/dup.txt")) != "OLD-CONTENT" {
		t.Fatal("rename 冲突策略读写结果不符合预期")
	}

	// skip 策略：保留目标旧文件不动
	rSkip, err := eng.EnqueueCloudBatch(ctx, CloudBatchOptions{
		SrcPaths:       []string{"/src/dup.txt"},
		DstDir:         "/dst",
		ConflictPolicy: "skip",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, st, rSkip.Tasks[0].ID, "done", 5*time.Second)
	if string(readVFSAll(t, v, "/dst/dup.txt")) != "OLD-CONTENT" {
		t.Fatal("skip 策略不应该覆盖目标旧文件")
	}

	// overwrite 策略：覆盖目标旧文件
	rOver, err := eng.EnqueueCloudBatch(ctx, CloudBatchOptions{
		SrcPaths:       []string{"/src/dup.txt"},
		DstDir:         "/dst",
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, st, rOver.Tasks[0].ID, "done", 5*time.Second)
	if string(readVFSAll(t, v, "/dst/dup.txt")) != "NEW-CONTENT" {
		t.Fatal("overwrite 策略应覆盖目标文件")
	}

	// 递归文件夹批量入队
	_ = srcDrv.MakeDir(ctx, "/", "Bundle")
	_ = srcDrv.MakeDir(ctx, "/Bundle", "Sub")
	_ = srcDrv.Put(ctx, "/Bundle", "a.txt", bytes.NewReader([]byte("A")), 1, time.Now())
	_ = srcDrv.Put(ctx, "/Bundle/Sub", "b.txt", bytes.NewReader([]byte("BB")), 2, time.Now())

	rDir, err := eng.EnqueueCloudBatch(ctx, CloudBatchOptions{
		SrcPaths: []string{"/src/Bundle"},
		DstDir:   "/dst",
	})
	if err != nil {
		t.Fatalf("目录递归入队失败: %v", err)
	}
	if rDir.CreatedDirs < 2 || rDir.EnqueuedCount != 2 || rDir.BatchID == "" {
		t.Fatalf("目录递归统计异常: %+v", rDir)
	}
	for _, tk := range rDir.Tasks {
		waitForStatus(t, st, tk.ID, "done", 5*time.Second)
	}
	if string(readVFSAll(t, v, "/dst/Bundle/a.txt")) != "A" || string(readVFSAll(t, v, "/dst/Bundle/Sub/b.txt")) != "BB" {
		t.Fatal("递归复制后的目录与文件内容不符合预期")
	}

	// 删除未完成的大文件云端任务应连带清理 staged / .part 临时文件
	orphanStaged := filepath.Join(cloudStageDir, "xf-orphan.staged")
	_ = os.MkdirAll(cloudStageDir, 0o700)
	_ = os.WriteFile(orphanStaged, []byte("staged"), 0o600)
	_ = os.WriteFile(orphanStaged+".part", []byte("part"), 0o600)
	if err := st.SaveXferTask(ctx, store.XferTask{
		ID:         "xf-orphan",
		AccountID:  "acc-dst",
		Direction:  DirectionCloudCopy,
		LocalPath:  orphanStaged,
		SrcVFSPath: "/src/dup.txt",
		VFSPath:    "/dst/dup-orphan.txt",
		Status:     "paused",
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.DeleteTask(ctx, "xf-orphan", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(orphanStaged); !os.IsNotExist(err) {
		t.Fatalf("DeleteTask 应清理 staged 文件: %v", err)
	}
	if _, err := os.Stat(orphanStaged + ".part"); !os.IsNotExist(err) {
		t.Fatalf("DeleteTask 应清理 .part 文件: %v", err)
	}
}
