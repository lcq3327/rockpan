package xfer

import (
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/store"
)

const (
	speedWindowDuration = 5 * time.Second
	speedBucketDuration = 250 * time.Millisecond
	speedBucketCount    = int(speedWindowDuration / speedBucketDuration) // 20 个 250ms 时间桶
)

// TaskTelemetry 描述单条传输任务驻留内存的实时运行态遥测信息（不落库，零 schema 变更）。
type TaskTelemetry struct {
	SpeedBPS       int64  `json:"speed_bps"`
	ETASec         int64  `json:"eta_sec"`
	Reconnects     int    `json:"reconnects"`
	SequentialPlay bool   `json:"sequential_play"`
	Playable       bool   `json:"playable"`
	PlayableBytes  int64  `json:"playable_bytes"`
	TailPrefetched bool   `json:"tail_prefetched"`
	Stage          string `json:"stage,omitempty"`
}

// EngineSummary 汇总当前引擎级实时上下行吞吐与活跃任务计数。
type EngineSummary struct {
	TotalDownloadBPS int64 `json:"total_download_bps"`
	TotalUploadBPS   int64 `json:"total_upload_bps"`
	ActiveDownloads  int   `json:"active_downloads"`
	ActiveUploads    int   `json:"active_uploads"`
}

type speedBucket struct {
	idx   int64
	bytes int64
}

// speedWindow 使用固定长度环形时间桶实现 O(1) 写入的 5 秒滑动窗口吞吐采样，避免额外常驻采样协程。
type speedWindow struct {
	mu        sync.Mutex
	startedAt time.Time
	buckets   [speedBucketCount]speedBucket
}

func (w *speedWindow) reset(now time.Time) {
	w.mu.Lock()
	w.startedAt = now
	for i := range w.buckets {
		w.buckets[i] = speedBucket{}
	}
	w.mu.Unlock()
}

func (w *speedWindow) add(now time.Time, n int64) {
	if n <= 0 {
		return
	}
	idx := now.UnixNano() / int64(speedBucketDuration)
	slot := int(idx % int64(speedBucketCount))
	if slot < 0 {
		slot += speedBucketCount
	}

	w.mu.Lock()
	if w.startedAt.IsZero() {
		w.startedAt = now
	}
	if w.buckets[slot].idx == idx {
		w.buckets[slot].bytes += n
	} else {
		w.buckets[slot] = speedBucket{idx: idx, bytes: n}
	}
	w.mu.Unlock()
}

func (w *speedWindow) speedBPS(now time.Time) int64 {
	curIdx := now.UnixNano() / int64(speedBucketDuration)
	minIdx := curIdx - int64(speedBucketCount)

	w.mu.Lock()
	startedAt := w.startedAt
	var total int64
	for _, b := range w.buckets {
		if b.idx > minIdx && b.idx <= curIdx && b.bytes > 0 {
			total += b.bytes
		}
	}
	w.mu.Unlock()

	if total <= 0 {
		return 0
	}
	elapsed := speedWindowDuration
	if !startedAt.IsZero() {
		elapsed = now.Sub(startedAt)
	}
	if elapsed < speedBucketDuration {
		elapsed = speedBucketDuration
	} else if elapsed > speedWindowDuration {
		elapsed = speedWindowDuration
	}
	return int64(float64(total) / elapsed.Seconds())
}

type taskRuntime struct {
	mu             sync.RWMutex
	direction      string
	stage          string
	active         bool
	sequentialPlay bool
	tailPrefetched bool
	tailStart      int64
	tailLen        int64
	seqOffset      int64
	playable       bool
	playableBytes  int64
	reconnects     int
	win            speedWindow
}

func computeETA(done, total, speedBPS int64) int64 {
	if speedBPS <= 0 || total <= 0 || done >= total {
		return 0
	}
	rem := total - done
	return (rem + speedBPS - 1) / speedBPS
}

func (e *Engine) getOrCreateRuntime(taskID, direction string) *taskRuntime {
	e.telMu.Lock()
	defer e.telMu.Unlock()
	if rt, ok := e.telemetry[taskID]; ok {
		if direction != "" {
			rt.mu.Lock()
			rt.direction = direction
			rt.mu.Unlock()
		}
		return rt
	}
	rt := &taskRuntime{direction: direction}
	e.telemetry[taskID] = rt
	return rt
}

func (e *Engine) getRuntime(taskID string) *taskRuntime {
	e.telMu.RLock()
	rt := e.telemetry[taskID]
	e.telMu.RUnlock()
	return rt
}

func (e *Engine) deleteRuntime(taskID string) {
	e.telMu.Lock()
	delete(e.telemetry, taskID)
	e.telMu.Unlock()
}

func (e *Engine) markTaskActive(taskID, direction string) *taskRuntime {
	rt := e.getOrCreateRuntime(taskID, direction)
	now := time.Now()
	rt.mu.Lock()
	rt.direction = direction
	rt.active = true
	rt.mu.Unlock()
	rt.win.reset(now)
	return rt
}

