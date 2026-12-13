package xfer

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

const (
	defaultCronCheckInterval  = 1 * time.Minute
	defaultLogPruneInterval   = 24 * time.Hour
	defaultCronStagger        = 500 * time.Millisecond
	pendingTrackPollInterval  = 30 * time.Millisecond
	backupMaxFileRetries      = 3
)

// BackupFailureItem 描述单向备份 2.0 中经过最多 3 次重试仍失败的单个文件条目（S7-02 实现）。
type BackupFailureItem struct {
	RelPath   string `json:"rel_path"`
	FailCount int    `json:"fail_count"`
	LastErr   string `json:"last_err"`
	UpdatedAt int64  `json:"updated_at"`
}

// BackupRunReport 汇总备份 2.0 单次扫描执行结果（含忽略、Hash 跳过、镜像删除与失败明细）。
type BackupRunReport struct {
	BackupSummary
	IgnoredCount     int                 `json:"ignored_count"`
	HashSkippedCount int                 `json:"hash_skipped_count"`
	DeletedCount     int                 `json:"deleted_count"`
	FailedCount      int                 `json:"failed_count"`
	SkippedByNetwork bool                `json:"skipped_by_network,omitempty"`
	Failures         []BackupFailureItem `json:"failures,omitempty"`
}

type pendingBackupUpload struct {
	TaskID        string
	JobID         string
	RelPath       string
	Size          int64
	MTime         int64
	Hash          string
	WorkerRetries int
	AttemptsMade  int
}

// BackupScheduler 承担内置 Cron 定时备份轮询、异步上传重试跟踪与 30/90 天历史日志自动清理。
type BackupScheduler struct {
	eng         *Engine
	notifyCh    chan struct{}
	trackWakeCh chan struct{}

	lifecycleMu sync.Mutex
	running     bool
	cancel      context.CancelFunc
	wg          sync.WaitGroup

	cfgMu         sync.RWMutex
	cronInterval  time.Duration
	pruneInterval time.Duration
	stagger       time.Duration
	nowFn         func() time.Time

	stateMu          sync.Mutex
	lastTriggered    map[string]time.Time
	lastTriggeredMin map[string]time.Time
	activeJobs       map[string]bool
	lastPrune        store.PruneResult
	lastPruneAt      time.Time

	reconcileMu sync.Mutex
	pendingMu   sync.Mutex
	pending     map[string]*pendingBackupUpload
}

// NewBackupScheduler 构造绑定传输引擎的后台备份与日志清理调度器。
func NewBackupScheduler(eng *Engine) *BackupScheduler {
	return &BackupScheduler{
		eng:              eng,
		notifyCh:         make(chan struct{}, 1),
		trackWakeCh:      make(chan struct{}, 1),
		cronInterval:     defaultCronCheckInterval,
		pruneInterval:    defaultLogPruneInterval,
		stagger:          defaultCronStagger,
		nowFn:            time.Now,
		lastTriggered:    make(map[string]time.Time),
		lastTriggeredMin: make(map[string]time.Time),
		activeJobs:       make(map[string]bool),
		pending:          make(map[string]*pendingBackupUpload),
	}
}

func (s *BackupScheduler) now() time.Time {
	s.cfgMu.RLock()
	fn := s.nowFn
	s.cfgMu.RUnlock()
	if fn == nil {
		return time.Now()
	}
	return fn()
}

// setScheduleTiming 供单测调整调度轮询周期、错峰间隔与虚拟时钟。
func (s *BackupScheduler) setScheduleTiming(cronInterval, pruneInterval, stagger time.Duration, nowFn func() time.Time) {
	s.cfgMu.Lock()
	if cronInterval > 0 {
		s.cronInterval = cronInterval
	}
	if pruneInterval > 0 {
		s.pruneInterval = pruneInterval
	}
	if stagger >= 0 {
		s.stagger = stagger
	}
	if nowFn != nil {
		s.nowFn = nowFn
	}
	s.cfgMu.Unlock()
}

