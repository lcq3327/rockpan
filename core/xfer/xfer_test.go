package xfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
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

func setupCustomEngineEnv(t *testing.T, customDrv driver.FSDriver, cfgMod func(*Config)) (*store.Store, *vfs.VFS, *Engine, string) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "xfer_custom.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	accID := "acc-test-s403"
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "139Yun",
		Label:         "S403测试盘",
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
		ID:        "mnt-s403",
		AccountID: accID,
		VFSPath:   "/pan",
		Profile:   "stream",
	}, drv); err != nil {
		t.Fatal(err)
	}

	cfg := Config{
		Store:         st,
		VFS:           v,
		MaxConcurrent: 2,
		IdleTimeout:   5 * time.Second,
		ChunkSize:     256 * 1024,
	}
	if cfgMod != nil {
		cfgMod(&cfg)
	}
	eng := NewEngine(cfg)
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)
	return st, v, eng, accID
}

func makePatternBytes(size int) []byte {
	b := make([]byte, size)
	for i := range b {
		b[i] = byte((i*31 + (i >> 8)*17) % 251)
	}
	return b
}

func TestSpeedWindowAndETACalculation(t *testing.T) {
	var w speedWindow
	base := time.Unix(1700000000, 0)
	w.reset(base)

	// 1 秒内累计写入 2 MiB，窗口速率应约为 2 MiB/s
	w.add(base.Add(200*time.Millisecond), 1024*1024)
	w.add(base.Add(800*time.Millisecond), 1024*1024)
	spd := w.speedBPS(base.Add(1 * time.Second))
	if spd < 1800*1024 || spd > 2300*1024 {
		t.Fatalf("滑动窗口速率估算异常: got=%d", spd)
	}

	// 超过 5 秒窗口期后旧桶自动过期归零
	if expired := w.speedBPS(base.Add(7 * time.Second)); expired != 0 {
		t.Fatalf("超出 5s 窗口期后速率应归零，实际=%d", expired)
	}

	if eta := computeETA(1024*1024, 5*1024*1024, 1024*1024); eta != 4 {
		t.Fatalf("ETA 计算异常: got=%d want=4", eta)
	}
	if etaDone := computeETA(500, 500, 100); etaDone != 0 {
		t.Fatalf("已完成任务 ETA 应为 0，实际=%d", etaDone)
	}
}

type slowFirstConnDriver struct {
	*fakedriver.FakeDriver
	raw    []byte
	mu     sync.Mutex
	calls  int
	starts []int64
}

type throttledReader struct {
	ctx   context.Context
	data  []byte
	pos   int
	step  int
	delay time.Duration
}

func (tr *throttledReader) Read(p []byte) (int, error) {
	if tr.pos >= len(tr.data) {
		return 0, io.EOF
	}
	select {
	case <-tr.ctx.Done():
		return 0, tr.ctx.Err()
	case <-time.After(tr.delay):
	}
	n := tr.step
	if n > len(p) {
		n = len(p)
	}
	if tr.pos+n > len(tr.data) {
		n = len(tr.data) - tr.pos
	}
	copy(p, tr.data[tr.pos:tr.pos+n])
	tr.pos += n
	return n, nil
}

func (d *slowFirstConnDriver) ResolveLink(_ context.Context, _ string, _ http.Header) (*driver.ResolvedLink, error) {
	return &driver.ResolvedLink{
		Policy:        driver.LinkMustProxy,
		ContentLength: int64(len(d.raw)),
		Header:        make(http.Header),
		OpenRange: func(ctx context.Context, start, _ int64) (io.ReadCloser, error) {
			d.mu.Lock()
			d.calls++
			callNo := d.calls
			d.starts = append(d.starts, start)
			d.mu.Unlock()

			if start >= int64(len(d.raw)) {
				return io.NopCloser(bytes.NewReader(nil)), nil
			}
			// 第 1 次连接故意降速至 ~32 KiB/s（1 KiB / 30ms），低于看门狗阈值触发主动换连；
			// 换连后的第 2 次请求立即全速返回剩余字节。
			if callNo == 1 {
				return io.NopCloser(&throttledReader{
					ctx:   ctx,
					data:  d.raw[start:],
					step:  1024,
					delay: 30 * time.Millisecond,
				}), nil
			}
			return io.NopCloser(bytes.NewReader(d.raw[start:])), nil
		},
	}, nil
}

