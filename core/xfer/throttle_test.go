package xfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

func assertRateWithinTolerance(t *testing.T, label string, totalBytes int64, elapsed time.Duration, targetBPS int64, maxRelErr float64) {
	t.Helper()
	if elapsed <= 0 {
		t.Fatalf("%s 耗时异常 (%v)", label, elapsed)
	}
	actualBPS := float64(totalBytes) / elapsed.Seconds()
	relErr := math.Abs(actualBPS-float64(targetBPS)) / float64(targetBPS)
	t.Logf("%s: bytes=%d elapsed=%.3fs target=%.1f KiB/s actual=%.1f KiB/s err=%.2f%%",
		label, totalBytes, elapsed.Seconds(), float64(targetBPS)/1024, actualBPS/1024, relErr*100)
	if relErr >= maxRelErr {
		t.Fatalf("%s 限速误差超标: got=%.2f%% want < %.2f%% (actual=%.1f B/s, target=%d B/s)",
			label, relErr*100, maxRelErr*100, actualBPS, targetBPS)
	}
}

func TestThrottleControllerAccuracy512KiB(t *testing.T) {
	ctx := context.Background()
	ctrl := NewThrottleController(nil)

	const oneMiB = 1024 * 1024
	const rate512KiB = 512 * 1024
	const rate1MiB = 1024 * 1024
	payload := makePatternBytes(oneMiB)

	// 1. 下行 WrapReader 512 KiB/s（128 KiB 缓冲读），验证实测误差 < 15%。
	if err := ctrl.SetGlobalLimits(ctx, 0, rate512KiB); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	r := ctrl.WrapReader(ctx, bytes.NewReader(payload), DirectionDownload, "t-read")
	got, err := io.ReadAll(r)
	elapsed := time.Since(start)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("WrapReader 读取内容不匹配: err=%v len=%d", err, len(got))
	}
	assertRateWithinTolerance(t, "WrapReader@512KiB", oneMiB, elapsed, rate512KiB, 0.15)

	// 2. 上行 WrapWriter 512 KiB/s（故意用 256 KiB 大块写，验证超 burst 步进 WaitN 绝不报错且误差 < 15%）。
	if err := ctrl.SetGlobalLimits(ctx, rate512KiB, 0); err != nil {
		t.Fatal(err)
	}
	var outBuf bytes.Buffer
	w := ctrl.WrapWriter(ctx, &outBuf, DirectionUpload, "t-write")
	start = time.Now()
	const bigSlice = 256 * 1024
	for off := 0; off < len(payload); off += bigSlice {
		end := off + bigSlice
		if end > len(payload) {
			end = len(payload)
		}
		n, wErr := w.Write(payload[off:end])
		if wErr != nil || n != end-off {
			t.Fatalf("WrapWriter 大块写入失败: n=%d err=%v", n, wErr)
		}
	}
	elapsed = time.Since(start)
	if !bytes.Equal(outBuf.Bytes(), payload) {
		t.Fatalf("WrapWriter 写入内容不一致")
	}
	assertRateWithinTolerance(t, "WrapWriter@512KiB", oneMiB, elapsed, rate512KiB, 0.15)

	// 3. 全局 1 MiB/s + 单任务 512 KiB/s 双桶串联 -> 生效 512 KiB/s；取消单任务限速后回升至 1 MiB/s。
	if err := ctrl.SetGlobalLimits(ctx, 0, rate1MiB); err != nil {
		t.Fatal(err)
	}
	if err := ctrl.SetTaskLimit("t-dual", rate512KiB); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	gotDual, err := io.ReadAll(ctrl.WrapReader(ctx, bytes.NewReader(payload), DirectionDownload, "t-dual"))
	elapsed = time.Since(start)
	if err != nil || !bytes.Equal(gotDual, payload) {
		t.Fatalf("双桶限速读取失败: err=%v", err)
	}
	assertRateWithinTolerance(t, "DualBucket@512KiB", oneMiB, elapsed, rate512KiB, 0.15)

	if err := ctrl.SetTaskLimit("t-dual", 0); err != nil {
		t.Fatal(err)
	}
	payload15 := makePatternBytes(oneMiB + 512*1024)
	start = time.Now()
	gotGlobal, err := io.ReadAll(ctrl.WrapReader(ctx, bytes.NewReader(payload15), DirectionDownload, "t-dual"))
	elapsed = time.Since(start)
	if err != nil || !bytes.Equal(gotGlobal, payload15) {
		t.Fatalf("取消单任务限速后读取失败: err=%v", err)
	}
	assertRateWithinTolerance(t, "GlobalAfterTaskClear@1MiB", int64(len(payload15)), elapsed, rate1MiB, 0.15)
}

