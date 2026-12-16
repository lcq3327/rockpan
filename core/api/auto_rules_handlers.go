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
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

const (
	autoRuleMaxBodyBytes = 64 * 1024
	autoRuleRunTimeout   = 2 * time.Minute
)

// AutoRuleDTO 为前端与本机 API 暴露的自动化整理规则结构（对齐 ui/src/api/p5.ts）。
type AutoRuleDTO struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	SourceKind      string   `json:"source_kind"`
	SourceAccountID string   `json:"source_account_id"`
	SourceDir       string   `json:"source_dir"`
	TargetAccountID string   `json:"target_account_id"`
	TargetDir       string   `json:"target_dir"`
	Action          string   `json:"action"`
	MatchExts       []string `json:"match_exts"`
	MatchRegex      string   `json:"match_regex"`
	MinBytes        int64    `json:"min_bytes"`
	MaxBytes        int64    `json:"max_bytes"`
	MinAgeSec       int64    `json:"min_age_sec"`
	ScheduleCron    string   `json:"schedule_cron"`
	WifiOnly        bool     `json:"wifi_only"`
	Enabled         bool     `json:"enabled"`
	LastRunAt       int64    `json:"last_run_at"`
	CreatedAt       int64    `json:"created_at,omitempty"`
	UpdatedAt       int64    `json:"updated_at,omitempty"`
}

type autoRuleCreateReq struct {
	Name            string   `json:"name"`
	SourceKind      string   `json:"source_kind"`
	SourceAccountID string   `json:"source_account_id"`
	SourceDir       string   `json:"source_dir"`
	TargetAccountID string   `json:"target_account_id"`
	TargetDir       string   `json:"target_dir"`
	Action          string   `json:"action"`
	MatchExts       []string `json:"match_exts"`
	MatchRegex      string   `json:"match_regex"`
	MinBytes        int64    `json:"min_bytes"`
	MaxBytes        int64    `json:"max_bytes"`
	MinAgeSec       *int64   `json:"min_age_sec"`
	ScheduleCron    string   `json:"schedule_cron"`
	WifiOnly        bool     `json:"wifi_only"`
	Enabled         *bool    `json:"enabled"`
}

type autoRulePatchReq struct {
	Name            *string   `json:"name"`
	SourceKind      *string   `json:"source_kind"`
	SourceAccountID *string   `json:"source_account_id"`
	SourceDir       *string   `json:"source_dir"`
	TargetAccountID *string   `json:"target_account_id"`
	TargetDir       *string   `json:"target_dir"`
	Action          *string   `json:"action"`
	MatchExts       *[]string `json:"match_exts"`
	MatchRegex      *string   `json:"match_regex"`
	MinBytes        *int64    `json:"min_bytes"`
	MaxBytes        *int64    `json:"max_bytes"`
	MinAgeSec       *int64    `json:"min_age_sec"`
	ScheduleCron    *string   `json:"schedule_cron"`
	WifiOnly        *bool     `json:"wifi_only"`
	Enabled         *bool     `json:"enabled"`
}

func normalizeMatchExts(raw []string) ([]string, string) {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		ext := strings.ToLower(strings.TrimSpace(item))
		if ext == "" {
			continue
		}
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		if _, ok := seen[ext]; ok {
			continue
		}
		seen[ext] = struct{}{}
		out = append(out, ext)
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return []string{}, "[]"
	}
	return out, string(encoded)
}

func parseMatchExtJSON(rawJSON string) []string {
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed == "" {
		return []string{}
	}
	var list []string
	if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
		return []string{}
	}
	out, _ := normalizeMatchExts(list)
	return out
}

