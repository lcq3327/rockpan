package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	storageAnalyticsTimeout   = 15 * time.Second
	cleanEmptyDirsTimeout     = 10 * time.Minute
	cleanEmptyDirsMaxBatch    = 500
	cleanEmptyDirsMaxBodySize = 256 * 1024
)

type cryptScopeExclusionRule struct {
	mountVFSPath string
	scopePrefix  string
}

func (s *Server) handleStorageAnalytics(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), storageAnalyticsTimeout)
	defer cancel()

	coldDays := 180
	if rawCold := strings.TrimSpace(r.URL.Query().Get("cold_days")); rawCold != "" {
		parsed, err := strconv.Atoi(rawCold)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "cold_days 参数必须为整数")
			return
		}
		if parsed < 1 {
			parsed = 1
		} else if parsed > 3650 {
			parsed = 3650
		}
		coldDays = parsed
	}

	accountLabels, excludeFn := s.buildStorageAnalyticsIsolation(ctx)
	report, err := s.cfg.Store.ComputeStorageAnalytics(ctx, store.StorageAnalyticsOptions{
		ColdDays:      coldDays,
		TopLimit:      200,
		ColdLimit:     200,
		EmptyDirLimit: 200,
		TopDirLimit:   30,
		AccountLabels: accountLabels,
		ExcludePathFn: excludeFn,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) buildStorageAnalyticsIsolation(ctx context.Context) (map[string]string, func(accountID, vfsPath string) bool) {
	accs, _ := s.cfg.Store.ListAccounts(ctx)
	accountLabels := make(map[string]string, len(accs))
	for _, acc := range accs {
		lbl := strings.TrimSpace(acc.Label)
		if lbl == "" {
			lbl = friendlyDriverTitle(acc.Driver)
		}
		if lbl != "" {
			accountLabels[acc.ID] = lbl
		}
	}

	encryptedAccounts := make(map[string]bool)
	var cryptRules []cryptScopeExclusionRule

	mounts, _ := s.cfg.Store.ListMounts(ctx)
	for _, m := range mounts {
		env, ok := s.loadCryptMountEnvelope(ctx, m.ID)
		if !ok || !env.Enabled {
			continue
		}
		cleanMount := normalizeBrowserVFSPath(m.VFSPath)
		cleanScope, err := vfs.NormalizeCryptScopePrefix(env.ScopePrefix)
		if err != nil || cleanScope == "" {
			if accID := strings.TrimSpace(m.AccountID); accID != "" {
				encryptedAccounts[accID] = true
			}
			cryptRules = append(cryptRules, cryptScopeExclusionRule{
				mountVFSPath: cleanMount,
				scopePrefix:  "",
			})
			continue
		}
		cryptRules = append(cryptRules, cryptScopeExclusionRule{
			mountVFSPath: cleanMount,
			scopePrefix:  cleanScope,
		})
	}

	if s.cfg.VFS != nil {
		for _, b := range s.cfg.VFS.ListMounts() {
			if cd, ok := b.Driver.(*vfs.CryptDriver); ok && cd != nil {
				cleanMount := normalizeBrowserVFSPath(b.Mount.VFSPath)
				if cd.ScopePrefix() == "" {
					if accID := strings.TrimSpace(b.Mount.AccountID); accID != "" {
						encryptedAccounts[accID] = true
					}
					cryptRules = append(cryptRules, cryptScopeExclusionRule{
						mountVFSPath: cleanMount,
						scopePrefix:  "",
					})
				} else {
					cryptRules = append(cryptRules, cryptScopeExclusionRule{
						mountVFSPath: cleanMount,
						scopePrefix:  cd.ScopePrefix(),
					})
				}
			}
		}
	}

	excludeFn := func(accountID, vfsPath string) bool {
		accID := strings.TrimSpace(accountID)
		if accID != "" && encryptedAccounts[accID] {
			return true
		}
		cleanVFS := normalizeBrowserVFSPath(vfsPath)
		if cleanVFS == "/" {
			return false
		}
		if hasCryptArtifactVFSPath(cleanVFS) {
			return true
		}
		if s.cfg.VFS != nil && s.cfg.VFS.IsEncryptedPath(cleanVFS) {
			return true
		}
		for _, rule := range cryptRules {
			if rule.mountVFSPath == "" || rule.mountVFSPath == "/" {
				continue
			}
			if cleanVFS == rule.mountVFSPath || strings.HasPrefix(cleanVFS, rule.mountVFSPath+"/") {
				if rule.scopePrefix == "" {
					return true
				}
				rel := driveRelPathFromVFS(rule.mountVFSPath, cleanVFS)
				if isPathInCryptScope(true, rule.scopePrefix, rel) {
					return true
				}
			}
		}
		return false
	}

	return accountLabels, excludeFn
}

func (s *Server) handleCleanEmptyDirs(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), cleanEmptyDirsTimeout)
	defer cancel()

	var req struct {
		VFSPaths []string `json:"vfs_paths"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, cleanEmptyDirsMaxBodySize)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "清理空目录请求参数格式非法")
		return
	}

	// 硬门控：全局云端删除保护开关未开启时立即返回 403 delete_gate_disabled。
	if !s.isVFSDeleteAllowed(ctx) {
		s.RecordAuditEvent("", "storage", "clean_empty_dirs", "", time.Since(start), errs.ErrPermission, "delete_gate_disabled")
		writeJSONErrorWithCode(w, http.StatusForbidden, "delete_gate_disabled", "清理空目录需要先开启「云端删除保护开关」")
		return
	}

	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	if len(req.VFSPaths) == 0 {
		writeJSONError(w, http.StatusBadRequest, "请至少选择一个待清理的空目录")
		return
	}
	if len(req.VFSPaths) > cleanEmptyDirsMaxBatch {
		writeJSONError(w, http.StatusBadRequest, "单次最多清理 500 个空目录")
		return
	}

	type validatedEmptyDir struct {
		cleanPath string
		binding   vfs.MountBinding
	}

	seen := make(map[string]bool, len(req.VFSPaths))
	targets := make([]validatedEmptyDir, 0, len(req.VFSPaths))

	for _, raw := range req.VFSPaths {
		if hasDotDotSegment(raw) {
			writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
			return
		}
		cleanP := normalizeBrowserVFSPath(raw)
		if cleanP == "/" {
			writeJSONError(w, http.StatusBadRequest, "禁止删除虚拟根目录 (/)")
			return
		}
		if containsTrashPathSegment(cleanP) {
			writeJSONErrorWithCode(w, http.StatusForbidden, "trash_protected", "禁止清理回收站保留目录 (.rockpan_trash)")
			return
		}
		if hasCryptArtifactVFSPath(cleanP) {
			writeJSONErrorWithCode(w, http.StatusForbidden, "encrypted_vault_forbidden", "禁止清理私密保险箱加密目录")
			return
		}
		if seen[cleanP] {
			continue
		}

		binding, _, rErr := s.resolveCleanEmptyDirBinding(ctx, cleanP)
		if rErr != nil {
			writeJSONError(w, errs.HTTPStatus(rErr), rErr.Error())
			return
		}
		if cleanP == binding.Mount.VFSPath {
			writeJSONErrorWithCode(w, http.StatusForbidden, "mount_root_forbidden", "禁止直接删除网盘挂载根目录")
			return
		}
		if s.cfg.VFS.IsEncryptedPath(cleanP) {
			writeJSONErrorWithCode(w, http.StatusForbidden, "encrypted_vault_forbidden", "私密保险箱加密目录禁止通过空间分析清理")
			return
		}
		if binding.Mount.ID != "" {
			if cryptEnv, ok := s.loadCryptMountEnvelope(ctx, binding.Mount.ID); ok && cryptEnv.Enabled {
				rel := driveRelPathFromVFS(binding.Mount.VFSPath, cleanP)
				if isPathInCryptScope(true, cryptEnv.ScopePrefix, rel) {
					writeJSONErrorWithCode(w, http.StatusForbidden, "encrypted_vault_forbidden", "私密保险箱加密目录禁止通过空间分析清理")
					return
				}
			}
		}

		if stCode, errCode, reason := s.checkVFSBindingPermission(ctx, binding, "delete"); stCode != 0 {
			s.RecordAuditEvent(binding.Mount.AccountID, "storage", "clean_empty_dirs", cleanP, time.Since(start), errs.ErrPermission, errCode)
			writeJSONErrorWithCode(w, stCode, errCode, reason)
			return
		}

		seen[cleanP] = true
		targets = append(targets, validatedEmptyDir{
			cleanPath: cleanP,
			binding:   binding,
		})
	}

	// 按路径层级从深到浅排序，确保先删底层空子目录再复核父目录是否已变空。
	sort.Slice(targets, func(i, j int) bool {
		di := strings.Count(targets[i].cleanPath, "/")
		dj := strings.Count(targets[j].cleanPath, "/")
		if di != dj {
			return di > dj
		}
		if len(targets[i].cleanPath) != len(targets[j].cleanPath) {
			return len(targets[i].cleanPath) > len(targets[j].cleanPath)
		}
		return targets[i].cleanPath < targets[j].cleanPath
	})

	bHex, _ := randomHex(4)
	if bHex == "" {
		bHex = strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	batchID := "empty-" + bHex

	deleted := 0
	skipped := 0
	errMsgs := []string{}
	deletedPaths := make(map[string]bool)
	nonEmptyPaths := make(map[string]bool)

	for _, tgt := range targets {
		cleanP := tgt.cleanPath
		// 同时失效目标与父目录的 VFS/驱动缓存，确保 Stat 与 List 均拉取远端真实状态。
		s.cfg.VFS.InvalidatePathWithParent(cleanP)

		statCtx, statCancel := context.WithTimeout(ctx, 20*time.Second)
		ent, stErr := s.cfg.VFS.Stat(statCtx, cleanP)
		statCancel()
		if stErr != nil {
			if errors.Is(stErr, errs.ErrNotFound) {
				skipped++
				deletedPaths[cleanP] = true
				continue
			}
			s.recordVFSOpLog(r.Context(), batchID, "delete", cleanP, "", stErr, false)
			errMsgs = append(errMsgs, cleanP+": "+stErr.Error())
			continue
		}
		if !ent.IsDir {
			skipped++
			nonEmptyPaths[cleanP] = true
			continue
		}

		lsCtx, lsCancel := context.WithTimeout(ctx, vfsMetaOpTimeout)
		children, lsErr := s.cfg.VFS.List(lsCtx, cleanP)
		lsCancel()
		if lsErr != nil {
			s.recordVFSOpLog(r.Context(), batchID, "delete", cleanP, "", lsErr, false)
			errMsgs = append(errMsgs, cleanP+": "+lsErr.Error())
			continue
		}
		if len(children) > 0 {
			skipped++
			nonEmptyPaths[cleanP] = true
			if s.cfg.Store != nil {
				idxCtx, idxCancel := context.WithTimeout(ctx, 2*time.Second)
				_ = s.cfg.VFS.UpsertDirIndexIncremental(idxCtx, s.cfg.Store, cleanP, children)
				idxCancel()
			}
			s.recordVFSOpLog(r.Context(), batchID, "delete", cleanP, "", nil, true)
			continue
		}

		delCtx, delCancel := context.WithTimeout(ctx, vfsMetaOpTimeout)
		delErr := s.cfg.VFS.Remove(delCtx, cleanP)
		delCancel()
		s.RecordAuditEvent(tgt.binding.Mount.AccountID, "storage", "clean_empty_dirs", cleanP, time.Since(start), delErr, batchID)
		s.recordVFSOpLog(r.Context(), batchID, "delete", cleanP, "", delErr, false)
		if delErr != nil {
			errMsgs = append(errMsgs, cleanP+": "+delErr.Error())
			continue
		}

		if s.cfg.Store != nil {
			_, _ = s.cfg.Store.DeleteFileIndexByPrefix(ctx, cleanP)
		}
		deletedPaths[cleanP] = true
		deleted++
	}

	s.pruneEmptyDirScanPaths(deletedPaths, nonEmptyPaths)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       len(errMsgs) == 0,
		"batch_id": batchID,
		"deleted":  deleted,
		"skipped":  skipped,
		"errors":   errMsgs,
	})
}

func (s *Server) resolveCleanEmptyDirBinding(ctx context.Context, cleanP string) (vfs.MountBinding, string, error) {
	binding, cloudPath, err := s.cfg.VFS.Resolve(cleanP)
	if err == nil || !errors.Is(err, errs.ErrNotFound) {
		return binding, cloudPath, err
	}
	if s.cfg.Store == nil || s.cfg.DriverMgr == nil {
		return binding, cloudPath, err
	}
	mounts, mErr := s.cfg.Store.ListMounts(ctx)
	if mErr != nil {
		return binding, cloudPath, err
	}
	for _, m := range mounts {
		mp := normalizeBrowserVFSPath(m.VFSPath)
		if mp == "/" {
			continue
		}
		if cleanP == mp || strings.HasPrefix(cleanP, mp+"/") {
			if _, _, _, bErr := s.ensureDriveVFSBinding(ctx, m.AccountID); bErr == nil {
				return s.cfg.VFS.Resolve(cleanP)
			}
			break
		}
	}
	return binding, cloudPath, err
}

func containsTrashPathSegment(cleanP string) bool {
	return strings.Contains(strings.ToLower(cleanP), ".rockpan_trash")
}

func hasCryptArtifactVFSPath(cleanP string) bool {
	lower := strings.ToLower(cleanP)
	if strings.HasSuffix(lower, ".rpcrypt") {
		return true
	}
	for _, seg := range strings.Split(strings.Trim(cleanP, "/"), "/") {
		trimmed := strings.TrimSpace(seg)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "rp1_") || strings.HasSuffix(strings.ToLower(trimmed), ".rpcrypt") {
			return true
		}
	}
	return false
}