func TestThrottleHotAdjustmentCancelAndRace(t *testing.T) {
	ctx := context.Background()
	ctrl := NewThrottleController(nil)

	// 1. 热调验证：从 16 KiB/s 切到不限速 0，应在 < 600ms 内完成 512 KiB 读取。
	if err := ctrl.SetGlobalLimits(ctx, 0, 16*1024); err != nil {
		t.Fatal(err)
	}
	data := makePatternBytes(512 * 1024)
	doneCh := make(chan error, 1)
	start := time.Now()
	go func() {
		r := ctrl.WrapReader(ctx, bytes.NewReader(data), DirectionDownload, "t-hot")
		_, err := io.ReadAll(r)
		doneCh <- err
	}()
	time.Sleep(120 * time.Millisecond)
	if err := ctrl.SetGlobalLimits(ctx, 0, 0); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("热调放开限速后读取失败: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("热调放开限速未及时生效")
	}
	if elapsed := time.Since(start); elapsed > 1200*time.Millisecond {
		t.Fatalf("热调放开限速耗时过长: %v", elapsed)
	}

	// 2. ctx 取消立即退出阻塞限速等待。
	cancelCtx, cancel := context.WithCancel(ctx)
	if err := ctrl.SetGlobalLimits(ctx, 0, 8*1024); err != nil {
		t.Fatal(err)
	}
	cancelDone := make(chan error, 1)
	go func() {
		_, err := io.ReadAll(ctrl.WrapReader(cancelCtx, bytes.NewReader(data), DirectionDownload, "t-cancel"))
		cancelDone <- err
	}()
	time.Sleep(80 * time.Millisecond)
	cancel()
	select {
	case err := <-cancelDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("期望 context.Canceled，实际=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatalf("ctx 取消未及时唤醒限速器")
	}

	// 3. 多协程并发热调速率与并发读/写，验证 -race 下零竞态、零 exceeds burst 错误。
	if err := ctrl.SetGlobalLimits(ctx, 2*1024*1024, 2*1024*1024); err != nil {
		t.Fatal(err)
	}
	stopMutate := make(chan struct{})
	var mutateWG sync.WaitGroup
	mutateWG.Add(1)
	go func() {
		defer mutateWG.Done()
		rates := []int64{256 * 1024, 1024 * 1024, 0, 512 * 1024}
		idx := 0
		for {
			select {
			case <-stopMutate:
				return
			default:
				r := rates[idx%len(rates)]
				_ = ctrl.SetGlobalLimits(ctx, r, r)
				_ = ctrl.SetTaskLimit("race-0", r)
				idx++
				time.Sleep(15 * time.Millisecond)
			}
		}
	}()

	var rwWG sync.WaitGroup
	small := makePatternBytes(64 * 1024)
	for i := 0; i < 4; i++ {
		rwWG.Add(1)
		go func(idx int) {
			defer rwWG.Done()
			id := "race-0"
			if idx%2 == 1 {
				id = "race-other"
			}
			got, err := io.ReadAll(ctrl.WrapReader(ctx, bytes.NewReader(small), DirectionDownload, id))
			if err != nil || !bytes.Equal(got, small) {
				t.Errorf("并发限速读取失败: err=%v len=%d", err, len(got))
			}
			var wb bytes.Buffer
			if _, err := ctrl.WrapWriter(ctx, &wb, DirectionUpload, id).Write(small); err != nil || !bytes.Equal(wb.Bytes(), small) {
				t.Errorf("并发限速写入失败: err=%v len=%d", err, wb.Len())
			}
		}(i)
	}
	rwWG.Wait()
	close(stopMutate)
	mutateWG.Wait()
}

func TestThrottlePersistenceAcrossRestart(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "throttle.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	c1 := NewThrottleController(st)
	if err := c1.SetGlobalLimits(ctx, 256*1024, 512*1024); err != nil {
		t.Fatal(err)
	}
	if err := c1.SetWifiOnly(ctx, true); err != nil {
		t.Fatal(err)
	}

	rawLim, err := st.GetPref(ctx, PrefXferLimits)
	if err != nil || rawLim == "" {
		t.Fatalf("未持久化 PrefXferLimits: err=%v raw=%q", err, rawLim)
	}
	rawWifi, err := st.GetPref(ctx, PrefXferWifiOnly)
	if err != nil || rawWifi != "1" {
		t.Fatalf("未持久化 PrefXferWifiOnly: err=%v raw=%q", err, rawWifi)
	}

	c2 := NewThrottleController(st)
	lim := c2.GetLimits()
	if lim.GlobalUploadBPS != 256*1024 || lim.GlobalDownloadBPS != 512*1024 {
		t.Fatalf("重启后未正确恢复全局限速: %+v", lim)
	}
	pol := c2.GetNetworkPolicy()
	if !pol.WifiOnly {
		t.Fatalf("重启后未正确恢复 wifi_only: %+v", pol)
	}
}

func TestEngineThrottledSingleAndMultiChunkDownloadAndUpload(t *testing.T) {
	ctx := context.Background()
	const oneMiB = 1024 * 1024
	const rate512KiB = 512 * 1024
	payload := makePatternBytes(oneMiB)
	wantHash := sha256.Sum256(payload)

	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "engine_throttle.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	accID := "acc-thr-1"
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "139Yun",
		Label:         "限速测试盘",
		PrimaryDriver: "139Yun",
	}, store.Credential{
		AccountID: accID,
		Cipher:    []byte{1, 2, 3},
		Nonce:     []byte("123456789012"),
	}); err != nil {
		t.Fatal(err)
	}

	fake := fakedriver.New(accID, "139Yun", nil)
	_ = fake.Put(ctx, "/", "single.bin", bytes.NewReader(payload), oneMiB, time.Now())
	_ = fake.Put(ctx, "/", "multi.bin", bytes.NewReader(payload), oneMiB, time.Now())

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	if err := v.Mount(store.Mount{
		ID:        "mnt-thr",
		AccountID: accID,
		VFSPath:   "/pan",
		Profile:   "docs",
	}, fake); err != nil {
		t.Fatal(err)
	}

	eng := NewEngine(Config{
		Store:               st,
		VFS:                 v,
		MaxConcurrent:       2,
		IdleTimeout:         10 * time.Second,
		ChunkSize:           256 * 1024,
		MultiChunkThreshold: 10 * 1024 * 1024, // 首轮强制单流下载
		Watchdog:            WatchdogConfig{Disabled: true},
	})
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)

	if err := eng.SetGlobalRateLimits(ctx, rate512KiB, rate512KiB); err != nil {
		t.Fatal(err)
	}

	// 1. 单流上传 1 MiB @ 512 KiB/s
	upSrc := filepath.Join(tmp, "up_src.bin")
	if err := os.WriteFile(upSrc, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	upTask, err := eng.Enqueue(ctx, accID, "upload", upSrc, "/pan/uploaded.bin")
	if err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, st, upTask.ID, "done", 10*time.Second)
	upElapsed := time.Since(start)
	assertRateWithinTolerance(t, "EngineSingleUpload@512KiB", oneMiB, upElapsed, rate512KiB, 0.15)
	lkUp, err := fake.ResolveLink(ctx, "/uploaded.bin", nil)
	if err != nil {
		t.Fatal(err)
	}
	rcUp, err := lkUp.OpenRange(ctx, 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	upGot, _ := io.ReadAll(rcUp)
	_ = rcUp.Close()
	if sha256.Sum256(upGot) != wantHash {
		t.Fatalf("限速上传后 SHA-256 不一致")
	}

	// 2. 单流下载 1 MiB @ 512 KiB/s
	dlSingleDst := filepath.Join(tmp, "dl_single.bin")
	start = time.Now()
	dlSingleTask, err := eng.Enqueue(ctx, accID, "download", dlSingleDst, "/pan/single.bin")
	if err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, st, dlSingleTask.ID, "done", 10*time.Second)
	dlSingleElapsed := time.Since(start)
	assertRateWithinTolerance(t, "EngineSingleDownload@512KiB", oneMiB, dlSingleElapsed, rate512KiB, 0.15)
	singleBytes, err := os.ReadFile(dlSingleDst)
	if err != nil || sha256.Sum256(singleBytes) != wantHash {
		t.Fatalf("限速单流下载后 SHA-256 不一致: err=%v", err)
	}

	// 3. 多线程分片下载 1 MiB（4 个 256 KiB 分片并发共享令牌桶 @ 512 KiB/s）
	eng.multiChunkThreshold = 512 * 1024
	dlMultiDst := filepath.Join(tmp, "dl_multi.bin")
	start = time.Now()
	dlMultiTask, err := eng.Enqueue(ctx, accID, "download", dlMultiDst, "/pan/multi.bin")
	if err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, st, dlMultiTask.ID, "done", 10*time.Second)
	dlMultiElapsed := time.Since(start)
	assertRateWithinTolerance(t, "EngineMultiChunkDownload@512KiB", oneMiB, dlMultiElapsed, rate512KiB, 0.15)
	multiBytes, err := os.ReadFile(dlMultiDst)
	if err != nil || sha256.Sum256(multiBytes) != wantHash {
		t.Fatalf("限速多线程分片下载后 SHA-256 不一致: err=%v", err)
	}
	totC, doneC, _ := eng.TaskChunkStats(dlMultiTask.ID)
	if totC != 4 || doneC != 4 {
		t.Fatalf("期望 4 路分片全部完成，实际 total=%d done=%d", totC, doneC)
	}
}

