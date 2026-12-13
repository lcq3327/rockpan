package api

import (
	"net/http"

	"github.com/lcq3327/rockpan/core/xfer"
)

// RateLimitsDTO 描述全局与单任务上下行限速接口载荷（单位 KiB/s 与 B/s，0 不限速）。
type RateLimitsDTO struct {
	GlobalUploadBPS   int64            `json:"global_upload_bps"`
	GlobalDownloadBPS int64            `json:"global_download_bps"`
	TaskLimits        map[string]int64 `json:"task_limits,omitempty"`
}

// TaskLimitRequest 定义更新单个传输任务速率上限请求。
type TaskLimitRequest struct {
	LimitBPS int64 `json:"limit_bps"`
}

// NetworkPolicyDTO 返回仅 Wi-Fi 传输守卫策略与当前网络状态快照。
type NetworkPolicyDTO struct {
	xfer.NetworkPolicy
}

// NetworkStateRequest 定义宿主主动推送网络类型变更时的请求体。
type NetworkStateRequest struct {
	NetworkType string `json:"network_type"`
	Metered     *bool  `json:"metered,omitempty"`
}

func (s *Server) handleGetXferLimits(w http.ResponseWriter, _ *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, "上下行限速查询将在 S7-03 实现")
}

func (s *Server) handleSetXferLimits(w http.ResponseWriter, _ *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, "全局限速设置将在 S7-03 实现")
}

func (s *Server) handleSetXferTaskLimit(w http.ResponseWriter, _ *http.Request, _ string) {
	writeJSONError(w, http.StatusNotImplemented, "单任务限速设置将在 S7-03 实现")
}

func (s *Server) handleGetNetworkPolicy(w http.ResponseWriter, _ *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, "仅 Wi-Fi 网络策略查询将在 S7-03 实现")
}

func (s *Server) handleSetNetworkPolicy(w http.ResponseWriter, _ *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, "仅 Wi-Fi 网络策略更新将在 S7-03 实现")
}

func (s *Server) handleReportNetworkState(w http.ResponseWriter, _ *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, "网络状态变更上报将在 S7-03 实现")
}
