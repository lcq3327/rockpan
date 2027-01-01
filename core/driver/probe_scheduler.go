package driver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/logx"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

const (
	// DefaultProbeInitialDelay 启动后延迟首轮探活时长，避开开屏抢占用户带宽。
	DefaultProbeInitialDelay = 2 * time.Minute
	// DefaultProbeInterval 后台巡检默认周期（6 小时）。
	DefaultProbeInterval = 6 * time.Hour
	// DefaultProbeStagger 单轮巡检内多账号间错峰间隔。
	DefaultProbeStagger = 1500 * time.Millisecond
	// DefaultProbeTimeout 单账号探活 List("/") 总超时（D-013 元数据 30s 上限）。
	DefaultProbeTimeout = 30 * time.Second
	// DefaultProbeFailThreshold 连续失败达到该次数后触发账号预警。
	DefaultProbeFailThreshold = 3
	// ProbeErrBackupDegraded 标记主驱动异常但已自动切到备用驱动运行。
	ProbeErrBackupDegraded = "backup_degraded"
)

// degradedReporter 通过局部接口检测天翼主备包装器是否处于降级态，避免循环依赖 cloud189 包。
type degradedReporter interface {
	IsDegraded() bool
}

// ProbeAdvice 描述连续异常或切备时面向用户的“三条人话”诊断建议。
type ProbeAdvice struct {
	Title   string   `json:"title"`
	Reasons []string `json:"reasons"`
	Action  string   `json:"action"` // relogin | retry | check_proxy | backup_active | none
}

// ProbeAccountSnapshot 表示单个网盘账号最近一次探活、凭据健康与连续异常状态快照。
type ProbeAccountSnapshot struct {
	AccountID           string      `json:"account_id"`
	Driver              string      `json:"driver"`
	Label               string      `json:"label"`
	PrimaryDriver       string      `json:"primary_driver"`
	BackupDriver        string      `json:"backup_driver"`
	AccountStatus       string      `json:"account_status"`
	ConsecutiveErr      int         `json:"consecutive_failures"`
	AlertActive         bool        `json:"alert_active"`
	BackupActive        bool        `json:"backup_active"`
	LastProbeTS         int64       `json:"last_probe_ts"`
	LastOK              bool        `json:"last_ok"`
	LastLatencyMs       int64       `json:"last_latency_ms"`
	LastErrCode         string      `json:"last_err_code"`
	CredentialHealth    string      `json:"credential_health,omitempty"`
	CredentialMode      string      `json:"credential_mode,omitempty"`
	CredentialUpdatedAt int64       `json:"credential_updated_at,omitempty"`
	CredentialExpiresAt int64       `json:"credential_expires_at,omitempty"`
	CredentialAgeDays   int         `json:"credential_age_days,omitempty"`
	CredentialWarning   string      `json:"credential_warning,omitempty"`
	Advice              ProbeAdvice `json:"advice"`
}

// ProbeSchedulerConfig 配置后台温和错峰探针调度器。
type ProbeSchedulerConfig struct {
	Store             *store.Store
	Vault             *vault.Vault
	Manager           *Manager
	Logger            *slog.Logger
	InitialDelay      time.Duration
	Interval          time.Duration
	Stagger           time.Duration
	DisableStagger    bool
	Timeout           time.Duration
	FailThreshold     int
	AuthFailThreshold int
	NowFn             func() time.Time
	ProbeFunc         func(ctx context.Context, acc store.Account) (backupActive bool, err error)
	OnAccountEvent    func(snap ProbeAccountSnapshot)
}

// ProbeScheduler 负责后台温和巡检各活跃账号连通性，写入 probe_log 并在连续异常时触发预警。
type ProbeScheduler struct {
	cfg    ProbeSchedulerConfig
	logger *slog.Logger
	nowFn  func() time.Time

	lifecycleMu   sync.Mutex
	running       bool
	closed        bool
	pauseDepth    int
	cancel        context.CancelFunc
	loopDone      chan struct{}
	inFlightRuns  int
	inFlightZero  chan struct{}
	nextRunSeq    uint64
	activeCancels map[uint64]context.CancelFunc

	runSemOnce sync.Once
	runSem     chan struct{}

	stateMu   sync.RWMutex
	states    map[string]ProbeAccountSnapshot
	resetDone map[string]bool
}

