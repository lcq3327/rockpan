package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

const (
	defaultSyncPairScheduleCron = "*/15 * * * *"
	syncPairExecuteTimeout      = 10 * time.Minute
	syncRequestBodyLimit        = 1 << 20
)

type syncPairLockKey struct {
	srv    *Server
	pairID string
}

// syncPairLocks 使用包级 sync.Map 为同一 Server 下的同一同步规则串行化写入/执行，不修改 Server 结构体。
var syncPairLocks sync.Map

func acquireSyncPairLock(s *Server, pairID string) func() {
	key := syncPairLockKey{
		srv:    s,
		pairID: strings.TrimSpace(pairID),
	}
	actual, _ := syncPairLocks.LoadOrStore(key, &sync.Mutex{})
	mu := actual.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

type syncPairUpsertPayload struct {
	Name           *string `json:"name"`
	LocalDir       *string `json:"local_dir"`
	AccountID      *string `json:"account_id"`
	RemoteDir      *string `json:"remote_dir"`
	DeviceID       *string `json:"device_id"`
	ConflictPolicy *string `json:"conflict_policy"`
	DeletePolicy   *string `json:"delete_policy"`
	IgnoreRules    *string `json:"ignore_rules"`
	ScheduleCron   *string `json:"schedule_cron"`
	WifiOnly       *bool   `json:"wifi_only"`
	Enabled        *bool   `json:"enabled"`
}

type syncResolveConflictPayload struct {
	Choice string `json:"choice"`
}

func decodeSyncJSONBody(r *http.Request, dst any) error {
	if r == nil || r.Body == nil {
		return errors.New("请求体不能为空")
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, syncRequestBodyLimit))
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return errors.New("请求体包含多余 JSON 数据")
	}
	return nil
}

func (s *Server) ensureSyncStoreReady(w http.ResponseWriter) bool {
	if s == nil || s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务尚未初始化")
		return false
	}
	return true
}

func validateSyncLocalDir(raw string) (string, int, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", http.StatusBadRequest, "本地同步目录 local_dir 不能为空"
	}
	cleanLocal, stCode, errMsg := validateAutoRuleLocalSafePath(trimmed)
	if errMsg != "" {
		return "", stCode, errMsg
	}
	if !filepath.IsAbs(cleanLocal) || filepath.Dir(cleanLocal) == cleanLocal {
		return "", http.StatusBadRequest, "本地同步目录必须为非盘符根目录的绝对路径"
	}
	if resolved, err := filepath.EvalSymlinks(cleanLocal); err == nil {
		if fi, stErr := os.Stat(resolved); stErr == nil && !fi.IsDir() {
			return "", http.StatusBadRequest, "本地同步路径必须是文件夹"
		}
	} else if fi, stErr := os.Stat(cleanLocal); stErr == nil && !fi.IsDir() {
		return "", http.StatusBadRequest, "本地同步路径必须是文件夹"
	}
	return cleanLocal, 0, ""
}

func (s *Server) validateSyncRemoteTarget(ctx context.Context, rawAccountID, rawRemoteDir string) (string, string, vfs.MountBinding, error) {
	accountID := strings.TrimSpace(rawAccountID)
	if accountID == "" {
		return "", "", vfs.MountBinding{}, &apiStatusError{http.StatusBadRequest, "请指定目标网盘账号 account_id"}
	}
	remoteTrim := strings.TrimSpace(rawRemoteDir)
	if remoteTrim == "" {
		return "", "", vfs.MountBinding{}, &apiStatusError{http.StatusBadRequest, "远端同步目录 remote_dir 不能为空"}
	}
	if hasDotDotSegment(remoteTrim) {
		return "", "", vfs.MountBinding{}, &apiStatusError{http.StatusBadRequest, "禁止云端同步路径越界访问 (..)"}
	}

	binding, isTempShare, _, bErr := s.ensureDriveVFSBinding(ctx, accountID)
	if bErr != nil {
		return "", "", vfs.MountBinding{}, bErr
	}
	if isTempShare {
		return "", "", vfs.MountBinding{}, &apiStatusError{http.StatusForbidden, "临时分享挂载不支持创建或运行受控双向同步"}
	}

	resolvedRemote, stCode, errMsg := resolveCloudDirWithinMount(s.cfg.VFS, binding.Mount.VFSPath, binding.Mount.AccountID, remoteTrim)
	if errMsg != "" {
		return "", "", vfs.MountBinding{}, &apiStatusError{stCode, errMsg}
	}
	if resolvedRemote == "/" {
		return "", "", vfs.MountBinding{}, &apiStatusError{http.StatusBadRequest, "远端同步目录不能指向虚拟根目录 /"}
	}
	if hasTrashSegmentInVFSPath(resolvedRemote) {
		return "", "", vfs.MountBinding{}, &apiStatusError{http.StatusForbidden, "不能将回收站隐藏目录设为同步路径"}
	}
	if s.cfg.VFS != nil && s.cfg.VFS.IsEncryptedPath(resolvedRemote) {
		return "", "", vfs.MountBinding{}, &apiStatusError{http.StatusForbidden, "受控双向同步严格禁止直接绑定私密保险箱加密作用域"}
	}
	return binding.Mount.AccountID, resolvedRemote, binding, nil
}