func toAutoRuleDTO(r store.AutoRule) AutoRuleDTO {
	return AutoRuleDTO{
		ID:              r.ID,
		Name:            r.Name,
		SourceKind:      r.SourceKind,
		SourceAccountID: r.SourceAccountID,
		SourceDir:       r.SourceDir,
		TargetAccountID: r.TargetAccountID,
		TargetDir:       r.TargetDir,
		Action:          r.Action,
		MatchExts:       parseMatchExtJSON(r.MatchExtJSON),
		MatchRegex:      r.MatchRegex,
		MinBytes:        r.MinBytes,
		MaxBytes:        r.MaxBytes,
		MinAgeSec:       r.MinAgeSec,
		ScheduleCron:    r.ScheduleCron,
		WifiOnly:        r.WifiOnly,
		Enabled:         r.Enabled,
		LastRunAt:       r.LastRunAt,
		CreatedAt:       r.CreatedAt,
		UpdatedAt:       r.UpdatedAt,
	}
}

func isForbiddenAutoRuleLocalPath(cleanPath string) bool {
	customKey := cleanCustomVaultKeyPath()
	protectedDirs := protectedRockPanDataDirs()
	if isForbiddenRockPanLocalPathFast(cleanPath, customKey, protectedDirs) {
		return true
	}
	cur := filepath.Clean(cleanPath)
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			return isForbiddenRockPanLocalPathFast(resolved, customKey, protectedDirs)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return false
}

func validateAutoRuleLocalSafePath(rawPath string) (string, int, string) {
	cleanPath, code, errMsg := validateAndCleanLocalPath(rawPath)
	if errMsg != "" {
		return "", code, errMsg
	}
	if isForbiddenAutoRuleLocalPath(cleanPath) {
		return "", http.StatusForbidden, "安全策略拒绝访问 RockPan 自身数据库或保险箱密钥路径"
	}
	return cleanPath, 0, ""
}

func validateAutoRuleLocalSourceDir(rawDir string) (string, int, string) {
	cleanPath, code, errMsg := validateAutoRuleLocalSafePath(rawDir)
	if errMsg != "" {
		return "", code, errMsg
	}
	if resolved, err := filepath.EvalSymlinks(cleanPath); err == nil {
		if fi, stErr := os.Stat(resolved); stErr == nil && !fi.IsDir() {
			return "", http.StatusBadRequest, "本地源路径不是文件夹"
		}
	} else if fi, stErr := os.Stat(cleanPath); stErr == nil && !fi.IsDir() {
		return "", http.StatusBadRequest, "本地源路径不是文件夹"
	}
	return cleanPath, 0, ""
}

func (s *Server) autoRuleLocalPathGuard() func(string) error {
	return func(raw string) error {
		clean, code, errMsg := validateAutoRuleLocalSafePath(raw)
		if errMsg != "" {
			if code == http.StatusForbidden {
				return errs.WrapWithDetail(errs.ErrPermission, "api", "local_guard", "forbidden_local_path", errMsg, nil)
			}
			return errs.WrapWithDetail(errs.ErrNotSupported, "api", "local_guard", "invalid_local_path", errMsg, nil)
		}
		if clean == "" {
			return errs.WrapWithDetail(errs.ErrNotSupported, "api", "local_guard", "empty_local_path", "本地路径不能为空", nil)
		}
		return nil
	}
}

func resolveCloudDirWithinMount(v *vfs.VFS, mountRoot, accountID, rawDir string) (string, int, string) {
	if hasDotDotSegment(rawDir) {
		return "", http.StatusBadRequest, "禁止云端路径越界访问 (..)"
	}
	clean := normalizeBrowserVFSPath(rawDir)
	if clean == "/" {
		return "", http.StatusBadRequest, "不能直接选择虚拟根目录 /，请指定网盘内的具体文件夹"
	}
	if clean == mountRoot || strings.HasPrefix(clean, mountRoot+"/") {
		return clean, 0, ""
	}
	if v != nil {
		if otherBind, _, err := v.Resolve(clean); err == nil && otherBind.Mount.AccountID != accountID {
			return "", http.StatusBadRequest, "所选云端目录不属于指定网盘账号"
		}
	}
	return joinDriveVFSPath(mountRoot, clean), 0, ""
}

func hasTrashSegmentInVFSPath(cleanP string) bool {
	for _, seg := range strings.Split(strings.TrimPrefix(cleanP, "/"), "/") {
		if seg == vfs.TrashDirName {
			return true
		}
	}
	return false
}

