package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	stdpath "path"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

type batchRenameRequest struct {
	Paths []string              `json:"paths"`
	Rules []vfs.BatchRenameRule `json:"rules"`
}

func newBatchRenameID(prefix string) string {
	if suf, err := randomHex(6); err == nil && suf != "" {
		return prefix + "-" + suf
	}
	return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
}

func normalizeBatchRenameInputPaths(rawPaths []string) ([]string, int, string) {
	if len(rawPaths) == 0 {
		return nil, http.StatusBadRequest, "请至少选择一个待重命名的文件或文件夹"
	}
	seen := make(map[string]bool, len(rawPaths))
	cleanPaths := make([]string, 0, len(rawPaths))
	for _, raw := range rawPaths {
		if hasDotDotSegment(raw) {
			return nil, http.StatusBadRequest, "禁止云端路径越界访问 (..)"
		}
		rel := normalizeBrowserVFSPath(raw)
		if rel == "/" {
			return nil, http.StatusBadRequest, "不能对网盘根目录执行批量重命名"
		}
		if seen[rel] {
			continue
		}
		seen[rel] = true
		cleanPaths = append(cleanPaths, rel)
	}
	return cleanPaths, 0, ""
}

func (s *Server) collectBatchRenameSiblings(ctx context.Context, mountVFSPath string, relPaths []string) (map[string]map[string]bool, error) {
	siblings := make(map[string]map[string]bool)
	for _, rel := range relPaths {
		parentRel := stdpath.Dir(rel)
		if _, ok := siblings[parentRel]; ok {
			continue
		}
		parentVFS := joinDriveVFSPath(mountVFSPath, parentRel)
		entries, err := s.cfg.VFS.List(ctx, parentVFS)
		if err != nil {
			return nil, err
		}
		names := make(map[string]bool, len(entries))
		for _, ent := range entries {
			names[ent.Name] = true
		}
		siblings[parentRel] = names
	}
	return siblings, nil
}

func isVFSPathUnderMount(fullPath, mountVFSPath string) bool {
	cleanFull := normalizeBrowserVFSPath(fullPath)
	cleanMount := normalizeBrowserVFSPath(mountVFSPath)
	if cleanMount == "/" {
		return false
	}
	return strings.HasPrefix(cleanFull, cleanMount+"/")
}

func (s *Server) executeOrderedRenameSteps(
	ctx context.Context,
	auditCtx context.Context,
	mountVFSPath string,
	batchID string,
	opType string,
	steps []vfs.RenameStep,
) (int, error) {
	tempOrigSrc := make(map[string]string)
	doneCount := 0

	for _, st := range steps {
		fullSrc := joinDriveVFSPath(mountVFSPath, st.SrcPath)
		fullDst := joinDriveVFSPath(mountVFSPath, st.DstPath)

		if st.IsTemp {
			if err := s.cfg.VFS.MoveOrRename(ctx, fullSrc, fullDst); err != nil {
				s.recordVFSOpLog(auditCtx, batchID, opType, fullSrc, fullDst, err, false)
				return doneCount, err
			}
			tempOrigSrc[st.DstPath] = st.SrcPath
			continue
		}

		logicalSrc := st.SrcPath
		if orig, fromTemp := tempOrigSrc[st.SrcPath]; fromTemp {
			logicalSrc = orig
			delete(tempOrigSrc, st.SrcPath)
		}
		fullLogicalSrc := joinDriveVFSPath(mountVFSPath, logicalSrc)

		mvErr := s.cfg.VFS.MoveOrRename(ctx, fullSrc, fullDst)
		s.recordVFSOpLog(auditCtx, batchID, opType, fullLogicalSrc, fullDst, mvErr, false)
		if mvErr != nil {
			return doneCount, mvErr
		}
		doneCount++
	}
	return doneCount, nil
}