func TestSlowWatchdogReconnectPreservesSHA256(t *testing.T) {
	ctx := context.Background()
	raw := makePatternBytes(1024 * 1024)
	wantHash := sha256.Sum256(raw)

	base := fakedriver.New("acc-test-s403", "139Yun", nil)
	_ = base.Put(ctx, "/", "slow_video.bin", bytes.NewReader(raw), int64(len(raw)), time.Now())
	drv := &slowFirstConnDriver{FakeDriver: base, raw: raw}

	st, _, eng, accID := setupCustomEngineEnv(t, drv, func(c *Config) {
		c.IdleTimeout = 5 * time.Second
		c.Watchdog = WatchdogConfig{
			GracePeriod:   30 * time.Millisecond,
			SlowWindow:    100 * time.Millisecond,
			MinSpeedBPS:   256 * 1024, // 256 KiB/s
			MaxReconnects: 3,
		}
	})

	dst := filepath.Join(t.TempDir(), "slow_video.bin")
	task, err := eng.Enqueue(ctx, accID, "download", dst, "/pan/slow_video.bin")
	if err != nil {
		t.Fatalf("Enqueue 失败: %v", err)
	}

	waitForStatus(t, st, task.ID, "done", 6*time.Second)

	tel := eng.TaskTelemetry(task.ID, int64(len(raw)), int64(len(raw)))
	if tel.Reconnects < 1 {
		t.Fatalf("期望慢连接看门狗触发至少 1 次主动换连，实际 reconnects=%d", tel.Reconnects)
	}

	drv.mu.Lock()
	calls := drv.calls
	starts := append([]int64(nil), drv.starts...)
	drv.mu.Unlock()
	if calls < 2 || len(starts) < 2 || starts[1] <= 0 {
		t.Fatalf("期望第 2 次 Range 请求从已落盘偏移续传，实际 starts=%v", starts)
	}

	gotBytes, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(gotBytes) != wantHash {
		t.Fatalf("看门狗换连合并后的文件 SHA256 校验失败: len=%d want=%d", len(gotBytes), len(raw))
	}
}

func TestDiskSpacePrecheckBlocksFullDisk(t *testing.T) {
	ctx := context.Background()
	raw := makePatternBytes(512 * 1024)
	base := fakedriver.New("acc-test-s403", "139Yun", nil)
	_ = base.Put(ctx, "/", "big.bin", bytes.NewReader(raw), int64(len(raw)), time.Now())

	var avail atomic.Uint64
	avail.Store(10 * 1024 * 1024) // 仅剩 10 MiB，低于默认 32 MiB 安全余量 + 文件大小

	st, _, eng, accID := setupCustomEngineEnv(t, base, func(c *Config) {
		c.DiskSpaceReserve = 32 * 1024 * 1024
		c.FreeSpaceFn = func(string) (uint64, error) {
			return avail.Load(), nil
		}
	})

	dst1 := filepath.Join(t.TempDir(), "blocked_enqueue.bin")
	_, err := eng.Enqueue(ctx, accID, "download", dst1, "/pan/big.bin")
	if !errors.Is(err, errs.ErrQuotaExceeded) {
		t.Fatalf("入队前可用空间不足应直接拦截并返回 ErrQuotaExceeded，实际 err=%v", err)
	}

	// 场景 B：入队时空间充足，但调度执行前磁盘被写满，执行阶段应二次拦截失败。
	avail.Store(200 * 1024 * 1024)
	dst2 := filepath.Join(t.TempDir(), "blocked_exec.bin")
	task2, err := eng.Enqueue(ctx, accID, "download", dst2, "/pan/big.bin")
	if err != nil {
		t.Fatalf("空间充足时入队失败: %v", err)
	}
	_ = eng.Pause(ctx, task2.ID)
	waitForStatus(t, st, task2.ID, "paused", 3*time.Second)

	avail.Store(1024) // 执行前空间骤降
	if err := eng.Resume(ctx, task2.ID); err != nil {
		t.Fatal(err)
	}
	failed := waitForStatus(t, st, task2.ID, "failed", 4*time.Second)
	if failed.ErrMsg == "" {
		t.Fatalf("执行前满盘拦截应写入错误信息: %+v", failed)
	}
}

type seqPlayRangeReq struct {
	start  int64
	length int64
}

type seqPlaySpyDriver struct {
	*fakedriver.FakeDriver
	raw           []byte
	headGateBytes int64
	releaseGate   chan struct{}
	headReached   chan struct{}
	headOnce      sync.Once
	failTailRange bool

	mu   sync.Mutex
	reqs []seqPlayRangeReq
}

