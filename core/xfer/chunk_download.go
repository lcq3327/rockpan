package xfer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

const (
	// DefaultMultiChunkThreshold 单大文件启用多线程分片并发下载的默认体积阈值（16 MiB）。
	DefaultMultiChunkThreshold int64 = 16 * 1024 * 1024
	// PrefXferSpeedTier 持久化传输并发倍率档位的 SQLite pref 键名。
	PrefXferSpeedTier = "xfer.speed_tier.v1"

	SpeedTierEco    = "eco"
	SpeedTierNormal = "normal"
	SpeedTierTurbo  = "turbo"
)

// SpeedTierOption 描述传输速度倍率档位的界面展示信息与限流提示。
type SpeedTierOption struct {
	Value       string  `json:"value"`
	Label       string  `json:"label"`
	Description string  `json:"description"`
	Multiplier  float64 `json:"multiplier"`
	RiskNotice  string  `json:"risk_notice,omitempty"`
}

var speedTierCatalog = []SpeedTierOption{
	{
		Value:       SpeedTierEco,
		Label:       "省流 ×0.5",
		Description: "降低分片并发数，节省后台带宽并减少网盘风控压力",
		Multiplier:  0.5,
	},
	{
		Value:       SpeedTierNormal,
		Label:       "标准 ×1.0",
		Description: "按挂载场景配置档均衡调度多线程分片并发",
		Multiplier:  1.0,
	},
	{
		Value:       SpeedTierTurbo,
		Label:       "超载 ×3.0",
		Description: "单大文件最高 3 倍并发分片拉取，同时仅加速一个活动任务",
		Multiplier:  3.0,
		RiskNotice:  "超载档位会显著提高单账号并发连接数，部分网盘可能触发临时限流或风控降速。",
	},
}

type taskChunkState struct {
	totalChunks   int
	doneChunks    int
	activeWorkers int
}

// AllSpeedTierOptions 返回全部三档传输速度倍率预设副本。
func AllSpeedTierOptions() []SpeedTierOption {
	out := make([]SpeedTierOption, len(speedTierCatalog))
	copy(out, speedTierCatalog)
	return out
}

// NormalizeSpeedTier 校验并归一速度倍率档位；空值归一为 normal，非法值返回 ok=false。
func NormalizeSpeedTier(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return SpeedTierNormal, true
	}
	switch s {
	case SpeedTierEco, SpeedTierNormal, SpeedTierTurbo:
		return s, true
	default:
		return SpeedTierNormal, false
	}
}

// SpeedTierMultiplier 返回档位对应的并发倍率系数。
func SpeedTierMultiplier(tier string) float64 {
	norm, _ := NormalizeSpeedTier(tier)
	switch norm {
	case SpeedTierEco:
		return 0.5
	case SpeedTierTurbo:
		return 3.0
	default:
		return 1.0
	}
}

// GetSpeedTier 返回当前运行中的全局速度倍率档位。
func (e *Engine) GetSpeedTier() string {
	e.speedTierMu.RLock()
	tier := e.speedTier
	e.speedTierMu.RUnlock()
	if tier == "" {
		return SpeedTierNormal
	}
	return tier
}

// SetSpeedTier 校验、更新并持久化当前速度倍率档位。
func (e *Engine) SetSpeedTier(ctx context.Context, raw string) (string, error) {
	norm, ok := NormalizeSpeedTier(raw)
	if !ok {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "speed_tier", "invalid_speed_tier", "不支持的速度倍率档位: "+raw, nil)
	}
	if e.st != nil {
		if err := e.st.SetPref(ctx, PrefXferSpeedTier, norm); err != nil {
			return "", err
		}
	}
	e.speedTierMu.Lock()
	e.speedTier = norm
	e.speedTierMu.Unlock()
	return norm, nil
}