func (s *Server) handleBatchRenamePreview(w http.ResponseWriter, r *http.Request, driveID string) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	var req batchRenameRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "批量重命名预览参数格式非法")
		return
	}

	cleanPaths, stCode, errMsg := normalizeBatchRenameInputPaths(req.Paths)
	if errMsg != "" {
		writeJSONError(w, stCode, errMsg)
		return
	}

	binding, _, _, err := s.ensureDriveVFSBinding(ctx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	if permStatus, permCode, reason := s.checkVFSBindingPermission(ctx, binding, "rename"); permStatus != 0 {
		writeJSONErrorWithCode(w, permStatus, permCode, reason)
		return
	}

	// 提前校验规则（含正则语法），避免非法正则还要多走一轮远端列表请求。
	if _, _, ruleErr := vfs.ComputeBatchRenamePlan(nil, nil, req.Rules); ruleErr != nil {
		writeJSONError(w, http.StatusBadRequest, ruleErr.Error())
		return
	}

	siblings, err := s.collectBatchRenameSiblings(ctx, binding.Mount.VFSPath, cleanPaths)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	items, hasConflict, err := vfs.ComputeBatchRenamePlan(cleanPaths, siblings, req.Rules)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items":        items,
		"has_conflict": hasConflict,
	})
}

func (s *Server) handleBatchRenameExecute(w http.ResponseWriter, r *http.Request, driveID string) {
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	var req batchRenameRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "批量重命名执行参数格式非法")
		return
	}

	cleanPaths, stCode, errMsg := normalizeBatchRenameInputPaths(req.Paths)
	if errMsg != "" {
		writeJSONError(w, stCode, errMsg)
		return
	}

	binding, _, _, err := s.ensureDriveVFSBinding(ctx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	if permStatus, permCode, reason := s.checkVFSBindingPermission(ctx, binding, "rename"); permStatus != 0 {
		s.RecordAuditEvent(binding.Mount.AccountID, "drives", "batch_rename", binding.Mount.VFSPath, time.Since(start), errs.ErrPermission, permCode)
		writeJSONErrorWithCode(w, permStatus, permCode, reason)
		return
	}

	if _, _, ruleErr := vfs.ComputeBatchRenamePlan(nil, nil, req.Rules); ruleErr != nil {
		writeJSONError(w, http.StatusBadRequest, ruleErr.Error())
		return
	}

	siblings, err := s.collectBatchRenameSiblings(ctx, binding.Mount.VFSPath, cleanPaths)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	items, hasConflict, err := vfs.ComputeBatchRenamePlan(cleanPaths, siblings, req.Rules)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if hasConflict {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":        "存在文件名冲突或非法字符，严禁静默覆盖，请先调整规则",
			"code":         "conflict",
			"items":        items,
			"has_conflict": true,
		})
		return
	}

	steps := vfs.BuildRenameSteps(items)
	if len(steps) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"batch_id":      "",
			"renamed_count": 0,
		})
		return
	}

	batchID := newBatchRenameID("bren")
	renamedCount, execErr := s.executeOrderedRenameSteps(ctx, r.Context(), binding.Mount.VFSPath, batchID, "batch_rename", steps)
	s.RecordAuditEvent(binding.Mount.AccountID, "drives", "batch_rename", binding.Mount.VFSPath, time.Since(start), execErr, fmt.Sprintf("batch=%s count=%d", batchID, renamedCount))
	if execErr != nil {
		writeJSONError(w, errs.HTTPStatus(execErr), execErr.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"batch_id":      batchID,
		"renamed_count": renamedCount,
	})
}

