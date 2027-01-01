package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/version"
)

// VaultStatusDTO 描述当前保险箱初始化、双因子主密码与解锁状态（绝不包含密码或密文信封）。
type VaultStatusDTO struct {
	Initialized       bool   `json:"initialized"`
	HasMasterPassword bool   `json:"has_master_password"`
	Unlocked          bool   `json:"unlocked"`
	Locked            bool   `json:"locked"`
	UpdatedAt         int64  `json:"updated_at"`
	AppVersion        string `json:"app_version"`
	GitCommit         string `json:"git_commit,omitempty"`
	BuildTime         string `json:"build_time,omitempty"`
}

// StreamHealStatsDTO 汇总传输层、分块直链与 HLS 流媒体的断线自愈统计指标。
type StreamHealStatsDTO struct {
	TransportRetries uint64 `json:"transport_retries"`
	IdleConnResets   uint64 `json:"idle_conn_resets"`
	LinkRefreshes    uint64 `json:"link_refreshes"`
	ChunkRetries     uint64 `json:"chunk_retries"`
	PartialResumes   uint64 `json:"partial_resumes"`
	HLSRetries       uint64 `json:"hls_retries"`
}

// DriveHealResultDTO 描述单盘一键自愈与诊断重连结果（零凭据透出）。
type DriveHealResultDTO struct {
	OK           bool                        `json:"ok"`
	DriveID      string                      `json:"drive_id"`
	NeedRelogin  bool                        `json:"need_relogin"`
	Message      string                      `json:"message"`
	ActionsTaken []string                    `json:"actions_taken"`
	Probe        driver.ProbeAccountSnapshot `json:"probe"`
	StreamHeal   StreamHealStatsDTO          `json:"stream_heal"`
}

// ProbesSummaryDTO 汇总全账号健康探针快照、当前激活告警列表与凭据提前续期预警。
type ProbesSummaryDTO struct {
	TotalAccounts     int                           `json:"total_accounts"`
	AlertCount        int                           `json:"alert_count"`
	DegradedCount     int                           `json:"degraded_count"`
	NeedReloginCount  int                           `json:"need_relogin_count"`
	ExpiringSoonCount int                           `json:"expiring_soon_count"`
	Items             []driver.ProbeAccountSnapshot `json:"items"`
	Alerts            []driver.ProbeAccountSnapshot `json:"alerts"`
	Warnings          []driver.ProbeAccountSnapshot `json:"warnings"`
	StreamHeal        StreamHealStatsDTO            `json:"stream_heal"`
}

const (
	vaultMasterPwdMaxFailures  = 5
	vaultMasterPwdLockDuration = 60 * time.Second
)

// masterPasswordRateLimiter 为主密码解锁/校验/修改/关闭提供线程安全共享失败限流。
type masterPasswordRateLimiter struct {
	mu          sync.Mutex
	failures    int
	lockedUntil time.Time
	nowFn       func() time.Time
}

func newMasterPasswordRateLimiter() *masterPasswordRateLimiter {
	return &masterPasswordRateLimiter{nowFn: time.Now}
}

func (l *masterPasswordRateLimiter) now() time.Time {
	if l.nowFn != nil {
		return l.nowFn()
	}
	return time.Now()
}

func (l *masterPasswordRateLimiter) checkLocked() (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lockedUntil.IsZero() {
		return false, 0
	}
	now := l.now()
	if now.Before(l.lockedUntil) {
		return true, l.lockedUntil.Sub(now)
	}
	l.failures = 0
	l.lockedUntil = time.Time{}
	return false, 0
}

func (l *masterPasswordRateLimiter) recordFailure() (locked bool, failures int, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if !l.lockedUntil.IsZero() && !now.Before(l.lockedUntil) {
		l.failures = 0
		l.lockedUntil = time.Time{}
	}
	l.failures++
	if l.failures >= vaultMasterPwdMaxFailures {
		l.lockedUntil = now.Add(vaultMasterPwdLockDuration)
		return true, l.failures, vaultMasterPwdLockDuration
	}
	return false, l.failures, 0
}

func (l *masterPasswordRateLimiter) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failures = 0
	l.lockedUntil = time.Time{}
}

func (s *Server) masterPasswordLimiterLocked() *masterPasswordRateLimiter {
	if s.vaultPwdLimiter == nil {
		s.vaultPwdLimiter = newMasterPasswordRateLimiter()
	}
	return s.vaultPwdLimiter
}