func (s *Server) buildSyncEngineConfig(binding vfs.MountBinding) xfer.SyncEngineConfig {
	_ = binding
	return xfer.SyncEngineConfig{
		Store:  s.cfg.Store,
		VFS:    s.cfg.VFS,
		Engine: s.cfg.Xfer,
		Trash:  s.trashManager(),
		DeleteGateAllowed: func(checkCtx context.Context, _ string) bool {
			return s.isVFSDeleteAllowed(checkCtx)
		},
	}
}

func writeSyncEngineError(w http.ResponseWriter, err error) {
	if err == nil {
		return
	}
	var apiErr *apiStatusError
	if errors.As(err, &apiErr) {
		writeAPIStatusError(w, err)
		return
	}
	if errors.Is(err, errs.ErrNotSupported) {
		msg := err.Error()
		if strings.Contains(msg, "尚未初始化") || strings.Contains(msg, "未就绪") {
			writeJSONError(w, http.StatusServiceUnavailable, msg)
			return
		}
		writeJSONError(w, http.StatusBadRequest, msg)
		return
	}
	st := errs.HTTPStatus(err)
	if st == http.StatusOK || st == 0 {
		st = http.StatusInternalServerError
	}
	writeJSONError(w, st, err.Error())
}

func (s *Server) handleListSyncPairs(w http.ResponseWriter, r *http.Request) {
	if !s.ensureSyncStoreReady(w) {
		return
	}
	pairs, err := s.cfg.Store.ListSyncPairs(r.Context())
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if pairs == nil {
		pairs = []store.SyncPair{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"pairs": pairs})
}

