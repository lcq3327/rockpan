package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	stdpath "path"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

const (
	// PrefQuickAccessFavorites 为 SQLite pref 表中持久化的跨盘收藏夹键名。
	PrefQuickAccessFavorites = "workspace.favorites.v1"
	// PrefQuickAccessRecents 为 SQLite pref 表中持久化的跨盘最近访问键名。
	PrefQuickAccessRecents = "workspace.recents.v1"

	maxQuickAccessFavorites = 50
	maxQuickAccessRecents   = 20
	quickAccessMaxBodyBytes = 64 * 1024
)

// QuickAccessItem 表示持久化存储的跨盘收藏或最近访问条目（仅含相对路径，不含凭据或内部 vfs_path）。
type QuickAccessItem struct {
	DriveID      string `json:"drive_id"`
	Path         string `json:"path"`
	Name         string `json:"name"`
	IsDir        bool   `json:"is_dir"`
	Category     string `json:"category,omitempty"`
	Size         int64  `json:"size,omitempty"`
	InCryptScope bool   `json:"in_crypt_scope,omitempty"`
	Timestamp    int64  `json:"timestamp"`
}

// QuickAccessItemDTO 为附加了网盘实时状态与显示名称的前端展示模型。
type QuickAccessItemDTO struct {
	QuickAccessItem
	DriveName   string `json:"drive_name"`
	DriveTitle  string `json:"drive_title"`
	DriveLetter string `json:"drive_letter,omitempty"`
	Mounted     bool   `json:"mounted"`
	IsTempShare bool   `json:"is_temp_share,omitempty"`
}

// QuickAccessUpsertRequest 描述添加收藏或记录最近访问的请求体。
type QuickAccessUpsertRequest struct {
	DriveID      string `json:"drive_id"`
	Path         string `json:"path"`
	Name         string `json:"name"`
	IsDir        bool   `json:"is_dir"`
	Category     string `json:"category"`
	Size         int64  `json:"size"`
	InCryptScope bool   `json:"in_crypt_scope"`
}

type quickAccessDriveMeta struct {
	Name        string
	Title       string
	Letter      string
	Mounted     bool
	IsTempShare bool
}

func (s *Server) loadQuickAccessList(ctx context.Context, prefKey string) ([]QuickAccessItem, error) {
	if s.cfg.Store == nil {
		return nil, nil
	}
	raw, err := s.cfg.Store.GetPref(ctx, prefKey)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	var items []QuickAccessItem
	if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
		// 若历史偏好数据损坏则回退为空列表，避免阻塞整个工作区加载。
		return nil, nil
	}
	return items, nil
}