func writeVaultMasterPwdRateLimited(w http.ResponseWriter, retryAfter time.Duration, msg string) int {
	retrySec := int(math.Ceil(retryAfter.Seconds()))
	if retrySec < 1 {
		retrySec = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(retrySec))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{
		"error":           msg,
		"code":            "rate_limited",
		"retry_after_sec": retrySec,
	})
	return retrySec
}

func (s *Server) isVaultLocked() bool {
	return s.cfg.Vault != nil && !s.cfg.Vault.IsUnlocked()
}

// SetProbeScheduler 将后台探针调度器挂载到 API 服务，供锁定停止与手动巡检复用。
func (s *Server) SetProbeScheduler(p *driver.ProbeScheduler) {
	s.probeSchedMu.Lock()
	defer s.probeSchedMu.Unlock()
	if s.probeClosed {
		if p != nil {
			p.MarkClosed()
		}
		return
	}
	s.probeSched = p
}

func (s *Server) cachedProbeScheduler() *driver.ProbeScheduler {
	s.probeSchedMu.Lock()
	p := s.probeSched
	s.probeSchedMu.Unlock()
	return p
}

func (s *Server) newDefaultProbeSchedulerLocked() *driver.ProbeScheduler {
	return driver.NewProbeScheduler(driver.ProbeSchedulerConfig{
		Store:             s.cfg.Store,
		Vault:             s.cfg.Vault,
		Manager:           s.cfg.DriverMgr,
		DisableStagger:    true,
		AuthFailThreshold: 1,
		ProbeFunc:         s.ProbeAccount,
		OnAccountEvent:    s.HandleProbeEvent,
	})
}

func (s *Server) closeProbeScheduler(ctx context.Context) error {
	s.probeSchedMu.Lock()
	s.probeClosed = true
	if s.probeSched == nil {
		s.probeSched = s.newDefaultProbeSchedulerLocked()
	}
	sched := s.probeSched
	sched.MarkClosed()
	s.probeSchedMu.Unlock()
	return sched.CloseContext(ctx)
}

// ProbeAccount 执行单账号轻量根目录探活，并联动检测天翼主备降级包装器状态。
func (s *Server) ProbeAccount(ctx context.Context, acc store.Account) (bool, error) {
	if s.cfg.DriverMgr == nil {
		return false, errs.WrapWithDetail(errs.ErrNotSupported, acc.Driver, "probe", "no_manager", "驱动管理器未就绪", nil)
	}
	drv, err := s.openAccountWithFallback(ctx, acc)
	if err != nil {
		return false, err
	}
	if _, err := drv.List(ctx, "/"); err != nil {
		return false, err
	}
	if rep, ok := drv.(interface{ IsDegraded() bool }); ok && rep.IsDegraded() {
		return true, nil
	}
	return false, nil
}

// HandleProbeEvent 在探针触发预警或恢复时同步更新内存态账号提示与脱敏诊断环。
func (s *Server) HandleProbeEvent(snap driver.ProbeAccountSnapshot) {
	if snap.AlertActive {
		s.statusNotes.Store(snap.AccountID, snap.Advice.Title)
		s.RecordAuditEvent(snap.AccountID, snap.Driver, "probe_alert", "/", time.Duration(snap.LastLatencyMs)*time.Millisecond, nil, snap.LastErrCode)
		return
	}
	if snap.LastOK {
		s.statusNotes.Delete(snap.AccountID)
	}
}

func (s *Server) buildVaultStatus(ctx context.Context) VaultStatusDTO {
	unlocked := !s.isVaultLocked()
	verInfo := version.Current()
	dto := VaultStatusDTO{
		Initialized: unlocked,
		Unlocked:    unlocked,
		Locked:      !unlocked,
		AppVersion:  verInfo.Version,
		GitCommit:   verInfo.Commit,
		BuildTime:   verInfo.BuildTime,
	}
	if s.cfg.Store != nil {
		if vm, err := s.cfg.Store.GetVaultMeta(ctx); err == nil {
			dto.Initialized = true
			dto.HasMasterPassword = vm.HasMasterPwd
			dto.UpdatedAt = vm.UpdatedAt
		}
	}
	return dto
}

func (s *Server) handleVaultStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, s.buildVaultStatus(ctx))
}