func (s *Server) handleCreateSyncPair(w http.ResponseWriter, r *http.Request) {
	if !s.ensureSyncStoreReady(w) {
		return
	}
	start := time.Now()
	var req syncPairUpsertPayload
	if err := decodeSyncJSONBody(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "新建双向同步规则参数格式非法: "+err.Error())
		return
	}

	var name, localDir, accountID, remoteDir, deviceID, conflictPolicy, deletePolicy, ignoreRules, scheduleCron string
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
	}
	if name == "" {
		writeJSONError(w, http.StatusBadRequest, "双向同步规则名称不能为空")
		return
	}
	if req.LocalDir != nil {
		localDir = *req.LocalDir
	}
	cleanLocal, stCode, errMsg := validateSyncLocalDir(localDir)
	if errMsg != "" {
		writeJSONError(w, stCode, errMsg)
		return
	}
	if req.AccountID != nil {
		accountID = strings.TrimSpace(*req.AccountID)
	}
	if req.RemoteDir != nil {
		remoteDir = strings.TrimSpace(*req.RemoteDir)
	}
	resolvedAccountID, resolvedRemoteDir, _, vErr := s.validateSyncRemoteTarget(r.Context(), accountID, remoteDir)
	if vErr != nil {
		writeAPIStatusError(w, vErr)
		return
	}

	if req.DeviceID != nil {
		deviceID = strings.TrimSpace(*req.DeviceID)
	}
	if req.ConflictPolicy != nil {
		conflictPolicy = strings.ToLower(strings.TrimSpace(*req.ConflictPolicy))
	}
	if conflictPolicy == "" {
		conflictPolicy = store.SyncConflictPolicyKeepBoth
	}
	if !store.IsValidSyncConflictPolicy(conflictPolicy) {
		writeJSONError(w, http.StatusBadRequest, "非法的 conflict_policy，仅支持 keep_both、local_wins 或 remote_wins")
		return
	}

	if req.DeletePolicy != nil {
		deletePolicy = strings.ToLower(strings.TrimSpace(*req.DeletePolicy))
	}
	if deletePolicy == "" {
		deletePolicy = store.SyncDeletePolicyTrashOnly
	}
	if !store.IsValidSyncDeletePolicy(deletePolicy) {
		writeJSONError(w, http.StatusBadRequest, "非法的 delete_policy，仅支持 trash_only、propagate_delete 或 never_delete")
		return
	}

	if req.IgnoreRules != nil {
		ignoreRules = *req.IgnoreRules
	}
	if req.ScheduleCron != nil {
		scheduleCron = strings.TrimSpace(*req.ScheduleCron)
	}
	if scheduleCron == "" {
		scheduleCron = defaultSyncPairScheduleCron
	}
	if err := xfer.ValidateCron(scheduleCron); err != nil {
		writeJSONError(w, http.StatusBadRequest, "调度 Cron 表达式非法: "+err.Error())
		return
	}

	wifiOnly := false
	if req.WifiOnly != nil {
		wifiOnly = *req.WifiOnly
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	pair := store.SyncPair{
		Name:           name,
		LocalDir:       cleanLocal,
		AccountID:      resolvedAccountID,
		RemoteDir:      resolvedRemoteDir,
		DeviceID:       deviceID,
		ConflictPolicy: conflictPolicy,
		DeletePolicy:   deletePolicy,
		IgnoreRules:    ignoreRules,
		ScheduleCron:   scheduleCron,
		WifiOnly:       wifiOnly,
		Enabled:        enabled,
	}
	saved, err := s.cfg.Store.SaveSyncPair(r.Context(), pair)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.recordVFSOpLog(r.Context(), "", "sync_pair_create", saved.LocalDir, saved.RemoteDir, nil, false)
	s.RecordAuditEvent(saved.AccountID, "sync", "create_sync_pair", saved.RemoteDir, time.Since(start), nil, saved.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"pair": saved})
}

func (s *Server) handlePatchSyncPair(w http.ResponseWriter, r *http.Request, pairID string) {
	if !s.ensureSyncStoreReady(w) {
		return
	}
	defer acquireSyncPairLock(s, pairID)()

	start := time.Now()
	var req syncPairUpsertPayload
	if err := decodeSyncJSONBody(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "更新双向同步规则参数格式非法: "+err.Error())
		return
	}

	existing, err := s.cfg.Store.GetSyncPair(r.Context(), pairID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if trimmed == "" {
			writeJSONError(w, http.StatusBadRequest, "双向同步规则名称不能为空")
			return
		}
		existing.Name = trimmed
	}
	if req.LocalDir != nil {
		cleanLocal, stCode, errMsg := validateSyncLocalDir(*req.LocalDir)
		if errMsg != "" {
			writeJSONError(w, stCode, errMsg)
			return
		}
		existing.LocalDir = cleanLocal
	}

	remoteChanged := false
	if req.AccountID != nil {
		trimmed := strings.TrimSpace(*req.AccountID)
		if trimmed == "" {
			writeJSONError(w, http.StatusBadRequest, "目标网盘账号 account_id 不能为空")
			return
		}
		existing.AccountID = trimmed
		remoteChanged = true
	}
	if req.RemoteDir != nil {
		trimmed := strings.TrimSpace(*req.RemoteDir)
		if trimmed == "" {
			writeJSONError(w, http.StatusBadRequest, "远端同步目录 remote_dir 不能为空")
			return
		}
		existing.RemoteDir = trimmed
		remoteChanged = true
	}
	if remoteChanged {
		resolvedAccountID, resolvedRemoteDir, _, vErr := s.validateSyncRemoteTarget(r.Context(), existing.AccountID, existing.RemoteDir)
		if vErr != nil {
			writeAPIStatusError(w, vErr)
			return
		}
		existing.AccountID = resolvedAccountID
		existing.RemoteDir = resolvedRemoteDir
	}

	if req.DeviceID != nil {
		existing.DeviceID = strings.TrimSpace(*req.DeviceID)
	}
	if req.ConflictPolicy != nil {
		pol := strings.ToLower(strings.TrimSpace(*req.ConflictPolicy))
		if !store.IsValidSyncConflictPolicy(pol) {
			writeJSONError(w, http.StatusBadRequest, "非法的 conflict_policy，仅支持 keep_both、local_wins 或 remote_wins")
			return
		}
		existing.ConflictPolicy = pol
	}
	if req.DeletePolicy != nil {
		pol := strings.ToLower(strings.TrimSpace(*req.DeletePolicy))
		if !store.IsValidSyncDeletePolicy(pol) {
			writeJSONError(w, http.StatusBadRequest, "非法的 delete_policy，仅支持 trash_only、propagate_delete 或 never_delete")
			return
		}
		existing.DeletePolicy = pol
	}
	if req.IgnoreRules != nil {
		existing.IgnoreRules = *req.IgnoreRules
	}
	if req.ScheduleCron != nil {
		cronExpr := strings.TrimSpace(*req.ScheduleCron)
		if cronExpr == "" {
			cronExpr = defaultSyncPairScheduleCron
		}
		if err := xfer.ValidateCron(cronExpr); err != nil {
			writeJSONError(w, http.StatusBadRequest, "调度 Cron 表达式非法: "+err.Error())
			return
		}
		existing.ScheduleCron = cronExpr
	}
	if req.WifiOnly != nil {
		existing.WifiOnly = *req.WifiOnly
	}
	if req.Enabled != nil {
		existing.Enabled = *req.Enabled
	}

	saved, err := s.cfg.Store.SaveSyncPair(r.Context(), existing)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.recordVFSOpLog(r.Context(), "", "sync_pair_update", saved.LocalDir, saved.RemoteDir, nil, false)
	s.RecordAuditEvent(saved.AccountID, "sync", "update_sync_pair", saved.RemoteDir, time.Since(start), nil, saved.ID)
	writeJSON(w, http.StatusOK, map[string]any{"pair": saved})
}

