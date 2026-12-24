package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

type cryptMigrateRequest struct {
	SourceDriveID string   `json:"source_drive_id"`
	SourcePaths   []string `json:"source_paths"`
	TargetDriveID string   `json:"target_drive_id"`
	TargetDir     string   `json:"target_dir"`
	Direction     string   `json:"direction"` // encrypt_in | decrypt_out
	DeleteSource  bool     `json:"delete_source"`
	OnConflict    string   `json:"on_conflict"` // rename | skip | overwrite
}

func ensureVFSDirChain(ctx context.Context, v *vfs.VFS, mountRoot, relDir string) error {
	cleanRel := normalizeBrowserVFSPath(relDir)
	if cleanRel == "/" {
		return nil
	}
	curRel := ""
	for _, seg := range strings.Split(strings.TrimPrefix(cleanRel, "/"), "/") {
		if seg == "" {
			continue
		}
		curRel += "/" + seg
		curVFS := joinDriveVFSPath(mountRoot, curRel)
		ent, err := v.Stat(ctx, curVFS)
		if err == nil {
			if !ent.IsDir {
				return errs.WrapWithDetail(errs.ErrNotDir, "crypt", "ensure_dir", "target_is_file", "目标路径已存在同名文件: "+curRel, nil)
			}
			continue
		}
		if !errors.Is(err, errs.ErrNotFound) {
			return err
		}
		if mkErr := v.MakeDir(ctx, curVFS); mkErr != nil {
			if stEnt, stErr := v.Stat(ctx, curVFS); stErr == nil {
				if !stEnt.IsDir {
					return errs.WrapWithDetail(errs.ErrNotDir, "crypt", "ensure_dir", "target_is_file", "目标路径已存在同名文件: "+curRel, nil)
				}
				continue
			}
			if !errors.Is(mkErr, errs.ErrAlreadyExists) {
				return mkErr
			}
		}
	}
	return nil
}