func (d *seqPlaySpyDriver) ResolveLink(_ context.Context, _ string, _ http.Header) (*driver.ResolvedLink, error) {
	return &driver.ResolvedLink{
		Policy:        driver.LinkMustProxy,
		ContentLength: int64(len(d.raw)),
		Header:        make(http.Header),
		OpenRange: func(ctx context.Context, start, length int64) (io.ReadCloser, error) {
			d.mu.Lock()
			d.reqs = append(d.reqs, seqPlayRangeReq{start: start, length: length})
			d.mu.Unlock()

			if d.failTailRange && start > 0 {
				return nil, errs.Wrap(errs.ErrNotSupported, "139Yun", "range", nil)
			}

			end := int64(len(d.raw))
			if length > 0 && start+length < end {
				end = start + length
			}
			slice := d.raw[start:end]

			if start == 0 && d.releaseGate != nil && d.headGateBytes > 0 && int64(len(slice)) > d.headGateBytes {
				return &gatedHeadReader{
					ctx:         ctx,
					head:        slice[:d.headGateBytes],
					rest:        slice[d.headGateBytes:],
					releaseGate: d.releaseGate,
					onGate: func() {
						d.headOnce.Do(func() {
							if d.headReached != nil {
								close(d.headReached)
							}
						})
					},
				}, nil
			}
			return io.NopCloser(bytes.NewReader(slice)), nil
		},
	}, nil
}

type gatedHeadReader struct {
	ctx         context.Context
	head        []byte
	rest        []byte
	headSent    bool
	releaseGate chan struct{}
	onGate      func()
}

func (g *gatedHeadReader) Read(p []byte) (int, error) {
	if len(g.head) > 0 {
		n := copy(p, g.head)
		g.head = g.head[n:]
		return n, nil
	}
	if !g.headSent {
		g.headSent = true
		if g.onGate != nil {
			g.onGate()
		}
		select {
		case <-g.releaseGate:
		case <-g.ctx.Done():
			return 0, g.ctx.Err()
		}
	}
	if len(g.rest) == 0 {
		return 0, io.EOF
	}
	n := copy(p, g.rest)
	g.rest = g.rest[n:]
	return n, nil
}

func (g *gatedHeadReader) Close() error { return nil }