// Start 启动 Cron 定时扫描与 30/90 天日志生命周期清理循环（幂等）。
func (s *BackupScheduler) Start(ctx context.Context) {
	if s == nil {
		return
	}
	// 部分入口（如 cmd/rockpan-core、android bridge）会将带短暂超时的启动 ctx 传入 Engine.Start；
	// 调度器必须独立于启动期短超时，仅由无期限宿主 ctx 或 Stop() 取消。
	baseCtx := context.Background()
	if ctx != nil {
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			baseCtx = ctx
		}
	}

	s.lifecycleMu.Lock()
	if s.running {
		s.lifecycleMu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(baseCtx)
	s.cancel = cancel
	s.running = true
	s.wg.Add(1)
	s.lifecycleMu.Unlock()

	go s.loop(runCtx)
}

// Stop 取消后台 Cron 与清理协程并等待全部退出（幂等，释放锁后再等待以防死锁）。
func (s *BackupScheduler) Stop() {
	if s == nil {
		return
	}
	s.lifecycleMu.Lock()
	if !s.running {
		s.lifecycleMu.Unlock()
		return
	}
	cancel := s.cancel
	s.cancel = nil
	s.running = false
	s.lifecycleMu.Unlock()

	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
}

// IsRunning 返回调度器后台协程是否正在运行。
func (s *BackupScheduler) IsRunning() bool {
	if s == nil {
		return false
	}
	s.lifecycleMu.Lock()
	r := s.running
	s.lifecycleMu.Unlock()
	return r
}

// NotifyChanged 在备份规则增删改后清理已删除任务的内存防重记录并唤醒调度器。
func (s *BackupScheduler) NotifyChanged() {
	if s == nil {
		return
	}
	select {
	case s.notifyCh <- struct{}{}:
	default:
	}
}

func (s *BackupScheduler) loop(ctx context.Context) {
	defer s.wg.Done()

	// 启动后先执行一轮 30/90 天超期日志清理。
	s.runPruneWithTimeout(ctx)

	s.cfgMu.RLock()
	cronEvery := s.cronInterval
	pruneEvery := s.pruneInterval
	s.cfgMu.RUnlock()
	if cronEvery <= 0 {
		cronEvery = defaultCronCheckInterval
	}
	if pruneEvery <= 0 {
		pruneEvery = defaultLogPruneInterval
	}

	cronTicker := time.NewTicker(cronEvery)
	defer cronTicker.Stop()
	pruneTicker := time.NewTicker(pruneEvery)
	defer pruneTicker.Stop()

	trackTimer := time.NewTimer(pendingTrackPollInterval)
	if !trackTimer.Stop() {
		select {
		case <-trackTimer.C:
		default:
		}
	}
	defer trackTimer.Stop()
	trackActive := false

	armTrackTimer := func() {
		if trackActive || !s.hasPending() {
			return
		}
		trackTimer.Reset(pendingTrackPollInterval)
		trackActive = true
	}

	for {
		armTrackTimer()
		select {
		case <-ctx.Done():
			return
		case <-cronTicker.C:
			s.TickCron(ctx, s.now())
		case <-pruneTicker.C:
			s.runPruneWithTimeout(ctx)
		case <-s.notifyCh:
			s.pruneStaleJobMarkers(ctx)
		case <-s.trackWakeCh:
			s.ReconcilePending(ctx)
			if s.hasPending() && !trackActive {
				trackTimer.Reset(pendingTrackPollInterval)
				trackActive = true
			}
		case <-trackTimer.C:
			trackActive = false
			s.ReconcilePending(ctx)
		}
	}
}

func (s *BackupScheduler) runPruneWithTimeout(ctx context.Context) {
	pruneCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, _ = s.RunPruneNow(pruneCtx)
}