// NewProbeScheduler 构造后台健康探针调度器。
func NewProbeScheduler(cfg ProbeSchedulerConfig) *ProbeScheduler {
	if cfg.InitialDelay <= 0 {
		cfg.InitialDelay = DefaultProbeInitialDelay
	}
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultProbeInterval
	}
	if cfg.DisableStagger {
		cfg.Stagger = 0
	} else if cfg.Stagger <= 0 {
		cfg.Stagger = DefaultProbeStagger
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultProbeTimeout
	}
	if cfg.FailThreshold <= 0 {
		cfg.FailThreshold = DefaultProbeFailThreshold
	}
	if cfg.AuthFailThreshold <= 0 {
		cfg.AuthFailThreshold = cfg.FailThreshold
	}
	nowFn := cfg.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	logger := cfg.Logger
	if logger == nil {
		logger = logx.NewLogger(nil, slog.LevelInfo)
	}
	s := &ProbeScheduler{
		cfg:           cfg,
		logger:        logger,
		nowFn:         nowFn,
		runSem:        make(chan struct{}, 1),
		activeCancels: make(map[uint64]context.CancelFunc),
		states:        make(map[string]ProbeAccountSnapshot),
		resetDone:     make(map[string]bool),
	}
	if s.cfg.ProbeFunc == nil {
		s.cfg.ProbeFunc = s.defaultProbeAccount
	}
	return s
}

func (s *ProbeScheduler) getRunSem() chan struct{} {
	s.runSemOnce.Do(func() {
		if s.runSem == nil {
			s.runSem = make(chan struct{}, 1)
		}
	})
	return s.runSem
}

func (s *ProbeScheduler) beginRun(ctx context.Context) (context.Context, func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.lifecycleMu.Lock()
	if s.pauseDepth > 0 || s.closed {
		s.lifecycleMu.Unlock()
		return nil, nil, vault.ErrVaultLocked
	}
	runCtx, cancel := context.WithCancel(ctx)
	if s.activeCancels == nil {
		s.activeCancels = make(map[uint64]context.CancelFunc)
	}
	s.nextRunSeq++
	id := s.nextRunSeq
	s.activeCancels[id] = cancel
	if s.inFlightRuns == 0 {
		s.inFlightZero = make(chan struct{})
	}
	s.inFlightRuns++
	s.lifecycleMu.Unlock()

	return runCtx, func() {
		cancel()
		s.lifecycleMu.Lock()
		delete(s.activeCancels, id)
		s.inFlightRuns--
		if s.inFlightRuns == 0 && s.inFlightZero != nil {
			close(s.inFlightZero)
			s.inFlightZero = nil
		}
		s.lifecycleMu.Unlock()
	}, nil
}

func (s *ProbeScheduler) isVaultUnlocked() bool {
	return s.cfg.Vault == nil || s.cfg.Vault.IsUnlocked()
}

// Start 启动后台温和错峰探针协程（幂等；处于暂停屏障或永久关闭态时拒绝启动）。
func (s *ProbeScheduler) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.running || s.pauseDepth > 0 || s.closed {
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.cancel = cancel
	s.loopDone = done
	s.running = true
	go s.loop(runCtx, done)
}