func TestSequentialPlayTailPrefetchAndPlayableReady(t *testing.T) {
	ctx := context.Background()
	const fileSize = 2*1024*1024 + 512*1024 // 2.5 MiB
	const tailLen = 1024 * 1024             // 1 MiB
	raw := makePatternBytes(fileSize)
	wantHash := sha256.Sum256(raw)

	base := fakedriver.New("acc-test-s403", "139Yun", nil)
	_ = base.Put(ctx, "/", "movie.mp4", bytes.NewReader(raw), int64(len(raw)), time.Now())

	releaseGate := make(chan struct{})
	headReached := make(chan struct{})
	spy := &seqPlaySpyDriver{
		FakeDriver:    base,
		raw:           raw,
		headGateBytes: 256 * 1024, // 256 KiB >= 5% of 2.5 MiB (128 KiB)
		releaseGate:   releaseGate,
		headReached:   headReached,
	}

	st, _, eng, accID := setupCustomEngineEnv(t, spy, func(c *Config) {
		c.Watchdog = WatchdogConfig{Disabled: true}
		c.TailPrefetchBytes = tailLen
	})

	dst := filepath.Join(t.TempDir(), "movie.mp4")
	task, err := eng.EnqueueWithOptions(ctx, EnqueueOptions{
		AccountID:      accID,
		Direction:      "download",
		LocalPath:      dst,
		VFSPath:        "/pan/movie.mp4",
		SequentialPlay: true,
	})
	if err != nil {
		t.Fatalf("EnqueueWithOptions 失败: %v", err)
	}

	select {
	case <-headReached:
	case <-time.After(4 * time.Second):
		t.Fatal("等待首部顺序写入达到 256 KiB 门控超时")
	}

	// 轮询直到运行态标记 playable == true（此时下载尚未完成）。
	var liveTel TaskTelemetry
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		liveTel = eng.TaskTelemetry(task.ID, 256*1024, fileSize)
		if liveTel.Playable {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !liveTel.Playable || !liveTel.TailPrefetched || !liveTel.SequentialPlay || liveTel.PlayableBytes < 256*1024 {
		close(releaseGate)
		t.Fatalf("边下边播就绪状态异常: %+v", liveTel)
	}
	if liveTel.SpeedBPS <= 0 || eng.Summary().TotalDownloadBPS <= 0 {
		close(releaseGate)
		t.Fatalf("活跃下载任务实时速率或总吞吐应大于 0: tel=%+v sum=%+v", liveTel, eng.Summary())
	}

	curRow, _ := st.GetXferTask(ctx, task.ID)
	if curRow.Status == "done" {
		close(releaseGate)
		t.Fatalf("期望在任务未完成前即达到 playable == true，当前已是 done")
	}

	// 核查 `.part` 尾部 1 MiB 已预先落盘且与源文件尾部字节完全一致。
	partFile, err := os.Open(dst + ".part")
	if err != nil {
		close(releaseGate)
		t.Fatal(err)
	}
	gotTail := make([]byte, tailLen)
	_, err = partFile.ReadAt(gotTail, fileSize-tailLen)
	_ = partFile.Close()
	if err != nil || !bytes.Equal(gotTail, raw[fileSize-tailLen:]) {
		close(releaseGate)
		t.Fatalf("边下边播尾部 1 MiB 稀疏预拉取内容不一致: err=%v", err)
	}

	spy.mu.Lock()
	reqs := append([]seqPlayRangeReq(nil), spy.reqs...)
	spy.mu.Unlock()
	if len(reqs) < 2 || reqs[0].start != fileSize-tailLen || reqs[0].length != tailLen || reqs[1].start != 0 {
		close(releaseGate)
		t.Fatalf("边下边播请求顺序应先尾后首: %+v", reqs)
	}

	// 放行剩余主体下载，等待完成并校验最终 SHA256。
	close(releaseGate)
	waitForStatus(t, st, task.ID, "done", 5*time.Second)

	finalBytes, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(finalBytes) != wantHash {
		t.Fatalf("边下边播完整落盘 SHA256 不一致: len=%d want=%d", len(finalBytes), fileSize)
	}

	// 子场景：服务端拒绝尾部 Range 时安全降级为从 0 开始的纯顺序流并保证完整 SHA256 一致。
	_ = base.Put(ctx, "/", "fallback.mp4", bytes.NewReader(raw), int64(len(raw)), time.Now())
	spyFallback := &seqPlaySpyDriver{
		FakeDriver:    base,
		raw:           raw,
		failTailRange: true,
	}
	st2, _, eng2, accID2 := setupCustomEngineEnv(t, spyFallback, func(c *Config) {
		c.Watchdog = WatchdogConfig{Disabled: true}
		c.TailPrefetchBytes = tailLen
	})
	dst2 := filepath.Join(t.TempDir(), "fallback.mp4")
	tk2, err := eng2.EnqueueWithOptions(ctx, EnqueueOptions{
		AccountID:      accID2,
		Direction:      "download",
		LocalPath:      dst2,
		VFSPath:        "/pan/fallback.mp4",
		SequentialPlay: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, st2, tk2.ID, "done", 5*time.Second)
	got2, err := os.ReadFile(dst2)
	if err != nil || sha256.Sum256(got2) != wantHash {
		t.Fatalf("Range 降级纯顺序流落盘 SHA256 不一致: err=%v len=%d", err, len(got2))
	}
}

func TestDeleteTaskTempFileControl(t *testing.T) {
	ctx := context.Background()
	raw := makePatternBytes(512 * 1024)
	base := fakedriver.New("acc-test-s403", "139Yun", nil)
	_ = base.Put(ctx, "/", "keep_or_del.bin", bytes.NewReader(raw), int64(len(raw)), time.Now())

	gate1 := make(chan struct{})
	reached1 := make(chan struct{})
	drv1 := &seqPlaySpyDriver{
		FakeDriver:    base,
		raw:           raw,
		headGateBytes: 64 * 1024,
		releaseGate:   gate1,
		headReached:   reached1,
	}
	st, _, eng, accID := setupCustomEngineEnv(t, drv1, func(c *Config) {
		c.Watchdog = WatchdogConfig{Disabled: true}
	})

	dst1 := filepath.Join(t.TempDir(), "keep.bin")
	tk1, err := eng.Enqueue(ctx, accID, "download", dst1, "/pan/keep_or_del.bin")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-reached1:
	case <-time.After(3 * time.Second):
		t.Fatal("等待下载 1 写入部分字节超时")
	}
	if err := eng.DeleteTask(ctx, tk1.ID, false); err != nil {
		t.Fatalf("DeleteTask(deleteTemp=false) 失败: %v", err)
	}
	if _, err := os.Stat(dst1 + ".part"); err != nil {
		t.Fatalf("delete_temp=false 时应保留本地 .part 断点文件: err=%v", err)
	}
	if _, err := st.GetXferTask(ctx, tk1.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("删除任务后数据库记录应不存在，实际 err=%v", err)
	}

	gate2 := make(chan struct{})
	reached2 := make(chan struct{})
	drv2 := &seqPlaySpyDriver{
		FakeDriver:    base,
		raw:           raw,
		headGateBytes: 64 * 1024,
		releaseGate:   gate2,
		headReached:   reached2,
	}
	st2, _, eng2, accID2 := setupCustomEngineEnv(t, drv2, func(c *Config) {
		c.Watchdog = WatchdogConfig{Disabled: true}
	})
	dst2 := filepath.Join(t.TempDir(), "remove.bin")
	tk2, err := eng2.Enqueue(ctx, accID2, "download", dst2, "/pan/keep_or_del.bin")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-reached2:
	case <-time.After(3 * time.Second):
		t.Fatal("等待下载 2 写入部分字节超时")
	}
	if err := eng2.DeleteTask(ctx, tk2.ID, true); err != nil {
		t.Fatalf("DeleteTask(deleteTemp=true) 失败: %v", err)
	}
	if _, err := os.Stat(dst2 + ".part"); !os.IsNotExist(err) {
		t.Fatalf("delete_temp=true 时应一并清除本地 .part 临时文件，实际 err=%v", err)
	}
	if _, err := st2.GetXferTask(ctx, tk2.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("删除任务后数据库记录应不存在，实际 err=%v", err)
	}
}

