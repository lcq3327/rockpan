package api

import (
	"net/http"

	"github.com/lcq3327/rockpan/core/store"
)

// SearchHitDTO 表示跨盘聚合搜索单条命中文件或目录（向前端屏蔽内部 vfs_path 术语，仅保留 drive_id 与相对 path）。
type SearchHitDTO struct {
	DriveID  string `json:"drive_id"`
	Drive    string `json:"drive_name"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	ModTime  int64  `json:"mod_time"`
	IsDir    bool   `json:"is_dir"`
	Category string `json:"category"`
	Source   string `json:"source"` // native | index | cache
}

// SearchSourceStatusDTO 描述单个网盘在并发聚合检索中的来源与超时/未解锁状态。
type SearchSourceStatusDTO struct {
	DriveID  string `json:"drive_id"`
	Drive    string `json:"drive_name"`
	Source   string `json:"source"`
	Degraded bool   `json:"degraded"`
	Skipped  bool   `json:"skipped"`
	Reason   string `json:"reason,omitempty"`
}

// SearchResponseDTO 汇总跨盘聚合搜索命中项与各网盘并发源状态。
type SearchResponseDTO struct {
	Query   string                  `json:"query"`
	Scope   string                  `json:"scope"` // dir | drive | all
	Hits    []SearchHitDTO          `json:"hits"`
	Sources []SearchSourceStatusDTO `json:"sources"`
}

// OpLogListDTO 返回持久化 op_log 分页列表。
type OpLogListDTO struct {
	Items []store.OpLog `json:"items"`
	Total int           `json:"total"`
}

func (s *Server) handleCrossDriveSearch(w http.ResponseWriter, _ *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, "跨盘聚合搜索将在 S7-04 实现")
}

func (s *Server) handleSearchReindex(w http.ResponseWriter, _ *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, "安全全文索引重建将在 S7-04 实现")
}

func (s *Server) handleListOpLogs(w http.ResponseWriter, _ *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, "批量操作审计日志查询将在 S7-04 实现")
}

func (s *Server) handleRetryOpLog(w http.ResponseWriter, _ *http.Request, _ string) {
	writeJSONError(w, http.StatusNotImplemented, "失败操作单条重试将在 S7-04 实现")
}
