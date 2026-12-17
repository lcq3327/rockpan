// Package auth 提供 RockPan 消费级登录所需的私有 OAuth 构建期注入解析、Cloudflare Worker 换码客户端及本机代理自动侦测能力。
package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vault"
)

// 构建期通过 -ldflags "-X github.com/lcq3327/rockpan/core/auth.<Var>=..." 注入。
// 源码仓库默认保持全部为空字符串，严禁在代码库中硬编码任何真实凭据。
var (
	BaiduClientID        = ""
	BaiduClientSecret    = ""
	GoogleClientID       = ""
	GoogleClientSecret   = ""
	OneDriveClientID     = ""
	OneDriveClientSecret = ""
	OAuthWorkerURL       = ""
)

var (
	overrideMu       sync.RWMutex
	overrideDefaults *OAuthDefaults
)

// OAuthAppConfig 封装单个网盘的私有 OAuth 注入凭据（序列化与日志均禁止透出任何凭据值）。
type OAuthAppConfig struct {
	ClientID     string `json:"-"`
	ClientSecret string `json:"-"`
	WorkerURL    string `json:"-"`
}

// String 返回不含任何凭据值的布尔状态摘要，防止 fmt 打印误泄漏。
func (c OAuthAppConfig) String() string {
	return fmt.Sprintf("OAuthAppConfig{mode=%s, has_id=%v, has_sec=%v, has_worker=%v}",
		c.Mode(),
		strings.TrimSpace(c.ClientID) != "",
		strings.TrimSpace(c.ClientSecret) != "",
		ValidateWorkerURL(c.WorkerURL) == nil,
	)
}

// HasDirectCredentials 判断是否同时具备完整的客户端 ID 与密钥，可走直连换码/设备扫码。
func (c OAuthAppConfig) HasDirectCredentials() bool {
	return strings.TrimSpace(c.ClientID) != "" && strings.TrimSpace(c.ClientSecret) != ""
}

// HasWorkerFlow 判断是否具备客户端 ID 与合法 HTTPS Worker 换码端点（无本地密钥）。
func (c OAuthAppConfig) HasWorkerFlow() bool {
	return strings.TrimSpace(c.ClientID) != "" && ValidateWorkerURL(c.WorkerURL) == nil
}

// IsConfigured 判断该网盘是否已具备私有 OAuth 一键直登能力。
func (c OAuthAppConfig) IsConfigured() bool {
	return c.HasDirectCredentials() || c.HasWorkerFlow()
}

// Mode 返回当前有效工作模式：private_direct | private_worker | manual。
func (c OAuthAppConfig) Mode() string {
	if c.HasDirectCredentials() {
		return "private_direct"
	}
	if c.HasWorkerFlow() {
		return "private_worker"
	}
	return "manual"
}

// OAuthDefaults 聚合构建期注入（或测试覆盖）的私有 OAuth 配置。
type OAuthDefaults struct {
	Baidu     OAuthAppConfig
	Google    OAuthAppConfig
	OneDrive  OAuthAppConfig
	WorkerURL string
}

// SetOAuthDefaultsForTest 仅用于单元测试并发安全覆写私有 OAuth 默认值，返回清理恢复闭包。
func SetOAuthDefaultsForTest(d OAuthDefaults) func() {
	overrideMu.Lock()
	prev := overrideDefaults
	copied := d
	overrideDefaults = &copied
	overrideMu.Unlock()
	return func() {
		overrideMu.Lock()
		overrideDefaults = prev
		overrideMu.Unlock()
	}
}