func (s *Server) handleCryptMigrate(w http.ResponseWriter, r *http.Request) {
	if s.cfg.VFS == nil || s.cfg.Xfer == nil || s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "传输或虚拟文件系统服务尚未就绪")
		return
	}
	if s.isVaultLocked() {
		writeJSONError(w, http.StatusForbidden, "保险箱处于锁定状态，请先解锁")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	var req cryptMigrateRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "保险箱迁移请求参数格式非法")
		return
	}

	direction := strings.ToLower(strings.TrimSpace(req.Direction))
	if direction != "encrypt_in" && direction != "decrypt_out" {
		writeJSONError(w, http.StatusBadRequest, "direction 仅支持 encrypt_in 或 decrypt_out")
		return
	}
	srcDriveID := strings.TrimSpace(req.SourceDriveID)
	if srcDriveID == "" {
		writeJSONError(w, http.StatusBadRequest, "请指定源网盘 ID")
		return
	}
	dstDriveID := strings.TrimSpace(req.TargetDriveID)
	if dstDriveID == "" {
		dstDriveID = srcDriveID
	}
	if len(req.SourcePaths) == 0 {
		writeJSONError(w, http.StatusBadRequest, "请至少选择一个要迁移的文件或文件夹")
		return
	}
	if hasDotDotSegment(req.TargetDir) {
		writeJSONError(w, http.StatusBadRequest, "目标目录路径包含非法越界段 (..)")
		return
	}
	for _, sp := range req.SourcePaths {
		if hasDotDotSegment(sp) {
			writeJSONError(w, http.StatusBadRequest, "源路径包含非法越界段 (..)")
			return
		}
	}

	allowDelete := s.isVFSDeleteAllowed(ctx)
	if req.DeleteSource && !allowDelete {
		writeJSONErrorWithCode(w, http.StatusForbidden, "delete_gate_disabled", "迁移后删除源文件需要开启「云端删除保护开关」")
		return
	}

	srcBind, _, srcScopePrefix, err := s.ensureDriveVFSBinding(ctx, srcDriveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	dstBind, _, dstScopePrefix, err := s.ensureDriveVFSBinding(ctx, dstDriveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	if dstBind.Mount.ReadOnly {
		writeJSONError(w, http.StatusForbidden, "目标网盘挂载点为只读模式，禁止写入")
		return
	}

	srcCryptEnv, _ := s.loadCryptMountEnvelope(ctx, srcBind.Mount.ID)
	dstCryptEnv, _ := s.loadCryptMountEnvelope(ctx, dstBind.Mount.ID)

	rawTarget := strings.TrimSpace(req.TargetDir)
	var targetRel string
	switch direction {
	case "encrypt_in":
		if !dstCryptEnv.Enabled {
			writeJSONError(w, http.StatusBadRequest, "目标网盘未启用私密保险箱加密，请先在网盘设置中开启私密保险箱")
			return
		}
		if rawTarget == "" {
			if dstScopePrefix != "" {
				targetRel = normalizeBrowserVFSPath(dstScopePrefix)
			} else {
				targetRel = "/"
			}
		} else {
			targetRel = normalizeBrowserVFSPath(rawTarget)
		}
	case "decrypt_out":
		if rawTarget == "" {
			if dstDriveID == srcDriveID {
				targetRel = "/解密导出"
			} else {
				targetRel = "/"
			}
		} else {
			targetRel = normalizeBrowserVFSPath(rawTarget)
		}
	}

	dstVFS := joinDriveVFSPath(dstBind.Mount.VFSPath, targetRel)
	if direction == "encrypt_in" && !s.cfg.VFS.IsEncryptedPath(dstVFS) {
		writeJSONError(w, http.StatusBadRequest, "目标目录不在私密保险箱加密作用域内，请选择加密子目录或整盘加密网盘")
		return
	}
	if direction == "decrypt_out" && s.cfg.VFS.IsEncryptedPath(dstVFS) {
		writeJSONError(w, http.StatusBadRequest, "解密导出目标目录仍处于私密保险箱加密范围内，请选择明文目录或其他非加密网盘")
		return
	}

	cleanDstScope, _ := vfs.NormalizeCryptScopePrefix(dstScopePrefix)
	cleanSrcScope, _ := vfs.NormalizeCryptScopePrefix(srcScopePrefix)

	srcVFSPaths := make([]string, 0, len(req.SourcePaths))
	for _, rawSrc := range req.SourcePaths {
		rel := normalizeBrowserVFSPath(rawSrc)
		if rel == "/" {
			writeJSONError(w, http.StatusBadRequest, "不能直接迁移整个网盘根目录，请选择具体文件或子文件夹")
			return
		}
		fullSrc := joinDriveVFSPath(srcBind.Mount.VFSPath, rel)
		srcEncrypted := s.cfg.VFS.IsEncryptedPath(fullSrc)

		if direction == "encrypt_in" {
			if srcEncrypted {
				writeJSONError(w, http.StatusBadRequest, "所选条目已位于加密保险箱内，无需重复加密迁入: "+rel)
				return
			}
			if srcDriveID == dstDriveID && cleanDstScope != "" && (rel == cleanDstScope || strings.HasPrefix(cleanDstScope, rel+"/")) {
				writeJSONError(w, http.StatusBadRequest, "不能将包含私密保险箱作用域的父目录迁入保险箱自身")
				return
			}
		} else {
			if !srcEncrypted {
				writeJSONError(w, http.StatusBadRequest, "所选条目并非加密数据，无需解密导出: "+rel)
				return
			}
			if req.DeleteSource && srcCryptEnv.Enabled && cleanSrcScope != "" && rel == cleanSrcScope {
				writeJSONError(w, http.StatusBadRequest, "不能删除私密保险箱根目录，请取消「迁移后删除源文件」或仅选择内部具体文件")
				return
			}
		}
		srcVFSPaths = append(srcVFSPaths, fullSrc)
	}

	ensureCtx, ensureCancel := context.WithTimeout(ctx, 20*time.Second)
	defer ensureCancel()
	if err := ensureVFSDirChain(ensureCtx, s.cfg.VFS, dstBind.Mount.VFSPath, targetRel); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	res, err := s.cfg.Xfer.EnqueueCloudBatch(ctx, xfer.CloudBatchOptions{
		SrcPaths:       srcVFSPaths,
		DstDir:         dstVFS,
		Move:           req.DeleteSource,
		ConflictPolicy: strings.TrimSpace(req.OnConflict),
		AllowDelete:    allowDelete,
	})
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	_, _ = s.cfg.VFS.PurgeEncryptedIndex(ctx, s.cfg.Store)
	s.RecordAuditEvent("", "crypt", "crypt_migrate_"+direction, dstVFS, 0, nil, fmt.Sprintf("batch=%s count=%d", res.BatchID, res.EnqueuedCount))

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"direction":       direction,
		"batch_id":        res.BatchID,
		"mode":            res.Mode,
		"conflict_policy": res.ConflictPolicy,
		"source_drive_id": srcDriveID,
		"target_drive_id": dstDriveID,
		"target_dir":      targetRel,
		"enqueued_count":  res.EnqueuedCount,
		"created_dirs":    res.CreatedDirs,
		"skipped_count":   res.SkippedCount,
		"tasks":           res.Tasks,
	})
}