type multiChunkSpyDriver struct {
	*fakedriver.FakeDriver
	raw         []byte
	ignoreRange bool
	chunkDelay  time.Duration
	gateStart   int64
	gateCh      chan struct{}

	inFlight    atomic.Int32
	maxInFlight atomic.Int32

	mu   sync.Mutex
	reqs []seqPlayRangeReq
}

func (d *multiChunkSpyDriver) ResolveLink(_ context.Context, _ string, _ http.Header) (*driver.ResolvedLink, error) {
	return &driver.ResolvedLink{
		Policy:        driver.LinkMustProxy,
		ContentLength: int64(len(d.raw)),
		Header:        make(http.Header),
		OpenRange: func(ctx context.Context, start, length int64) (io.ReadCloser, error) {
			d.mu.Lock()
			d.reqs = append(d.reqs, seqPlayRangeReq{start: start, length: length})
			d.mu.Unlock()

			if d.ignoreRange {
				return io.NopCloser(bytes.NewReader(d.raw)), nil
			}

			// 1 字节 Range 探测直接放行，不计入分片并发等待。
			if length == 1 && start == int64(len(d.raw))-1 {
				return io.NopCloser(bytes.NewReader(d.raw[start : start+1])), nil
			}

			cur := d.inFlight.Add(1)
			for {
				prev := d.maxInFlight.Load()
				if cur <= prev || d.maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}

			if d.gateCh != nil && start >= d.gateStart {
				select {
				case <-d.gateCh:
				case <-ctx.Done():
					d.inFlight.Add(-1)
					return nil, ctx.Err()
				}
			}
			if d.chunkDelay > 0 {
				select {
				case <-time.After(d.chunkDelay):
				case <-ctx.Done():
					d.inFlight.Add(-1)
					return nil, ctx.Err()
				}
			}

			end := int64(len(d.raw))
			if length > 0 && start+length < end {
				end = start + length
			}
			slice := d.raw[start:end]
			return &inFlightTrackReader{
				r:        bytes.NewReader(slice),
				inFlight: &d.inFlight,
			}, nil
		},
	}, nil
}

type inFlightTrackReader struct {
	r        *bytes.Reader
	inFlight *atomic.Int32
	once     sync.Once
}

func (tr *inFlightTrackReader) Read(p []byte) (int, error) {
	return tr.r.Read(p)
}

func (tr *inFlightTrackReader) Close() error {
	tr.once.Do(func() {
		tr.inFlight.Add(-1)
	})
	return nil
}