// CurrentOAuthDefaults 读取当前生效的私有 OAuth 配置快照（并发安全）。
func CurrentOAuthDefaults() OAuthDefaults {
	overrideMu.RLock()
	ov := overrideDefaults
	overrideMu.RUnlock()

	var d OAuthDefaults
	if ov != nil {
		d = *ov
	} else {
		d = OAuthDefaults{
			Baidu: OAuthAppConfig{
				ClientID:     strings.TrimSpace(BaiduClientID),
				ClientSecret: strings.TrimSpace(BaiduClientSecret),
				WorkerURL:    strings.TrimSpace(OAuthWorkerURL),
			},
			Google: OAuthAppConfig{
				ClientID:     strings.TrimSpace(GoogleClientID),
				ClientSecret: strings.TrimSpace(GoogleClientSecret),
				WorkerURL:    strings.TrimSpace(OAuthWorkerURL),
			},
			OneDrive: OAuthAppConfig{
				ClientID:     strings.TrimSpace(OneDriveClientID),
				ClientSecret: strings.TrimSpace(OneDriveClientSecret),
				WorkerURL:    strings.TrimSpace(OAuthWorkerURL),
			},
			WorkerURL: strings.TrimSpace(OAuthWorkerURL),
		}
	}

	d.WorkerURL = strings.TrimSpace(d.WorkerURL)
	d.Baidu.ClientID = strings.TrimSpace(d.Baidu.ClientID)
	d.Baidu.ClientSecret = strings.TrimSpace(d.Baidu.ClientSecret)
	d.Baidu.WorkerURL = strings.TrimSpace(d.Baidu.WorkerURL)
	d.Google.ClientID = strings.TrimSpace(d.Google.ClientID)
	d.Google.ClientSecret = strings.TrimSpace(d.Google.ClientSecret)
	d.Google.WorkerURL = strings.TrimSpace(d.Google.WorkerURL)
	d.OneDrive.ClientID = strings.TrimSpace(d.OneDrive.ClientID)
	d.OneDrive.ClientSecret = strings.TrimSpace(d.OneDrive.ClientSecret)
	d.OneDrive.WorkerURL = strings.TrimSpace(d.OneDrive.WorkerURL)

	if d.WorkerURL != "" && ValidateWorkerURL(d.WorkerURL) == nil {
		if d.Baidu.WorkerURL == "" {
			d.Baidu.WorkerURL = d.WorkerURL
		}
		if d.Google.WorkerURL == "" {
			d.Google.WorkerURL = d.WorkerURL
		}
		if d.OneDrive.WorkerURL == "" {
			d.OneDrive.WorkerURL = d.WorkerURL
		}
	}
	return d
}

// ProviderCapability 描述单个网盘的脱敏 OAuth 能力摘要（严禁包含任何密钥与完整凭据）。
type ProviderCapability struct {
	Driver             string `json:"driver"`
	PrivateOAuthReady  bool   `json:"private_oauth_ready"`
	DirectSecretReady  bool   `json:"direct_secret_ready"`
	WorkerReady        bool   `json:"worker_ready"`
	OneClickSupported  bool   `json:"one_click_supported"`
	RecommendedChannel string `json:"recommended_channel"`
	Mode               string `json:"mode"`
	ClientIDMask       string `json:"client_id_mask"`
	WorkerHostMask     string `json:"worker_host_mask,omitempty"`
	Label              string `json:"label"`
}

// AuthCapabilities 描述向前端 `/api/auth/capabilities` 公开的脱敏登录能力。
type AuthCapabilities struct {
	PrivateOAuthInjected bool               `json:"private_oauth_injected"`
	WorkerConfigured     bool               `json:"worker_configured"`
	WorkerHostMask       string             `json:"worker_host_mask,omitempty"`
	Baidu                ProviderCapability `json:"baidu"`
	Google               ProviderCapability `json:"google"`
	OneDrive             ProviderCapability `json:"onedrive"`
}

// CurrentCapabilities 返回面向前端展示的脱敏能力声明（0 字节 secret 暴露）。
func CurrentCapabilities() AuthCapabilities {
	d := CurrentOAuthDefaults()
	baiduCap := buildProviderCapability("BaiduNetdisk", d.Baidu)
	googleCap := buildProviderCapability("GoogleDrive", d.Google)
	onedriveCap := buildProviderCapability("Onedrive", d.OneDrive)

	topWorkerMask := ""
	workerOK := false
	if ValidateWorkerURL(d.WorkerURL) == nil {
		workerOK = true
		topWorkerMask = maskWorkerHost(d.WorkerURL)
	} else if baiduCap.WorkerReady {
		workerOK = true
		topWorkerMask = baiduCap.WorkerHostMask
	} else if googleCap.WorkerReady {
		workerOK = true
		topWorkerMask = googleCap.WorkerHostMask
	} else if onedriveCap.WorkerReady {
		workerOK = true
		topWorkerMask = onedriveCap.WorkerHostMask
	}

	return AuthCapabilities{
		PrivateOAuthInjected: baiduCap.PrivateOAuthReady || googleCap.PrivateOAuthReady || onedriveCap.PrivateOAuthReady,
		WorkerConfigured:     workerOK,
		WorkerHostMask:       vault.Redact(topWorkerMask),
		Baidu:                baiduCap,
		Google:               googleCap,
		OneDrive:             onedriveCap,
	}
}

