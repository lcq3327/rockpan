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
)

// PrefWorkspaceDefaultLocation 持久化软件启动默认打开目录偏好的 SQLite pref 键名。
const PrefWorkspaceDefaultLocation = "workspace.default_location.v1"

// WorkspaceDefaultLocationDTO 描述软件启动时默认打开的工作区位置（全部网盘根目录或指定网盘/合并池目录）。
type WorkspaceDefaultLocationDTO struct {
	Kind      string `json:"kind"` // "root" | "drive"
	DriveID   string `json:"drive_id,omitempty"`
	Path      string `json:"path,omitempty"`
	UpdatedAt int64  `json:"updated_at,omitempty"`
}

func defaultRootWorkspaceLocation() WorkspaceDefaultLocationDTO {
	return WorkspaceDefaultLocationDTO{Kind: "root"}
}

func (s *Server) loadWorkspaceDefaultLocation(ctx context.Context) WorkspaceDefaultLocationDTO {
	if s.cfg.Store == nil {
		return defaultRootWorkspaceLocation()
	}
	raw, err := s.cfg.Store.GetPref(ctx, PrefWorkspaceDefaultLocation)
	if err != nil {
		return defaultRootWorkspaceLocation()
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultRootWorkspaceLocation()
	}
	var loc WorkspaceDefaultLocationDTO
	if err := json.Unmarshal([]byte(trimmed), &loc); err != nil {
		return defaultRootWorkspaceLocation()
	}
	loc.Kind = strings.ToLower(strings.TrimSpace(loc.Kind))
	loc.DriveID = strings.TrimSpace(loc.DriveID)
	if loc.Kind != "drive" || loc.DriveID == "" || hasDotDotSegment(loc.Path) {
		return defaultRootWorkspaceLocation()
	}
	loc.Path = normalizeBrowserVFSPath(loc.Path)
	return loc
}

func (s *Server) saveWorkspaceDefaultLocation(ctx context.Context, loc WorkspaceDefaultLocationDTO) (WorkspaceDefaultLocationDTO, error) {
	if s.cfg.Store == nil {
		return WorkspaceDefaultLocationDTO{}, errors.New("存储服务未初始化")
	}
	kind := strings.ToLower(strings.TrimSpace(loc.Kind))
	if kind == "" {
		kind = "root"
	}
	if kind != "root" && kind != "drive" {
		return WorkspaceDefaultLocationDTO{}, &apiStatusError{http.StatusBadRequest, "默认打开位置类型仅支持 root 或 drive"}
	}
	out := WorkspaceDefaultLocationDTO{
		Kind:      kind,
		UpdatedAt: time.Now().Unix(),
	}
	if kind == "drive" {
		driveID := strings.TrimSpace(loc.DriveID)
		if driveID == "" {
			return WorkspaceDefaultLocationDTO{}, &apiStatusError{http.StatusBadRequest, "指定默认网盘目录时 drive_id 不能为空"}
		}
		if hasDotDotSegment(loc.Path) {
			return WorkspaceDefaultLocationDTO{}, &apiStatusError{http.StatusBadRequest, "默认打开路径禁止包含越界片段 (..)"}
		}
		out.DriveID = driveID
		out.Path = normalizeBrowserVFSPath(loc.Path)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return WorkspaceDefaultLocationDTO{}, err
	}
	if err := s.cfg.Store.SetPref(ctx, PrefWorkspaceDefaultLocation, string(raw)); err != nil {
		return WorkspaceDefaultLocationDTO{}, err
	}
	return out, nil
}

func (s *Server) clearWorkspaceDefaultLocationIfDrive(ctx context.Context, driveID string) {
	target := strings.TrimSpace(driveID)
	if target == "" || s.cfg.Store == nil {
		return
	}
	cur := s.loadWorkspaceDefaultLocation(ctx)
	if cur.Kind == "drive" && cur.DriveID == target {
		_, _ = s.saveWorkspaceDefaultLocation(ctx, defaultRootWorkspaceLocation())
	}
}

func (s *Server) resolveValidWorkspaceDefaultLocation(ctx context.Context, drives []DriveEntityDTO) WorkspaceDefaultLocationDTO {
	loc := s.loadWorkspaceDefaultLocation(ctx)
	if loc.Kind != "drive" || loc.DriveID == "" {
		return defaultRootWorkspaceLocation()
	}
	for _, d := range drives {
		if d.ID == loc.DriveID {
			return loc
		}
	}
	return defaultRootWorkspaceLocation()
}

func (s *Server) workspaceDefaultDriveExists(ctx context.Context, driveID string) bool {
	if s.cfg.Store == nil {
		return false
	}
	if pool, ok, err := s.tryGetUnionPool(ctx, driveID); err == nil && ok && pool.Enabled {
		return true
	}
	if _, _, err := s.resolveDriveTarget(ctx, driveID); err == nil {
		return true
	}
	return false
}

func (s *Server) handleGetWorkspaceDefaultLocation(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	loc := s.loadWorkspaceDefaultLocation(ctx)
	if loc.Kind == "drive" && !s.workspaceDefaultDriveExists(ctx, loc.DriveID) {
		loc = defaultRootWorkspaceLocation()
	}
	writeJSON(w, http.StatusOK, loc)
}

func (s *Server) handleSaveWorkspaceDefaultLocation(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var req WorkspaceDefaultLocationDTO
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "默认打开目录参数格式非法")
		return
	}
	if strings.EqualFold(strings.TrimSpace(req.Kind), "drive") {
		driveID := strings.TrimSpace(req.DriveID)
		if driveID == "" {
			writeJSONError(w, http.StatusBadRequest, "指定默认网盘目录时 drive_id 不能为空")
			return
		}
		if !s.workspaceDefaultDriveExists(ctx, driveID) {
			writeJSONError(w, errs.HTTPStatus(errs.ErrNotFound), "指定的默认网盘或合并池不存在或已停用")
			return
		}
	}

	saved, err := s.saveWorkspaceDefaultLocation(ctx, req)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}