func (s *Server) handleVaultUnlock(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取解锁请求失败")
		return
	}
	defer vault.WipeBytes(rawBody)

	var req struct {
		Password string `json:"password"`
	}
	if err := json.Unmarshal(rawBody, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "解锁请求格式非法")
		return
	}
	pwdBytes := []byte(req.Password)
	defer vault.WipeBytes(pwdBytes)

	s.vaultOpMu.Lock()
	defer s.vaultOpMu.Unlock()

	if s.cfg.Vault == nil || s.cfg.Store == nil {
		writeJSONError(w, http.StatusInternalServerError, "保险箱服务尚未就绪")
		return
	}
	if s.cfg.Vault.IsUnlocked() {
		writeJSON(w, http.StatusOK, s.buildVaultStatus(ctx))
		return
	}

	vm, err := s.cfg.Store.GetVaultMeta(ctx)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), "尚未初始化保险箱信封")
		return
	}

	limiter := s.masterPasswordLimiterLocked()
	if locked, retryAfter := limiter.checkLocked(); locked {
		retrySec := writeVaultMasterPwdRateLimited(w, retryAfter, fmt.Sprintf("主密码连续错误过多，请 %d 秒后再试", max(1, int(math.Ceil(retryAfter.Seconds())))))
		s.RecordAuditEvent("", "vault", "vault_unlock", "/", 0, errs.ErrRateLimited, fmt.Sprintf("rate_limited retry_after=%ds", retrySec))
		return
	}

	if err := s.cfg.Vault.Unlock(vault.Envelope{
		HasMasterPwd: vm.HasMasterPwd,
		WrappedDEK:   vm.WrappedDEK,
		Nonce:        vm.Nonce,
		Salt:         vm.Salt,
	}, string(pwdBytes)); err != nil {
		nowLocked, failCount, retryAfter := limiter.recordFailure()
		if nowLocked {
			retrySec := writeVaultMasterPwdRateLimited(w, retryAfter, fmt.Sprintf("主密码连续错误 %d 次，已临时锁定 %d 秒", failCount, max(1, int(math.Ceil(retryAfter.Seconds())))))
			s.RecordAuditEvent("", "vault", "vault_unlock", "/", 0, errs.ErrRateLimited, fmt.Sprintf("rate_limited failures=%d retry_after=%ds", failCount, retrySec))
			return
		}
		s.RecordAuditEvent("", "vault", "vault_unlock", "/", 0, errs.ErrPermission, fmt.Sprintf("wrong_master_password failures=%d", failCount))
		writeJSONError(w, http.StatusForbidden, "主密码错误，请重新输入")
		return
	}

	limiter.reset()
	s.RecordAuditEvent("", "vault", "vault_unlock", "/", 0, nil, "unlocked")
	s.applyMCPStateFromStore(ctx)
	if s.cfg.OnVaultUnlocked != nil {
		s.cfg.OnVaultUnlocked(ctx)
	}
	writeJSON(w, http.StatusOK, s.buildVaultStatus(ctx))
}