func (s *Server) validateAndPrepareAutoRule(ctx context.Context, rule store.AutoRule) (store.AutoRule, int, string, error) {
	rule.Name = strings.TrimSpace(rule.Name)
	rule.SourceKind = strings.ToLower(strings.TrimSpace(rule.SourceKind))
	rule.SourceAccountID = strings.TrimSpace(rule.SourceAccountID)
	rule.SourceDir = strings.TrimSpace(rule.SourceDir)
	rule.TargetAccountID = strings.TrimSpace(rule.TargetAccountID)
	rule.TargetDir = strings.TrimSpace(rule.TargetDir)
	rule.Action = strings.ToLower(strings.TrimSpace(rule.Action))
	rule.MatchRegex = strings.TrimSpace(rule.MatchRegex)
	rule.ScheduleCron = strings.TrimSpace(rule.ScheduleCron)
	if rule.ScheduleCron == "" {
		rule.ScheduleCron = "*/30 * * * *"
	}

	if rule.TargetAccountID == "" {
		return store.AutoRule{}, http.StatusBadRequest, "", errors.New("请选择目标网盘账号")
	}
	dstBind, isTempShare, _, err := s.ensureDriveVFSBinding(ctx, rule.TargetAccountID)
	if err != nil {
		return store.AutoRule{}, 0, "", err
	}
	if isTempShare || dstBind.Mount.ReadOnly {
		return store.AutoRule{}, http.StatusForbidden, "read_only_mount", errors.New("目标网盘为只读或临时分享模式，禁止写入")
	}

	resolvedDst, code, errMsg := resolveCloudDirWithinMount(s.cfg.VFS, dstBind.Mount.VFSPath, dstBind.Mount.AccountID, rule.TargetDir)
	if errMsg != "" {
		return store.AutoRule{}, code, "", errors.New(errMsg)
	}
	if hasTrashSegmentInVFSPath(resolvedDst) {
		return store.AutoRule{}, http.StatusForbidden, "trash_target_forbidden", errors.New("目标目录不能指向回收站保留目录")
	}
	rule.TargetDir = resolvedDst

	if rule.Action == store.AutoRuleActionEncryptIn {
		if s.cfg.VFS == nil || !s.cfg.VFS.IsEncryptedPath(rule.TargetDir) {
			return store.AutoRule{}, http.StatusBadRequest, "target_not_encrypted", errors.New("encrypt_in 规则的目标目录必须处于私密保险箱加密作用域内")
		}
	}

	switch rule.SourceKind {
	case store.AutoRuleSourceLocal:
		cleanLocal, lCode, lMsg := validateAutoRuleLocalSourceDir(rule.SourceDir)
		if lMsg != "" {
			return store.AutoRule{}, lCode, "", errors.New(lMsg)
		}
		rule.SourceDir = cleanLocal
		rule.SourceAccountID = ""
	case store.AutoRuleSourceCloud:
		if hasDotDotSegment(rule.SourceDir) {
			return store.AutoRule{}, http.StatusBadRequest, "", errors.New("禁止云端源路径越界访问 (..)")
		}
		if rule.SourceAccountID == "" && s.cfg.VFS != nil {
			if b, _, rErr := s.cfg.VFS.Resolve(normalizeBrowserVFSPath(rule.SourceDir)); rErr == nil {
				rule.SourceAccountID = b.Mount.AccountID
			}
		}
		if rule.SourceAccountID == "" {
			return store.AutoRule{}, http.StatusBadRequest, "", errors.New("请选择云端源网盘账号")
		}
		srcBind, srcTemp, _, sErr := s.ensureDriveVFSBinding(ctx, rule.SourceAccountID)
		if sErr != nil {
			return store.AutoRule{}, 0, "", sErr
		}
		if rule.Action == store.AutoRuleActionMove && (srcTemp || srcBind.Mount.ReadOnly) {
			return store.AutoRule{}, http.StatusForbidden, "read_only_mount", errors.New("源网盘为只读或临时分享模式，禁止执行 move_to 移动")
		}
		resolvedSrc, sCode, sMsg := resolveCloudDirWithinMount(s.cfg.VFS, srcBind.Mount.VFSPath, srcBind.Mount.AccountID, rule.SourceDir)
		if sMsg != "" {
			return store.AutoRule{}, sCode, "", errors.New(sMsg)
		}
		if hasTrashSegmentInVFSPath(resolvedSrc) {
			return store.AutoRule{}, http.StatusForbidden, "trash_source_forbidden", errors.New("源目录不能指向回收站保留目录")
		}
		rule.SourceDir = resolvedSrc
	default:
		return store.AutoRule{}, http.StatusBadRequest, "", errors.New("source_kind 仅支持 local 或 cloud")
	}

	if err := xfer.ValidateAutoRule(rule); err != nil {
		return store.AutoRule{}, http.StatusBadRequest, "", err
	}
	return rule, 0, "", nil
}