// ComputeChunkConcurrency 依据目标挂载档位连接预算与当前倍率计算单任务分片并发工作数。
func (e *Engine) ComputeChunkConcurrency(vfsPath string) int {
	maxConn, _, _, _ := e.ResolveTaskBudget(vfsPath)
	base := clampInt(maxConn, 2, 8)
	switch e.GetSpeedTier() {
	case SpeedTierEco:
		return clampInt(int(math.Round(float64(base)*0.5)), 1, 4)
	case SpeedTierTurbo:
		return clampInt(int(math.Round(float64(base)*3.0)), 3, 24)
	default:
		return base
	}
}

// TaskChunkStats 返回任务当前的总分片数、已完成分片数与活跃并发分片数。
func (e *Engine) TaskChunkStats(taskID string) (total, done, active int) {
	e.chunkStatMu.RLock()
	st := e.chunkStats[taskID]
	if st != nil {
		total = st.totalChunks
		done = st.doneChunks
		active = st.activeWorkers
	}
	e.chunkStatMu.RUnlock()
	return total, done, active
}

// TotalActiveChunkWorkers 汇总所有任务当前活跃的多线程分片协程总数。
func (e *Engine) TotalActiveChunkWorkers() int {
	e.chunkStatMu.RLock()
	var sum int
	for _, st := range e.chunkStats {
		if st != nil && st.activeWorkers > 0 {
			sum += st.activeWorkers
		}
	}
	e.chunkStatMu.RUnlock()
	return sum
}

func (e *Engine) setChunkStats(taskID string, total, done, active int) {
	e.chunkStatMu.Lock()
	if e.chunkStats == nil {
		e.chunkStats = make(map[string]*taskChunkState)
	}
	e.chunkStats[taskID] = &taskChunkState{
		totalChunks:   total,
		doneChunks:    done,
		activeWorkers: active,
	}
	e.chunkStatMu.Unlock()
}