type gatedSlowDriver struct {
	*fakedriver.FakeDriver
	raw       []byte
	fastMode  atomic.Bool
	startedCh chan struct{}
	once      sync.Once
}

func (d *gatedSlowDriver) ResolveLink(_ context.Context, relPath string, hdr http.Header) (*driver.ResolvedLink, error) {
	if relPath != "/gated.bin" {
		return d.FakeDriver.ResolveLink(context.Background(), relPath, hdr)
	}
	return &driver.ResolvedLink{
		Policy:        driver.LinkMustProxy,
		ContentLength: int64(len(d.raw)),
		Header:        make(http.Header),
		OpenRange: func(ctx context.Context, start, length int64) (io.ReadCloser, error) {
			if start >= int64(len(d.raw)) {
				return io.NopCloser(bytes.NewReader(nil)), nil
			}
			end := int64(len(d.raw))
			if length > 0 && start+length < end {
				end = start + length
			}
			slice := d.raw[start:end]
			if d.fastMode.Load() {
				return io.NopCloser(bytes.NewReader(slice)), nil
			}
			d.once.Do(func() {
				close(d.startedCh)
			})
			return io.NopCloser(&throttledReader{
				ctx:   ctx,
				data:  slice,
				step:  16 * 1024,
				delay: 30 * time.Millisecond,
			}), nil
		},
	}, nil
}