func TestMultiChunkConcurrentDownloadAndResume(t *testing.T) {
	ctx := context.Background()
	const fileSize = 1024 * 1024 // 1 MiB -> 8 chunks @ 128 KiB
	const chunkSize = 128 * 1024
	raw := makePatternBytes(fileSize)
	wantHash := sha256.Sum256(raw)

	base := fakedriver.New("acc-test-s403", "139Yun", nil)
	_ = base.Put(ctx, "/", "large_archive.bin", bytes.NewReader(raw), int64(len(raw)), time.Now())

	gateCh := make(chan struct{})
	spy := &multiChunkSpyDriver{
		FakeDriver: base,
		raw:        raw,
		chunkDelay: 40 * time.Millisecond,
		gateStart:  3 * chunkSize, // 放行前 3 个分片并发跑完，阻塞后续分片等待暂停
		gateCh:     gateCh,
	}

	st, _, eng, accID := setupCustomEngineEnv(t, spy, func(c *Config) {
		c.MaxConcurrent = 4
		c.ChunkSize = chunkSize
		c.MultiChunkThreshold = 256 * 1024
		c.Watchdog = WatchdogConfig{Disabled: true}
	})

	dst := filepath.Join(t.TempDir(), "large_archive.bin")
	task, err := eng.Enqueue(ctx, accID, "download", dst, "/pan/large_archive.bin")
	if err != nil {
		t.Fatalf("Enqueue 失败: %v", err)
	}

	// 等待至少 2 个分片完成持久化，且确实存在并发在途分片请求。
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		chunks, lErr := st.ListXferChunks(ctx, task.ID)
		if lErr == nil {
			doneCnt := 0
			for _, c := range chunks {
				if c.Done {
					doneCnt++
				}
			}
			if doneCnt >= 2 && spy.maxInFlight.Load() >= 2 {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}

	if spy.maxInFlight.Load() < 2 {
		close(gateCh)
		t.Fatalf("期望多线程分片并发数 >= 2，实际 maxInFlight=%d", spy.maxInFlight.Load())
	}

	if err := eng.Pause(ctx, task.ID); err != nil {
		close(gateCh)
		t.Fatalf("Pause 失败: %v", err)
	}
	waitForStatus(t, st, task.ID, "paused", 5*time.Second)

	pausedChunks, err := st.ListXferChunks(ctx, task.ID)
	if err != nil || len(pausedChunks) != 8 {
		close(gateCh)
		t.Fatalf("暂停后 xfer_chunk 数量异常: len=%d err=%v", len(pausedChunks), err)
	}
	doneOffsets := make(map[int64]bool)
	for _, c := range pausedChunks {
		if c.Done {
			doneOffsets[c.OffsetBytes] = true
		}
	}
	if len(doneOffsets) == 0 || len(doneOffsets) == len(pausedChunks) {
		close(gateCh)
		t.Fatalf("期望部分分片已完成而剩余未完成，实际 done=%d/%d", len(doneOffsets), len(pausedChunks))
	}

	// 清空第一阶段请求轨迹，放行阻塞门控并恢复任务，验证绝不重复拉取已完成分片。
	spy.mu.Lock()
	spy.reqs = nil
	spy.mu.Unlock()
	close(gateCh)

	if err := eng.Resume(ctx, task.ID); err != nil {
		t.Fatalf("Resume 失败: %v", err)
	}
	doneTask := waitForStatus(t, st, task.ID, "done", 6*time.Second)
	if doneTask.DoneBytes != int64(fileSize) {
		t.Fatalf("恢复完成字节数不匹配: got=%d want=%d", doneTask.DoneBytes, fileSize)
	}

	spy.mu.Lock()
	resumedReqs := append([]seqPlayRangeReq(nil), spy.reqs...)
	spy.mu.Unlock()
	for _, rq := range resumedReqs {
		if rq.length == 1 && rq.start == int64(fileSize-1) {
			continue
		}
		if doneOffsets[rq.start] {
			t.Fatalf("断点续传不应重拉已完成分片 offset=%d (reqs=%+v)", rq.start, resumedReqs)
		}
	}

	if _, err := os.Stat(dst + ".part"); !os.IsNotExist(err) {
		t.Fatalf("完成后应移除 .part 临时文件，实际 err=%v", err)
	}
	gotBytes, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(gotBytes) != wantHash {
		t.Fatalf("多线程分片合并后文件 SHA256 校验不一致: len=%d want=%d", len(gotBytes), fileSize)
	}
}

func TestMultiChunkSpeedTierConcurrencyAndFallback(t *testing.T) {
	ctx := context.Background()
	raw := makePatternBytes(640 * 1024)
	wantHash := sha256.Sum256(raw)

	base := fakedriver.New("acc-test-s403", "139Yun", nil)
	_ = base.Put(ctx, "/", "no_range.bin", bytes.NewReader(raw), int64(len(raw)), time.Now())

	// 1. 服务端忽略 Range 返回全量流时，probeRangeSupport 应识别并安全回退顺序流，保证 SHA256 一致。
	noRangeSpy := &multiChunkSpyDriver{
		FakeDriver:  base,
		raw:         raw,
		ignoreRange: true,
	}
	st, v, eng, accID := setupCustomEngineEnv(t, noRangeSpy, func(c *Config) {
		c.MaxConcurrent = 4
		c.ChunkSize = 128 * 1024
		c.MultiChunkThreshold = 256 * 1024
		c.Watchdog = WatchdogConfig{Disabled: true}
	})

	// 验证三档速度倍率切换、并发预算计算、非法值拦截与 SQLite pref 重启恢复。
	if _, err := eng.SetSpeedTier(ctx, "invalid-tier"); err == nil {
		t.Fatalf("非法速度倍率档位应被拦截返回错误")
	}
	if tier, err := eng.SetSpeedTier(ctx, SpeedTierEco); err != nil || tier != SpeedTierEco {
		t.Fatalf("切换 eco 档失败: tier=%q err=%v", tier, err)
	}
	ecoConc := eng.ComputeChunkConcurrency("/pan/no_range.bin")

	if tier, err := eng.SetSpeedTier(ctx, SpeedTierNormal); err != nil || tier != SpeedTierNormal {
		t.Fatalf("切换 normal 档失败: tier=%q err=%v", tier, err)
	}
	normalConc := eng.ComputeChunkConcurrency("/pan/no_range.bin")

	if tier, err := eng.SetSpeedTier(ctx, SpeedTierTurbo); err != nil || tier != SpeedTierTurbo {
		t.Fatalf("切换 turbo 档失败: tier=%q err=%v", tier, err)
	}
	turboConc := eng.ComputeChunkConcurrency("/pan/no_range.bin")

	if !(ecoConc < normalConc && normalConc < turboConc) {
		t.Fatalf("倍率并发梯度异常: eco=%d normal=%d turbo=%d", ecoConc, normalConc, turboConc)
	}

	eng2 := NewEngine(Config{Store: st, VFS: v, MaxConcurrent: 4})
	if err := eng2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if got := eng2.GetSpeedTier(); got != SpeedTierTurbo {
		eng2.Close()
		t.Fatalf("重启新引擎应从 pref 恢复 turbo 倍率，实际=%q", got)
	}
	// 验证完持久化倍率后立即关闭临时引擎，避免双引擎同时消费同一 store 争抢 .part 重命名。
	eng2.Close()

	dst := filepath.Join(t.TempDir(), "no_range.bin")
	task, err := eng.Enqueue(ctx, accID, "download", dst, "/pan/no_range.bin")
	if err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, st, task.ID, "done", 5*time.Second)

	gotBytes, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(gotBytes) != wantHash {
		t.Fatalf("Range 回退顺序流后 SHA256 不一致: len=%d want=%d", len(gotBytes), len(raw))
	}
}