func (e *Engine) deleteChunkStats(taskID string) {
	e.chunkStatMu.Lock()
	delete(e.chunkStats, taskID)
	e.chunkStatMu.Unlock()
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func isValidChunkPlan(chunks []store.XferChunk, total int64) bool {
	if len(chunks) < 2 || total <= 0 {
		return false
	}
	var expectedOff int64
	for i, c := range chunks {
		if c.ChunkIdx != i || c.OffsetBytes != expectedOff || c.LengthBytes <= 0 {
			return false
		}
		expectedOff += c.LengthBytes
	}
	return expectedOff == total
}

func buildChunkPlan(taskID string, total, chunkBytes int64) []store.XferChunk {
	eff := chunkBytes
	if eff <= 0 || eff >= total {
		eff = total / 4
		if eff < 256*1024 {
			eff = 256 * 1024
		}
		if eff >= total {
			eff = total / 2
		}
		if eff < 1 {
			eff = 1
		}
	}
	var chunks []store.XferChunk
	for idx, off := 0, int64(0); off < total; idx, off = idx+1, off+eff {
		ln := eff
		if off+ln > total {
			ln = total - off
		}
		chunks = append(chunks, store.XferChunk{
			TaskID:      taskID,
			ChunkIdx:    idx,
			OffsetBytes: off,
			LengthBytes: ln,
		})
	}
	return chunks
}

// probeRangeSupport 请求文件末尾 1 字节，验证上游是否真正遵守 Range 返回 206 而非回退 200 全量流。
func (e *Engine) probeRangeSupport(ctx context.Context, lk *driver.ResolvedLink, total int64, isPausedFn func() bool) bool {
	if lk == nil || lk.OpenRange == nil || total < 2 {
		return false
	}
	if isPausedFn != nil && isPausedFn() {
		return false
	}
	probeWait := e.idleTimeout
	if probeWait <= 0 || probeWait > 15*time.Second {
		probeWait = 15 * time.Second
	}
	probeCtx, cancel := context.WithTimeout(ctx, probeWait)
	defer cancel()

	rc, err := lk.OpenRange(probeCtx, total-1, 1)
	if err != nil {
		return false
	}
	defer rc.Close()

	wrapped := newIdleWatchReader(probeCtx, rc, probeWait, isPausedFn)
	buf, rErr := io.ReadAll(io.LimitReader(wrapped, 2))
	return rErr == nil && len(buf) == 1
}

func (e *Engine) tryMultiChunkDownload(
	ctx context.Context,
	task store.XferTask,
	entry *runningEntry,
	rt *taskRuntime,
	lk *driver.ResolvedLink,
	total int64,
	partPath string,
	onProgress func(done, total int64),
) (bool, error) {
	reportTaskProgress := func(d, tot int64) {
		if onProgress != nil {
			onProgress(d, tot)
		} else {
			e.persistTaskOnlyProgress(task.ID, d, tot)
		}
	}
	isPausedFn := func() bool {
		return e.checkTaskPaused(task.ID, entry)
	}
	if isPausedFn() {
		return true, errTaskPaused
	}

	if !e.probeRangeSupport(ctx, lk, total, isPausedFn) {
		return false, nil
	}

	dbCtx, dbCancel := context.WithTimeout(ctx, 10*time.Second)
	chunks, err := e.st.ListXferChunks(dbCtx, task.ID)
	dbCancel()
	if err != nil {
		return true, err
	}

	if !isValidChunkPlan(chunks, total) {
		_, effChunk, _, _ := e.ResolveTaskBudget(task.VFSPath)
		if effChunk <= 0 {
			effChunk = e.chunkSize
		}
		chunks = buildChunkPlan(task.ID, total, effChunk)
		if len(chunks) < 2 {
			return false, nil
		}
		saveCtx, saveCancel := context.WithTimeout(ctx, 10*time.Second)
		saveErr := e.st.SaveXferChunks(saveCtx, chunks)
		saveCancel()
		if saveErr != nil {
			return true, saveErr
		}
	}

	// 若本地 .part 临时文件已缺失，重置分片完成标记以防出现稀疏空洞损坏。
	if st, stErr := os.Stat(partPath); stErr != nil || st.IsDir() {
		needReset := false
		for i := range chunks {
			if chunks[i].Done {
				chunks[i].Done = false
				needReset = true
			}
		}
		if needReset {
			rstCtx, rstCancel := context.WithTimeout(ctx, 10*time.Second)
			rstErr := e.st.SaveXferChunks(rstCtx, chunks)
			rstCancel()
			if rstErr != nil {
				return true, rstErr
			}
		}
	}

	var doneFromChunks int64
	var doneChunkCount int
	var pending []store.XferChunk
	for _, c := range chunks {
		if c.Done {
			doneFromChunks += c.LengthBytes
			doneChunkCount++
		} else {
			pending = append(pending, c)
		}
	}

	if len(pending) == 0 {
		if st, stErr := os.Stat(partPath); stErr == nil && !st.IsDir() && st.Size() == total {
			_ = os.Remove(task.LocalPath)
			if err := os.Rename(partPath, task.LocalPath); err != nil {
				return true, err
			}
			e.setChunkStats(task.ID, len(chunks), len(chunks), 0)
			reportTaskProgress(total, total)
			return true, nil
		}
		// 文件大小不符时安全回退为重下全部分片。
		for i := range chunks {
			chunks[i].Done = false
		}
		rstCtx, rstCancel := context.WithTimeout(ctx, 10*time.Second)
		_ = e.st.SaveXferChunks(rstCtx, chunks)
		rstCancel()
		pending = append(pending[:0], chunks...)
		doneFromChunks = 0
		doneChunkCount = 0
	}

	if err := e.checkLocalDiskSpace(task.LocalPath, total, doneFromChunks); err != nil {
		return true, err
	}

	flags := os.O_CREATE | os.O_WRONLY
	if doneFromChunks == 0 {
		flags |= os.O_TRUNC
	}
	outFile, err := os.OpenFile(partPath, flags, 0o600)
	if err != nil {
		return true, err
	}

	conc := e.ComputeChunkConcurrency(task.VFSPath)
	if e.GetSpeedTier() == SpeedTierTurbo {
		if e.turboInUse.CompareAndSwap(false, true) {
			defer e.turboInUse.Store(false)
		} else {
			maxConn, _, _, _ := e.ResolveTaskBudget(task.VFSPath)
			conc = clampInt(maxConn, 2, 8)
		}
	}
	workers := conc
	if workers > len(pending) {
		workers = len(pending)
	}
	if workers < 1 {
		workers = 1
	}

	e.setChunkStats(task.ID, len(chunks), doneChunkCount, workers)
	reportTaskProgress(doneFromChunks, total)

	chunkCtx, chunkCancel := context.WithCancel(ctx)
	defer chunkCancel()

	_, _, _, mountPrefix := e.ResolveTaskBudget(task.VFSPath)
	mountKey := normalizeAdaptiveMountKey(mountPrefix)

	var (
		completedBytes atomic.Int64
		inFlightBytes  atomic.Int64
		inFlightChunks atomic.Int32
		doneCount      atomic.Int32
		activeWorkers  atomic.Int32
		lastFlushNano  atomic.Int64

		linkMu      sync.RWMutex
		curLk       = lk
		lastRefresh time.Time

		errMu    sync.Mutex
		firstErr error
	)
	completedBytes.Store(doneFromChunks)
	doneCount.Store(int32(doneChunkCount))
	activeWorkers.Store(int32(workers))
	lastFlushNano.Store(time.Now().UnixNano())

	setFirstErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
			chunkCancel()
		}
		errMu.Unlock()
	}

	getLink := func() *driver.ResolvedLink {
		linkMu.RLock()
		res := curLk
		linkMu.RUnlock()
		return res
	}

	refreshLink := func(prev *driver.ResolvedLink) (*driver.ResolvedLink, error) {
		linkMu.Lock()
		defer linkMu.Unlock()
		if curLk != prev && time.Since(lastRefresh) < 10*time.Second {
			return curLk, nil
		}
		mCtx, mCancel := context.WithTimeout(chunkCtx, 30*time.Second)
		newLk, _, lErr := e.vfs.ResolveLink(mCtx, task.VFSPath, make(http.Header))
		mCancel()
		if lErr != nil {
			return nil, lErr
		}
		curLk = newLk
		lastRefresh = time.Now()
		return curLk, nil
	}

	maybeFlushProgress := func() {
		nowNano := time.Now().UnixNano()
		prev := lastFlushNano.Load()
		if nowNano-prev < int64(300*time.Millisecond) {
			return
		}
		if !lastFlushNano.CompareAndSwap(prev, nowNano) {
			return
		}
		liveDone := completedBytes.Load() + inFlightBytes.Load()
		if liveDone > total {
			liveDone = total
		}
		reportTaskProgress(liveDone, total)
	}

	jobsCh := make(chan store.XferChunk, len(pending))
	for _, c := range pending {
		jobsCh <- c
	}
	close(jobsCh)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				rem := activeWorkers.Add(-1)
				e.setChunkStats(task.ID, len(chunks), int(doneCount.Load()), int(rem))
			}()

			buf := make([]byte, 128*1024)
			for chunk := range jobsCh {
				if isPausedFn() {
					setFirstErr(errTaskPaused)
					return
				}
				if chunkCtx.Err() != nil {
					return
				}

				for {
					allowed := int32(workers)
					if e.adaptive != nil {
						allowed = int32(e.adaptive.EffectiveConcurrency(mountKey, workers))
					}
					if allowed < 1 {
						allowed = 1
					}
					cur := inFlightChunks.Load()
					if cur < allowed {
						if inFlightChunks.CompareAndSwap(cur, cur+1) {
							break
						}
						continue
					}
					if isPausedFn() {
						setFirstErr(errTaskPaused)
						return
					}
					select {
					case <-chunkCtx.Done():
						return
					case <-time.After(40 * time.Millisecond):
					}
				}

				err := e.downloadSingleChunk(
					chunkCtx,
					task,
					rt,
					outFile,
					chunk,
					buf,
					workers,
					mountKey,
					isPausedFn,
					getLink,
					refreshLink,
					&inFlightBytes,
					maybeFlushProgress,
				)
				inFlightChunks.Add(-1)
				if err != nil {
					setFirstErr(err)
					return
				}
				if e.adaptive != nil {
					e.adaptive.OnSuccess(mountKey, workers)
				}

				chunk.Done = true
				pCtx, pCancel := context.WithTimeout(context.Background(), 5*time.Second)
				sErr := e.st.SaveXferChunks(pCtx, []store.XferChunk{chunk})
				pCancel()
				if sErr != nil {
					setFirstErr(sErr)
					return
				}

				inFlightBytes.Add(-chunk.LengthBytes)
				newComp := completedBytes.Add(chunk.LengthBytes)
				dc := int(doneCount.Add(1))
				e.setChunkStats(task.ID, len(chunks), dc, int(activeWorkers.Load()))
				reportTaskProgress(newComp, total)
			}
		}()
	}

	wg.Wait()

	e.setChunkStats(task.ID, len(chunks), int(doneCount.Load()), 0)
	if isPausedFn() && firstErr == nil {
		firstErr = errTaskPaused
	}
	if firstErr != nil {
		_ = outFile.Close()
		reportTaskProgress(completedBytes.Load(), total)
		return true, firstErr
	}

	if err := outFile.Close(); err != nil {
		return true, err
	}
	fi, stErr := os.Stat(partPath)
	if stErr != nil || fi.Size() != total {
		actual := int64(0)
		if fi != nil {
			actual = fi.Size()
		}
		return true, errs.WrapWithDetail(
			errs.ErrNetwork,
			"xfer",
			"multi_chunk_verify",
			"size_mismatch",
			fmt.Sprintf("分片合并校验长度不匹配（实际 %d，期望 %d）", actual, total),
			stErr,
		)
	}

	_ = os.Remove(task.LocalPath)
	if err := os.Rename(partPath, task.LocalPath); err != nil {
		return true, err
	}
	e.setChunkStats(task.ID, len(chunks), len(chunks), 0)
	reportTaskProgress(total, total)
	return true, nil
}

