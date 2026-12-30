// Package xfer 实现并发连接预算受控的分片断点续传队列与本地→网盘单向增量备份引擎（遵循 D-003 与 D-013）：
// 1. 数据流一律使用空闲超时（默认 30s 无字节进展才中断），严禁用短总超时掐断正常大文件传输；
// 2. 下载任务落地 `.part` 临时文件并支持暂停/进程重启后按已有字节偏移发起 Range 断点续传；
// 3. 支持内存级滑动窗口实时速率、本地磁盘可用空间预检、慢连接看门狗自动换连与边下边播（sequential_play）调度；
// 4. 单向备份仅对比大小与修改时间把新增或变更的本地文件推入上传队列，不做双向冲突合并。
package xfer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	stdpath "path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	defaultWorkerPool        = 8
	defaultIdleTimeout       = 30 * time.Second
	defaultChunkSize         = 8 * 1024 * 1024 // 8 MiB 兜底逻辑分片粒度（未绑定挂载点时使用）
	defaultDiskSpaceReserve  = 32 * 1024 * 1024
	defaultTailPrefetchBytes = 1 * 1024 * 1024
	defaultPlayableHeadCap   = 4 * 1024 * 1024
	defaultWatchdogGrace     = 5 * time.Second
	defaultWatchdogWindow    = 10 * time.Second
	defaultWatchdogMinBPS    = 64 * 1024
	defaultWatchdogMaxReconn = 3
)

var errTaskPaused = errors.New("xfer: task paused by user")

// WatchdogConfig 定义 Range 下载慢连接看门狗（§9.2）的检测窗口与换连上限。
type WatchdogConfig struct {
	Disabled      bool
	GracePeriod   time.Duration // 连接建立后的宽限期（默认 5s）
	SlowWindow    time.Duration // 持续低速统计窗口（默认 10s）
	MinSpeedBPS   int64         // 期望最低健康速率（默认 64 KiB/s）
	MaxReconnects int           // 单次任务执行最多主动换连次数（默认 3 次）
}

// Config 定义传输引擎参数。
type Config struct {
	Store               *store.Store
	VFS                 *vfs.VFS
	MaxConcurrent       int
	IdleTimeout         time.Duration
	ChunkSize           int64
	MultiChunkThreshold int64
	SpeedTier           string
	Watchdog            WatchdogConfig
	DiskSpaceReserve    int64
	TailPrefetchBytes   int64
	FreeSpaceFn         func(dir string) (uint64, error)
	CloudStageThreshold int64
	CloudStagingDir     string
}

// EnqueueOptions 定义单文件传输任务入队参数。
type EnqueueOptions struct {
	AccountID      string
	Direction      string
	LocalPath      string
	VFSPath        string
	BatchID        string
	SequentialPlay bool
}

type runningEntry struct {
	cancel          context.CancelFunc
	paused          bool
	pausedByNetwork bool
	deleted         bool
	mountPrefix     string
	doneCh          chan struct{}
}

// Engine 调度上传与断点下载工作协程池。
type Engine struct {
	st                  *store.Store
	vfs                 *vfs.VFS
	maxConc             int
	fixedMaxConc        bool
	idleTimeout         time.Duration
	chunkSize           int64
	fixedChunkSize      bool
	multiChunkThreshold int64
	watchdog            WatchdogConfig
	diskReserve         int64
	tailPrefetch        int64
	freeSpaceFn         func(dir string) (uint64, error)
	cloudStageThreshold int64
	cloudStagingDir     string

	wakeCh chan struct{}
	stopCh chan struct{}
	wg     sync.WaitGroup

	// 锁层级（严格单向无环）：statusMu -> mu -> (throttle.mu | SQLite)。
	// statusMu 仅包裹状态内存集合与 DB 状态读写，严禁在等待 <-doneCh、网络/VFS I/O 或 close(doneCh)/notifyWake 时持有。
	statusMu       sync.Mutex
	mu             sync.Mutex
	running        map[string]*runningEntry
	netPausedTasks map[string]struct{}
	manualPaused   map[string]struct{}
	deletingTasks  map[string]struct{}
	closed         bool

	speedTierMu sync.RWMutex
	speedTier   string
	turboInUse  atomic.Bool

	chunkStatMu sync.RWMutex
	chunkStats  map[string]*taskChunkState

	telMu     sync.RWMutex
	telemetry map[string]*taskRuntime

	throttle    *ThrottleController
	adaptive    *AdaptiveController
	backupSched *BackupScheduler
}

// NewEngine 创建并初始化断点传输调度引擎。
func NewEngine(cfg Config) *Engine {
	fixedConc := cfg.MaxConcurrent > 0
	conc := cfg.MaxConcurrent
	if conc <= 0 {
		conc = defaultWorkerPool
	}
	idle := cfg.IdleTimeout
	if idle <= 0 {
		idle = defaultIdleTimeout
	}
	fixedChunk := cfg.ChunkSize > 0
	cSize := cfg.ChunkSize
	if cSize <= 0 {
		cSize = defaultChunkSize
	}
	wd := cfg.Watchdog
	if wd.GracePeriod <= 0 {
		wd.GracePeriod = defaultWatchdogGrace
	}
	if wd.SlowWindow <= 0 {
		wd.SlowWindow = defaultWatchdogWindow
	}
	if wd.MinSpeedBPS <= 0 {
		wd.MinSpeedBPS = defaultWatchdogMinBPS
	}
	if wd.MaxReconnects <= 0 {
		wd.MaxReconnects = defaultWatchdogMaxReconn
	}
	reserve := cfg.DiskSpaceReserve
	if reserve == 0 {
		reserve = defaultDiskSpaceReserve
	} else if reserve < 0 {
		reserve = 0
	}
	tailBytes := cfg.TailPrefetchBytes
	if tailBytes <= 0 {
		tailBytes = defaultTailPrefetchBytes
	}
	freeFn := cfg.FreeSpaceFn
	if freeFn == nil {
		freeFn = availableDiskSpace
	}
	multiThresh := cfg.MultiChunkThreshold
	if multiThresh <= 0 {
		multiThresh = DefaultMultiChunkThreshold
	}
	initTier, ok := NormalizeSpeedTier(cfg.SpeedTier)
	if !ok {
		initTier = SpeedTierNormal
	}
	stageThresh := cfg.CloudStageThreshold
	if stageThresh <= 0 {
		stageThresh = DefaultCloudStageThreshold
	}
	cloudStageDir := strings.TrimSpace(cfg.CloudStagingDir)
	if cloudStageDir == "" {
		if cfg.VFS != nil && strings.TrimSpace(cfg.VFS.StagingDir()) != "" {
			cloudStageDir = filepath.Join(cfg.VFS.StagingDir(), "cloud-xfer")
		} else {
			cloudStageDir = filepath.Join(os.TempDir(), "rockpan-cloud-xfer")
		}
	}

	eng := &Engine{
		st:                  cfg.Store,
		vfs:                 cfg.VFS,
		maxConc:             conc,
		fixedMaxConc:        fixedConc,
		idleTimeout:         idle,
		chunkSize:           cSize,
		fixedChunkSize:      fixedChunk,
		multiChunkThreshold: multiThresh,
		watchdog:            wd,
		diskReserve:         reserve,
		tailPrefetch:        tailBytes,
		freeSpaceFn:         freeFn,
		cloudStageThreshold: stageThresh,
		cloudStagingDir:     cloudStageDir,
		wakeCh:              make(chan struct{}, 1),
		stopCh:              make(chan struct{}),
		running:             make(map[string]*runningEntry),
		netPausedTasks:      make(map[string]struct{}),
		manualPaused:        make(map[string]struct{}),
		deletingTasks:       make(map[string]struct{}),
		speedTier:           initTier,
		chunkStats:          make(map[string]*taskChunkState),
		telemetry:           make(map[string]*taskRuntime),
	}
	eng.throttle = NewThrottleController(cfg.Store)
	eng.throttle.SetNetworkHooks(eng.suspendForNetwork, eng.resumeFromNetwork)
	eng.adaptive = NewAdaptiveController()
	eng.backupSched = NewBackupScheduler(eng)
	return eng
}