func (s *ProbeScheduler) drainActive(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		s.lifecycleMu.Lock()
		loopCancel := s.cancel
		done := s.loopDone
		zeroCh := s.inFlightZero
		cancels := make([]context.CancelFunc, 0, len(s.activeCancels))
		for _, c := range s.activeCancels {
			if c != nil {
				cancels = append(cancels, c)
			}
		}
		s.lifecycleMu.Unlock()

		if loopCancel != nil {
			loopCancel()
		}
		for _, c := range cancels {
			c()
		}
		if done == nil && zeroCh == nil {
			return nil
		}
		if done != nil {
			select {
			case <-done:
			case <-ctx.Done():
				return ctx.Err()
			}
			continue
		}
		if zeroCh != nil {
			select {
			case <-zeroCh:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

// PauseAndStop 原子开启准入屏障阻止新探活进入，随后取消并有界排空后台循环与在途探活。
// 排空超时/失败时自动解除屏障并返回错误；排空成功后调用方须在锁箱或清理完毕后调用返回的 resume。
func (s *ProbeScheduler) PauseAndStop(ctx context.Context) (func(), error) {
	s.lifecycleMu.Lock()
	s.pauseDepth++
	s.lifecycleMu.Unlock()

	var resumeOnce sync.Once
	resume := func() {
		resumeOnce.Do(func() {
			s.lifecycleMu.Lock()
			if s.pauseDepth > 0 {
				s.pauseDepth--
			}
			s.lifecycleMu.Unlock()
		})
	}

	if err := s.drainActive(ctx); err != nil {
		resume()
		return nil, err
	}
	return resume, nil
}

// MarkClosed 非阻塞标记调度器永久关闭，并立即取消后台循环与全部在途探活（不等待退出）。
// 供上层在持有外层互斥锁（如 probeSchedMu）时瞬间封门，随后在锁外调用 CloseContext 排空等待。
func (s *ProbeScheduler) MarkClosed() {
	if s == nil {
		return
	}
	s.lifecycleMu.Lock()
	s.closed = true
	loopCancel := s.cancel
	cancels := make([]context.CancelFunc, 0, len(s.activeCancels))
	for _, c := range s.activeCancels {
		if c != nil {
			cancels = append(cancels, c)
		}
	}
	s.lifecycleMu.Unlock()

	if loopCancel != nil {
		loopCancel()
	}
	for _, c := range cancels {
		c()
	}
}

// CloseContext 永久关闭探针调度器（拒绝后续所有新探活与后台循环启动）并有界等待既有任务退出。
func (s *ProbeScheduler) CloseContext(ctx context.Context) error {
	s.MarkClosed()
	return s.drainActive(ctx)
}

// StopContext 取消后台探针循环与全部在途手动探活，并在 ctx 期限内有界等待其退出。
// 超时仅返回 ctx.Err()，绝不提前改写 running 状态以便后续继续等待。
func (s *ProbeScheduler) StopContext(ctx context.Context) error {
	return s.drainActive(ctx)
}

// Stop 取消后台探针协程及在途手动探活并等待退出，确保关闭数据库前无残留读写。
func (s *ProbeScheduler) Stop() {
	_ = s.StopContext(context.Background())
}

func (s *ProbeScheduler) loop(ctx context.Context, done chan struct{}) {
	defer func() {
		s.lifecycleMu.Lock()
		if s.loopDone == done {
			s.running = false
			s.cancel = nil
			s.loopDone = nil
		}
		s.lifecycleMu.Unlock()
		close(done)
	}()

	initTimer := time.NewTimer(s.cfg.InitialDelay)
	select {
	case <-ctx.Done():
		initTimer.Stop()
		return
	case <-initTimer.C:
	}

	if s.isVaultUnlocked() {
		_, _ = s.RunNow(ctx)
	}

	ticker := time.NewTicker(s.cfg.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if s.isVaultUnlocked() {
				_, _ = s.RunNow(ctx)
			}
		}
	}
}

// RunNow 立即按错峰顺序对全部非禁用账号执行一轮健康探活。
func (s *ProbeScheduler) RunNow(ctx context.Context) ([]ProbeAccountSnapshot, error) {
	runCtx, finishRun, err := s.beginRun(ctx)
	if err != nil {
		return nil, err
	}
	defer finishRun()

	sem := s.getRunSem()
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-runCtx.Done():
		return nil, runCtx.Err()
	}

	if !s.isVaultUnlocked() {
		return nil, vault.ErrVaultLocked
	}
	if s.cfg.Store == nil {
		return nil, nil
	}

	listCtx, cancel := context.WithTimeout(runCtx, 10*time.Second)
	accounts, err := s.cfg.Store.ListAccounts(listCtx)
	cancel()
	if err != nil {
		return nil, err
	}

	active := make([]store.Account, 0, len(accounts))
	for _, acc := range accounts {
		if acc.Status == "disabled" {
			continue
		}
		active = append(active, acc)
	}

	out := make([]ProbeAccountSnapshot, 0, len(active))
	for i, acc := range active {
		if runCtx.Err() != nil {
			return out, runCtx.Err()
		}
		if i > 0 && s.cfg.Stagger > 0 {
			t := time.NewTimer(s.cfg.Stagger)
			select {
			case <-runCtx.Done():
				t.Stop()
				return out, runCtx.Err()
			case <-t.C:
			}
		}
		snap, pErr := s.probeOne(runCtx, acc)
		if pErr == nil {
			out = append(out, snap)
		}
	}
	return out, nil
}

// RunAccount 对指定单个账号立即执行一次探活并落库更新状态。
func (s *ProbeScheduler) RunAccount(ctx context.Context, accountID string) (ProbeAccountSnapshot, error) {
	runCtx, finishRun, err := s.beginRun(ctx)
	if err != nil {
		return ProbeAccountSnapshot{}, err
	}
	defer finishRun()

	sem := s.getRunSem()
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-runCtx.Done():
		return ProbeAccountSnapshot{}, runCtx.Err()
	}

	if !s.isVaultUnlocked() {
		return ProbeAccountSnapshot{}, vault.ErrVaultLocked
	}
	if s.cfg.Store == nil {
		return ProbeAccountSnapshot{}, errs.WrapWithDetail(errs.ErrNotSupported, "probe", "run", "no_store", "存储层未就绪", nil)
	}

	getCtx, cancel := context.WithTimeout(runCtx, 10*time.Second)
	acc, err := s.cfg.Store.GetAccount(getCtx, accountID)
	cancel()
	if err != nil {
		return ProbeAccountSnapshot{}, err
	}
	return s.probeOne(runCtx, acc)
}