func (s *Server) handleDeleteSyncPair(w http.ResponseWriter, r *http.Request, pairID string) {
	if !s.ensureSyncStoreReady(w) {
		return
	}
	defer acquireSyncPairLock(s, pairID)()

	start := time.Now()
	existing, err := s.cfg.Store.GetSyncPair(r.Context(), pairID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if err := s.cfg.Store.DeleteSyncPair(r.Context(), pairID); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	s.recordVFSOpLog(r.Context(), "", "sync_pair_delete", existing.LocalDir, existing.RemoteDir, nil, false)
	s.RecordAuditEvent(existing.AccountID, "sync", "delete_sync_pair", existing.RemoteDir, time.Since(start), nil, pairID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) prepareSyncExecution(ctx context.Context, pairID string) (store.SyncPair, xfer.SyncEngineConfig, error) {
	pair, err := s.cfg.Store.GetSyncPair(ctx, pairID)
	if err != nil {
		return store.SyncPair{}, xfer.SyncEngineConfig{}, err
	}
	cleanLocal, stCode, errMsg := validateSyncLocalDir(pair.LocalDir)
	if errMsg != "" {
		return store.SyncPair{}, xfer.SyncEngineConfig{}, &apiStatusError{stCode, errMsg}
	}
	pair.LocalDir = cleanLocal

	resolvedAccountID, resolvedRemoteDir, binding, vErr := s.validateSyncRemoteTarget(ctx, pair.AccountID, pair.RemoteDir)
	if vErr != nil {
		return store.SyncPair{}, xfer.SyncEngineConfig{}, vErr
	}
	pair.AccountID = resolvedAccountID
	pair.RemoteDir = resolvedRemoteDir

	return pair, s.buildSyncEngineConfig(binding), nil
}

func (s *Server) handleDryRunSyncPair(w http.ResponseWriter, r *http.Request, pairID string) {
	if !s.ensureSyncStoreReady(w) {
		return
	}
	defer acquireSyncPairLock(s, pairID)()

	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), syncPairExecuteTimeout)
	defer cancel()

	pair, cfg, err := s.prepareSyncExecution(ctx, pairID)
	if err != nil {
		writeSyncEngineError(w, err)
		return
	}

	report, err := xfer.PlanBidirSync(ctx, cfg, pair)
	if err != nil {
		s.RecordAuditEvent(pair.AccountID, "sync", "dry_run_sync_pair", pair.RemoteDir, time.Since(start), err, "")
		writeSyncEngineError(w, err)
		return
	}

	s.recordVFSOpLog(ctx, "", "sync_dry_run", pair.LocalDir, pair.RemoteDir, nil, report.SkippedNetwork)
	s.RecordAuditEvent(pair.AccountID, "sync", "dry_run_sync_pair", pair.RemoteDir, time.Since(start), nil, report.Summary)
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleRunSyncPair(w http.ResponseWriter, r *http.Request, pairID string) {
	if !s.ensureSyncStoreReady(w) {
		return
	}
	defer acquireSyncPairLock(s, pairID)()

	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), syncPairExecuteTimeout)
	defer cancel()

	pair, cfg, err := s.prepareSyncExecution(ctx, pairID)
	if err != nil {
		writeSyncEngineError(w, err)
		return
	}

	report, err := xfer.ExecuteBidirSync(ctx, cfg, pair)
	if err != nil {
		_ = s.cfg.Store.UpdateSyncPairRunStatus(ctx, pair.ID, time.Now().Unix(), "error", err.Error())
		s.recordVFSOpLog(ctx, "", "sync", pair.LocalDir, pair.RemoteDir, err, false)
		s.RecordAuditEvent(pair.AccountID, "sync", "run_sync_pair", pair.RemoteDir, time.Since(start), err, "")
		writeSyncEngineError(w, err)
		return
	}

	if report.SkippedNetwork || (report.Pushed == 0 && report.Pulled == 0 && report.Trashed == 0 && report.Deleted == 0 && report.Conflicts == 0) {
		s.recordVFSOpLog(ctx, "", "sync", pair.LocalDir, pair.RemoteDir, nil, report.SkippedNetwork)
	}
	s.RecordAuditEvent(pair.AccountID, "sync", "run_sync_pair", pair.RemoteDir, time.Since(start), nil, report.Summary)
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleListSyncConflicts(w http.ResponseWriter, r *http.Request, pairID string) {
	if !s.ensureSyncStoreReady(w) {
		return
	}
	if _, err := s.cfg.Store.GetSyncPair(r.Context(), pairID); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	includeResolved := true
	if rawInc := strings.TrimSpace(r.URL.Query().Get("include_resolved")); rawInc != "" {
		switch strings.ToLower(rawInc) {
		case "0", "false", "no":
			includeResolved = false
		case "1", "true", "yes":
			includeResolved = true
		default:
			writeJSONError(w, http.StatusBadRequest, "include_resolved 参数值非法")
			return
		}
	}

	conflicts, err := s.cfg.Store.ListSyncConflicts(r.Context(), pairID, includeResolved)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if conflicts == nil {
		conflicts = []store.SyncConflict{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"conflicts": conflicts})
}

