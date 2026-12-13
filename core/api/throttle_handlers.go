package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/xfer"
)

// RateLimitsDTO 描述全局与单任务上下行限速接口载荷（单位 bytes/sec，0 不限速）。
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
	Blocked bool `json:"blocked"`
}

// NetworkStateRequest 定义宿主主动推送网络类型变更时的请求体。
type NetworkStateRequest struct {
	NetworkType string `json:"network_type"`
	Metered     *bool  `json:"metered,omitempty"`
}

func toRateLimitsDTO(lim xfer.RateLimitConfig) RateLimitsDTO {
	return RateLimitsDTO{
		GlobalUploadBPS:   lim.GlobalUploadBPS,
		GlobalDownloadBPS: lim.GlobalDownloadBPS,
		TaskLimits:        lim.TaskLimits,
	}
}

func (s *Server) readLimitsSnapshot(ctx context.Context) xfer.RateLimitConfig {
	if s.cfg.Xfer != nil {
		return s.cfg.Xfer.GetRateLimits()
	}
	var out xfer.RateLimitConfig
	if s.cfg.Store != nil {
		if raw, err := s.cfg.Store.GetPref(ctx, xfer.PrefXferLimits); err == nil && strings.TrimSpace(raw) != "" {
			if json.Unmarshal([]byte(raw), &out) == nil {
				if out.GlobalUploadBPS < 0 {
					out.GlobalUploadBPS = 0
				}
				if out.GlobalDownloadBPS < 0 {
					out.GlobalDownloadBPS = 0
				}
			}
		}
	}
	return out
}

func (s *Server) readNetworkPolicySnapshot(ctx context.Context) (xfer.NetworkPolicy, bool) {
	if s.cfg.Xfer != nil {
		return s.cfg.Xfer.GetNetworkPolicy(), s.cfg.Xfer.IsWifiOnlyBlocked()
	}
	pol := xfer.NetworkPolicy{NetworkType: "unknown"}
	if s.cfg.Store != nil {
		if raw, err := s.cfg.Store.GetPref(ctx, xfer.PrefXferWifiOnly); err == nil {
			trimmed := strings.TrimSpace(raw)
			pol.WifiOnly = trimmed == "1" || strings.EqualFold(trimmed, "true")
		}
	}
	return pol, false
}

func (s *Server) handleGetXferLimits(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	lim := s.readLimitsSnapshot(ctx)
	writeJSON(w, http.StatusOK, toRateLimitsDTO(lim))
}

func (s *Server) handleSetXferLimits(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var req struct {
		GlobalUploadBPS   *int64 `json:"global_upload_bps"`
		GlobalDownloadBPS *int64 `json:"global_download_bps"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "限速参数格式非法")
		return
	}
	if req.GlobalUploadBPS == nil && req.GlobalDownloadBPS == nil {
		writeJSONError(w, http.StatusBadRequest, "请至少提供 global_upload_bps 或 global_download_bps")
		return
	}
	if (req.GlobalUploadBPS != nil && *req.GlobalUploadBPS < 0) || (req.GlobalDownloadBPS != nil && *req.GlobalDownloadBPS < 0) {
		writeJSONError(w, http.StatusBadRequest, "上下行限速值不能为负数")
		return
	}

	cur := s.readLimitsSnapshot(ctx)
	upBPS := cur.GlobalUploadBPS
	downBPS := cur.GlobalDownloadBPS
	if req.GlobalUploadBPS != nil {
		upBPS = *req.GlobalUploadBPS
	}
	if req.GlobalDownloadBPS != nil {
		downBPS = *req.GlobalDownloadBPS
	}

	if s.cfg.Xfer != nil {
		if err := s.cfg.Xfer.SetGlobalRateLimits(ctx, upBPS, downBPS); err != nil {
			writeJSONError(w, errs.HTTPStatus(err), err.Error())
			return
		}
	} else if s.cfg.Store != nil {
		raw, err := json.Marshal(struct {
			GlobalUploadBPS   int64 `json:"global_upload_bps"`
			GlobalDownloadBPS int64 `json:"global_download_bps"`
		}{
			GlobalUploadBPS:   upBPS,
			GlobalDownloadBPS: downBPS,
		})
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := s.cfg.Store.SetPref(ctx, xfer.PrefXferLimits, string(raw)); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	lim := s.readLimitsSnapshot(ctx)
	s.RecordAuditEvent("", "xfer", "set_limits", "/", 0, nil, fmt.Sprintf("up=%d,down=%d", lim.GlobalUploadBPS, lim.GlobalDownloadBPS))
	writeJSON(w, http.StatusOK, toRateLimitsDTO(lim))
}

func (s *Server) handleSetXferTaskLimit(w http.ResponseWriter, r *http.Request, taskID string) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		writeJSONError(w, http.StatusBadRequest, "任务 ID 不能为空")
		return
	}
	if s.cfg.Xfer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "传输引擎未启用")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var req struct {
		LimitBPS *int64 `json:"limit_bps"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil || req.LimitBPS == nil {
		writeJSONError(w, http.StatusBadRequest, "请提供合法的 limit_bps 参数")
		return
	}
	if *req.LimitBPS < 0 {
		writeJSONError(w, http.StatusBadRequest, "单任务限速值不能为负数")
		return
	}

	if s.cfg.Store != nil {
		if _, err := s.cfg.Store.GetXferTask(ctx, taskID); err != nil {
			writeJSONError(w, errs.HTTPStatus(err), err.Error())
			return
		}
	}

	if err := s.cfg.Xfer.SetTaskRateLimit(taskID, *req.LimitBPS); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	lim := s.cfg.Xfer.GetRateLimits()
	s.RecordAuditEvent("", "xfer", "set_task_limit", "/", 0, nil, fmt.Sprintf("task_id=%s,limit_bps=%d", taskID, *req.LimitBPS))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"task_id":   taskID,
		"limit_bps": *req.LimitBPS,
		"limits":    toRateLimitsDTO(lim),
	})
}