func (s *ProbeScheduler) defaultProbeAccount(ctx context.Context, acc store.Account) (bool, error) {
	if s.cfg.Manager == nil {
		return false, errs.WrapWithDetail(errs.ErrNotSupported, acc.Driver, "probe", "no_manager", "驱动管理器未就绪", nil)
	}
	drv, err := s.cfg.Manager.OpenAccount(ctx, acc.ID)
	if err != nil {
		return false, err
	}
	if _, err := drv.List(ctx, "/"); err != nil {
		return false, err
	}
	if rep, ok := drv.(degradedReporter); ok && rep.IsDegraded() {
		return true, nil
	}
	return false, nil
}

func (s *ProbeScheduler) probeOne(ctx context.Context, acc store.Account) (ProbeAccountSnapshot, error) {
	prevConsec := s.currentConsecutiveFailures(ctx, acc.ID)

	callCtx, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
	start := s.nowFn()
	backupActive, probeErr := s.cfg.ProbeFunc(callCtx, acc)
	latencyMs := s.nowFn().Sub(start).Milliseconds()
	if latencyMs < 0 {
		latencyMs = 0
	}
	cancel()

	// 外层主动取消时不把正常中断记入失败次数或 probe_log。
	if probeErr != nil && errors.Is(probeErr, context.Canceled) && ctx.Err() != nil {
		return ProbeAccountSnapshot{}, ctx.Err()
	}

	nowTS := s.nowFn().Unix()
	errCode := ""
	ok := probeErr == nil
	consecutive := prevConsec
	alertActive := false
	nextStatus := acc.Status
	if nextStatus == "" {
		nextStatus = "ok"
	}

	if ok && !backupActive {
		consecutive = 0
		alertActive = false
		nextStatus = "ok"
	} else if ok && backupActive {
		errCode = ProbeErrBackupDegraded
		consecutive = 0
		alertActive = true
		nextStatus = "degraded"
	} else {
		errCode = errs.Class(probeErr)
		consecutive++
		isAuthErr := errors.Is(probeErr, errs.ErrNeedRelogin) || errors.Is(probeErr, errs.ErrTokenExpired)
		threshold := s.cfg.FailThreshold
		if isAuthErr {
			threshold = s.cfg.AuthFailThreshold
		}
		if consecutive >= threshold {
			alertActive = true
			if isAuthErr {
				nextStatus = "need_relogin"
			} else {
				nextStatus = "degraded"
			}
		}
	}

	logCtx, logCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer logCancel()

	if s.cfg.Store != nil {
		if appendErr := s.cfg.Store.AppendProbeLog(logCtx, store.ProbeLog{
			AccountID: acc.ID,
			TS:        nowTS,
			OK:        ok,
			LatencyMs: latencyMs,
			ErrCode:   errCode,
		}); appendErr != nil {
			s.logger.Error("probe_append_log", logx.OpAttrs(acc.ID, acc.Driver, "probe", "/", time.Duration(latencyMs)*time.Millisecond, appendErr)...)
		}
		if nextStatus != acc.Status {
			if stErr := s.cfg.Store.UpdateAccountStatus(logCtx, acc.ID, nextStatus); stErr == nil {
				acc.Status = nextStatus
			}
		}
	}

	primary := acc.PrimaryDriver
	if primary == "" {
		primary = acc.Driver
	}
	advice := BuildProbeAdvice(errCode, acc.Driver, acc.BackupDriver, backupActive, consecutive)
	snap := ProbeAccountSnapshot{
		AccountID:      acc.ID,
		Driver:         acc.Driver,
		Label:          acc.Label,
		PrimaryDriver:  primary,
		BackupDriver:   acc.BackupDriver,
		AccountStatus:  nextStatus,
		ConsecutiveErr: consecutive,
		AlertActive:    alertActive,
		BackupActive:   backupActive,
		LastProbeTS:    nowTS,
		LastOK:         ok,
		LastLatencyMs:  latencyMs,
		LastErrCode:    errCode,
		Advice:         advice,
	}
	s.enrichCredentialHealth(logCtx, acc, &snap)

	s.stateMu.Lock()
	s.states[acc.ID] = snap
	delete(s.resetDone, acc.ID)
	s.stateMu.Unlock()

	attrs := logx.OpAttrs(acc.ID, acc.Driver, "probe", "/", time.Duration(latencyMs)*time.Millisecond, probeErr)
	attrs = append(attrs,
		slog.Int("consecutive_failures", consecutive),
		slog.Bool("backup_active", backupActive),
	)
	if alertActive {
		s.logger.Warn("account_probe_alert", attrs...)
	} else {
		s.logger.Debug("account_probe", attrs...)
	}

	if s.cfg.OnAccountEvent != nil {
		s.cfg.OnAccountEvent(snap)
	}
	return snap, nil
}