func (s *Server) handleResolveSyncConflict(w http.ResponseWriter, r *http.Request, pairID, conflictID string) {
	if !s.ensureSyncStoreReady(w) {
		return
	}
	defer acquireSyncPairLock(s, pairID)()

	start := time.Now()
	var req syncResolveConflictPayload
	if err := decodeSyncJSONBody(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "冲突裁决参数格式非法: "+err.Error())
		return
	}
	choice := strings.ToLower(strings.TrimSpace(req.Choice))
	switch choice {
	case "keep_both", "use_local", "use_remote":
	default:
		writeJSONError(w, http.StatusBadRequest, "非法的冲突裁决选项 choice，仅支持 keep_both、use_local 或 use_remote")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), syncPairExecuteTimeout)
	defer cancel()

	pair, err := s.cfg.Store.GetSyncPair(ctx, pairID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	conflict, err := s.cfg.Store.GetSyncConflict(ctx, conflictID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if conflict.PairID != pair.ID {
		writeJSONError(w, http.StatusNotFound, "冲突记录不属于指定双向同步规则")
		return
	}

	cfg := xfer.SyncEngineConfig{Store: s.cfg.Store}
	if choice != "keep_both" {
		preparedPair, engineCfg, prepErr := s.prepareSyncExecution(ctx, pairID)
		if prepErr != nil {
			writeSyncEngineError(w, prepErr)
			return
		}
		pair = preparedPair
		cfg = engineCfg
	}

	updated, err := xfer.ResolveSyncConflictWithChoice(ctx, cfg, pair, conflict, choice)
	if err != nil {
		s.RecordAuditEvent(pair.AccountID, "sync", "resolve_sync_conflict", conflict.RelPath, time.Since(start), err, choice)
		writeSyncEngineError(w, err)
		return
	}

	s.RecordAuditEvent(pair.AccountID, "sync", "resolve_sync_conflict", conflict.RelPath, time.Since(start), nil, choice)
	writeJSON(w, http.StatusOK, map[string]any{"conflict": updated})
}