func (s *Server) saveQuickAccessList(ctx context.Context, prefKey string, items []QuickAccessItem) error {
	if items == nil {
		items = []QuickAccessItem{}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return s.cfg.Store.SetPref(ctx, prefKey, string(raw))
}

func sanitizeQuickAccessRequest(req QuickAccessUpsertRequest) (QuickAccessItem, int, string) {
	driveID := strings.TrimSpace(req.DriveID)
	if driveID == "" {
		return QuickAccessItem{}, http.StatusBadRequest, "drive_id 不能为空"
	}
	if hasDotDotSegment(req.Path) {
		return QuickAccessItem{}, http.StatusBadRequest, "禁止云端路径越界访问 (..)"
	}
	cleanPath := normalizeBrowserVFSPath(req.Path)
	name := strings.TrimSpace(req.Name)
	if name == "" && cleanPath != "/" {
		name = stdpath.Base(cleanPath)
	}
	size := req.Size
	if size < 0 {
		size = 0
	}
	return QuickAccessItem{
		DriveID:      driveID,
		Path:         cleanPath,
		Name:         name,
		IsDir:        req.IsDir,
		Category:     strings.TrimSpace(req.Category),
		Size:         size,
		InCryptScope: req.InCryptScope,
		Timestamp:    time.Now().Unix(),
	}, 0, ""
}

func upsertQuickAccessItem(list []QuickAccessItem, item QuickAccessItem, maxLen int) []QuickAccessItem {
	out := make([]QuickAccessItem, 0, len(list)+1)
	out = append(out, item)
	for _, existing := range list {
		if existing.DriveID == item.DriveID && normalizeBrowserVFSPath(existing.Path) == item.Path {
			continue
		}
		out = append(out, existing)
		if maxLen > 0 && len(out) >= maxLen {
			break
		}
	}
	return out
}

func removeQuickAccessItem(list []QuickAccessItem, driveID, relPath string) []QuickAccessItem {
	cleanPath := normalizeBrowserVFSPath(relPath)
	out := make([]QuickAccessItem, 0, len(list))
	for _, existing := range list {
		if existing.DriveID == driveID && normalizeBrowserVFSPath(existing.Path) == cleanPath {
			continue
		}
		out = append(out, existing)
	}
	return out
}

func (s *Server) buildQuickAccessDriveMetaMap(ctx context.Context) map[string]quickAccessDriveMeta {
	meta := make(map[string]quickAccessDriveMeta)
	if s.cfg.Store == nil {
		return meta
	}
	accs, err := s.cfg.Store.ListAccounts(ctx)
	if err == nil {
		mounts, _ := s.cfg.Store.ListMounts(ctx)
		for _, acc := range accs {
			title := friendlyDriverTitle(acc.Driver)
			name := strings.TrimSpace(acc.Label)
			if name == "" {
				name = title
			}
			m, hasMount := s.findAccountPrimaryMount(mounts, acc.ID)
			mounted := false
			letter := ""
			if hasMount {
				mounted, letter = s.resolveActiveMountState(m)
			}
			meta[acc.ID] = quickAccessDriveMeta{
				Name:   name,
				Title:  title,
				Letter: letter,
				Mounted: hasMount && mounted,
			}
		}
	}
	if pools, pErr := s.cfg.Store.ListUnionPools(ctx); pErr == nil {
		for _, p := range pools {
			if !p.Enabled {
				continue
			}
			meta[p.ID] = quickAccessDriveMeta{
				Name:    p.Name,
				Title:   "多盘合并池",
				Mounted: true,
			}
		}
	}
	tempShares, _ := s.loadAndSweepTempShareMounts(ctx)
	for _, ts := range tempShares {
		title := strings.TrimSpace(ts.Title)
		if title == "" {
			title = friendlyDriverTitle(ts.Provider) + " 分享"
		}
		mounted, letter := s.resolveActiveMountState(store.Mount{
			ID:      ts.ID,
			VFSPath: ts.VFSPath,
			Letter:  ts.Letter,
		})
		meta[ts.ID] = quickAccessDriveMeta{
			Name:        title,
			Title:       friendlyDriverTitle(ts.Provider),
			Letter:      letter,
			Mounted:     mounted,
			IsTempShare: true,
		}
	}
	return meta
}

func (s *Server) enrichQuickAccessList(items []QuickAccessItem, metaMap map[string]quickAccessDriveMeta) []QuickAccessItemDTO {
	out := make([]QuickAccessItemDTO, 0, len(items))
	for _, it := range items {
		dm, ok := metaMap[it.DriveID]
		if !ok {
			// 自动过滤已移除网盘或过期临时分享的陈旧记录。
			continue
		}
		cleanPath := normalizeBrowserVFSPath(it.Path)
		name := strings.TrimSpace(it.Name)
		if name == "" {
			if cleanPath == "/" {
				name = dm.Name
			} else {
				name = stdpath.Base(cleanPath)
			}
		}
		it.Path = cleanPath
		it.Name = name
		out = append(out, QuickAccessItemDTO{
			QuickAccessItem: it,
			DriveName:       dm.Name,
			DriveTitle:      dm.Title,
			DriveLetter:     dm.Letter,
			Mounted:         dm.Mounted,
			IsTempShare:     dm.IsTempShare,
		})
	}
	return out
}

func (s *Server) enrichQuickAccessPayload(ctx context.Context) ([]QuickAccessItemDTO, []QuickAccessItemDTO, error) {
	favRaw, err := s.loadQuickAccessList(ctx, PrefQuickAccessFavorites)
	if err != nil {
		return nil, nil, err
	}
	recRaw, err := s.loadQuickAccessList(ctx, PrefQuickAccessRecents)
	if err != nil {
		return nil, nil, err
	}
	metaMap := s.buildQuickAccessDriveMetaMap(ctx)
	return s.enrichQuickAccessList(favRaw, metaMap), s.enrichQuickAccessList(recRaw, metaMap), nil
}

func (s *Server) handleGetQuickAccess(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	s.quickAccessMu.Lock()
	favs, recs, err := s.enrichQuickAccessPayload(ctx)
	s.quickAccessMu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"favorites": favs,
		"recents":   recs,
	})
}