func TestEngineWifiOnlyGuardSuspendAndSelectiveResume(t *testing.T) {
	ctx := context.Background()
	raw := makePatternBytes(1536 * 1024)
	wantHash := sha256.Sum256(raw)

	baseFake := fakedriver.New("acc-test-1", "139Yun", nil)
	_ = baseFake.Put(ctx, "/", "gated.bin", bytes.NewReader(raw), int64(len(raw)), time.Now())
	_ = baseFake.Put(ctx, "/", "manual.bin", bytes.NewReader(raw), int64(len(raw)), time.Now())
	_ = baseFake.Put(ctx, "/", "queued.bin", bytes.NewReader(raw), int64(len(raw)), time.Now())

	drv := &gatedSlowDriver{
		FakeDriver: baseFake,
		raw:        raw,
		startedCh:  make(chan struct{}),
	}
	st, _, eng, accID := setupTestEnv(t, drv, 5*time.Second)
	eng.multiChunkThreshold = 100 * 1024 * 1024
	eng.watchdog.Disabled = true

	if err := eng.SetWifiOnly(ctx, true); err != nil {
		t.Fatal(err)
	}
	if eng.IsWifiOnlyBlocked() {
		t.Fatalf("未知网络默认状态不应阻断传输")
	}

	// 1. 创建一个由用户手动暂停的任务 B，确保网络恢复时绝不会误恢复它。
	manualDst := filepath.Join(t.TempDir(), "manual.bin")
	manualTask, err := eng.Enqueue(ctx, accID, "download", manualDst, "/pan/manual.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Pause(ctx, manualTask.ID); err != nil {
		t.Fatal(err)
	}

	// 2. 启动活跃慢速任务 A，等待其进入下载中状态后切换蜂窝计费网络。
	activeDst := filepath.Join(t.TempDir(), "gated.bin")
	activeTask, err := eng.Enqueue(ctx, accID, "download", activeDst, "/pan/gated.bin")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-drv.startedCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("等待受控下载启动超时")
	}

	pol := eng.SetNetworkState("cellular", true)
	if !pol.PausedByNetwork || !eng.IsWifiOnlyBlocked() {
		t.Fatalf("切至蜂窝网络应进入阻塞态: %+v", pol)
	}
	waitForStatus(t, st, activeTask.ID, "paused", 3*time.Second)
	if !eng.IsTaskPausedByNetwork(activeTask.ID) {
		t.Fatalf("任务 A 应被标记为网络自动挂起")
	}
	if eng.IsTaskPausedByNetwork(manualTask.ID) {
		t.Fatalf("手动暂停任务 B 不应被标记为网络挂起")
	}

	// 3. 在阻塞态新入队的任务 D 应停留在 queued 而不执行。
	queuedDst := filepath.Join(t.TempDir(), "queued.bin")
	queuedTask, err := eng.Enqueue(ctx, accID, "download", queuedDst, "/pan/queued.bin")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	qSnap, err := st.GetXferTask(ctx, queuedTask.ID)
	if err != nil || qSnap.Status != "queued" {
		t.Fatalf("仅 Wi-Fi 阻塞态期间新入队任务应保持 queued，实际: %+v err=%v", qSnap, err)
	}

	// 4. 切换至「计费 Wi-Fi 热点」仍应保持阻塞与暂停。
	pol = eng.SetNetworkState("wifi", true)
	if !pol.PausedByNetwork || !eng.IsWifiOnlyBlocked() {
		t.Fatalf("计费 Wi-Fi 热点仍应阻断自动传输: %+v", pol)
	}
	aSnap, _ := st.GetXferTask(ctx, activeTask.ID)
	if aSnap.Status != "paused" {
		t.Fatalf("计费 Wi-Fi 下任务 A 应维持 paused，实际=%q", aSnap.Status)
	}

	// 5. 切回非计费 Wi-Fi：仅自动恢复网络挂起任务 A 与排队任务 D，绝不误恢复手动暂停任务 B。
	drv.fastMode.Store(true)
	pol = eng.SetNetworkState("wifi", false)
	if pol.PausedByNetwork || eng.IsWifiOnlyBlocked() {
		t.Fatalf("连回非计费 Wi-Fi 应解除阻塞态: %+v", pol)
	}
	waitForStatus(t, st, activeTask.ID, "done", 5*time.Second)
	waitForStatus(t, st, queuedTask.ID, "done", 5*time.Second)

	gotActive, err := os.ReadFile(activeDst)
	if err != nil || sha256.Sum256(gotActive) != wantHash {
		t.Fatalf("Wi-Fi 恢复续传后文件校验失败: err=%v", err)
	}
	manualSnap, err := st.GetXferTask(ctx, manualTask.ID)
	if err != nil || manualSnap.Status != "paused" {
		t.Fatalf("用户手动暂停任务 B 绝不可被误恢复，实际状态: %+v", manualSnap)
	}

	// 6. 在蜂窝网络阻塞期间关闭 wifi_only 开关，也应立即自动恢复网络挂起任务。
	drv.fastMode.Store(false)
	drv.once = sync.Once{}
	drv.startedCh = make(chan struct{})
	activeDst2 := filepath.Join(t.TempDir(), "gated2.bin")
	activeTask2, err := eng.Enqueue(ctx, accID, "download", activeDst2, "/pan/gated.bin")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-drv.startedCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("等待第二次受控下载启动超时")
	}
	eng.SetNetworkState("cellular", true)
	waitForStatus(t, st, activeTask2.ID, "paused", 3*time.Second)

	drv.fastMode.Store(true)
	if err := eng.SetWifiOnly(ctx, false); err != nil {
		t.Fatal(err)
	}
	if eng.IsWifiOnlyBlocked() {
		t.Fatalf("关闭 wifi_only 后应解除阻塞态")
	}
	waitForStatus(t, st, activeTask2.ID, "done", 5*time.Second)
}
