package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
)

func writeP6NotImplemented(w http.ResponseWriter, cardID, feature string) {
	writeJSON(w, http.StatusNotImplemented, map[string]any{
		"error":   fmt.Sprintf("接口尚未实现（所属任务卡 %s：%s）", cardID, feature),
		"code":    "not_implemented",
		"card":    cardID,
		"feature": feature,
	})
}

func rejectDisallowedMethod(w http.ResponseWriter, r *http.Request, allowed ...string) bool {
	if slices.Contains(allowed, r.Method) {
		return false
	}
	writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
	return true
}

// routeP6API 分发全部 P6（V2.6 方向 B/D）契约路由；返回 true 表示已匹配并处理完毕（含 404/405），返回 false 交回原有路由表。
func (s *Server) routeP6API(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path

	switch {
	// P6-01: 方向 B 受控三方双向同步
	case p == "/api/sync-pairs":
		if rejectDisallowedMethod(w, r, http.MethodGet, http.MethodPost) {
			return true
		}
		if r.Method == http.MethodGet {
			s.handleListSyncPairs(w, r)
		} else {
			s.handleCreateSyncPair(w, r)
		}
		return true

	case strings.HasPrefix(p, "/api/sync-pairs/"):
		rest := strings.TrimPrefix(p, "/api/sync-pairs/")
		parts := strings.Split(rest, "/")
		pairID, ok := sanitizeP5Segment(parts[0])
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "非法的同步规则标识")
			return true
		}
		if len(parts) == 1 {
			if rejectDisallowedMethod(w, r, http.MethodPatch, http.MethodDelete) {
				return true
			}
			if r.Method == http.MethodPatch {
				s.handlePatchSyncPair(w, r, pairID)
			} else {
				s.handleDeleteSyncPair(w, r, pairID)
			}
			return true
		}
		if len(parts) == 2 {
			switch parts[1] {
			case "dry-run":
				if rejectDisallowedMethod(w, r, http.MethodPost) {
					return true
				}
				s.handleDryRunSyncPair(w, r, pairID)
				return true
			case "run":
				if rejectDisallowedMethod(w, r, http.MethodPost) {
					return true
				}
				s.handleRunSyncPair(w, r, pairID)
				return true
			case "conflicts":
				if rejectDisallowedMethod(w, r, http.MethodGet) {
					return true
				}
				s.handleListSyncConflicts(w, r, pairID)
				return true
			}
		}
		if len(parts) == 4 && parts[1] == "conflicts" && parts[3] == "resolve" {
			cid, cidOK := sanitizeP5Segment(parts[2])
			if !cidOK {
				writeJSONError(w, http.StatusBadRequest, "非法的同步冲突标识")
				return true
			}
			if rejectDisallowedMethod(w, r, http.MethodPost) {
				return true
			}
			s.handleResolveSyncConflict(w, r, pairID, cid)
			return true
		}
		writeJSONError(w, http.StatusNotFound, "未知双向同步子接口路径")
		return true

	// P6-02: 方向 D1 离线星标缓存与 Android 自动相册备份
	case p == "/api/offline-cache":
		if rejectDisallowedMethod(w, r, http.MethodGet) {
			return true
		}
		s.handleListOfflineCache(w, r)
		return true

	case p == "/api/offline-cache/pin":
		if rejectDisallowedMethod(w, r, http.MethodPost) {
			return true
		}
		s.handlePinOfflineCache(w, r)
		return true

	case p == "/api/offline-cache/sync":
		if rejectDisallowedMethod(w, r, http.MethodPost) {
			return true
		}
		s.handleSyncOfflineCache(w, r)
		return true

	case strings.HasPrefix(p, "/api/offline-cache/"):
		rest := strings.TrimPrefix(p, "/api/offline-cache/")
		parts := strings.Split(rest, "/")
		itemID, ok := sanitizeP5Segment(parts[0])
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "非法的离线缓存条目标识")
			return true
		}
		if len(parts) == 1 {
			if rejectDisallowedMethod(w, r, http.MethodDelete) {
				return true
			}
			s.handleDeleteOfflineCache(w, r, itemID)
			return true
		}
		if len(parts) == 2 && parts[1] == "file" {
			if rejectDisallowedMethod(w, r, http.MethodGet, http.MethodHead) {
				return true
			}
			s.handleReadOfflineCacheFile(w, r, itemID)
			return true
		}
		writeJSONError(w, http.StatusNotFound, "未知离线缓存子接口路径")
		return true

	case p == "/api/mobile/photo-backup":
		if rejectDisallowedMethod(w, r, http.MethodGet, http.MethodPut) {
			return true
		}
		if r.Method == http.MethodGet {
			s.handleGetMobilePhotoBackup(w, r)
		} else {
			s.handleSaveMobilePhotoBackup(w, r)
		}
		return true

	case p == "/api/mobile/photo-backup/run":
		if rejectDisallowedMethod(w, r, http.MethodPost) {
			return true
		}
		s.handleRunMobilePhotoBackup(w, r)
		return true

	// P6-03: 方向 D2 NAS 无头 Web 控制台状态与只读外链管理
	case p == "/api/console/status":
		if rejectDisallowedMethod(w, r, http.MethodGet) {
			return true
		}
		s.handleGetConsoleStatus(w, r)
		return true

	case p == "/api/console/shares":
		if rejectDisallowedMethod(w, r, http.MethodGet, http.MethodPost) {
			return true
		}
		if r.Method == http.MethodGet {
			s.handleListConsoleShares(w, r)
		} else {
			s.handleCreateConsoleShare(w, r)
		}
		return true

	case strings.HasPrefix(p, "/api/console/shares/"):
		rest := strings.TrimPrefix(p, "/api/console/shares/")
		parts := strings.Split(rest, "/")
		shareID, ok := sanitizeP5Segment(parts[0])
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "非法的分享外链标识")
			return true
		}
		if len(parts) == 1 {
			if rejectDisallowedMethod(w, r, http.MethodDelete) {
				return true
			}
			s.handleDeleteConsoleShare(w, r, shareID)
			return true
		}
		writeJSONError(w, http.StatusNotFound, "未知无头分享子接口路径")
		return true
	}

	return false
}