func (s *Server) resolveQuickAccessRootName(ctx context.Context, driveID string) (string, error) {
	if pool, ok, pErr := s.tryGetUnionPool(ctx, driveID); pErr == nil && ok && pool.Enabled {
		return pool.Name, nil
	}
	acc, tempMeta, err := s.resolveDriveTarget(ctx, driveID)
	if err != nil {
		return "", err
	}
	if acc != nil {
		if label := strings.TrimSpace(acc.Label); label != "" {
			return label, nil
		}
		return friendlyDriverTitle(acc.Driver), nil
	}
	if tempMeta != nil {
		if title := strings.TrimSpace(tempMeta.Title); title != "" {
			return title, nil
		}
		return friendlyDriverTitle(tempMeta.Provider) + " 分享", nil
	}
	return driveID, nil
}

func (s *Server) handleAddQuickAccessFavorite(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	var req QuickAccessUpsertRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, quickAccessMaxBodyBytes)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求 JSON 格式非法")
		return
	}
	item, code, msg := sanitizeQuickAccessRequest(req)
	if code != 0 {
		writeJSONError(w, code, msg)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	rootName, err := s.resolveQuickAccessRootName(ctx, item.DriveID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), "目标网盘不存在或已被移除")
		return
	}
	if item.Name == "" {
		item.Name = rootName
	}

	s.quickAccessMu.Lock()
	defer s.quickAccessMu.Unlock()

	list, err := s.loadQuickAccessList(ctx, PrefQuickAccessFavorites)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	next := upsertQuickAccessItem(list, item, maxQuickAccessFavorites)
	if err := s.saveQuickAccessList(ctx, PrefQuickAccessFavorites, next); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	favs, recs, err := s.enrichQuickAccessPayload(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"item":      item,
		"favorites": favs,
		"recents":   recs,
	})
}