// RunPruneNow 立即执行一次 30 天 probe_log / 90 天 op_log 事务清理。
func (s *BackupScheduler) RunPruneNow(ctx context.Context) (store.PruneResult, error) {
	if s == nil || s.eng == nil || s.eng.st == nil {
		return store.PruneResult{}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	now := s.now()
	res, err := s.eng.st.PruneOldLogs(ctx, now, store.DefaultProbeLogRetentionDays, store.DefaultOpLogRetentionDays)
	if err != nil {
		return store.PruneResult{}, err
	}
	s.stateMu.Lock()
	s.lastPrune = res
	s.lastPruneAt = now
	s.stateMu.Unlock()
	return res, nil
}

// LastPruneStats 返回最近一次自动日志清理的结果与时间快照。
func (s *BackupScheduler) LastPruneStats() (store.PruneResult, time.Time) {
	if s == nil {
		return store.PruneResult{}, time.Time{}
	}
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.lastPrune, s.lastPruneAt
}

// TickCron 检查全部已启用带 Cron 规则的备份任务，按错峰顺序触发到期任务并返回本次触发数。
func (s *BackupScheduler) TickCron(ctx context.Context, now time.Time) int {
	if s == nil || s.eng == nil || s.eng.st == nil || ctx.Err() != nil {
		return 0
	}
	if now.IsZero() {
		now = s.now()
	}
	listCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	jobs, err := s.eng.st.ListBackupJobs(listCtx)
	cancel()
	if err != nil {
		return 0
	}

	s.cfgMu.RLock()
	stagger := s.stagger
	s.cfgMu.RUnlock()

	minuteBucket := now.Truncate(time.Minute)
	triggered := 0
	for _, job := range jobs {
		if ctx.Err() != nil {
			break
		}
		if !job.Enabled || strings.TrimSpace(job.ScheduleCron) == "" {
			continue
		}
		sched, parseErr := ParseCron(job.ScheduleCron)
		if parseErr != nil {
			continue
		}

		s.stateMu.Lock()
		if s.activeJobs[job.ID] {
			s.stateMu.Unlock()
			continue
		}
		if prevMin, ok := s.lastTriggeredMin[job.ID]; ok && prevMin.Equal(minuteBucket) {
			s.stateMu.Unlock()
			continue
		}
		lastRun := s.lastTriggered[job.ID]
		if lastRun.IsZero() && job.LastRunAt > 0 {
			lastRun = time.Unix(job.LastRunAt, 0).In(now.Location())
		}
		if !sched.IsDue(lastRun, now) {
			s.stateMu.Unlock()
			continue
		}
		s.activeJobs[job.ID] = true
		s.lastTriggered[job.ID] = now
		s.lastTriggeredMin[job.ID] = minuteBucket
		s.stateMu.Unlock()

		if triggered > 0 && stagger > 0 {
			t := time.NewTimer(stagger)
			select {
			case <-ctx.Done():
				t.Stop()
				s.clearJobActive(job.ID)
				return triggered
			case <-t.C:
			}
		}

		triggered++
		_, _ = s.eng.ExecuteBackupSpecV2(ctx, job)
		s.clearJobActive(job.ID)
	}
	return triggered
}

func (s *BackupScheduler) pruneStaleJobMarkers(ctx context.Context) {
	if s == nil || s.eng == nil || s.eng.st == nil {
		return
	}
	qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	jobs, err := s.eng.st.ListBackupJobs(qCtx)
	cancel()
	if err != nil {
		return
	}
	alive := make(map[string]bool, len(jobs))
	for _, j := range jobs {
		alive[j.ID] = true
	}

	s.stateMu.Lock()
	for id := range s.lastTriggered {
		if !alive[id] {
			delete(s.lastTriggered, id)
			delete(s.lastTriggeredMin, id)
		}
	}
	s.stateMu.Unlock()

	s.pendingMu.Lock()
	for k, p := range s.pending {
		if !alive[p.JobID] {
			delete(s.pending, k)
		}
	}
	s.pendingMu.Unlock()
}

func (s *BackupScheduler) tryAcquireJob(jobID string) bool {
	if s == nil || jobID == "" {
		return true
	}
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if s.activeJobs[jobID] {
		return false
	}
	s.activeJobs[jobID] = true
	return true
}

func (s *BackupScheduler) clearJobActive(jobID string) {
	if s == nil || jobID == "" {
		return
	}
	s.stateMu.Lock()
	delete(s.activeJobs, jobID)
	s.stateMu.Unlock()
}

func pendingKey(jobID, relPath string) string {
	return jobID + "\x00" + relPath
}

func (s *BackupScheduler) registerPending(item *pendingBackupUpload) {
	if s == nil || item == nil || item.JobID == "" || item.RelPath == "" {
		return
	}
	if item.WorkerRetries < 1 {
		item.WorkerRetries = 1
	}
	s.pendingMu.Lock()
	s.pending[pendingKey(item.JobID, item.RelPath)] = item
	s.pendingMu.Unlock()

	select {
	case s.trackWakeCh <- struct{}{}:
	default:
	}
}

func (s *BackupScheduler) hasPending() bool {
	if s == nil {
		return false
	}
	s.pendingMu.Lock()
	n := len(s.pending)
	s.pendingMu.Unlock()
	return n > 0
}

// IsPathPending 返回指定备份规则下的相对路径是否仍在异步上传/重试跟踪中。
func (s *BackupScheduler) IsPathPending(jobID, relPath string) bool {
	if s == nil || jobID == "" || relPath == "" {
		return false
	}
	s.pendingMu.Lock()
	_, ok := s.pending[pendingKey(jobID, relPath)]
	s.pendingMu.Unlock()
	return ok
}

// ReconcilePending 同步正在进行的异步上传备份任务到 backup_state，并对失败项补足最多 3 次自动重试。
func (s *BackupScheduler) ReconcilePending(ctx context.Context) {
	if s == nil || s.eng == nil || s.eng.st == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}

	s.reconcileMu.Lock()
	defer s.reconcileMu.Unlock()

	s.pendingMu.Lock()
	if len(s.pending) == 0 {
		s.pendingMu.Unlock()
		return
	}
	snapshot := make([]*pendingBackupUpload, 0, len(s.pending))
	for _, item := range s.pending {
		snapshot = append(snapshot, item)
	}
	s.pendingMu.Unlock()

	for _, item := range snapshot {
		if ctx.Err() != nil {
			return
		}
		qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		task, err := s.eng.st.GetXferTask(qCtx, item.TaskID)
		cancel()
		if err != nil {
			if errors.Is(err, errs.ErrNotFound) {
				s.removePendingIfSame(item)
			}
			continue
		}

		switch task.Status {
		case "done":
			uCtx, uCancel := context.WithTimeout(ctx, 5*time.Second)
			_ = s.eng.st.UpsertBackupState(uCtx, store.BackupState{
				JobID:     item.JobID,
				RelPath:   item.RelPath,
				Size:      item.Size,
				MTime:     item.MTime,
				Hash:      item.Hash,
				SyncedAt:  s.now().Unix(),
				FailCount: 0,
				LastErr:   "",
			})
			uCancel()
			s.removePendingIfSame(item)
		case "failed":
			item.AttemptsMade += item.WorkerRetries
			failCount := item.AttemptsMade
			if failCount > backupMaxFileRetries {
				failCount = backupMaxFileRetries
			}
			errMsg := strings.TrimSpace(task.ErrMsg)
			if errMsg == "" {
				errMsg = "备份上传失败"
			}
			uCtx, uCancel := context.WithTimeout(ctx, 5*time.Second)
			_ = s.eng.st.UpsertBackupState(uCtx, store.BackupState{
				JobID:     item.JobID,
				RelPath:   item.RelPath,
				Size:      item.Size,
				MTime:     item.MTime,
				Hash:      item.Hash,
				SyncedAt:  s.now().Unix(),
				FailCount: failCount,
				LastErr:   errMsg,
			})
			uCancel()

			if item.AttemptsMade < backupMaxFileRetries {
				rCtx, rCancel := context.WithTimeout(ctx, 5*time.Second)
				rErr := s.eng.Resume(rCtx, item.TaskID)
				rCancel()
				if rErr != nil {
					s.removePendingIfSame(item)
				}
			} else {
				s.removePendingIfSame(item)
			}
		}
	}
}

func (s *BackupScheduler) removePendingIfSame(item *pendingBackupUpload) {
	k := pendingKey(item.JobID, item.RelPath)
	s.pendingMu.Lock()
	if cur, ok := s.pending[k]; ok && cur == item {
		delete(s.pending, k)
	}
	s.pendingMu.Unlock()
}

// NotifyBackupChanged 通知内置备份调度器规则已更新。
func (e *Engine) NotifyBackupChanged() {
	if e != nil && e.backupSched != nil {
		e.backupSched.NotifyChanged()
	}
}

// SyncBackupTaskStates 主动将已完成的异步上传备份任务刷新进 backup_state。
func (e *Engine) SyncBackupTaskStates(ctx context.Context) {
	if e != nil && e.backupSched != nil {
		e.backupSched.ReconcilePending(ctx)
	}
}

// BackupScheduler 返回引擎关联的备份与日志清理调度器（供调度管理与测试使用）。
func (e *Engine) BackupScheduler() *BackupScheduler {
	if e == nil {
		return nil
	}
	return e.backupSched
}