func (s *Server) handleVaultMasterPassword(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取主密码请求失败")
		return
	}
	defer vault.WipeBytes(rawBody)

	var req struct {
		Action          string `json:"action"`
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := json.Unmarshal(rawBody, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "主密码配置参数非法")
		return
	}
	curPwd := []byte(req.CurrentPassword)
	newPwd := []byte(req.NewPassword)
	defer vault.WipeBytes(curPwd)
	defer vault.WipeBytes(newPwd)

	s.vaultOpMu.Lock()
	defer s.vaultOpMu.Unlock()

	if s.cfg.Vault == nil || s.cfg.Store == nil {
		writeJSONError(w, http.StatusInternalServerError, "保险箱服务尚未就绪")
		return
	}
	if !s.cfg.Vault.IsUnlocked() {
		writeJSON(w, http.StatusLocked, map[string]any{
			"error":  "保险箱已锁定，请先输入主密码解锁",
			"code":   "vault_locked",
			"locked": true,
		})
		return
	}

	vm, err := s.cfg.Store.GetVaultMeta(ctx)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), "读取保险箱信封失败")
		return
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		if !vm.HasMasterPwd {
			action = "enable"
		} else if len(newPwd) == 0 {
			action = "disable"
		} else {
			action = "change"
		}
	}

	limiter := s.masterPasswordLimiterLocked()
	var oldArg, newArg string
	switch action {
	case "enable":
		if vm.HasMasterPwd {
			writeJSONError(w, http.StatusBadRequest, "已开启主密码保护，请使用修改或关闭功能")
			return
		}
		if len(newPwd) < 8 {
			writeJSONError(w, http.StatusBadRequest, "主密码长度至少为 8 位")
			return
		}
		oldArg = ""
		newArg = string(newPwd)
	case "change":
		if !vm.HasMasterPwd {
			writeJSONError(w, http.StatusBadRequest, "尚未开启主密码保护，请先开启")
			return
		}
		if len(curPwd) == 0 {
			writeJSONError(w, http.StatusBadRequest, "请输入当前主密码以验证身份")
			return
		}
		if len(newPwd) < 8 {
			writeJSONError(w, http.StatusBadRequest, "新主密码长度至少为 8 位")
			return
		}
		if locked, retryAfter := limiter.checkLocked(); locked {
			retrySec := writeVaultMasterPwdRateLimited(w, retryAfter, fmt.Sprintf("主密码验证失败次数过多，请 %d 秒后再试", max(1, int(math.Ceil(retryAfter.Seconds())))))
			s.RecordAuditEvent("", "vault", "vault_master_password", "/", 0, errs.ErrRateLimited, fmt.Sprintf("action=change rate_limited retry_after=%ds", retrySec))
			return
		}
		oldArg = string(curPwd)
		newArg = string(newPwd)
	case "verify":
		if !vm.HasMasterPwd {
			writeJSONError(w, http.StatusBadRequest, "尚未开启主密码保护")
			return
		}
		if len(curPwd) == 0 {
			writeJSONError(w, http.StatusBadRequest, "请输入当前主密码以验证身份")
			return
		}
		if locked, retryAfter := limiter.checkLocked(); locked {
			retrySec := writeVaultMasterPwdRateLimited(w, retryAfter, fmt.Sprintf("主密码验证失败次数过多，请 %d 秒后再试", max(1, int(math.Ceil(retryAfter.Seconds())))))
			s.RecordAuditEvent("", "vault", "vault_master_password", "/", 0, errs.ErrRateLimited, fmt.Sprintf("action=verify rate_limited retry_after=%ds", retrySec))
			return
		}
		if err := s.cfg.Vault.VerifyMasterPassword(vault.Envelope{
			HasMasterPwd: vm.HasMasterPwd,
			WrappedDEK:   vm.WrappedDEK,
			Nonce:        vm.Nonce,
			Salt:         vm.Salt,
		}, string(curPwd)); err != nil {
			nowLocked, failCount, retryAfter := limiter.recordFailure()
			if nowLocked {
				retrySec := writeVaultMasterPwdRateLimited(w, retryAfter, fmt.Sprintf("主密码连续错误 %d 次，已临时锁定 %d 秒", failCount, max(1, int(math.Ceil(retryAfter.Seconds())))))
				s.RecordAuditEvent("", "vault", "vault_master_password", "/", 0, errs.ErrRateLimited, fmt.Sprintf("action=verify rate_limited failures=%d retry_after=%ds", failCount, retrySec))
				return
			}
			s.RecordAuditEvent("", "vault", "vault_master_password", "/", 0, errs.ErrPermission, fmt.Sprintf("verify_wrong_password failures=%d", failCount))
			writeJSONError(w, http.StatusForbidden, "当前主密码验证失败")
			return
		}
		limiter.reset()
		s.RecordAuditEvent("", "vault", "vault_master_password", "/", 0, nil, "action=verify")
		writeJSON(w, http.StatusOK, s.buildVaultStatus(ctx))
		return
	case "disable":
		if !vm.HasMasterPwd {
			writeJSON(w, http.StatusOK, s.buildVaultStatus(ctx))
			return
		}
		if len(curPwd) == 0 {
			writeJSONError(w, http.StatusBadRequest, "关闭主密码保护前必须输入当前主密码")
			return
		}
		if locked, retryAfter := limiter.checkLocked(); locked {
			retrySec := writeVaultMasterPwdRateLimited(w, retryAfter, fmt.Sprintf("主密码验证失败次数过多，请 %d 秒后再试", max(1, int(math.Ceil(retryAfter.Seconds())))))
			s.RecordAuditEvent("", "vault", "vault_master_password", "/", 0, errs.ErrRateLimited, fmt.Sprintf("action=disable rate_limited retry_after=%ds", retrySec))
			return
		}
		oldArg = string(curPwd)
		newArg = ""
	default:
		writeJSONError(w, http.StatusBadRequest, "不支持的主密码操作类型")
		return
	}

	// O(1) 重封装同一个 DEK，不重加密各账号凭据，也不改数据库 schema。
	nextEnv, err := s.cfg.Vault.ChangeMasterPassword(vault.Envelope{
		HasMasterPwd: vm.HasMasterPwd,
		WrappedDEK:   vm.WrappedDEK,
		Nonce:        vm.Nonce,
		Salt:         vm.Salt,
	}, oldArg, newArg)
	if err != nil {
		if errors.Is(err, vault.ErrWrongMasterPassword) {
			nowLocked, failCount, retryAfter := limiter.recordFailure()
			if nowLocked {
				retrySec := writeVaultMasterPwdRateLimited(w, retryAfter, fmt.Sprintf("主密码连续错误 %d 次，已临时锁定 %d 秒", failCount, max(1, int(math.Ceil(retryAfter.Seconds())))))
				s.RecordAuditEvent("", "vault", "vault_master_password", "/", 0, errs.ErrRateLimited, fmt.Sprintf("action=%s rate_limited failures=%d retry_after=%ds", action, failCount, retrySec))
				return
			}
			s.RecordAuditEvent("", "vault", "vault_master_password", "/", 0, errs.ErrPermission, fmt.Sprintf("wrong_current_password action=%s failures=%d", action, failCount))
			writeJSONError(w, http.StatusForbidden, "当前主密码验证失败")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "重封装保险箱信封失败")
		return
	}

	if err := s.cfg.Store.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: nextEnv.HasMasterPwd,
		WrappedDEK:   nextEnv.WrappedDEK,
		Nonce:        nextEnv.Nonce,
		Salt:         nextEnv.Salt,
	}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	limiter.reset()
	s.RecordAuditEvent("", "vault", "vault_master_password", "/", 0, nil, "action="+action)
	writeJSON(w, http.StatusOK, s.buildVaultStatus(ctx))
}