func (s *Server) handleListAutoRules(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	rules, err := s.cfg.Store.ListAutoRules(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	dtos := make([]AutoRuleDTO, 0, len(rules))
	for _, rule := range rules {
		dtos = append(dtos, toAutoRuleDTO(rule))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rules": dtos,
	})
}

func (s *Server) handleCreateAutoRule(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储或虚拟文件系统服务尚未就绪")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	var req autoRuleCreateReq
	if err := json.NewDecoder(io.LimitReader(r.Body, autoRuleMaxBodyBytes)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "自动化规则请求参数格式非法")
		return
	}

	minAge := int64(60)
	if req.MinAgeSec != nil {
		minAge = *req.MinAgeSec
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	_, extJSON := normalizeMatchExts(req.MatchExts)

	candidate := store.AutoRule{
		Name:            req.Name,
		SourceKind:      req.SourceKind,
		SourceAccountID: req.SourceAccountID,
		SourceDir:       req.SourceDir,
		TargetAccountID: req.TargetAccountID,
		TargetDir:       req.TargetDir,
		Action:          req.Action,
		MatchExtJSON:    extJSON,
		MatchRegex:      req.MatchRegex,
		MinBytes:        req.MinBytes,
		MaxBytes:        req.MaxBytes,
		MinAgeSec:       minAge,
		ScheduleCron:    req.ScheduleCron,
		WifiOnly:        req.WifiOnly,
		Enabled:         enabled,
	}

	prepared, status, code, vErr := s.validateAndPrepareAutoRule(ctx, candidate)
	if vErr != nil {
		if status == 0 {
			writeAPIStatusError(w, vErr)
		} else if code != "" {
			writeJSONErrorWithCode(w, status, code, vErr.Error())
		} else {
			writeJSONError(w, status, vErr.Error())
		}
		return
	}

	created, err := s.cfg.Store.CreateAutoRule(ctx, prepared)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.RecordAuditEvent(created.TargetAccountID, "auto_rules", "create", created.ID, 0, nil, created.Action)
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":   true,
		"rule": toAutoRuleDTO(created),
	})
}