func buildProviderCapability(drvName string, cfg OAuthAppConfig) ProviderCapability {
	directReady := cfg.HasDirectCredentials()
	workerReady := cfg.HasWorkerFlow()
	ready := directReady || workerReady
	mode := cfg.Mode()

	channel := "manual"
	switch drvName {
	case "BaiduNetdisk":
		if directReady {
			channel = "device_qr"
		} else if workerReady {
			channel = "local_oauth"
		}
	case "GoogleDrive", "Onedrive":
		if ready {
			channel = "local_oauth"
		}
	}

	label := "个人凭据模式"
	switch mode {
	case "private_direct":
		label = "已内置私有授权"
	case "private_worker":
		label = "已内置私有云端换码"
	}

	var idMask string
	if strings.TrimSpace(cfg.ClientID) != "" {
		idMask = maskClientID(cfg.ClientID)
	}
	var hostMask string
	if ValidateWorkerURL(cfg.WorkerURL) == nil {
		hostMask = maskWorkerHost(cfg.WorkerURL)
	}

	return ProviderCapability{
		Driver:             drvName,
		PrivateOAuthReady:  ready,
		DirectSecretReady:  directReady,
		WorkerReady:        workerReady,
		OneClickSupported:  ready,
		RecommendedChannel: channel,
		Mode:               mode,
		ClientIDMask:       vault.Redact(idMask),
		WorkerHostMask:     vault.Redact(hostMask),
		Label:              vault.Redact(label),
	}
}

func maskClientID(id string) string {
	s := strings.TrimSpace(id)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "***"
	}
	return s[:2] + "****" + s[len(s)-2:]
}

func maskWorkerHost(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return ""
	}
	parts := strings.Split(host, ".")
	if len(parts) == 0 {
		return "***"
	}
	first := parts[0]
	if len(first) <= 2 {
		parts[0] = "***"
	} else {
		parts[0] = first[:2] + "***"
	}
	return strings.Join(parts, ".")
}

// ValidateWorkerURL 校验 Cloudflare Worker 换码端点是否满足 HTTPS 与 D-010/SSRF 安全基线。
func ValidateWorkerURL(raw string) error {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return errs.WrapWithDetail(errs.ErrNotSupported, "auth", "validate_worker", "empty_worker_url", "未配置私有 Worker 地址", nil)
	}
	u, err := url.Parse(clean)
	if err != nil {
		return errs.WrapWithDetail(errs.ErrNotSupported, "auth", "validate_worker", "invalid_worker_url", "私有 Worker URL 格式非法", err)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return errs.WrapWithDetail(errs.ErrOutboundBlocked, "auth", "validate_worker", "worker_https_required", "私有 OAuth Worker 必须使用 https:// 协议", nil)
	}
	if u.User != nil {
		return errs.WrapWithDetail(errs.ErrOutboundBlocked, "auth", "validate_worker", "worker_userinfo_forbidden", "私有 Worker URL 禁止内嵌认证信息", nil)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errs.WrapWithDetail(errs.ErrOutboundBlocked, "auth", "validate_worker", "worker_query_forbidden", "私有 Worker URL 禁止包含查询参数或锚点", nil)
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return errs.WrapWithDetail(errs.ErrNotSupported, "auth", "validate_worker", "worker_host_empty", "私有 Worker URL 缺少主机名", nil)
	}
	if ip := net.ParseIP(host); ip != nil && isMetadataIP(ip) {
		return errs.WrapWithDetail(errs.ErrOutboundBlocked, "auth", "validate_worker", "ssrf_metadata", "禁止将云元数据地址配置为 Worker", nil)
	}
	if host == "api.oplist.org" || strings.HasSuffix(host, ".oplist.org") ||
		host == "api.extscreen.com" || strings.HasSuffix(host, ".extscreen.com") {
		return errs.WrapWithDetail(errs.ErrOutboundBlocked, "auth", "validate_worker", "third_party_api_blocked", "私有 Worker URL 禁止指向第三方公共令牌服务域名", nil)
	}
	return nil
}