func (s *Server) handleVaultLock(w http.ResponseWriter, r *http.Request) {
	reqCtx, reqCancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer reqCancel()

	s.vaultOpMu.Lock()
	defer s.vaultOpMu.Unlock()

	if s.cfg.Vault == nil {
		writeJSONError(w, http.StatusInternalServerError, "保险箱服务尚未就绪")
		return
	}
	if s.cfg.Store != nil {
		if vm, err := s.cfg.Store.GetVaultMeta(reqCtx); err == nil && !vm.HasMasterPwd {
			writeJSONError(w, http.StatusBadRequest, "请先开启主密码双因子保护，再执行手动锁定")
			return
		}
	}

	waitTimeout := s.cfg.VaultLockWaitTimeout
	if waitTimeout <= 0 || waitTimeout > 10*time.Second {
		waitTimeout = 10 * time.Second
	}
	if s.cfg.OnVaultLocked != nil {
		waitCtx, waitCancel := context.WithTimeout(r.Context(), waitTimeout)
		err := s.cfg.OnVaultLocked(waitCtx)
		waitCancel()
		if err != nil {
			// 未确认后台自动挂载恢复退出前绝不继续锁箱，避免产生半清理/假锁定竞态。
			writeJSONError(w, http.StatusServiceUnavailable, "后台自动挂载恢复尚未安全退出，已中止锁定，请稍后重试")
			return
		}
	}
	sched := s.activeProbeScheduler()
	probeWaitCtx, probeWaitCancel := context.WithTimeout(r.Context(), waitTimeout)
	resumeProbe, err := sched.PauseAndStop(probeWaitCtx)
	probeWaitCancel()
	if err != nil {
		// 探活任务未在有界时间内退出时中止锁箱，保留解锁态供重试。
		writeJSONError(w, http.StatusServiceUnavailable, "后台健康探活任务尚未安全退出，已中止锁定，请稍后重试")
		return
	}
	defer resumeProbe()

	if s.cfg.DriverMgr != nil {
		endMgrCleanup := s.cfg.DriverMgr.BeginLockCleanup()
		defer endMgrCleanup()
	}

	// 确认恢复与探活均已退出且驱动准入屏障已开启后，改用独立有界上下文完成卸载与账号关闭，防止原请求接近超时导致跳过清理。
	cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cleanCancel()

	var cleanupErrs []error
	if s.cfg.Gateway != nil {
		if err := s.cfg.Gateway.DisableLocalDAV(cleanCtx); err != nil {
			cleanupErrs = append(cleanupErrs, fmt.Errorf("disable_local_dav: %w", err))
		}
		if err := s.cfg.Gateway.DisableLAN(cleanCtx); err != nil {
			cleanupErrs = append(cleanupErrs, fmt.Errorf("disable_lan: %w", err))
		}
	}
	if s.cfg.Platform != nil {
		if err := s.cfg.Platform.UnmountAll(cleanCtx); err != nil {
			cleanupErrs = append(cleanupErrs, fmt.Errorf("unmount_all: %w", err))
		}
	}
	if s.cfg.VFS != nil {
		for _, b := range s.cfg.VFS.ListMounts() {
			s.cfg.VFS.Unmount(b.Mount.VFSPath)
		}
	}
	if s.cfg.DriverMgr != nil {
		seenIDs := make(map[string]struct{})
		closeIDs := make([]string, 0)
		addCloseID := func(id string) {
			id = strings.TrimSpace(id)
			if id == "" {
				return
			}
			if _, exists := seenIDs[id]; exists {
				return
			}
			seenIDs[id] = struct{}{}
			closeIDs = append(closeIDs, id)
		}
		if s.cfg.Store != nil {
			accs, err := s.cfg.Store.ListAccounts(cleanCtx)
			if err != nil {
				// 查询账号失败时不得静默跳过 CloseAccount 并继续擦除 DEK，避免已激活会话滞留内存。
				cleanupErrs = append(cleanupErrs, fmt.Errorf("list_accounts: %w", err))
			} else {
				for _, a := range accs {
					addCloseID(a.ID)
				}
			}
			peers, pErr := s.loadPairedPeersStrict(cleanCtx)
			if pErr != nil {
				cleanupErrs = append(cleanupErrs, fmt.Errorf("load_paired_peers: %w", pErr))
			} else {
				for _, peer := range peers {
					addCloseID(peer.ID)
				}
			}
		}
		for _, activeID := range s.cfg.DriverMgr.ActiveAccountIDs() {
			addCloseID(activeID)
		}
		for _, id := range closeIDs {
			if cErr := s.cfg.DriverMgr.CloseAccount(cleanCtx, id); cErr != nil {
				cleanupErrs = append(cleanupErrs, fmt.Errorf("close_account(%s): %w", id, cErr))
			}
		}
	}
	if err := cleanCtx.Err(); err != nil {
		cleanupErrs = append(cleanupErrs, fmt.Errorf("cleanup_ctx: %w", err))
	}
	if len(cleanupErrs) > 0 {
		joined := errors.Join(cleanupErrs...)
		status := http.StatusInternalServerError
		if cleanCtx.Err() != nil || errors.Is(joined, context.DeadlineExceeded) || errors.Is(joined, context.Canceled) {
			status = http.StatusServiceUnavailable
		}
		writeJSONError(w, status, "锁定前清理资源失败，已中止锁定并保留解锁态，请重试："+vault.Redact(joined.Error()))
		return
	}
	s.cfg.Vault.Lock()
	s.RecordAuditEvent("", "vault", "vault_lock", "/", 0, nil, "locked")
	writeJSON(w, http.StatusOK, s.buildVaultStatus(cleanCtx))
}