func (s *Server) handleBatchRenameRollback(w http.ResponseWriter, r *http.Request, driveID string) {
	if s.cfg.VFS == nil || s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统或存储服务尚未初始化")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	var req struct {
		BatchID string `json:"batch_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "批量重命名回滚参数格式非法")
		return
	}
	batchID := strings.TrimSpace(req.BatchID)
	if batchID == "" {
		writeJSONError(w, http.StatusBadRequest, "batch_id 不能为空")
		return
	}

	binding, _, _, err := s.ensureDriveVFSBinding(ctx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	if permStatus, permCode, reason := s.checkVFSBindingPermission(ctx, binding, "rename"); permStatus != 0 {
		s.RecordAuditEvent(binding.Mount.AccountID, "drives", "batch_rename_rollback", binding.Mount.VFSPath, time.Since(start), errs.ErrPermission, permCode)
		writeJSONErrorWithCode(w, permStatus, permCode, reason)
		return
	}

	logs, _, err := s.cfg.Store.ListOpLogs(ctx, store.OpLogFilter{
		BatchID: batchID,
		OpType:  "batch_rename",
		Status:  store.OpLogStatusOK,
		Limit:   200,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(logs) == 0 {
		writeJSONError(w, http.StatusNotFound, "未找到可回滚的批量重命名操作记录")
		return
	}

	mountRoot := binding.Mount.VFSPath
	revItems := make([]vfs.BatchRenamePreviewItem, 0, len(logs))
	allRelPaths := make([]string, 0, len(logs)*2)
	rollbackSrcSet := make(map[string]bool, len(logs))
	seenTargetSet := make(map[string]bool, len(logs))

	for _, entry := range logs {
		if !isVFSPathUnderMount(entry.SrcPath, mountRoot) || !isVFSPathUnderMount(entry.DstPath, mountRoot) {
			writeJSONErrorWithCode(w, http.StatusForbidden, "rollback_mount_mismatch", "回滚记录不属于当前网盘，已拒绝跨盘回滚")
			return
		}
		curSrc := driveRelPathFromVFS(mountRoot, entry.DstPath)
		curDst := driveRelPathFromVFS(mountRoot, entry.SrcPath)
		if curSrc == "/" || curDst == "/" {
			writeJSONError(w, http.StatusBadRequest, "回滚记录包含非法根路径")
			return
		}
		if rollbackSrcSet[curSrc] || seenTargetSet[curDst] {
			writeJSONError(w, http.StatusConflict, "回滚批次中存在重复路径冲突，无法安全恢复")
			return
		}
		rollbackSrcSet[curSrc] = true
		seenTargetSet[curDst] = true
		allRelPaths = append(allRelPaths, curSrc, curDst)
		revItems = append(revItems, vfs.BatchRenamePreviewItem{
			SrcPath: curSrc,
			DstPath: curDst,
			SrcName: stdpath.Base(curSrc),
			DstName: stdpath.Base(curDst),
			Status:  vfs.RenameStatusOK,
		})
	}

	siblings, err := s.collectBatchRenameSiblings(ctx, mountRoot, allRelPaths)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	for _, it := range revItems {
		curSib := siblings[stdpath.Dir(it.SrcPath)]
		if curSib == nil || !curSib[it.SrcName] {
			// 双重 Stat 确认，兼容目录缓存边界情况
			if _, stErr := s.cfg.VFS.Stat(ctx, joinDriveVFSPath(mountRoot, it.SrcPath)); stErr != nil {
				if errors.Is(stErr, errs.ErrNotFound) {
					writeJSONErrorWithCode(w, http.StatusConflict, "rollback_source_missing", "回滚源文件已不存在或已被移动: "+it.SrcPath)
					return
				}
				writeJSONError(w, errs.HTTPStatus(stErr), stErr.Error())
				return
			}
		}
		if it.DstPath == it.SrcPath {
			continue
		}
		// 若原路径现在被回滚集合之外的外部文件占用，严禁覆盖，必须 409 Conflict 阻断。
		if !rollbackSrcSet[it.DstPath] {
			dstSib := siblings[stdpath.Dir(it.DstPath)]
			if dstSib != nil && dstSib[it.DstName] {
				writeJSONErrorWithCode(w, http.StatusConflict, "rollback_conflict", "原路径已被外部新增文件占用，无法安全回滚: "+it.DstPath)
				return
			}
		}
	}

	steps := vfs.BuildRenameSteps(revItems)
	restoredCount, rbErr := s.executeOrderedRenameSteps(ctx, r.Context(), mountRoot, batchID, "batch_rename_rollback", steps)
	s.RecordAuditEvent(binding.Mount.AccountID, "drives", "batch_rename_rollback", mountRoot, time.Since(start), rbErr, fmt.Sprintf("batch=%s restored=%d", batchID, restoredCount))
	if rbErr != nil {
		writeJSONError(w, errs.HTTPStatus(rbErr), rbErr.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"restored_count": restoredCount,
	})
}
