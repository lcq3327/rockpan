package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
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

// ProbesSummaryDTO 汇总全账号健康探针快照与当前激活告警列表。
type ProbesSummaryDTO struct {
	TotalAccounts    int                           `json:"total_accounts"`
	AlertCount       int                           `json:"alert_count"`
	DegradedCount    int                           `json:"degraded_count"`
	NeedReloginCount int                           `json:"need_relogin_count"`
	Items            []driver.ProbeAccountSnapshot `json:"items"`
	Alerts           []driver.ProbeAccountSnapshot `json:"alerts"`
}

func (s *Server) isVaultLocked() bool {
	return s.cfg.Vault != nil && !s.cfg.Vault.IsUnlocked()
}

// SetProbeScheduler 将后台探针调度器挂载到 API 服务，供锁定停止与手动巡检复用。
func (s *Server) SetProbeScheduler(p *driver.ProbeScheduler) {
	s.probeSched = p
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

	if err := s.cfg.Vault.Unlock(vault.Envelope{
		HasMasterPwd: vm.HasMasterPwd,
		WrappedDEK:   vm.WrappedDEK,
		Nonce:        vm.Nonce,
		Salt:         vm.Salt,
	}, string(pwdBytes)); err != nil {
		s.RecordAuditEvent("", "vault", "vault_unlock", "/", 0, errs.ErrPermission, "wrong_master_password")
		writeJSONError(w, http.StatusForbidden, "主密码错误，请重新输入")
		return
	}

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
		oldArg = string(curPwd)
		newArg = string(newPwd)
	case "disable":
		if !vm.HasMasterPwd {
			writeJSON(w, http.StatusOK, s.buildVaultStatus(ctx))
			return
		}
		if len(curPwd) == 0 {
			writeJSONError(w, http.StatusBadRequest, "关闭主密码保护前必须输入当前主密码")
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
			s.RecordAuditEvent("", "vault", "vault_master_password", "/", 0, errs.ErrPermission, "wrong_current_password")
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

	s.RecordAuditEvent("", "vault", "vault_master_password", "/", 0, nil, "action="+action)
	writeJSON(w, http.StatusOK, s.buildVaultStatus(ctx))
}

func (s *Server) handleVaultLock(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	s.vaultOpMu.Lock()
	defer s.vaultOpMu.Unlock()

	if s.cfg.Vault == nil {
		writeJSONError(w, http.StatusInternalServerError, "保险箱服务尚未就绪")
		return
	}
	if s.cfg.Store != nil {
		if vm, err := s.cfg.Store.GetVaultMeta(ctx); err == nil && !vm.HasMasterPwd {
			writeJSONError(w, http.StatusBadRequest, "请先开启主密码双因子保护，再执行手动锁定")
			return
		}
	}

	if s.probeSched != nil {
		s.probeSched.Stop()
	}
	if s.cfg.OnVaultLocked != nil {
		s.cfg.OnVaultLocked(ctx)
	}
	if s.cfg.Platform != nil {
		_ = s.cfg.Platform.UnmountAll(ctx)
	}
	if s.cfg.VFS != nil {
		for _, b := range s.cfg.VFS.ListMounts() {
			s.cfg.VFS.Unmount(b.Mount.VFSPath)
		}
	}
	if s.cfg.DriverMgr != nil && s.cfg.Store != nil {
		if accs, err := s.cfg.Store.ListAccounts(ctx); err == nil {
			for _, a := range accs {
				_ = s.cfg.DriverMgr.CloseAccount(ctx, a.ID)
			}
		}
		for _, peer := range s.loadPairedPeers(ctx) {
			_ = s.cfg.DriverMgr.CloseAccount(ctx, peer.ID)
		}
	}
	s.cfg.Vault.Lock()
	s.RecordAuditEvent("", "vault", "vault_lock", "/", 0, nil, "locked")
	writeJSON(w, http.StatusOK, s.buildVaultStatus(ctx))
}

func (s *Server) activeProbeScheduler() *driver.ProbeScheduler {
	if s.probeSched != nil {
		return s.probeSched
	}
	return driver.NewProbeScheduler(driver.ProbeSchedulerConfig{
		Store:          s.cfg.Store,
		Vault:          s.cfg.Vault,
		Manager:        s.cfg.DriverMgr,
		DisableStagger: true,
		ProbeFunc:      s.ProbeAccount,
		OnAccountEvent: s.HandleProbeEvent,
	})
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
	degradedCount := 0
	needReloginCount := 0
	for _, it := range items {
		if it.AccountStatus == "degraded" {
			degradedCount++
		} else if it.AccountStatus == "need_relogin" {
			needReloginCount++
		}
		if it.AlertActive {
			alerts = append(alerts, it)
		}
	}
	return ProbesSummaryDTO{
		TotalAccounts:    len(items),
		AlertCount:       len(alerts),
		DegradedCount:    degradedCount,
		NeedReloginCount: needReloginCount,
		Items:            items,
		Alerts:           alerts,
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