func (s *Server) handlePatchAutoRule(w http.ResponseWriter, r *http.Request, ruleID string) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储或虚拟文件系统服务尚未就绪")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	existing, err := s.cfg.Store.GetAutoRule(ctx, ruleID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	var req autoRulePatchReq
	if err := json.NewDecoder(io.LimitReader(r.Body, autoRuleMaxBodyBytes)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "更新自动化规则参数格式非法")
		return
	}

	if req.Name != nil {
		existing.Name = *req.Name
	}
	if req.SourceKind != nil {
		existing.SourceKind = *req.SourceKind
	}
	if req.SourceAccountID != nil {
		existing.SourceAccountID = *req.SourceAccountID
	}
	if req.SourceDir != nil {
		existing.SourceDir = *req.SourceDir
	}
	if req.TargetAccountID != nil {
		existing.TargetAccountID = *req.TargetAccountID
	}
	if req.TargetDir != nil {
		existing.TargetDir = *req.TargetDir
	}
	if req.Action != nil {
		existing.Action = *req.Action
	}
	if req.MatchExts != nil {
		_, existing.MatchExtJSON = normalizeMatchExts(*req.MatchExts)
	}
	if req.MatchRegex != nil {
		existing.MatchRegex = *req.MatchRegex
	}
	if req.MinBytes != nil {
		existing.MinBytes = *req.MinBytes
	}
	if req.MaxBytes != nil {
		existing.MaxBytes = *req.MaxBytes
	}
	if req.MinAgeSec != nil {
		existing.MinAgeSec = *req.MinAgeSec
	}
	if req.ScheduleCron != nil {
		existing.ScheduleCron = *req.ScheduleCron
	}
	if req.WifiOnly != nil {
		existing.WifiOnly = *req.WifiOnly
	}
	if req.Enabled != nil {
		existing.Enabled = *req.Enabled
	}

	prepared, status, code, vErr := s.validateAndPrepareAutoRule(ctx, existing)
	if vErr != nil {
		if status == 0 {
			writeAPIStatusError(w, vErr)
		} else if code != "" {
			writeJSONErrorWithCode(w, status, code, vErr.Error())
		} else {
			writeJSONError(w, status, vErr.Error())
		}
		return
	}

	updated, err := s.cfg.Store.UpdateAutoRule(ctx, prepared)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	s.RecordAuditEvent(updated.TargetAccountID, "auto_rules", "patch", updated.ID, 0, nil, updated.Action)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"rule": toAutoRuleDTO(updated),
	})
}

func (s *Server) handleDeleteAutoRule(w http.ResponseWriter, r *http.Request, ruleID string) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	if err := s.cfg.Store.DeleteAutoRule(ctx, ruleID); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	s.RecordAuditEvent("", "auto_rules", "delete", ruleID, 0, nil, "")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"id": ruleID,
	})
}

func (s *Server) handleDryRunAutoRule(w http.ResponseWriter, r *http.Request, ruleID string) {
	s.executeAutoRuleEndpoint(w, r, ruleID, true)
}

func (s *Server) handleRunAutoRule(w http.ResponseWriter, r *http.Request, ruleID string) {
	s.executeAutoRuleEndpoint(w, r, ruleID, false)
}

func (s *Server) executeAutoRuleEndpoint(w http.ResponseWriter, r *http.Request, ruleID string, dryRun bool) {
	if s.cfg.Store == nil || s.cfg.VFS == nil || s.cfg.Xfer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "自动化规则执行服务尚未就绪")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), autoRuleRunTimeout)
	defer cancel()

	rule, err := s.cfg.Store.GetAutoRule(ctx, ruleID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	if rule.TargetAccountID != "" {
		if _, _, _, bErr := s.ensureDriveVFSBinding(ctx, rule.TargetAccountID); bErr != nil {
			writeAPIStatusError(w, bErr)
			return
		}
	}
	if rule.SourceKind == store.AutoRuleSourceCloud && rule.SourceAccountID != "" {
		if _, _, _, bErr := s.ensureDriveVFSBinding(ctx, rule.SourceAccountID); bErr != nil {
			writeAPIStatusError(w, bErr)
			return
		}
	}

	allowDelete := s.isVFSDeleteAllowed(ctx)
	res, err := xfer.EvaluateAutoRule(ctx, s.cfg.Xfer, rule, xfer.AutoRuleExecOptions{
		DryRun:         dryRun,
		AllowDelete:    allowDelete,
		LocalPathGuard: s.autoRuleLocalPathGuard(),
	})

	opName := "run"
	if dryRun {
		opName = "dry_run"
	}
	s.RecordAuditEvent(rule.TargetAccountID, "auto_rules", opName, rule.ID, time.Since(start), err, "")
	if err != nil {
		if errors.Is(err, errs.ErrPermission) && strings.Contains(err.Error(), "云端删除保护开关") {
			writeJSONErrorWithCode(w, http.StatusForbidden, "delete_gate_disabled", err.Error())
			return
		}
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}