type releaseOnSignalReader struct {
	started chan struct{}
	release chan struct{}
	done    chan struct{}
	once    sync.Once
}

func (r *releaseOnSignalReader) Read(p []byte) (int, error) {
	r.once.Do(func() { close(r.started) })
	<-r.release
	for i := range p {
		p[i] = 0xAA
	}
	close(r.done)
	return len(p), nil
}

func TestIdleWatchReaderCancelDoesNotRaceCallerBuf(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rr := &releaseOnSignalReader{
		started: make(chan struct{}),
		release: make(chan struct{}),
		done:    make(chan struct{}),
	}
	ir := newIdleWatchReader(ctx, rr, 2*time.Second, nil)

	callerBuf := make([]byte, 64)
	errCh := make(chan error, 1)
	go func() {
		_, err := ir.Read(callerBuf)
		errCh <- err
	}()

	<-rr.started
	cancel()

	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("期望取消返回 context.Canceled，实际=%v", err)
	}

	close(rr.release)
	for i := range callerBuf {
		callerBuf[i] = 0x55
	}
	<-rr.done

	for i, b := range callerBuf {
		if b != 0x55 {
			t.Fatalf("callerBuf[%d]=0x%02x 遭到后台滞留协程污染，期望=0x55", i, b)
		}
	}
}

