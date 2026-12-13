package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/lcq3327/rockpan/core/store"
)

const (
	// PrefNetworkProxy 存储顶层全局代理设置与按网盘路由配置（非敏感元信息，认证口令独立封存在 Vault）。
	PrefNetworkProxy = "network.proxy.v1"
	// VaultProxyGlobalAAD 绑定全局代理可选认证口令的 Vault AAD（D-021）。
	VaultProxyGlobalAAD = "proxy:global"

	// 网盘出站代理路由模式枚举：直连 | 跟随全局代理 | 独立自定义代理。
	ProxyModeDirect = "direct"
	ProxyModeGlobal = "global"
	ProxyModeCustom = "custom"
)

// DriveProxyRouteDTO 描述单网盘当前的代理路由模式及实际生效出口。
type DriveProxyRouteDTO struct {
	DriveID        string `json:"drive_id"`
	Name           string `json:"name"`
	Driver         string `json:"driver"`
	DriverTitle    string `json:"driver_title"`
	ProxyMode      string `json:"proxy_mode"`
	CustomProxy    string `json:"custom_proxy,omitempty"`
	EffectiveProxy string `json:"effective_proxy,omitempty"`
	UseProxy       bool   `json:"use_proxy"`
}

// GlobalProxySettingsDTO 为全局代理设置与各网盘精细化路由详情的接口响应体。
type GlobalProxySettingsDTO struct {
	Enabled         bool                 `json:"enabled"`
	Type            string               `json:"type"` // http | https | socks5 | socks5h
	Host            string               `json:"host"`
	Port            int                  `json:"port"`
	Username        string               `json:"username,omitempty"`
	HasAuthPass     bool                 `json:"has_auth_pass"`
	ProxiedDriveIDs []string             `json:"proxied_drive_ids"`
	EffectiveURL    string               `json:"effective_url,omitempty"`
	Drives          []DriveProxyRouteDTO `json:"drives"`
}

// GlobalProxyUpdateRequest 提交更新顶层全局代理及各盘直连/代理路由策略。
type GlobalProxyUpdateRequest struct {
	Enabled         bool     `json:"enabled"`
	Type            string   `json:"type"`
	Host            string   `json:"host"`
	Port            int      `json:"port"`
	Username        string   `json:"username"`
	AuthPass        string   `json:"auth_pass"`
	ClearAuthPass   bool     `json:"clear_auth_pass"`
	ProxiedDriveIDs []string `json:"proxied_drive_ids"`
}

// ProxyTestRequest 描述设置页或向导中的代理连通性探测参数。
type ProxyTestRequest struct {
	ProxyURL  string `json:"proxy_url,omitempty"`
	Type      string `json:"type,omitempty"`
	Host      string `json:"host,omitempty"`
	Port      int    `json:"port,omitempty"`
	Username  string `json:"username,omitempty"`
	AuthPass  string `json:"auth_pass,omitempty"`
	TargetURL string `json:"target_url,omitempty"`
}

// ProxyTestResponse 返回代理探测可达性、延迟与状态码。
type ProxyTestResponse struct {
	Reachable  bool   `json:"reachable"`
	LatencyMs  int64  `json:"latency_ms"`
	StatusCode int    `json:"status_code"`
	TargetURL  string `json:"target_url"`
	Message    string `json:"message"`
}

func (s *Server) fillDriveProxyInfo(_ context.Context, acc store.Account, dto *DriveEntityDTO) {
	if dto == nil {
		return
	}
	if strings.TrimSpace(acc.Proxy) != "" {
		dto.ProxyMode = ProxyModeCustom
		dto.EffectiveProxy = redactProxyURL(acc.Proxy)
		return
	}
	dto.ProxyMode = ProxyModeDirect
	dto.EffectiveProxy = ""
}

func (s *Server) applyDriveProxyPatch(_ context.Context, _ *store.Account, proxyMode *string) (changed bool, err error) {
	if proxyMode == nil {
		return false, nil
	}
	mode := strings.ToLower(strings.TrimSpace(*proxyMode))
	switch mode {
	case ProxyModeDirect, ProxyModeGlobal, ProxyModeCustom:
		return false, nil
	default:
		return false, fmt.Errorf("不支持的代理路由模式 %q，仅允许 direct / global / custom", mode)
	}
}

func (s *Server) resolveEffectiveLoginProxy(_ context.Context, _ string, explicitProxy string, useProxy *bool) (proxyURL string, direct bool) {
	if useProxy != nil && !*useProxy {
		return "", true
	}
	if trimmed := strings.TrimSpace(explicitProxy); trimmed != "" {
		return trimmed, false
	}
	return "", false
}

func (s *Server) handleGetProxySettings(w http.ResponseWriter, r *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, "全局代理与路由策略接口（S8-02）尚未实现")
}

func (s *Server) handleSaveProxySettings(w http.ResponseWriter, r *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, "保存全局代理与路由策略接口（S8-02）尚未实现")
}

func (s *Server) handleTestProxySettings(w http.ResponseWriter, r *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, "代理连通性探测接口（S8-02）尚未实现")
}