func (s *ProbeScheduler) currentConsecutiveFailures(ctx context.Context, accountID string) int {
	s.stateMu.RLock()
	cached, hasCached := s.states[accountID]
	wasReset := s.resetDone[accountID]
	s.stateMu.RUnlock()

	if hasCached {
		return cached.ConsecutiveErr
	}
	if wasReset || s.cfg.Store == nil {
		return 0
	}
	rows, err := s.cfg.Store.ListRecentProbes(ctx, accountID, 10)
	if err != nil {
		return 0
	}
	return countLeadingFailures(rows)
}

func countLeadingFailures(rows []store.ProbeLog) int {
	n := 0
	for _, r := range rows {
		if r.OK {
			break
		}
		n++
	}
	return n
}

// Snapshot 返回全部账号的最新探活状态快照（重启后可从 probe_log 自动重建历史计数）。
func (s *ProbeScheduler) Snapshot(ctx context.Context) ([]ProbeAccountSnapshot, error) {
	if s.cfg.Store == nil {
		return nil, nil
	}
	accounts, err := s.cfg.Store.ListAccounts(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]ProbeAccountSnapshot, 0, len(accounts))
	for _, acc := range accounts {
		primary := acc.PrimaryDriver
		if primary == "" {
			primary = acc.Driver
		}

		s.stateMu.RLock()
		cached, hasCached := s.states[acc.ID]
		wasReset := s.resetDone[acc.ID]
		s.stateMu.RUnlock()

		if hasCached {
			cached.Driver = acc.Driver
			cached.Label = acc.Label
			cached.PrimaryDriver = primary
			cached.BackupDriver = acc.BackupDriver
			cached.AccountStatus = acc.Status
			s.enrichCredentialHealth(ctx, acc, &cached)
			out = append(out, cached)
			continue
		}

		snap := ProbeAccountSnapshot{
			AccountID:     acc.ID,
			Driver:        acc.Driver,
			Label:         acc.Label,
			PrimaryDriver: primary,
			BackupDriver:  acc.BackupDriver,
			AccountStatus: acc.Status,
			Advice:        BuildProbeAdvice("", acc.Driver, acc.BackupDriver, false, 0),
		}

		if !wasReset {
			rows, pErr := s.cfg.Store.ListRecentProbes(ctx, acc.ID, 10)
			if pErr == nil && len(rows) > 0 {
				latest := rows[0]
				consec := countLeadingFailures(rows)
				// 若账号已被重新登录修复且状态回归 ok，不把历史遗留失败计作当前告警。
				if acc.Status == "ok" && !latest.OK {
					consec = 0
				}
				backupActive := latest.OK && latest.ErrCode == ProbeErrBackupDegraded
				errCode := latest.ErrCode
				if consec == 0 && !backupActive {
					errCode = ""
				}
				isAuthCode := errCode == "need_relogin" || errCode == "token_expired"
				threshold := s.cfg.FailThreshold
				if isAuthCode {
					threshold = s.cfg.AuthFailThreshold
				}
				alertActive := (consec >= threshold) || backupActive
				snap.ConsecutiveErr = consec
				snap.AlertActive = alertActive
				snap.BackupActive = backupActive
				snap.LastProbeTS = latest.TS
				snap.LastOK = latest.OK
				snap.LastLatencyMs = latest.LatencyMs
				snap.LastErrCode = errCode
				snap.Advice = BuildProbeAdvice(errCode, acc.Driver, acc.BackupDriver, backupActive, consec)
			}
		}
		s.enrichCredentialHealth(ctx, acc, &snap)
		out = append(out, snap)
	}
	return out, nil
}