type multiRoundGateDriver struct {
	*fakedriver.FakeDriver
	raw           []byte
	headGateBytes int64

	mu          sync.Mutex
	releaseGate chan struct{}
	headReached chan struct{}
	once        *sync.Once
}

func (d *multiRoundGateDriver) resetGate() (release, reached chan struct{}) {
	release = make(chan struct{})
	reached = make(chan struct{})
	d.mu.Lock()
	d.releaseGate = release
	d.headReached = reached
	d.once = &sync.Once{}
	d.mu.Unlock()
	return release, reached
}

func (d *multiRoundGateDriver) ResolveLink(_ context.Context, _ string, _ http.Header) (*driver.ResolvedLink, error) {
	return &driver.ResolvedLink{
		Policy:        driver.LinkMustProxy,
		ContentLength: int64(len(d.raw)),
		Header:        make(http.Header),
		OpenRange: func(ctx context.Context, start, length int64) (io.ReadCloser, error) {
			end := int64(len(d.raw))
			if length > 0 && start+length < end {
				end = start + length
			}
			slice := d.raw[start:end]
			d.mu.Lock()
			rel := d.releaseGate
			rch := d.headReached
			once := d.once
			d.mu.Unlock()

			if start == 0 && rel != nil && d.headGateBytes > 0 && int64(len(slice)) > d.headGateBytes {
				return &gatedHeadReader{
					ctx:         ctx,
					head:        slice[:d.headGateBytes],
					rest:        slice[d.headGateBytes:],
					releaseGate: rel,
					onGate: func() {
						if once != nil {
							once.Do(func() {
								if rch != nil {
									close(rch)
								}
							})
						}
					},
				}, nil
			}
			return io.NopCloser(bytes.NewReader(slice)), nil
		},
	}, nil
}

func TestDeleteTaskWithDeleteTempNeverResurrectsPartFile(t *testing.T) {
	ctx := context.Background()
	raw := makePatternBytes(256 * 1024)
	base := fakedriver.New("acc-test-s403", "139Yun", nil)
	_ = base.Put(ctx, "/", "race_del.bin", bytes.NewReader(raw), int64(len(raw)), time.Now())

	drv := &multiRoundGateDriver{
		FakeDriver:    base,
		raw:           raw,
		headGateBytes: 32 * 1024,
	}
	st, _, eng, accID := setupCustomEngineEnv(t, drv, func(c *Config) {
		c.MaxConcurrent = 4
		c.Watchdog = WatchdogConfig{Disabled: true}
	})

	outDir := t.TempDir()
	for round := 0; round < 15; round++ {
		_, reached := drv.resetGate()
		dst := filepath.Join(outDir, "round_"+string(rune('a'+round))+".bin")
		tk, err := eng.Enqueue(ctx, accID, "download", dst, "/pan/race_del.bin")
		if err != nil {
			t.Fatalf("round %d Enqueue 失败: %v", round, err)
		}
		select {
		case <-reached:
		case <-time.After(4 * time.Second):
			t.Fatalf("round %d 等待首块写入超时", round)
		}

		if err := eng.DeleteTask(ctx, tk.ID, true); err != nil {
			t.Fatalf("round %d DeleteTask(true) 失败: %v", round, err)
		}
		if _, err := os.Stat(dst + ".part"); !os.IsNotExist(err) {
			t.Fatalf("round %d DeleteTask 后 .part 应立即删除，实际 err=%v", round, err)
		}
		if _, err := st.GetXferTask(ctx, tk.ID); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("round %d DeleteTask 后数据库记录应不存在，实际 err=%v", round, err)
		}

		// 等待一个短窗口复检：绝不允许兄弟 worker 协程误把已删除任务回写为 queued 并重建 .part。
		time.Sleep(30 * time.Millisecond)
		if _, err := os.Stat(dst + ".part"); !os.IsNotExist(err) {
			t.Fatalf("round %d DeleteTask 后 .part 被兄弟协程复活，实际 err=%v", round, err)
		}
		if _, err := st.GetXferTask(ctx, tk.ID); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("round %d DeleteTask 后数据库记录被兄弟协程复活，实际 err=%v", round, err)
		}
	}
}