func readQuickAccessDeleteTarget(r *http.Request) (driveID, relPath string) {
	driveID = strings.TrimSpace(r.URL.Query().Get("drive_id"))
	relPath = strings.TrimSpace(r.URL.Query().Get("path"))
	if driveID == "" && r.Body != nil {
		var body struct {
			DriveID string `json:"drive_id"`
			Path    string `json:"path"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, quickAccessMaxBodyBytes)).Decode(&body); err == nil {
			driveID = strings.TrimSpace(body.DriveID)
			if relPath == "" {
				relPath = strings.TrimSpace(body.Path)
			}
		}
	}
	return driveID, relPath
}

func (s *Server) handleDeleteQuickAccessFavorite(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	driveID, relPath := readQuickAccessDeleteTarget(r)
	if driveID == "" {
		writeJSONError(w, http.StatusBadRequest, "drive_id 不能为空")
		return
	}
	if hasDotDotSegment(relPath) {
		writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	s.quickAccessMu.Lock()
	defer s.quickAccessMu.Unlock()

	list, err := s.loadQuickAccessList(ctx, PrefQuickAccessFavorites)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	next := removeQuickAccessItem(list, driveID, relPath)
	if err := s.saveQuickAccessList(ctx, PrefQuickAccessFavorites, next); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	favs, recs, err := s.enrichQuickAccessPayload(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"favorites": favs,
		"recents":   recs,
	})
}

func (s *Server) handleReorderQuickAccessFavorites(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	var req struct {
		Items []struct {
			DriveID string `json:"drive_id"`
			Path    string `json:"path"`
		} `json:"items"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, quickAccessMaxBodyBytes)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求 JSON 格式非法")
		return
	}
	for _, it := range req.Items {
		if hasDotDotSegment(it.Path) {
			writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	s.quickAccessMu.Lock()
	defer s.quickAccessMu.Unlock()

	existing, err := s.loadQuickAccessList(ctx, PrefQuickAccessFavorites)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	byKey := make(map[string]QuickAccessItem, len(existing))
	for _, it := range existing {
		key := it.DriveID + "\x00" + normalizeBrowserVFSPath(it.Path)
		byKey[key] = it
	}
	seen := make(map[string]bool, len(existing))
	next := make([]QuickAccessItem, 0, len(existing))
	for _, ref := range req.Items {
		did := strings.TrimSpace(ref.DriveID)
		if did == "" {
			continue
		}
		key := did + "\x00" + normalizeBrowserVFSPath(ref.Path)
		if seen[key] {
			continue
		}
		if item, ok := byKey[key]; ok {
			next = append(next, item)
			seen[key] = true
		}
	}
	for _, it := range existing {
		key := it.DriveID + "\x00" + normalizeBrowserVFSPath(it.Path)
		if !seen[key] {
			next = append(next, it)
			seen[key] = true
		}
	}
	if err := s.saveQuickAccessList(ctx, PrefQuickAccessFavorites, next); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	favs, recs, err := s.enrichQuickAccessPayload(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"favorites": favs,
		"recents":   recs,
	})
}

func (s *Server) handleRecordQuickAccessRecent(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	var req QuickAccessUpsertRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, quickAccessMaxBodyBytes)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求 JSON 格式非法")
		return
	}
	item, code, msg := sanitizeQuickAccessRequest(req)
	if code != 0 {
		writeJSONError(w, code, msg)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	rootName, err := s.resolveQuickAccessRootName(ctx, item.DriveID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), "目标网盘不存在或已被移除")
		return
	}
	if item.Name == "" {
		item.Name = rootName
	}

	s.quickAccessMu.Lock()
	defer s.quickAccessMu.Unlock()

	list, err := s.loadQuickAccessList(ctx, PrefQuickAccessRecents)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	next := upsertQuickAccessItem(list, item, maxQuickAccessRecents)
	if err := s.saveQuickAccessList(ctx, PrefQuickAccessRecents, next); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	favs, recs, err := s.enrichQuickAccessPayload(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"favorites": favs,
		"recents":   recs,
	})
}

func (s *Server) handleDeleteQuickAccessRecent(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	clearAll := strings.TrimSpace(r.URL.Query().Get("clear")) == "1"
	driveID, relPath := readQuickAccessDeleteTarget(r)
	if !clearAll && driveID != "" && hasDotDotSegment(relPath) {
		writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	s.quickAccessMu.Lock()
	defer s.quickAccessMu.Unlock()

	var next []QuickAccessItem
	if !clearAll && driveID != "" {
		list, err := s.loadQuickAccessList(ctx, PrefQuickAccessRecents)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		next = removeQuickAccessItem(list, driveID, relPath)
	} else {
		next = []QuickAccessItem{}
	}
	if err := s.saveQuickAccessList(ctx, PrefQuickAccessRecents, next); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	favs, recs, err := s.enrichQuickAccessPayload(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"favorites": favs,
		"recents":   recs,
	})
}