func (s *ProbeScheduler) enrichCredentialHealth(ctx context.Context, acc store.Account, snap *ProbeAccountSnapshot) {
	if snap == nil {
		return
	}
	var rep CredentialHealthReport
	if s.cfg.Store != nil && s.cfg.Vault != nil && s.isVaultUnlocked() {
		if cred, err := s.cfg.Store.GetCredential(ctx, acc.ID); err == nil {
			if plain, oErr := s.cfg.Vault.OpenCredential(acc.ID, cred.Cipher, cred.Nonce); oErr == nil {
				rep = InspectCredentialHealth(acc.Driver, plain, cred.UpdatedAt, s.nowFn())
				vault.WipeBytes(plain)
				snap.CredentialHealth = rep.Health
				snap.CredentialMode = rep.Mode
				snap.CredentialUpdatedAt = rep.UpdatedAt
				snap.CredentialExpiresAt = rep.ExpiresAt
				snap.CredentialAgeDays = rep.AgeDays
				snap.CredentialWarning = rep.Warning
			}
		}
	}
	if snap.AccountStatus == "need_relogin" || snap.LastErrCode == "need_relogin" || snap.LastErrCode == "token_expired" {
		snap.CredentialHealth = CredentialHealthExpired
		if snap.CredentialWarning == "" {
			snap.CredentialWarning = "当前网盘登录凭据已失效，请重新登录"
		}
		rep.Health = CredentialHealthExpired
		rep.Warning = snap.CredentialWarning
	}
	if !snap.AlertActive &&
		(snap.CredentialHealth == CredentialHealthExpiringSoon || snap.CredentialHealth == CredentialHealthExpired) &&
		snap.Advice.Action == "none" {
		snap.Advice = BuildCredentialExpiryAdvice(acc.Driver, rep)
	}
}