func (s *Server) activeProbeScheduler() *driver.ProbeScheduler {
	s.probeSchedMu.Lock()
	defer s.probeSchedMu.Unlock()
	if s.probeSched == nil {
		s.probeSched = s.newDefaultProbeSchedulerLocked()
	}
	if s.probeClosed {
		s.probeSched.MarkClosed()
	}
	return s.probeSched
}

func (s *Server) collectStreamHealStats() StreamHealStatsDTO {
	var out StreamHealStatsDTO
	if s.cfg.DriverMgr != nil {
		ts := s.cfg.DriverMgr.TransportStats()
		out.TransportRetries = ts.Retries
		out.IdleConnResets = ts.IdleResets
	}
	if s.cfg.VFS != nil && s.cfg.VFS.ReadCache() != nil {
		rs := s.cfg.VFS.ReadCache().Stats()
		out.LinkRefreshes = rs.LinkRefreshes
		out.ChunkRetries = rs.ChunkRetries
		out.PartialResumes = rs.PartialResumes
	}
	if s.cfg.Gateway != nil {
		hs := s.cfg.Gateway.HLSCacheStats()
		out.HLSRetries = hs.Retries
	}
	return out
}

func (s *Server) buildProbesSummary(ctx context.Context, sched *driver.ProbeScheduler) (ProbesSummaryDTO, error) {
	items, err := sched.Snapshot(ctx)
	if err != nil {
		return ProbesSummaryDTO{}, err
	}
	if items == nil {
		items = []driver.ProbeAccountSnapshot{}
	}
	alerts := make([]driver.ProbeAccountSnapshot, 0)
	warnings := make([]driver.ProbeAccountSnapshot, 0)
	degradedCount := 0
	needReloginCount := 0
	expiringSoonCount := 0
	for _, it := range items {
		if it.AccountStatus == "degraded" {
			degradedCount++
		} else if it.AccountStatus == "need_relogin" {
			needReloginCount++
		}
		if it.CredentialHealth == driver.CredentialHealthExpiringSoon {
			expiringSoonCount++
		}
		if it.AlertActive {
			alerts = append(alerts, it)
		}
		if it.AlertActive ||
			it.CredentialHealth == driver.CredentialHealthExpiringSoon ||
			it.CredentialHealth == driver.CredentialHealthExpired {
			warnings = append(warnings, it)
		}
	}
	return ProbesSummaryDTO{
		TotalAccounts:     len(items),
		AlertCount:        len(alerts),
		DegradedCount:     degradedCount,
		NeedReloginCount:  needReloginCount,
		ExpiringSoonCount: expiringSoonCount,
		Items:             items,
		Alerts:            alerts,
		Warnings:          warnings,
		StreamHeal:        s.collectStreamHealStats(),
	}, nil
}