// WorkerRenewEndpoint 返回用于驱动续期的 Worker `/renew` 完整地址。
func WorkerRenewEndpoint(workerBaseURL string) (string, error) {
	if err := ValidateWorkerURL(workerBaseURL); err != nil {
		return "", err
	}
	clean := strings.TrimRight(strings.TrimSpace(workerBaseURL), "/")
	return clean + "/renew", nil
}

// WorkerTokenResult 承载私有 Cloudflare Worker `/exchange` 返回的授权令牌结果。
type WorkerTokenResult struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
}

// ExchangeCodeViaWorker 通过私有 HTTPS Cloudflare Worker 将 OAuth 授权码换取访问/刷新令牌（本地绝不携带 client_secret）。
func ExchangeCodeViaWorker(ctx context.Context, httpCli *http.Client, workerBaseURL, provider, code, redirectURI, codeVerifier, proxyURL string) (*WorkerTokenResult, error) {
	if err := ValidateWorkerURL(workerBaseURL); err != nil {
		return nil, err
	}
	cleanCode := strings.TrimSpace(code)
	if cleanCode == "" {
		return nil, errs.WrapWithDetail(errs.ErrNeedRelogin, provider, "worker_exchange", "empty_code", "缺少授权码 code", nil)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	routeCtx := driver.WithAccountRoute(reqCtx, driver.AccountRoute{
		DriverName:     provider,
		ProxyURL:       strings.TrimSpace(proxyURL),
		AllowOnlineAPI: false,
	})

	if httpCli == nil {
		httpCli = &http.Client{Transport: driver.NewPolicyTransport(nil)}
	}

	bodyPayload := map[string]string{
		"provider":     strings.TrimSpace(provider),
		"code":         cleanCode,
		"redirect_uri": strings.TrimSpace(redirectURI),
	}
	if strings.TrimSpace(codeVerifier) != "" {
		bodyPayload["code_verifier"] = strings.TrimSpace(codeVerifier)
	}
	rawBody, err := json.Marshal(bodyPayload)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, provider, "worker_exchange", err)
	}
	defer vault.WipeBytes(rawBody)

	endpoint := strings.TrimRight(strings.TrimSpace(workerBaseURL), "/") + "/exchange"
	req, err := http.NewRequestWithContext(routeCtx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, provider, "worker_exchange", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := httpCli.Do(req)
	if err != nil {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, provider, "worker_exchange", "worker_request_failed", vault.Redact(err.Error()), err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, provider, "worker_exchange", err)
	}
	defer vault.WipeBytes(respBytes)

	var parsed struct {
		AccessToken      string `json:"access_token"`
		RefreshToken     string `json:"refresh_token"`
		ExpiresIn        int64  `json:"expires_in"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, provider, "worker_exchange", "worker_bad_json", "私有 Worker 返回格式无法解析", err)
	}
	if resp.StatusCode >= 400 || parsed.Error != "" || strings.TrimSpace(parsed.RefreshToken) == "" {
		errMsg := strings.TrimSpace(parsed.Error)
		if desc := strings.TrimSpace(parsed.ErrorDescription); desc != "" {
			if errMsg != "" {
				errMsg += " (" + desc + ")"
			} else {
				errMsg = desc
			}
		}
		if errMsg == "" {
			errMsg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return nil, errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			provider,
			"worker_exchange",
			"worker_exchange_failed",
			"私有 Worker 换取令牌失败: "+vault.Redact(errMsg),
			nil,
		)
	}

	return &WorkerTokenResult{
		AccessToken:  strings.TrimSpace(parsed.AccessToken),
		RefreshToken: strings.TrimSpace(parsed.RefreshToken),
		ExpiresIn:    parsed.ExpiresIn,
	}, nil
}

func isMetadataIP(ip net.IP) bool {
	ip4 := ip.To4()
	return ip4 != nil && ip4[0] == 169 && ip4[1] == 254 && ip4[2] == 169 && ip4[3] == 254
}