func (e *Engine) downloadSingleChunk(
	ctx context.Context,
	task store.XferTask,
	rt *taskRuntime,
	outFile *os.File,
	chunk store.XferChunk,
	buf []byte,
	workerShare int,
	mountKey string,
	isPausedFn func() bool,
	getLink func() *driver.ResolvedLink,
	refreshLink func(prev *driver.ResolvedLink) (*driver.ResolvedLink, error),
	inFlightBytes *atomic.Int64,
	maybeFlushProgress func(),
) error {
	var written int64
	defer func() {
		if written > 0 && written < chunk.LengthBytes {
			inFlightBytes.Add(-written)
		}
	}()

	const maxChunkAttempts = 3
	attempts := 0
	var localReconnects int

	for written < chunk.LengthBytes {
		if isPausedFn() {
			return errTaskPaused
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}

		curOff := chunk.OffsetBytes + written
		remaining := chunk.LengthBytes - written
		lk := getLink()

		streamCtx, streamCancel := context.WithCancel(ctx)
		rc, openErr := lk.OpenRange(streamCtx, curOff, remaining)
		if openErr != nil {
			streamCancel()
			if isPausedFn() {
				return errTaskPaused
			}
			isRL := errors.Is(openErr, errs.ErrRateLimited)
			if isRL && e.adaptive != nil {
				e.adaptive.OnThrottle(mountKey, workerShare, "rate_limited", true)
			}
			attempts++
			if attempts < maxChunkAttempts && ctx.Err() == nil {
				_, _ = refreshLink(lk)
				wait := time.Duration(attempts) * 150 * time.Millisecond
				if isRL {
					wait = time.Duration(attempts) * 500 * time.Millisecond
					if wait > 2*time.Second {
						wait = 2 * time.Second
					}
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(wait):
				}
				continue
			}
			return openErr
		}

		reader := io.LimitReader(rc, remaining)
		var connBytes atomic.Int64
		var wdTriggered atomic.Bool
		wdStop := make(chan struct{})
		var wdWg sync.WaitGroup

		if !e.watchdog.Disabled && localReconnects < e.watchdog.MaxReconnects {
			wdWg.Add(1)
			go func(cancelFn context.CancelFunc, connRC io.ReadCloser) {
				defer wdWg.Done()
				e.runSlowWatchdog(wdStop, &connBytes, &wdTriggered, cancelFn, connRC, task.ID, workerShare)
			}(streamCancel, rc)
		}

		var wrappedR io.Reader = newIdleWatchReader(streamCtx, reader, e.idleTimeout, isPausedFn)
		if e.throttle != nil {
			wrappedR = e.throttle.WrapReader(streamCtx, wrappedR, DirectionDownload, task.ID)
		}
		var streamErr error
		for written < chunk.LengthBytes {
			n, rErr := wrappedR.Read(buf)
			if n > 0 {
				need := chunk.LengthBytes - written
				if int64(n) > need {
					n = int(need)
				}
				if _, wErr := outFile.WriteAt(buf[:n], chunk.OffsetBytes+written); wErr != nil {
					streamErr = wErr
					break
				}
				written += int64(n)
				connBytes.Add(int64(n))
				inFlightBytes.Add(int64(n))
				e.recordBytes(task.ID, int64(n))
				maybeFlushProgress()
			}
			if rErr != nil {
				streamErr = rErr
				break
			}
		}

		close(wdStop)
		wdWg.Wait()
		_ = rc.Close()
		streamCancel()

		if written >= chunk.LengthBytes {
			return nil
		}
		if isPausedFn() || errors.Is(streamErr, errTaskPaused) {
			return errTaskPaused
		}
		if wdTriggered.Load() && ctx.Err() == nil {
			if e.adaptive != nil {
				e.adaptive.OnThrottle(mountKey, workerShare, "slow_watchdog", false)
			}
			localReconnects++
			if rt != nil {
				rt.mu.Lock()
				rt.reconnects++
				rt.mu.Unlock()
			}
			continue
		}
		if errors.Is(streamErr, io.EOF) || streamErr != nil {
			isRL := errors.Is(streamErr, errs.ErrRateLimited)
			if isRL && e.adaptive != nil {
				e.adaptive.OnThrottle(mountKey, workerShare, "rate_limited", true)
			}
			attempts++
			if attempts < maxChunkAttempts && ctx.Err() == nil {
				_, _ = refreshLink(lk)
				wait := time.Duration(attempts) * 150 * time.Millisecond
				if isRL {
					wait = time.Duration(attempts) * 500 * time.Millisecond
					if wait > 2*time.Second {
						wait = 2 * time.Second
					}
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(wait):
				}
				continue
			}
			if streamErr == nil || errors.Is(streamErr, io.EOF) {
				return errs.WrapWithDetail(errs.ErrNetwork, "xfer", "chunk_download", "chunk_short_eof", "分片流提前结束，尚未写满预期字节", io.ErrUnexpectedEOF)
			}
			return streamErr
		}
	}
	return nil
}

func (e *Engine) persistTaskOnlyProgress(taskID string, done, total int64) {
	pCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = e.st.UpdateXferProgress(pCtx, taskID, done, total)
}