func (s *Server) handleProbesSummary(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	sched := s.activeProbeScheduler()
	summary, err := s.buildProbesSummary(ctx, sched)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleProbesRun(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()

	var req struct {
		AccountID string `json:"account_id"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req)
	}

	sched := s.activeProbeScheduler()
	accID := strings.TrimSpace(req.AccountID)
	if accID != "" {
		if _, err := sched.RunAccount(ctx, accID); err != nil {
			writeJSONError(w, errs.HTTPStatus(err), err.Error())
			return
		}
	} else {
		if _, err := sched.RunNow(ctx); err != nil {
			writeJSONError(w, errs.HTTPStatus(err), err.Error())
			return
		}
	}

	summary, err := s.buildProbesSummary(ctx, sched)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

// ProbesSummary 返回当前账号健康探针与凭据预警快照（纯本地读取，不发起外网请求）。
func (s *Server) ProbesSummary(ctx context.Context) (ProbesSummaryDTO, error) {
	if s.isVaultLocked() {
		return ProbesSummaryDTO{}, vault.ErrVaultLocked
	}
	return s.buildProbesSummary(ctx, s.activeProbeScheduler())
}

// HealAllDrives 执行全盘连接池重置、直链缓存失效与一轮健康巡检，供桌面宿主快捷入口复用。
func (s *Server) HealAllDrives(ctx context.Context) (ProbesSummaryDTO, error) {
	return s.healProbes(ctx, "")
}

func (s *Server) healProbes(ctx context.Context, accID string) (ProbesSummaryDTO, error) {
	if s.isVaultLocked() {
		return ProbesSummaryDTO{}, vault.ErrVaultLocked
	}

	if s.cfg.DriverMgr != nil {
		s.cfg.DriverMgr.ResetNetworkState()
	}
	if s.cfg.VFS != nil {
		s.cfg.VFS.InvalidateAllLinks()
	}
	if s.cfg.Gateway != nil {
		s.cfg.Gateway.InvalidatePooledLinks()
	}

	sched := s.activeProbeScheduler()
	accID = strings.TrimSpace(accID)
	if accID != "" {
		if s.cfg.DriverMgr != nil {
			_ = s.cfg.DriverMgr.CloseAccount(ctx, accID)
		}
		if _, err := sched.RunAccount(ctx, accID); err != nil {
			return ProbesSummaryDTO{}, err
		}
	} else {
		if s.cfg.DriverMgr != nil && s.cfg.Store != nil {
			if accs, err := s.cfg.Store.ListAccounts(ctx); err == nil {
				for _, acc := range accs {
					if acc.Status != "ok" && acc.Status != "disabled" {
						_ = s.cfg.DriverMgr.CloseAccount(ctx, acc.ID)
					}
				}
			}
		}
		if _, err := sched.RunNow(ctx); err != nil {
			return ProbesSummaryDTO{}, err
		}
	}

	s.RecordAuditEvent(accID, "probe", "probes_heal", "/", 0, nil, "reset_idle_and_links")
	return s.buildProbesSummary(ctx, sched)
}

func (s *Server) handleProbesHeal(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()

	var req struct {
		AccountID string `json:"account_id"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req)
	}

	summary, err := s.healProbes(ctx, req.AccountID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleHealDrive(w http.ResponseWriter, r *http.Request, driveID string) {
	ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
	defer cancel()

	acc, tempMeta, err := s.resolveDriveTarget(ctx, driveID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	actions := make([]string, 0, 5)
	if s.cfg.DriverMgr != nil {
		s.cfg.DriverMgr.ResetNetworkState()
		actions = append(actions, "已重置底层空闲网络连接池")
	}
	if s.cfg.VFS != nil {
		s.cfg.VFS.InvalidateAllLinks()
	}
	if s.cfg.Gateway != nil {
		s.cfg.Gateway.InvalidatePooledLinks()
	}
	actions = append(actions, "已刷新全盘直链与流媒体缓存")

	if tempMeta != nil {
		writeJSON(w, http.StatusOK, DriveHealResultDTO{
			OK:           true,
			DriveID:      driveID,
			NeedRelogin:  false,
			Message:      "已刷新临时分享挂载直链缓存，请重试访问",
			ActionsTaken: actions,
			StreamHeal:   s.collectStreamHealStats(),
		})
		return
	}

	if s.cfg.DriverMgr != nil {
		_ = s.cfg.DriverMgr.CloseAccount(ctx, acc.ID)
		actions = append(actions, "已重建该网盘驱动会话实例")
	}

	sched := s.activeProbeScheduler()
	snap, runErr := sched.RunAccount(ctx, acc.ID)
	if runErr != nil {
		writeJSONError(w, errs.HTTPStatus(runErr), vault.Redact(runErr.Error()))
		return
	}

	if snap.LastOK && s.cfg.Store != nil {
		if mnts, lErr := s.cfg.Store.ListMounts(ctx); lErr == nil {
			for _, m := range mnts {
				if m.AccountID == acc.ID {
					_ = s.reloadMountBindingIfActive(ctx, m)
				}
			}
		}
		actions = append(actions, "已同步恢复虚拟盘挂载通道")
	}

	needRelogin := snap.AccountStatus == "need_relogin" ||
		snap.LastErrCode == "need_relogin" ||
		snap.LastErrCode == "token_expired" ||
		snap.CredentialHealth == driver.CredentialHealthExpired

	var msg string
	switch {
	case snap.LastOK && snap.CredentialHealth == driver.CredentialHealthExpiringSoon:
		msg = "连接已恢复，但凭据即将到期，建议近期扫码续期"
	case snap.LastOK && snap.BackupActive:
		msg = "主驱动暂不可用，已保持备用通道连通"
	case snap.LastOK:
		msg = "自愈重连成功，网盘读写与直链已恢复正常"
	case needRelogin:
		msg = "登录凭据已失效或过期，无法自动恢复，请重新扫码或授权登录"
	default:
		msg = "已完成连接池重置与直链刷新，但上游网络仍不稳定，请稍后重试"
	}

	s.RecordAuditEvent(acc.ID, acc.Driver, "drive_self_heal", "/", time.Duration(snap.LastLatencyMs)*time.Millisecond, nil, fmt.Sprintf("ok=%t relogin=%t", snap.LastOK, needRelogin))
	writeJSON(w, http.StatusOK, DriveHealResultDTO{
		OK:           snap.LastOK,
		DriveID:      driveID,
		NeedRelogin:  needRelogin,
		Message:      msg,
		ActionsTaken: actions,
		Probe:        snap,
		StreamHeal:   s.collectStreamHealStats(),
	})
}