// SetAdaptiveEnabled 动态启用或旁路 AIMD 自适应并发调度。
func (e *Engine) SetAdaptiveEnabled(enabled bool) {
	e.adaptive.SetEnabled(enabled)
}

// IsAdaptiveEnabled 返回 AIMD 自适应并发调度是否启用。
func (e *Engine) IsAdaptiveEnabled() bool {
	return e.adaptive.Enabled()
}

// AdaptiveSnapshot 返回按挂载前缀排序的实时 AIMD 并发控制状态快照。
func (e *Engine) AdaptiveSnapshot() []AdaptiveMountSnapshot {
	return e.adaptive.Snapshot()
}

// ResolveTaskBudget 按目标虚拟路径所属挂载点的场景配置档（§23.2）动态计算并发预算、分片粒度与重试次数。
func (e *Engine) ResolveTaskBudget(vfsPath string) (maxConn int, chunkBytes int64, maxRetries int, mountPrefix string) {
	maxConn = e.maxConc
	chunkBytes = e.chunkSize
	maxRetries = 1

	if e.vfs != nil && vfsPath != "" {
		if binding, _, err := e.vfs.Resolve(vfsPath); err == nil {
			mountPrefix = binding.Mount.VFSPath
			spec := vfs.LookupProfile(binding.Mount.Profile)
			if !e.fixedMaxConc && spec.MaxConnections > 0 {
				maxConn = spec.MaxConnections
			}
			if !e.fixedChunkSize && spec.ChunkBytes > 0 {
				chunkBytes = spec.ChunkBytes
			}
			if spec.MaxRetries > 1 {
				maxRetries = spec.MaxRetries
			}
		}
	}
	return maxConn, chunkBytes, maxRetries, mountPrefix
}

// Start 重置上次未退出的中断任务并启动后台受预算限制的工作协程组。
func (e *Engine) Start(ctx context.Context) error {
	if e.st != nil {
		_ = e.st.ResetInterruptedXferTasks(ctx)
		if savedTier, err := e.st.GetPref(ctx, PrefXferSpeedTier); err == nil {
			if norm, ok := NormalizeSpeedTier(savedTier); ok {
				e.speedTierMu.Lock()
				e.speedTier = norm
				e.speedTierMu.Unlock()
			}
		}
	}
	if e.throttle != nil {
		e.throttle.LoadPersisted(ctx)
	}
	for i := 0; i < e.maxConc; i++ {
		e.wg.Add(1)
		go e.workerLoop()
	}
	if e.backupSched != nil {
		e.backupSched.Start(ctx)
	}
	e.notifyWake()
	return nil
}