func (e *Engine) markTaskInactive(taskID string) {
	rt := e.getRuntime(taskID)
	if rt == nil {
		return
	}
	now := time.Now()
	rt.mu.Lock()
	rt.active = false
	rt.stage = ""
	rt.mu.Unlock()
	rt.win.reset(now)
}

func (e *Engine) setTaskStage(taskID, stage string) {
	rt := e.getRuntime(taskID)
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.stage = stage
	rt.mu.Unlock()
}

func (e *Engine) recordBytes(taskID string, n int64) {
	if n <= 0 {
		return
	}
	rt := e.getRuntime(taskID)
	if rt == nil {
		return
	}
	rt.win.add(time.Now(), n)
}

// TaskTelemetry 返回指定任务当前的滑动窗口速率、ETA 与边下边播状态。
func (e *Engine) TaskTelemetry(taskID string, doneBytes, totalBytes int64) TaskTelemetry {
	rt := e.getRuntime(taskID)
	if rt == nil {
		return TaskTelemetry{}
	}
	now := time.Now()
	rt.mu.RLock()
	active := rt.active
	out := TaskTelemetry{
		Reconnects:     rt.reconnects,
		SequentialPlay: rt.sequentialPlay,
		Playable:       rt.playable,
		PlayableBytes:  rt.playableBytes,
		TailPrefetched: rt.tailPrefetched,
		Stage:          rt.stage,
	}
	rt.mu.RUnlock()

	if active {
		out.SpeedBPS = rt.win.speedBPS(now)
		out.ETASec = computeETA(doneBytes, totalBytes, out.SpeedBPS)
	}
	return out
}

func accumulateSummary(sum *EngineSummary, dir, stage string, spd int64) {
	switch dir {
	case DirectionUpload:
		sum.ActiveUploads++
		sum.TotalUploadBPS += spd
	case DirectionCloudCopy, DirectionCloudMove:
		switch stage {
		case StageUploading:
			sum.ActiveUploads++
			sum.TotalUploadBPS += spd
		case StageStreaming:
			sum.ActiveDownloads++
			sum.ActiveUploads++
			sum.TotalDownloadBPS += spd
			sum.TotalUploadBPS += spd
		case StageDeletingSource:
			// 删除源阶段不再产生网络数据传输
		default:
			sum.ActiveDownloads++
			sum.TotalDownloadBPS += spd
		}
	default:
		sum.ActiveDownloads++
		sum.TotalDownloadBPS += spd
	}
}

// Summary 汇总所有活跃任务的引擎级下行与上行总吞吐速率。
func (e *Engine) Summary() EngineSummary {
	e.telMu.RLock()
	rts := make([]*taskRuntime, 0, len(e.telemetry))
	for _, rt := range e.telemetry {
		rts = append(rts, rt)
	}
	e.telMu.RUnlock()

	now := time.Now()
	var sum EngineSummary
	for _, rt := range rts {
		rt.mu.RLock()
		active := rt.active
		dir := rt.direction
		stage := rt.stage
		rt.mu.RUnlock()
		if !active {
			continue
		}
		accumulateSummary(&sum, dir, stage, rt.win.speedBPS(now))
	}
	return sum
}

// SnapshotTelemetry 在单次时间基准下为任务列表生成逐任务遥测字典与全局汇总。
func (e *Engine) SnapshotTelemetry(tasks []store.XferTask) (map[string]TaskTelemetry, EngineSummary) {
	out := make(map[string]TaskTelemetry, len(tasks))
	now := time.Now()

	e.telMu.RLock()
	rts := make([]*taskRuntime, 0, len(e.telemetry))
	byID := make(map[string]*taskRuntime, len(e.telemetry))
	for id, rt := range e.telemetry {
		rts = append(rts, rt)
		byID[id] = rt
	}
	e.telMu.RUnlock()

	var sum EngineSummary
	for _, rt := range rts {
		rt.mu.RLock()
		active := rt.active
		dir := rt.direction
		stage := rt.stage
		rt.mu.RUnlock()
		if !active {
			continue
		}
		accumulateSummary(&sum, dir, stage, rt.win.speedBPS(now))
	}

	for _, t := range tasks {
		rt, ok := byID[t.ID]
		if !ok {
			continue
		}
		rt.mu.RLock()
		active := rt.active && t.Status == "running"
		tel := TaskTelemetry{
			Reconnects:     rt.reconnects,
			SequentialPlay: rt.sequentialPlay,
			Playable:       rt.playable,
			PlayableBytes:  rt.playableBytes,
			TailPrefetched: rt.tailPrefetched,
			Stage:          rt.stage,
		}
		rt.mu.RUnlock()
		if active {
			tel.SpeedBPS = rt.win.speedBPS(now)
			tel.ETASec = computeETA(t.DoneBytes, t.TotalBytes, tel.SpeedBPS)
		}
		out[t.ID] = tel
	}
	return out, sum
}
