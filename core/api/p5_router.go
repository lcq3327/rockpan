package api

import (
	"fmt"
	"net/http"
	"strings"
)

func writeP5NotImplemented(w http.ResponseWriter, cardID, feature string) {
	writeJSON(w, http.StatusNotImplemented, map[string]any{
		"error":   fmt.Sprintf("接口尚未实现（所属任务卡 %s：%s）", cardID, feature),
		"code":    "not_implemented",
		"card":    cardID,
		"feature": feature,
	})
}

func sanitizeP5Segment(raw string) (string, bool) {
	id := strings.TrimSpace(raw)
	if id == "" || id == "." || id == ".." || strings.Contains(id, "/") {
		return "", false
	}
	return id, true
}

// routeP5API 分发全部 P5（V2.5）契约路由；返回 true 表示已匹配并处理完毕（含 405），返回 false 交回原有路由表。
func (s *Server) routeP5API(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path

	switch {
	// P5-02: 目录差异对比
	case p == "/api/vfs/diff":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		s.handleVFSDiff(w, r)
		return true

	// P5-03: 空间分析、按需实盘空目录扫描与安全门控清理
	case p == "/api/storage/analytics":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		s.handleStorageAnalytics(w, r)
		return true
	case p == "/api/storage/empty-dirs/scans":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		s.handleStartEmptyDirScan(w, r)
		return true
	case p == "/api/storage/empty-dirs/scans/latest":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		s.handleGetLatestEmptyDirScan(w, r)
		return true
	case strings.HasPrefix(p, "/api/storage/empty-dirs/scans/"):
		rest := strings.TrimPrefix(p, "/api/storage/empty-dirs/scans/")
		parts := strings.Split(rest, "/")
		scanID, ok := sanitizeP5Segment(parts[0])
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "非法的空目录扫描任务标识")
			return true
		}
		if len(parts) == 1 {
			if r.Method != http.MethodGet {
				writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
				return true
			}
			s.handleGetEmptyDirScan(w, r, scanID)
			return true
		}
		if len(parts) == 2 && parts[1] == "cancel" {
			if r.Method != http.MethodPost {
				writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
				return true
			}
			s.handleCancelEmptyDirScan(w, r, scanID)
			return true
		}
		writeJSONError(w, http.StatusNotFound, "未知空目录扫描子接口路径")
		return true
	case p == "/api/storage/clean-empty-dirs":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		s.handleCleanEmptyDirs(w, r)
		return true

	// P5-06: 13 盘配额汇总与多盘合并池
	case p == "/api/storage/quotas":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		s.handleStorageQuotas(w, r)
		return true
	case p == "/api/unions":
		switch r.Method {
		case http.MethodGet:
			s.handleListUnionPools(w, r)
		case http.MethodPost:
			s.handleCreateUnionPool(w, r)
		default:
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		}
		return true
	case strings.HasPrefix(p, "/api/unions/"):
		rest := strings.TrimPrefix(p, "/api/unions/")
		parts := strings.Split(rest, "/")
		poolID, ok := sanitizeP5Segment(parts[0])
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "非法的合并池标识")
			return true
		}
		if len(parts) == 1 {
			switch r.Method {
			case http.MethodPatch:
				s.handlePatchUnionPool(w, r, poolID)
			case http.MethodDelete:
				s.handleDeleteUnionPool(w, r, poolID)
			default:
				writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			}
			return true
		}
		if len(parts) == 2 {
			switch parts[1] {
			case "ls":
				if r.Method != http.MethodGet {
					writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
					return true
				}
				s.handleListUnionFiles(w, r, poolID)
				return true
			case "upload":
				if r.Method != http.MethodPost {
					writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
					return true
				}
				s.handleUploadUnionFile(w, r, poolID)
				return true
			}
		}
		writeJSONError(w, http.StatusNotFound, "未知合并池子接口路径")
		return true

	// P5-04: 媒体播放偏好
	case p == "/api/media/prefs":
		switch r.Method {
		case http.MethodGet:
			s.handleGetMediaPrefs(w, r)
		case http.MethodPut:
			s.handleSaveMediaPrefs(w, r)
		default:
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		}
		return true

	// P5-05: DLNA 局域网投屏发现与控制
	case p == "/api/dlna/devices":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		s.handleListDLNADevices(w, r)
		return true
	case p == "/api/dlna/cast":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		s.handleDLNACast(w, r)
		return true
	case p == "/api/dlna/control":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		s.handleDLNAControl(w, r)
		return true

	// P5-07: 自动化整理规则引擎
	case p == "/api/auto-rules":
		switch r.Method {
		case http.MethodGet:
			s.handleListAutoRules(w, r)
		case http.MethodPost:
			s.handleCreateAutoRule(w, r)
		default:
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		}
		return true
	case strings.HasPrefix(p, "/api/auto-rules/"):
		rest := strings.TrimPrefix(p, "/api/auto-rules/")
		parts := strings.Split(rest, "/")
		ruleID, ok := sanitizeP5Segment(parts[0])
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "非法的自动化规则标识")
			return true
		}
		if len(parts) == 1 {
			switch r.Method {
			case http.MethodPatch:
				s.handlePatchAutoRule(w, r, ruleID)
			case http.MethodDelete:
				s.handleDeleteAutoRule(w, r, ruleID)
			default:
				writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			}
			return true
		}
		if len(parts) == 2 && r.Method == http.MethodPost {
			switch parts[1] {
			case "dry-run":
				s.handleDryRunAutoRule(w, r, ruleID)
				return true
			case "run":
				s.handleRunAutoRule(w, r, ruleID)
				return true
			}
		} else if len(parts) == 2 && (parts[1] == "dry-run" || parts[1] == "run") {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		writeJSONError(w, http.StatusNotFound, "未知自动化规则子接口路径")
		return true

	// P5-07: 双轨防误删回收站
	case p == "/api/trash":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		s.handleListTrash(w, r)
		return true
	case p == "/api/trash/restore":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		s.handleRestoreTrash(w, r)
		return true
	case p == "/api/trash/purge":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		s.handlePurgeTrash(w, r)
		return true

	// P5-08: 统一离线下载中心
	case p == "/api/offline-tasks":
		switch r.Method {
		case http.MethodGet:
			s.handleListOfflineTasks(w, r)
		case http.MethodPost:
			s.handleCreateOfflineTask(w, r)
		default:
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		}
		return true
	case strings.HasPrefix(p, "/api/offline-tasks/"):
		rest := strings.TrimPrefix(p, "/api/offline-tasks/")
		parts := strings.Split(rest, "/")
		if len(parts) == 2 && parts[1] == "cancel" {
			taskID, ok := sanitizeP5Segment(parts[0])
			if !ok {
				writeJSONError(w, http.StatusBadRequest, "非法的离线任务标识")
				return true
			}
			if r.Method != http.MethodPost {
				writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
				return true
			}
			s.handleCancelOfflineTask(w, r, taskID)
			return true
		}
		writeJSONError(w, http.StatusNotFound, "未知离线任务子接口路径")
		return true
	}

	// 单盘扩展子路由（/api/drives/{id}/...，排除 connect）
	if !strings.HasPrefix(p, "/api/drives/") {
		return false
	}
	rest := strings.TrimPrefix(p, "/api/drives/")
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || parts[0] == "connect" {
		return false
	}
	driveID, ok := sanitizeP5Segment(parts[0])
	if !ok {
		return false
	}

	switch {
	// P5-01: 压缩包浏览、预览与按需解压
	case len(parts) == 3 && parts[1] == "archive":
		switch parts[2] {
		case "ls":
			if r.Method != http.MethodGet {
				writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
				return true
			}
			s.handleArchiveList(w, r, driveID)
			return true
		case "preview":
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
				return true
			}
			s.handleArchivePreview(w, r, driveID)
			return true
		case "extract":
			if r.Method != http.MethodPost {
				writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
				return true
			}
			s.handleArchiveExtract(w, r, driveID)
			return true
		}

	// P5-02: 批量重命名
	case len(parts) == 3 && parts[1] == "batch-rename":
		if r.Method != http.MethodPost && (parts[2] == "preview" || parts[2] == "execute" || parts[2] == "rollback") {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		switch parts[2] {
		case "preview":
			s.handleBatchRenamePreview(w, r, driveID)
			return true
		case "execute":
			s.handleBatchRenameExecute(w, r, driveID)
			return true
		case "rollback":
			s.handleBatchRenameRollback(w, r, driveID)
			return true
		}

	// P5-04: 图片 EXIF 与相册时间轴
	case len(parts) == 2 && parts[1] == "exif":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		s.handleDrivePhotoEXIF(w, r, driveID)
		return true
	case len(parts) == 2 && parts[1] == "album-timeline":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		s.handleDriveAlbumTimeline(w, r, driveID)
		return true

	// P5-05: .m3u 聚合播单导出
	case len(parts) == 2 && parts[1] == "playlist.m3u":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
			return true
		}
		s.handleDrivePlaylistM3U(w, r, driveID)
		return true
	}

	return false
}