// Close 优雅停止全部工作协程与备份定时调度器。
func (e *Engine) Close() {
	if e.backupSched != nil {
		e.backupSched.Stop()
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	close(e.stopCh)
	for _, r := range e.running {
		r.cancel()
	}
	e.mu.Unlock()
	e.wg.Wait()
}

func (e *Engine) notifyWake() {
	select {
	case e.wakeCh <- struct{}{}:
	default:
	}
}

// Enqueue 提交一条新的上传或下载任务进入队列并唤醒调度器。
func (e *Engine) Enqueue(ctx context.Context, accountID, direction, localPath, vfsPath string) (store.XferTask, error) {
	return e.EnqueueWithOptions(ctx, EnqueueOptions{
		AccountID: accountID,
		Direction: direction,
		LocalPath: localPath,
		VFSPath:   vfsPath,
	})
}

// EnqueueWithOptions 提交上传/下载任务（下载支持 sequential_play 边下边播调度与入队前本地可用空间预检）。
func (e *Engine) EnqueueWithOptions(ctx context.Context, opts EnqueueOptions) (store.XferTask, error) {
	if opts.Direction != "upload" && opts.Direction != "download" {
		return store.XferTask{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "enqueue", "bad_direction", "传输方向必须为 upload 或 download", nil)
	}
	if opts.LocalPath == "" || opts.VFSPath == "" {
		return store.XferTask{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "enqueue", "empty_path", "本地路径与网盘挂载路径均不能为空", nil)
	}

	var total int64
	if opts.Direction == "upload" {
		fi, err := os.Stat(opts.LocalPath)
		if err != nil {
			return store.XferTask{}, errs.WrapWithDetail(errs.ErrNotFound, "xfer", "enqueue", "local_not_found", "待上传的本地文件不存在: "+err.Error(), err)
		}
		if fi.IsDir() {
			return store.XferTask{}, errs.WrapWithDetail(errs.ErrIsDir, "xfer", "enqueue", "local_is_dir", "单文件任务不支持直接传目录，目录请使用单向备份规则", nil)
		}
		total = fi.Size()
	} else {
		metaCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		ent, err := e.vfs.Stat(metaCtx, opts.VFSPath)
		cancel()
		if err != nil {
			return store.XferTask{}, err
		}
		if ent.IsDir {
			return store.XferTask{}, errs.Wrap(errs.ErrIsDir, "xfer", "enqueue", nil)
		}
		total = ent.Size

		var existingPart int64
		if st, sErr := os.Stat(opts.LocalPath + ".part"); sErr == nil && !st.IsDir() && st.Size() <= total {
			existingPart = st.Size()
		}
		if spErr := e.checkLocalDiskSpace(opts.LocalPath, total, existingPart); spErr != nil {
			return store.XferTask{}, spErr
		}
	}

	taskID := newXferID("xf")
	task := store.XferTask{
		ID:         taskID,
		AccountID:  opts.AccountID,
		Direction:  opts.Direction,
		LocalPath:  opts.LocalPath,
		VFSPath:    opts.VFSPath,
		BatchID:    strings.TrimSpace(opts.BatchID),
		TotalBytes: total,
		DoneBytes:  0,
		Status:     "queued",
	}
	if opts.Direction == "download" && opts.SequentialPlay {
		rt := e.getOrCreateRuntime(taskID, opts.Direction)
		rt.mu.Lock()
		rt.sequentialPlay = true
		rt.mu.Unlock()
	}

	if err := e.st.SaveXferTask(ctx, task); err != nil {
		e.deleteRuntime(taskID)
		return store.XferTask{}, err
	}

	if total > 0 {
		_, effChunk, _, _ := e.ResolveTaskBudget(opts.VFSPath)
		if effChunk <= 0 {
			effChunk = e.chunkSize
		}
		var chunks []store.XferChunk
		for idx, off := 0, int64(0); off < total; idx, off = idx+1, off+effChunk {
			ln := effChunk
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
		_ = e.st.SaveXferChunks(ctx, chunks)
	}

	e.notifyWake()
	return task, nil
}

// Pause 暂停正在排队或传输中的任务（保留下载 `.part` 断点文件供后续 Resume）。
func (e *Engine) Pause(ctx context.Context, taskID string) error {
	e.statusMu.Lock()
	e.mu.Lock()
	if e.deletingTasks != nil {
		if _, del := e.deletingTasks[taskID]; del {
			e.mu.Unlock()
			e.statusMu.Unlock()
			return nil
		}
	}
	if e.netPausedTasks != nil {
		delete(e.netPausedTasks, taskID)
	}
	if e.manualPaused == nil {
		e.manualPaused = make(map[string]struct{})
	}
	e.manualPaused[taskID] = struct{}{}
	var waitDone chan struct{}
	if r, ok := e.running[taskID]; ok {
		r.paused = true
		r.pausedByNetwork = false
		r.cancel()
		waitDone = r.doneCh
	}
	e.mu.Unlock()

	if waitDone != nil {
		e.statusMu.Unlock()
		select {
		case <-waitDone:
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
		}
		e.statusMu.Lock()
	}
	defer e.statusMu.Unlock()

	e.mu.Lock()
	_, stillManual := e.manualPaused[taskID]
	var del bool
	if e.deletingTasks != nil {
		_, del = e.deletingTasks[taskID]
	}
	e.mu.Unlock()
	if !stillManual || del {
		return nil
	}
	t, err := e.st.GetXferTask(ctx, taskID)
	if errors.Is(err, errs.ErrNotFound) || (err == nil && t.Status == "done") {
		e.mu.Lock()
		if e.manualPaused != nil {
			delete(e.manualPaused, taskID)
		}
		e.mu.Unlock()
		return nil
	}
	if err != nil {
		return err
	}
	return e.st.UpdateXferStatus(ctx, taskID, "paused", "")
}

// Resume 恢复已暂停或失败的任务继续从断点传输。
func (e *Engine) Resume(ctx context.Context, taskID string) error {
	e.statusMu.Lock()
	e.mu.Lock()
	if e.deletingTasks != nil {
		if _, del := e.deletingTasks[taskID]; del {
			e.mu.Unlock()
			e.statusMu.Unlock()
			return errs.Wrap(errs.ErrNotFound, "xfer", "resume", nil)
		}
	}
	if e.netPausedTasks != nil {
		delete(e.netPausedTasks, taskID)
	}
	if e.manualPaused != nil {
		delete(e.manualPaused, taskID)
	}
	var waitDone chan struct{}
	if r, ok := e.running[taskID]; ok && r.paused && r.doneCh != nil {
		waitDone = r.doneCh
	}
	e.mu.Unlock()

	if waitDone != nil {
		e.statusMu.Unlock()
		select {
		case <-waitDone:
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
		}
		e.statusMu.Lock()
	}

	e.mu.Lock()
	var del bool
	if e.deletingTasks != nil {
		_, del = e.deletingTasks[taskID]
	}
	_, rePaused := e.manualPaused[taskID]
	_, netPaused := e.netPausedTasks[taskID]
	e.mu.Unlock()
	if del {
		e.statusMu.Unlock()
		return errs.Wrap(errs.ErrNotFound, "xfer", "resume", nil)
	}
	if rePaused || netPaused {
		e.statusMu.Unlock()
		return nil
	}

	t, err := e.st.GetXferTask(ctx, taskID)
	if err != nil {
		e.statusMu.Unlock()
		return err
	}
	if t.Status == "done" || t.Status == "running" {
		e.statusMu.Unlock()
		return nil
	}
	if err := e.st.UpdateXferStatus(ctx, taskID, "queued", ""); err != nil {
		e.statusMu.Unlock()
		return err
	}
	e.statusMu.Unlock()
	e.notifyWake()
	return nil
}

// Delete 取消并删除任务（默认清理未完成下载任务的 `.part` 临时文件）。
func (e *Engine) Delete(ctx context.Context, taskID string) error {
	return e.DeleteTask(ctx, taskID, true)
}

// DeleteTask 取消并删除任务，由 deleteTemp 精确控制是否连带删除未完成任务的本地 `.part` 临时文件。
func (e *Engine) DeleteTask(ctx context.Context, taskID string, deleteTemp bool) error {
	t, err := e.st.GetXferTask(ctx, taskID)
	if err != nil && !errors.Is(err, errs.ErrNotFound) {
		return err
	}
	e.statusMu.Lock()
	e.mu.Lock()
	if e.deletingTasks == nil {
		e.deletingTasks = make(map[string]struct{})
	}
	e.deletingTasks[taskID] = struct{}{}
	if e.netPausedTasks != nil {
		delete(e.netPausedTasks, taskID)
	}
	if e.manualPaused != nil {
		delete(e.manualPaused, taskID)
	}
	var waitDone chan struct{}
	if r, ok := e.running[taskID]; ok {
		r.deleted = true
		r.paused = true
		r.pausedByNetwork = false
		r.cancel()
		waitDone = r.doneCh
	}
	e.mu.Unlock()
	e.statusMu.Unlock()

	// 先等待工作协程关闭本地 `.part` 句柄再执行文件删除，防止 Windows 文件句柄占用或并发协程重建 `.part`。
	if waitDone != nil {
		select {
		case <-waitDone:
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
		}
	}

	if deleteTemp && t.LocalPath != "" && t.Status != "done" {
		_ = os.Remove(t.LocalPath + ".part")
		if t.Direction == DirectionCloudCopy || t.Direction == DirectionCloudMove {
			_ = os.Remove(t.LocalPath)
		}
	}
	e.deleteRuntime(taskID)
	e.deleteChunkStats(taskID)
	if e.throttle != nil {
		e.throttle.DeleteTaskLimit(taskID)
	}
	e.statusMu.Lock()
	delErr := e.st.DeleteXferTask(ctx, taskID)
	e.mu.Lock()
	if e.deletingTasks != nil {
		delete(e.deletingTasks, taskID)
	}
	e.mu.Unlock()
	e.statusMu.Unlock()
	return delErr
}

// IsTaskPausedByNetwork 判断指定任务当前是否处于「仅 Wi-Fi 守卫」自动挂起状态。
func (e *Engine) IsTaskPausedByNetwork(taskID string) bool {
	if e == nil || taskID == "" {
		return false
	}
	e.mu.Lock()
	_, ok := e.netPausedTasks[taskID]
	e.mu.Unlock()
	return ok
}

func (e *Engine) checkTaskPaused(taskID string, entry *runningEntry) bool {
	blocked := e.IsWifiOnlyBlocked()
	e.mu.Lock()
	defer e.mu.Unlock()
	if entry.paused {
		return true
	}
	if blocked {
		if _, mp := e.manualPaused[taskID]; mp {
			return true
		}
		entry.paused = true
		entry.pausedByNetwork = true
		if e.netPausedTasks == nil {
			e.netPausedTasks = make(map[string]struct{})
		}
		e.netPausedTasks[taskID] = struct{}{}
		return true
	}
	return false
}

func (e *Engine) suspendForNetwork() {
	var tasks []store.XferTask
	if e.st != nil {
		ctx, cancel := context.WithTimeout(context.TODO(), 5*time.Second)
		listed, err := e.st.ListXferTasks(ctx, 500)
		cancel()
		if err == nil {
			tasks = listed
		}
	}

	e.mu.Lock()
	if e.netPausedTasks == nil {
		e.netPausedTasks = make(map[string]struct{})
	}
	var waitChans []chan struct{}
	for id, r := range e.running {
		if e.deletingTasks != nil {
			if _, del := e.deletingTasks[id]; del {
				continue
			}
		}
		if r.paused && !r.pausedByNetwork {
			continue
		}
		if _, mp := e.manualPaused[id]; mp {
			continue
		}
		r.paused = true
		r.pausedByNetwork = true
		e.netPausedTasks[id] = struct{}{}
		r.cancel()
		if r.doneCh != nil {
			waitChans = append(waitChans, r.doneCh)
		}
	}
	var toPause []string
	for _, t := range tasks {
		if t.Status != "queued" && t.Status != "running" {
			continue
		}
		if e.deletingTasks != nil {
			if _, del := e.deletingTasks[t.ID]; del {
				continue
			}
		}
		if _, mp := e.manualPaused[t.ID]; mp {
			continue
		}
		if r, ok := e.running[t.ID]; ok && r.paused && !r.pausedByNetwork {
			continue
		}
		e.netPausedTasks[t.ID] = struct{}{}
		toPause = append(toPause, t.ID)
	}
	e.mu.Unlock()

	if len(waitChans) > 0 {
		deadline := time.NewTimer(1500 * time.Millisecond)
		for _, ch := range waitChans {
			select {
			case <-ch:
			case <-deadline.C:
			}
		}
		deadline.Stop()
	}

	if e.st == nil || len(toPause) == 0 {
		return
	}
	updCtx, updCancel := context.WithTimeout(context.TODO(), 5*time.Second)
	defer updCancel()
	for _, id := range toPause {
		if !e.IsWifiOnlyBlocked() {
			break
		}
		e.statusMu.Lock()
		e.mu.Lock()
		_, stillNet := e.netPausedTasks[id]
		_, mp := e.manualPaused[id]
		var del bool
		if e.deletingTasks != nil {
			_, del = e.deletingTasks[id]
		}
		e.mu.Unlock()
		if !stillNet || mp || del {
			e.statusMu.Unlock()
			continue
		}
		cur, gErr := e.st.GetXferTask(updCtx, id)
		if errors.Is(gErr, errs.ErrNotFound) || (gErr == nil && cur.Status == "done") {
			e.mu.Lock()
			delete(e.netPausedTasks, id)
			e.mu.Unlock()
			e.statusMu.Unlock()
			continue
		}
		if gErr == nil {
			_ = e.st.UpdateXferStatus(updCtx, id, "paused", "")
		}
		e.statusMu.Unlock()
	}
}

func (e *Engine) resumeFromNetwork() {
	e.mu.Lock()
	var waitChans []chan struct{}
	for _, r := range e.running {
		if r.pausedByNetwork && r.doneCh != nil {
			waitChans = append(waitChans, r.doneCh)
		}
	}
	var ids []string
	for id := range e.netPausedTasks {
		var del bool
		if e.deletingTasks != nil {
			_, del = e.deletingTasks[id]
		}
		if _, mp := e.manualPaused[id]; !mp && !del {
			ids = append(ids, id)
		}
		delete(e.netPausedTasks, id)
	}
	e.mu.Unlock()

	if len(waitChans) > 0 {
		deadline := time.NewTimer(1500 * time.Millisecond)
		for _, ch := range waitChans {
			select {
			case <-ch:
			case <-deadline.C:
			}
		}
		deadline.Stop()
	}

	if e.st != nil && len(ids) > 0 {
		ctx, cancel := context.WithTimeout(context.TODO(), 5*time.Second)
		for _, id := range ids {
			if e.IsWifiOnlyBlocked() {
				break
			}
			e.statusMu.Lock()
			e.mu.Lock()
			_, mp := e.manualPaused[id]
			var del bool
			if e.deletingTasks != nil {
				_, del = e.deletingTasks[id]
			}
			e.mu.Unlock()
			if mp || del {
				e.statusMu.Unlock()
				continue
			}
			t, err := e.st.GetXferTask(ctx, id)
			if err == nil && t.Status == "paused" {
				_ = e.st.UpdateXferStatus(ctx, id, "queued", "")
			}
			e.statusMu.Unlock()
		}
		cancel()
	}
	e.notifyWake()
}

func (e *Engine) workerLoop() {
	defer e.wg.Done()
	ticker := time.NewTicker(1200 * time.Millisecond)
	defer ticker.Stop()

	for {
		if !e.pickAndExecuteOne() {
			select {
			case <-e.stopCh:
				return
			case <-e.wakeCh:
			case <-ticker.C:
			}
		} else {
			select {
			case <-e.stopCh:
				return
			default:
			}
		}
	}
}

func (e *Engine) pickAndExecuteOne() bool {
	if e.IsWifiOnlyBlocked() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	tasks, err := e.st.ListXferTasks(ctx, 100)
	cancel()
	if err != nil {
		return false
	}

	var picked *store.XferTask
	var pickedMountPrefix string
	var pickedMaxRetries int
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return false
	}
	mountActive := make(map[string]int, len(e.running))
	for _, r := range e.running {
		if r.mountPrefix != "" {
			mountActive[r.mountPrefix]++
		}
	}
	var fallback *store.XferTask
	var fallbackMountPrefix string
	var fallbackMaxRetries int
	for i := range tasks {
		t := &tasks[i]
		if t.Status != "queued" {
			continue
		}
		if e.deletingTasks != nil {
			if _, del := e.deletingTasks[t.ID]; del {
				continue
			}
		}
		if _, mp := e.manualPaused[t.ID]; mp {
			continue
		}
		if _, busy := e.running[t.ID]; busy {
			continue
		}
		mntConc, _, retries, mntPrefix := e.ResolveTaskBudget(t.VFSPath)
		if mntPrefix != "" && mntConc > 0 && mountActive[mntPrefix] >= mntConc {
			continue
		}
		if e.adaptive != nil && e.adaptive.InRateLimitCooldown(mntPrefix) {
			if fallback == nil {
				fallback = t
				fallbackMountPrefix = mntPrefix
				fallbackMaxRetries = retries
			}
			continue
		}
		picked = t
		pickedMountPrefix = mntPrefix
		pickedMaxRetries = retries
		break
	}
	if picked == nil && fallback != nil {
		picked = fallback
		pickedMountPrefix = fallbackMountPrefix
		pickedMaxRetries = fallbackMaxRetries
	}
	if picked == nil {
		e.mu.Unlock()
		return false
	}

	taskCtx, taskCancel := context.WithCancel(context.Background())
	entry := &runningEntry{
		cancel:      taskCancel,
		mountPrefix: pickedMountPrefix,
		doneCh:      make(chan struct{}),
	}
	e.running[picked.ID] = entry
	e.mu.Unlock()

	// 在将任务状态置为 running 前加 statusMu 二次核验内存暂停/删除集合与数据库真实状态，
	// 防止陈旧 ListXferTasks 快照重复领取已完成任务或与极速 Pause/Resume/Delete 交叉覆写。
	updCtx, updCancel := context.WithTimeout(context.Background(), 5*time.Second)
	e.statusMu.Lock()
	e.mu.Lock()
	prePaused := entry.paused
	if !prePaused {
		_, prePaused = e.manualPaused[picked.ID]
	}
	if !prePaused && e.netPausedTasks != nil {
		_, prePaused = e.netPausedTasks[picked.ID]
	}
	preDeleted := entry.deleted
	if !preDeleted && e.deletingTasks != nil {
		_, preDeleted = e.deletingTasks[picked.ID]
	}
	e.mu.Unlock()

	var runErr error
	if preDeleted || prePaused {
		e.statusMu.Unlock()
		updCancel()
		runErr = errTaskPaused
	} else {
		curTask, gErr := e.st.GetXferTask(updCtx, picked.ID)
		if gErr != nil || curTask.Status != "queued" {
			e.mu.Lock()
			delete(e.running, picked.ID)
			e.mu.Unlock()
			e.statusMu.Unlock()
			updCancel()
			close(entry.doneCh)
			taskCancel()
			return true
		}
		_ = e.st.UpdateXferStatus(updCtx, picked.ID, "running", "")
		e.statusMu.Unlock()
		updCancel()

		if pickedMaxRetries < 1 {
			pickedMaxRetries = 1
		}
		for attempt := 1; attempt <= pickedMaxRetries; attempt++ {
			switch picked.Direction {
			case "download":
				runErr = e.executeDownload(taskCtx, *picked, entry)
			case DirectionCloudCopy, DirectionCloudMove:
				runErr = e.executeCloudTransfer(taskCtx, *picked, entry)
			default:
				runErr = e.executeUpload(taskCtx, *picked, entry)
			}
			if runErr == nil ||
				errors.Is(runErr, errTaskPaused) ||
				errors.Is(runErr, errs.ErrQuotaExceeded) ||
				errors.Is(runErr, errs.ErrPermission) ||
				errors.Is(runErr, errs.ErrConflict) ||
				errors.Is(runErr, errs.ErrNotFound) ||
				errors.Is(runErr, errs.ErrIsDir) ||
				errors.Is(runErr, errs.ErrNotDir) ||
				errors.Is(runErr, errs.ErrNotSupported) ||
				taskCtx.Err() != nil {
				break
			}
			if attempt < pickedMaxRetries {
				select {
				case <-taskCtx.Done():
				case <-e.stopCh:
				case <-time.After(time.Duration(attempt) * 200 * time.Millisecond):
				}
			}
		}
	}

	// 保持 entry 在 e.running 中且 doneCh 未关闭，并在 statusMu 下完成最终数据库状态落盘，
	// 确保 Pause/Resume/DeleteTask 返回时旧协程绝不可能再迟到覆写任务状态。
	shouldWake := false
	wifiBlocked := e.IsWifiOnlyBlocked()
	finCtx, finCancel := context.WithTimeout(context.Background(), 5*time.Second)
	e.statusMu.Lock()
	e.mu.Lock()
	wasPaused := entry.paused
	wasDeleted := entry.deleted
	if !wasDeleted && e.deletingTasks != nil {
		_, wasDeleted = e.deletingTasks[picked.ID]
	}
	e.mu.Unlock()

	if !wasDeleted {
		if curTask, getErr := e.st.GetXferTask(finCtx, picked.ID); getErr == nil && curTask.Status != "done" {
			if wasPaused || errors.Is(runErr, errTaskPaused) {
				e.mu.Lock()
				stillDeleted := entry.deleted
				if !stillDeleted && e.deletingTasks != nil {
					_, stillDeleted = e.deletingTasks[picked.ID]
				}
				_, stillNetPaused := e.netPausedTasks[picked.ID]
				_, isManualPaused := e.manualPaused[picked.ID]
				e.mu.Unlock()
				if !stillDeleted {
					if !isManualPaused && !stillNetPaused && !wifiBlocked {
						_ = e.st.UpdateXferStatus(finCtx, picked.ID, "queued", "")
						shouldWake = true
					} else {
						_ = e.st.UpdateXferStatus(finCtx, picked.ID, "paused", "")
					}
				}
			} else {
				e.mu.Lock()
				stillDeleted := entry.deleted
				if !stillDeleted && e.deletingTasks != nil {
					_, stillDeleted = e.deletingTasks[picked.ID]
				}
				if !stillDeleted && e.manualPaused != nil {
					delete(e.manualPaused, picked.ID)
				}
				e.mu.Unlock()
				if !stillDeleted {
					if runErr != nil {
						_ = e.st.UpdateXferStatus(finCtx, picked.ID, "failed", runErr.Error())
					} else {
						_ = e.st.UpdateXferStatus(finCtx, picked.ID, "done", "")
					}
				}
			}
		} else if getErr == nil && curTask.Status == "done" {
			e.mu.Lock()
			if e.manualPaused != nil {
				delete(e.manualPaused, picked.ID)
			}
			e.mu.Unlock()
		}
	}

	e.mu.Lock()
	delete(e.running, picked.ID)
	e.mu.Unlock()
	e.statusMu.Unlock()
	finCancel()
	close(entry.doneCh)
	taskCancel()

	if shouldWake {
		e.notifyWake()
	}
	return true
}

func (e *Engine) executeDownload(ctx context.Context, task store.XferTask, entry *runningEntry) error {
	rt := e.markTaskActive(task.ID, "download")
	defer e.markTaskInactive(task.ID)
	return e.downloadToLocalFile(ctx, task, entry, rt, nil)
}

func (e *Engine) downloadToLocalFile(
	ctx context.Context,
	task store.XferTask,
	entry *runningEntry,
	rt *taskRuntime,
	onProgress func(done, total int64),
) error {
	if err := os.MkdirAll(filepath.Dir(task.LocalPath), 0o700); err != nil {
		return err
	}
	partPath := task.LocalPath + ".part"

	reportProgress := func(d, tot int64) {
		if onProgress != nil {
			onProgress(d, tot)
		} else {
			e.persistProgress(task.ID, d, tot)
		}
	}

	rt.mu.RLock()
	seqPlay := rt.sequentialPlay
	tailPrefetched := rt.tailPrefetched
	tailStart := rt.tailStart
	tailLen := rt.tailLen
	seqOffset := rt.seqOffset
	reconnects := rt.reconnects
	rt.mu.RUnlock()

	isPausedFn := func() bool {
		return e.checkTaskPaused(task.ID, entry)
	}
	if isPausedFn() {
		return errTaskPaused
	}

	metaCtx, metaCancel := context.WithTimeout(ctx, 30*time.Second)
	lk, _, err := e.vfs.ResolveLink(metaCtx, task.VFSPath, make(http.Header))
	metaCancel()
	if err != nil {
		return err
	}

	total := task.TotalBytes
	if lk.ContentLength > 0 {
		total = lk.ContentLength
	}

	if !seqPlay && total >= e.multiChunkThreshold && lk.OpenRange != nil && e.st != nil {
		if usedMulti, mErr := e.tryMultiChunkDownload(ctx, task, entry, rt, lk, total, partPath, onProgress); usedMulti {
			return mErr
		}
	}

	var writeOff int64
	if seqPlay && tailPrefetched {
		if _, stErr := os.Stat(partPath); stErr != nil {
			tailPrefetched = false
			tailStart = 0
			tailLen = 0
			writeOff = 0
			rt.mu.Lock()
			rt.tailPrefetched = false
			rt.tailStart = 0
			rt.tailLen = 0
			rt.seqOffset = 0
			rt.playable = false
			rt.playableBytes = 0
			rt.mu.Unlock()
		} else {
			writeOff = seqOffset
			if writeOff < 0 {
				writeOff = 0
			}
			if writeOff > tailStart {
				writeOff = tailStart
			}
		}
	} else {
		if st, stErr := os.Stat(partPath); stErr == nil && !st.IsDir() {
			writeOff = st.Size()
		}
		if writeOff > total && total > 0 {
			writeOff = 0
			_ = os.Remove(partPath)
		}
		if total > 0 && writeOff == total {
			_ = os.Remove(task.LocalPath)
			if err := os.Rename(partPath, task.LocalPath); err != nil {
				return err
			}
			if seqPlay {
				rt.mu.Lock()
				rt.playable = true
				rt.playableBytes = total
				rt.mu.Unlock()
			}
			reportProgress(total, total)
			return nil
		}
	}

	existingBytes := writeOff
	if tailPrefetched {
		existingBytes += tailLen
	}
	if err := e.checkLocalDiskSpace(task.LocalPath, total, existingBytes); err != nil {
		return err
	}

	flags := os.O_CREATE | os.O_WRONLY
	if writeOff == 0 && !tailPrefetched {
		flags |= os.O_TRUNC
	}
	outFile, err := os.OpenFile(partPath, flags, 0o600)
	if err != nil {
		return err
	}

	rangeSupported := true
	if seqPlay && !tailPrefetched && total > e.tailPrefetch && isVideoFile(task.VFSPath) {
		tStart := total - e.tailPrefetch
		tLen := e.tailPrefetch
		tailCtx, tailCancel := context.WithCancel(ctx)
		tailRC, tErr := lk.OpenRange(tailCtx, tStart, tLen)
		if tErr == nil {
			var wrappedTail io.Reader = newIdleWatchReader(tailCtx, tailRC, e.idleTimeout, isPausedFn)
			if e.throttle != nil {
				wrappedTail = e.throttle.WrapReader(tailCtx, wrappedTail, DirectionDownload, task.ID)
			}
			tailBuf, rErr := io.ReadAll(io.LimitReader(wrappedTail, tLen+1))
			_ = tailRC.Close()
			tailCancel()

			if rErr == nil && int64(len(tailBuf)) == tLen {
				if _, wErr := outFile.WriteAt(tailBuf, tStart); wErr != nil {
					_ = outFile.Close()
					return wErr
				}
				tailPrefetched = true
				tailStart = tStart
				tailLen = tLen
				rt.mu.Lock()
				rt.tailPrefetched = true
				rt.tailStart = tStart
				rt.tailLen = tLen
				rt.mu.Unlock()
				e.recordBytes(task.ID, tLen)
				reportProgress(writeOff+tLen, total)
			} else if int64(len(tailBuf)) > tLen {
				// 服务端忽略 Range 回退 200 全量流时，安全降级为从偏移 0 开始的纯顺序流。
				rangeSupported = false
			}
		} else {
			tailCancel()
		}
	}

	headTarget := total
	if tailPrefetched {
		headTarget = tailStart
	}
	playableThreshold := computePlayableThreshold(total)

	initialDone := writeOff
	if tailPrefetched {
		initialDone += tailLen
	}
	reportProgress(initialDone, total)

	buf := make([]byte, 128*1024)
	lastFlush := time.Now()
	relinkUsed := false

	for {
		if tailPrefetched && writeOff >= headTarget {
			break
		}

		reqLen := int64(-1)
		if tailPrefetched {
			reqLen = headTarget - writeOff
		}

		streamCtx, streamCancel := context.WithCancel(ctx)
		rc, openErr := lk.OpenRange(streamCtx, writeOff, reqLen)
		if openErr != nil {
			streamCancel()
			if !relinkUsed && !isPausedFn() && ctx.Err() == nil {
				relinkUsed = true
				mCtx, mCancel := context.WithTimeout(ctx, 30*time.Second)
				newLk, _, lErr := e.vfs.ResolveLink(mCtx, task.VFSPath, make(http.Header))
				mCancel()
				if lErr == nil {
					lk = newLk
					continue
				}
			}
			_ = outFile.Close()
			return openErr
		}

		var reader io.Reader = rc
		if tailPrefetched && reqLen > 0 {
			reader = io.LimitReader(rc, reqLen)
		}

		var connBytes atomic.Int64
		var wdTriggered atomic.Bool
		wdStop := make(chan struct{})
		var wdWg sync.WaitGroup

		canWatchdog := !e.watchdog.Disabled && rangeSupported && total > 0 && reconnects < e.watchdog.MaxReconnects
		if canWatchdog {
			wdWg.Add(1)
			go func(cancelFn context.CancelFunc, connRC io.ReadCloser) {
				defer wdWg.Done()
				e.runSlowWatchdog(wdStop, &connBytes, &wdTriggered, cancelFn, connRC, task.ID, 1)
			}(streamCancel, rc)
		}

		var wrappedR io.Reader = newIdleWatchReader(streamCtx, reader, e.idleTimeout, isPausedFn)
		if e.throttle != nil {
			wrappedR = e.throttle.WrapReader(streamCtx, wrappedR, DirectionDownload, task.ID)
		}
		var streamErr error
		for {
			n, rErr := wrappedR.Read(buf)
			if n > 0 {
				if _, wErr := outFile.WriteAt(buf[:n], writeOff); wErr != nil {
					streamErr = wErr
					break
				}
				writeOff += int64(n)
				connBytes.Add(int64(n))
				e.recordBytes(task.ID, int64(n))

				if seqPlay {
					rt.mu.Lock()
					rt.seqOffset = writeOff
					rt.playableBytes = writeOff
					if !rt.playable && writeOff >= playableThreshold {
						rt.playable = true
					}
					rt.mu.Unlock()
				}

				doneBytes := writeOff
				if tailPrefetched {
					doneBytes += tailLen
				}
				if time.Since(lastFlush) >= 300*time.Millisecond {
					reportProgress(doneBytes, total)
					lastFlush = time.Now()
				}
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

		if wdTriggered.Load() && !isPausedFn() && ctx.Err() == nil {
			reconnects++
			rt.mu.Lock()
			rt.reconnects = reconnects
			rt.mu.Unlock()
			continue
		}

		if streamErr == nil || errors.Is(streamErr, io.EOF) {
			break
		}
		_ = outFile.Close()
		return streamErr
	}

	if tailPrefetched && writeOff < headTarget {
		_ = outFile.Close()
		return errs.WrapWithDetail(errs.ErrNetwork, "xfer", "download", "premature_eof", "顺序流提前结束，尚未补齐文件主体", io.ErrUnexpectedEOF)
	}

	if err := outFile.Close(); err != nil {
		return err
	}
	_ = os.Remove(task.LocalPath)
	if err := os.Rename(partPath, task.LocalPath); err != nil {
		return err
	}
	finalDone := writeOff
	if tailPrefetched {
		finalDone += tailLen
	}
	if seqPlay {
		rt.mu.Lock()
		rt.playable = true
		rt.playableBytes = writeOff
		rt.mu.Unlock()
	}
	reportProgress(finalDone, total)
	return nil
}

func (e *Engine) runSlowWatchdog(
	stop <-chan struct{},
	connBytes *atomic.Int64,
	triggered *atomic.Bool,
	cancelFn context.CancelFunc,
	rc io.ReadCloser,
	taskID string,
	workerShare int,
) {
	grace := e.watchdog.GracePeriod
	window := e.watchdog.SlowWindow
	minBPS := e.watchdog.MinSpeedBPS

	tickDur := window / 4
	if tickDur > 500*time.Millisecond {
		tickDur = 500 * time.Millisecond
	}
	if tickDur < 10*time.Millisecond {
		tickDur = 10 * time.Millisecond
	}

	type sample struct {
		at    time.Time
		bytes int64
	}
	connStart := time.Now()
	samples := []sample{{at: connStart, bytes: connBytes.Load()}}

	ticker := time.NewTicker(tickDur)
	defer ticker.Stop()

	for {
		select {
		case <-stop:
			return
		case now := <-ticker.C:
			cur := connBytes.Load()
			samples = append(samples, sample{at: now, bytes: cur})

			cutoff := now.Add(-window)
			pruneIdx := 0
			for i := 0; i < len(samples)-1; i++ {
				if !samples[i+1].at.After(cutoff) {
					pruneIdx = i + 1
				} else {
					break
				}
			}
			if pruneIdx > 0 {
				samples = samples[pruneIdx:]
			}

			if now.Sub(connStart) < grace+window {
				continue
			}
			base := samples[0]
			dt := now.Sub(base.at)
			if dt < window/2 {
				continue
			}
			delta := cur - base.bytes
			if delta < 0 {
				delta = 0
			}
			speed := float64(delta) / dt.Seconds()
			if speed < float64(minBPS) {
				if e.throttle != nil {
					if limBPS := e.throttle.EffectiveLimitBPS(DirectionDownload, taskID); limBPS > 0 {
						shares := int64(workerShare)
						if shares < 1 {
							shares = 1
						}
						if limBPS <= minBPS*shares*2 {
							continue
						}
					}
				}
				triggered.Store(true)
				cancelFn()
				if rc != nil {
					_ = rc.Close()
				}
				return
			}
		}
	}
}

func (e *Engine) checkLocalDiskSpace(localPath string, totalBytes, existingPartBytes int64) error {
	if totalBytes <= 0 || e.freeSpaceFn == nil {
		return nil
	}
	dir, err := nearestExistingDir(localPath)
	if err != nil {
		return nil
	}
	avail, err := e.freeSpaceFn(dir)
	if err != nil {
		return nil
	}
	remaining := totalBytes - existingPartBytes
	if remaining < 0 {
		remaining = 0
	}
	needed := uint64(remaining) + uint64(e.diskReserve)
	if avail < needed {
		return errs.WrapWithDetail(
			errs.ErrQuotaExceeded,
			"xfer",
			"disk_space",
			"local_disk_full",
			fmt.Sprintf("本地磁盘可用空间不足（需约 %d 字节，当前可用 %d 字节）", needed, avail),
			nil,
		)
	}
	return nil
}

func nearestExistingDir(localPath string) (string, error) {
	dir := filepath.Dir(filepath.Clean(localPath))
	for {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", os.ErrNotExist
		}
		dir = parent
	}
}

func computePlayableThreshold(total int64) int64 {
	if total <= 0 {
		return defaultPlayableHeadCap
	}
	fivePct := total / 20
	if fivePct < 1 {
		fivePct = 1
	}
	if fivePct < defaultPlayableHeadCap {
		return fivePct
	}
	return defaultPlayableHeadCap
}

func isVideoFile(vfsPath string) bool {
	ext := strings.ToLower(stdpath.Ext(strings.ReplaceAll(vfsPath, `\`, "/")))
	switch ext {
	case ".mp4", ".mkv", ".avi", ".mov", ".wmv", ".flv", ".webm", ".ts", ".m2ts", ".rmvb", ".m4v", ".m4s", ".3gp":
		return true
	default:
		return false
	}
}

func (e *Engine) executeUpload(ctx context.Context, task store.XferTask, entry *runningEntry) error {
	e.markTaskActive(task.ID, "upload")
	defer e.markTaskInactive(task.ID)

	isPausedFn := func() bool {
		return e.checkTaskPaused(task.ID, entry)
	}
	if isPausedFn() {
		return errTaskPaused
	}

	inFile, err := os.Open(task.LocalPath)
	if err != nil {
		return err
	}
	defer inFile.Close()

	fi, err := inFile.Stat()
	if err != nil {
		return err
	}
	total := fi.Size()

	wh, err := e.vfs.OpenWrite(ctx, task.VFSPath)
	if err != nil {
		return err
	}

	wrappedR := newIdleWatchReader(ctx, inFile, e.idleTimeout, isPausedFn)
	var dst io.Writer = wh
	if e.throttle != nil {
		dst = e.throttle.WrapWriter(ctx, wh, DirectionUpload, task.ID)
	}

	var done int64
	buf := make([]byte, 128*1024)
	lastFlush := time.Now()
	for {
		readBuf := buf
		if e.throttle != nil {
			if sl := e.throttle.suggestedSliceLen(DirectionUpload, task.ID, len(buf)); sl > 0 && sl < len(readBuf) {
				readBuf = buf[:sl]
			}
		}
		n, rErr := wrappedR.Read(readBuf)
		if n > 0 {
			if _, wErr := dst.Write(readBuf[:n]); wErr != nil {
				_ = wh.Close()
				if isPausedFn() {
					return errTaskPaused
				}
				return wErr
			}
			done += int64(n)
			e.recordBytes(task.ID, int64(n))
			if time.Since(lastFlush) >= 300*time.Millisecond {
				e.persistProgress(task.ID, done, total)
				lastFlush = time.Now()
			}
		}
		if rErr != nil {
			if errors.Is(rErr, io.EOF) {
				break
			}
			_ = wh.Close()
			return rErr
		}
	}

	if err := wh.Close(); err != nil {
		return err
	}
	e.persistProgress(task.ID, total, total)
	return nil
}

func (e *Engine) persistProgress(taskID string, done, total int64) {
	pCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = e.st.UpdateXferProgress(pCtx, taskID, done, total)
	if done > 0 {
		_ = e.st.MarkXferChunkDone(pCtx, taskID, done)
	}
}

// idleWatchReader 执行 D-013 数据流空闲超时保护：每次成功读取字节即续期，仅当连续 idleTimeout 无任何进展时中断。
type idleWatchReader struct {
	ctx        context.Context
	r          io.Reader
	idle       time.Duration
	isPausedFn func() bool
	buf        []byte
}

func newIdleWatchReader(ctx context.Context, r io.Reader, idle time.Duration, isPausedFn func() bool) *idleWatchReader {
	return &idleWatchReader{
		ctx:        ctx,
		r:          r,
		idle:       idle,
		isPausedFn: isPausedFn,
	}
}

func (ir *idleWatchReader) Read(p []byte) (int, error) {
	if ir.isPausedFn != nil && ir.isPausedFn() {
		return 0, errTaskPaused
	}
	select {
	case <-ir.ctx.Done():
		if ir.isPausedFn != nil && ir.isPausedFn() {
			return 0, errTaskPaused
		}
		return 0, ir.ctx.Err()
	default:
	}

	if cap(ir.buf) < len(p) {
		ir.buf = make([]byte, len(p))
	}
	readBuf := ir.buf[:len(p)]

	type res struct {
		n   int
		err error
	}
	ch := make(chan res, 1)
	go func(b []byte) {
		n, err := ir.r.Read(b)
		ch <- res{n: n, err: err}
	}(readBuf)

	timer := time.NewTimer(ir.idle)
	defer timer.Stop()

	select {
	case out := <-ch:
		if out.n > 0 {
			n := out.n
			if n > len(readBuf) {
				n = len(readBuf)
			}
			copy(p, readBuf[:n])
		}
		if ir.isPausedFn != nil && ir.isPausedFn() && out.err != nil {
			return out.n, errTaskPaused
		}
		return out.n, out.err
	case <-ir.ctx.Done():
		// 放弃对内部缓冲区的引用，防止后续读写或调用方复用 p 时与滞留后台协程产生数据竞态。
		ir.buf = nil
		if ir.isPausedFn != nil && ir.isPausedFn() {
			return 0, errTaskPaused
		}
		return 0, ir.ctx.Err()
	case <-timer.C:
		ir.buf = nil
		return 0, errs.WrapWithDetail(
			errs.ErrNetwork,
			"xfer",
			"stream_idle",
			"idle_timeout",
			fmt.Sprintf("传输流连续 %s 无字节读写进展，已安全中断以便续传重试", ir.idle),
			context.DeadlineExceeded,
		)
	}
}

func newXferID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "-" + hex.EncodeToString(b[:])
}