// ResetAccount 在账号重新登录或移除后清零内存中的探针告警状态。
func (s *ProbeScheduler) ResetAccount(accountID string) {
	s.stateMu.Lock()
	delete(s.states, accountID)
	s.resetDone[accountID] = true
	s.stateMu.Unlock()
}

// BuildProbeAdvice 根据错误归类生成面向用户的“三条人话”诊断指引与建议动作。
func BuildProbeAdvice(errCode, driverName, backupDriver string, backupActive bool, consecutive int) ProbeAdvice {
	if backupActive || errCode == ProbeErrBackupDegraded {
		bk := backupDriver
		if bk == "" {
			bk = "备用驱动"
		}
		return ProbeAdvice{
			Title: fmt.Sprintf("主驱动异常，已切换至备用通道 (%s)", bk),
			Reasons: []string{
				fmt.Sprintf("怎么了：主驱动 %s 探活失败，系统已自动降级到 %s 维持目录读取。", driverName, bk),
				"影响什么：读取和下载仍可继续，但写入/新建操作可能受限。",
				"建议操作：点击「立即巡检」观察主驱动是否恢复；若持续降级，请重新登录账号。",
			},
			Action: "backup_active",
		}
	}

	if errCode == "" {
		return ProbeAdvice{
			Title:  "账号连接健康",
			Action: "none",
		}
	}

	switch errCode {
	case "need_relogin", "token_expired":
		return ProbeAdvice{
			Title: fmt.Sprintf("登录凭据已失效（连续 %d 次）", consecutive),
			Reasons: []string{
				"怎么了：网盘服务端拒绝了当前令牌或 Cookie（可能已在手机端退出或过期）。",
				"影响什么：依赖该账号的挂载盘符读写与传输队列会被暂停，防止继续触发风控。",
				"建议操作：点击右侧「重新登录」重新扫码或授权即可立即恢复。",
			},
			Action: "relogin",
		}
	case "rate_limited":
		return ProbeAdvice{
			Title: fmt.Sprintf("触发网盘限流保护（连续 %d 次）", consecutive),
			Reasons: []string{
				"怎么了：短时间内请求频次偏高，网盘返回限流响应。",
				"影响什么：RockPan 已自动降频退避，暂缓后台自动巡检以免加重风控。",
				"建议操作：等待数分钟后点击「一键巡检」重试，或暂时调低传输并发数。",
			},
			Action: "retry",
		}
	case "network", "circuit_open":
		if driverName == "GoogleDrive" {
			return ProbeAdvice{
				Title: fmt.Sprintf("跨境网络或代理不可达（连续 %d 次）", consecutive),
				Reasons: []string{
					"怎么了：Google Drive 访问超时或账号独立代理未连通，已触发熔断保护。",
					"影响什么：当前盘符暂时无法浏览最新目录，国内其他网盘不受影响。",
					"建议操作：检查本机代理端口是否开启，随后点击「一键巡检」确认恢复。",
				},
				Action: "check_proxy",
			}
		}
		return ProbeAdvice{
			Title: fmt.Sprintf("网盘网络连线异常（连续 %d 次）", consecutive),
			Reasons: []string{
				"怎么了：连续探测网盘根目录均出现网络超时或上游服务波动。",
				"影响什么：关联盘符的在线读写与后台传输任务可能失败或卡顿。",
				"建议操作：确认本机网络连接正常后点击「一键巡检」重试。",
			},
			Action: "retry",
		}
	default:
		return ProbeAdvice{
			Title: fmt.Sprintf("账号健康检查异常（连续 %d 次）", consecutive),
			Reasons: []string{
				fmt.Sprintf("怎么了：连续 %d 次轻量探活未能成功读取 %s 根目录（错误类：%s）。", consecutive, driverName, errCode),
				"影响什么：该账号关联的挂载目录或备份任务可能暂时不可用。",
				"建议操作：先尝试「一键巡检」复测；若仍报错，请点击「重新登录」刷新会话。",
			},
			Action: "relogin",
		}
	}
}
