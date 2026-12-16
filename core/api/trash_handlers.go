package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

const trashMaxBodyBytes = 64 * 1024

// TrashItemDTO 为前端提供双轨防误删回收站条目展示模型（对齐 ui/src/api/p5.ts）。
type TrashItemDTO struct {
	ID           string `json:"id"`
	AccountID    string `json:"account_id"`
	Track        string `json:"track"`
	IsEncrypted  bool   `json:"is_encrypted"`
	Locked       bool   `json:"locked,omitempty"`
	DisplayName  string `json:"display_name"`
	OrigVFSPath  string `json:"orig_vfs_path"`
	TrashVFSPath string `json:"trash_vfs_path"`
	SizeBytes    int64  `json:"size_bytes"`
	IsDir        bool   `json:"is_dir"`
	DeletedAt    int64  `json:"deleted_at"`
	ExpiresAt    int64  `json:"expires_at"`
}

func (s *Server) trashManager() *vfs.TrashManager {
	return &vfs.TrashManager{
		VFS:   s.cfg.VFS,
		Store: s.cfg.Store,
		Vault: s.cfg.Vault,
	}
}

func toTrashItemDTO(v vfs.TrashItemView) TrashItemDTO {
	return TrashItemDTO{
		ID:           v.ID,
		AccountID:    v.AccountID,
		Track:        v.Track,
		IsEncrypted:  v.IsEncrypted,
		Locked:       v.Locked,
		DisplayName:  v.DisplayName,
		OrigVFSPath:  v.OrigVFSPath,
		TrashVFSPath: v.TrashVFSPath,
		SizeBytes:    v.SizeBytes,
		IsDir:        v.IsDir,
		DeletedAt:    v.DeletedAt,
		ExpiresAt:    v.ExpiresAt,
	}
}

func (s *Server) handleListTrash(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "回收站存储或虚拟文件系统尚未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	accountID := strings.TrimSpace(r.URL.Query().Get("account_id"))
	trackFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("track")))
	if trackFilter != "" && trackFilter != "all" && trackFilter != store.TrashTrackVFSSoft && trackFilter != store.TrashTrackDriverNative {
		writeJSONError(w, http.StatusBadRequest, "track 仅支持 all、vfs_soft 或 driver_native")
		return
	}

	if accountID != "" && s.cfg.DriverMgr != nil {
		_, _, _, _ = s.ensureDriveVFSBinding(ctx, accountID)
	}

	tm := s.trashManager()
	if !s.isVaultLocked() {
		_, _ = tm.PurgeExpired(ctx, time.Now())
	}

	views, err := tm.ListAll(ctx, accountID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	dtos := make([]TrashItemDTO, 0, len(views))
	for _, view := range views {
		if trackFilter != "" && trackFilter != "all" && view.Track != trackFilter {
			continue
		}
		dtos = append(dtos, toTrashItemDTO(view))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items":        dtos,
		"allow_delete": s.isVFSDeleteAllowed(ctx),
	})
}

func (s *Server) handleRestoreTrash(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "回收站服务尚未初始化")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	var req struct {
		IDs        []string `json:"ids"`
		OnConflict string   `json:"on_conflict"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, trashMaxBodyBytes)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "还原请求参数格式非法")
		return
	}
	if len(req.IDs) == 0 {
		writeJSONError(w, http.StatusBadRequest, "请至少选择一个待还原的回收站条目")
		return
	}

	policy, polErr := vfs.NormalizeConflictPolicy(req.OnConflict, vfs.ConflictRename)
	if polErr != nil {
		writeJSONError(w, http.StatusBadRequest, polErr.Error())
		return
	}

	tm := s.trashManager()
	restored := 0
	restoredPaths := make([]string, 0, len(req.IDs))
	for _, rawID := range req.IDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		restoredPath, err := tm.Restore(ctx, id, string(policy))
		if err != nil {
			s.RecordAuditEvent("", "trash", "trash_restore", id, time.Since(start), err, "")
			if errors.Is(err, errs.ErrConflict) {
				writeConflictJSON(w, restoredPath, "")
				return
			}
			writeJSONError(w, errs.HTTPStatus(err), err.Error())
			return
		}
		if restoredPath != "" {
			restored++
			restoredPaths = append(restoredPaths, restoredPath)
		}
	}

	s.RecordAuditEvent("", "trash", "trash_restore", strings.Join(req.IDs, ","), time.Since(start), nil, string(policy))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"restored":       restored,
		"restored_paths": restoredPaths,
	})
}

func (s *Server) handlePurgeTrash(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "回收站服务尚未初始化")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	// 硬性删除门控：彻底清空回收站属于不可逆物理删除，必须先开启全局云端删除保护开关。
	if !s.isVFSDeleteAllowed(ctx) {
		s.RecordAuditEvent("", "trash", "trash_purge", "", time.Since(start), errs.ErrPermission, "delete_gate_disabled")
		writeJSONErrorWithCode(w, http.StatusForbidden, "delete_gate_disabled", "彻底清空回收站属于不可逆操作，请先在「系统设置」开启云端删除保护开关")
		return
	}

	var req struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, trashMaxBodyBytes)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "彻底清空请求参数格式非法")
		return
	}
	if len(req.IDs) == 0 {
		writeJSONError(w, http.StatusBadRequest, "请至少选择一个待彻底删除的回收站条目")
		return
	}

	tm := s.trashManager()
	purged := 0
	for _, rawID := range req.IDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		if err := tm.Purge(ctx, id); err != nil {
			s.RecordAuditEvent("", "trash", "trash_purge", id, time.Since(start), err, "")
			writeJSONError(w, errs.HTTPStatus(err), err.Error())
			return
		}
		purged++
	}

	s.RecordAuditEvent("", "trash", "trash_purge", strings.Join(req.IDs, ","), time.Since(start), nil, "")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"purged": purged,
	})
}