func (s *Server) handleGetNetworkPolicy(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	pol, blocked := s.readNetworkPolicySnapshot(ctx)
	writeJSON(w, http.StatusOK, NetworkPolicyDTO{
		NetworkPolicy: pol,
		Blocked:       blocked,
	})
}

func (s *Server) handleSetNetworkPolicy(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	var req struct {
		WifiOnly *bool `json:"wifi_only"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil || req.WifiOnly == nil {
		writeJSONError(w, http.StatusBadRequest, "请提供合法的 wifi_only 布尔参数")
		return
	}

	if s.cfg.Xfer != nil {
		if err := s.cfg.Xfer.SetWifiOnly(ctx, *req.WifiOnly); err != nil {
			writeJSONError(w, errs.HTTPStatus(err), err.Error())
			return
		}
	} else if s.cfg.Store != nil {
		val := "0"
		if *req.WifiOnly {
			val = "1"
		}
		if err := s.cfg.Store.SetPref(ctx, xfer.PrefXferWifiOnly, val); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	pol, blocked := s.readNetworkPolicySnapshot(ctx)
	s.RecordAuditEvent("", "xfer", "set_network_policy", "/", 0, nil, fmt.Sprintf("wifi_only=%t,blocked=%t", pol.WifiOnly, blocked))
	writeJSON(w, http.StatusOK, NetworkPolicyDTO{
		NetworkPolicy: pol,
		Blocked:       blocked,
	})
}

func (s *Server) handleReportNetworkState(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	var req NetworkStateRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "网络状态参数格式非法")
		return
	}
	if strings.TrimSpace(req.NetworkType) == "" {
		writeJSONError(w, http.StatusBadRequest, "network_type 不能为空")
		return
	}

	netType := xfer.NormalizeNetworkType(req.NetworkType)
	metered := netType == "cellular"
	if req.Metered != nil {
		metered = *req.Metered
	}

	var pol xfer.NetworkPolicy
	var blocked bool
	if s.cfg.Xfer != nil {
		pol = s.cfg.Xfer.SetNetworkState(netType, metered)
		blocked = s.cfg.Xfer.IsWifiOnlyBlocked()
	} else {
		pol, _ = s.readNetworkPolicySnapshot(ctx)
		pol.NetworkType = netType
		pol.Metered = metered
		blocked = pol.WifiOnly && (metered || netType == "cellular" || netType == "none")
		pol.PausedByNetwork = blocked
	}

	s.RecordAuditEvent("", "xfer", "report_network_state", "/", 0, nil, fmt.Sprintf("net=%s,metered=%t,blocked=%t", pol.NetworkType, pol.Metered, blocked))
	writeJSON(w, http.StatusOK, NetworkPolicyDTO{
		NetworkPolicy: pol,
		Blocked:       blocked,
	})
}
