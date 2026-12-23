// Package baidu 实现百度网盘（上游注册名 "BaiduNetdisk"）配置合规清洗、官方接口锁死、本地 OAuth 换令牌与错误映射。
package baidu

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	stdpath "path"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

// DriverName 为上游 OpenList 注册的百度网盘驱动名。
const DriverName = "BaiduNetdisk"

const (
	baiduAuthorizeEndpoint     = "https://openapi.baidu.com/oauth/2.0/authorize"
	baiduOAuthExchangeEndpoint = "https://openapi.baidu.com/oauth/2.0/token"
	defaultOnlineAPI           = "https://api.oplist.org/baiduyun/renewapi"
)

// Register 向 core/driver 注册百度网盘适配规范。
func Register() {
	driver.RegisterAdapter(Spec())
}

// Spec 返回百度网盘适配规范：
// 1. 硬编码锁死 DownloadAPI="official"（严禁 crack / crack_video 非官方接口）；
// 2. 默认禁用第三方在线刷新（D-010）；
// 3. DefaultLinkPolicy=LinkPreferProxy（官方直链要求特定 User-Agent，需由本机网关附带 Header 中继）；
// 4. 支持免开放平台配置的 Passport 网页扫码会话（InstantiateCustom）。
func Spec() driver.AdapterSpec {
	return driver.AdapterSpec{
		DriverName:        DriverName,
		DefaultLinkPolicy: driver.LinkPreferProxy,
		SanitizeAddition:  SanitizeAddition,
		InstantiateCustom: instantiateCustomBaiduDriver,
		MapError:          toRockErr,
	}
}

// SanitizeAddition 在传入上游驱动前清洗配置 JSON：
// 无论输入传入何种 download_api（如 "crack" 或 "crack_video"），一律强制覆写为 "official"。
func SanitizeAddition(rawJSON string, allowOnlineAPI bool) (string, error) {
	m := make(map[string]any)
	if strings.TrimSpace(rawJSON) != "" {
		if err := json.Unmarshal([]byte(rawJSON), &m); err != nil {
			return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "invalid_json", "百度网盘凭据 JSON 格式非法", err)
		}
	}

	// 红线锁死：无条件使用官方开放平台下载接口。
	m["download_api"] = "official"
	m["custom_crack_ua"] = "netdisk"

	if !allowOnlineAPI {
		m["use_online_api"] = false
		m["api_url_address"] = ""
	} else {
		if useOnline, ok := m["use_online_api"].(bool); ok && useOnline {
			if addr, _ := m["api_url_address"].(string); strings.TrimSpace(addr) == "" {
				m["api_url_address"] = defaultOnlineAPI
			}
		} else {
			m["use_online_api"] = false
			m["api_url_address"] = ""
		}
	}

	if _, ok := m["order_by"]; !ok {
		m["order_by"] = "name"
	}
	if _, ok := m["order_direction"]; !ok {
		m["order_direction"] = "asc"
	}
	if _, ok := m["upload_thread"]; !ok {
		m["upload_thread"] = "3"
	}
	if _, ok := m["upload_timeout"]; !ok {
		m["upload_timeout"] = 60
	}
	if _, ok := m["upload_api"]; !ok {
		m["upload_api"] = "https://d.pcs.baidu.com"
	}
	if _, ok := m["use_dynamic_upload_api"]; !ok {
		m["use_dynamic_upload_api"] = true
	}

	rootPath, _ := m["root_folder_path"].(string)
	rootPath = strings.ReplaceAll(strings.TrimSpace(rootPath), "\\", "/")
	if rootPath == "" || rootPath == "/" || rootPath == "." {
		rootPath = "/"
	} else {
		rootPath = stdpath.Clean("/" + strings.TrimPrefix(rootPath, "/"))
	}
	m["root_folder_path"] = rootPath

	if isWebSessionAddition(m) {
		m["auth_mode"] = "web_cookie"
		m["use_online_api"] = false
		m["api_url_address"] = ""
		bdussVal, _ := m["bduss"].(string)
		rawCk, _ := m["cookie"].(string)
		if strings.TrimSpace(bdussVal) == "" {
			bdussVal = extractCookiePair(rawCk, "BDUSS")
		}
		if strings.TrimSpace(bdussVal) == "" {
			return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "missing_bduss", "缺少百度网盘网页会话凭证 BDUSS，请重新扫码登录", nil)
		}
		m["bduss"] = strings.TrimSpace(bdussVal)
		out, err := json.Marshal(m)
		if err != nil {
			return "", errs.Wrap(errs.ErrNetwork, DriverName, "sanitize", err)
		}
		return string(out), nil
	}

	rt, _ := m["refresh_token"].(string)
	if strings.TrimSpace(rt) == "" {
		return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "missing_refresh_token", "缺少百度网盘 refresh_token，请完成 OAuth 授权", nil)
	}

	useOnlineNow, _ := m["use_online_api"].(bool)
	if !useOnlineNow {
		cid, _ := m["client_id"].(string)
		csec, _ := m["client_secret"].(string)
		if strings.TrimSpace(cid) == "" || strings.TrimSpace(csec) == "" {
			return "", errs.WrapWithDetail(
				errs.ErrNeedRelogin,
				DriverName,
				"sanitize",
				"missing_oauth_app",
				"默认禁用第三方在线刷新服务，请提供百度开放平台自建应用的 client_id 与 client_secret",
				nil,
			)
		}
	}

	out, err := json.Marshal(m)
	if err != nil {
		return "", errs.Wrap(errs.ErrNetwork, DriverName, "sanitize", err)
	}
	return string(out), nil
}

// BuildAuthorizeURL 生成百度开放平台本地回环 OAuth2 授权地址。
func BuildAuthorizeURL(clientID, redirectURI, state string) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", strings.TrimSpace(clientID))
	q.Set("redirect_uri", strings.TrimSpace(redirectURI))
	q.Set("scope", "basic,netdisk")
	if state != "" {
		q.Set("state", state)
	}
	return baiduAuthorizeEndpoint + "?" + q.Encode()
}

// OAuthTokens 承载本地 OAuth 授权码换回的令牌结果（调用方用完后应立即加密入库并擦除）。
type OAuthTokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

// ExchangeAuthCode 使用本机直连请求将授权码换取百度 OAuth 令牌（带显式超时）。
func ExchangeAuthCode(ctx context.Context, httpCli *http.Client, clientID, clientSecret, code, redirectURI string) (*OAuthTokens, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	if httpCli == nil {
		httpCli = &http.Client{Transport: driver.NewPolicyTransport(nil)}
	}

	q := url.Values{}
	q.Set("grant_type", "authorization_code")
	q.Set("code", strings.TrimSpace(code))
	q.Set("client_id", strings.TrimSpace(clientID))
	q.Set("client_secret", strings.TrimSpace(clientSecret))
	q.Set("redirect_uri", strings.TrimSpace(redirectURI))

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, baiduOAuthExchangeEndpoint+"?"+q.Encode(), nil)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "oauth_exchange", err)
	}

	resp, err := httpCli.Do(req)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "oauth_exchange", err)
	}
	defer resp.Body.Close()

	var payload struct {
		AccessToken      string `json:"access_token"`
		RefreshToken     string `json:"refresh_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "oauth_exchange", err)
	}
	if payload.Error != "" || payload.RefreshToken == "" {
		return nil, errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"oauth_exchange",
			"oauth_exchange_failed",
			fmt.Sprintf("百度 OAuth 换取令牌失败: %s (%s)", payload.Error, payload.ErrorDescription),
			nil,
		)
	}
	return &OAuthTokens{
		AccessToken:  payload.AccessToken,
		RefreshToken: payload.RefreshToken,
	}, nil
}

func toRockErr(op string, err error) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())

	switch {
	case strings.Contains(msg, "empty files are not allowed by baidu netdisk"):
		return errs.WrapWithDetail(
			errs.ErrNotSupported,
			DriverName,
			op,
			"empty_file_not_allowed",
			"百度网盘官方接口不支持直接上传 0 字节空文件",
			err,
		)
	case strings.Contains(msg, "errno: 111") || strings.Contains(msg, "errno: 20016") || strings.Contains(msg, "errno: 20017"):
		return errs.WrapWithDetail(errs.ErrTokenExpired, DriverName, op, "token_expired", "百度网盘访问令牌已过期", err)
	case strings.Contains(msg, "errno: -6") ||
		strings.Contains(msg, "invalid_grant") ||
		strings.Contains(msg, "invalid_client") ||
		strings.Contains(msg, "empty clientid or clientsecret") ||
		strings.Contains(msg, "wrong refresh token"):
		return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, op, "auth_invalid", "百度网盘登录授权已失效，请重新授权", err)
	case strings.Contains(msg, "errno: 31034") ||
		strings.Contains(msg, "errno: 31045") ||
		strings.Contains(msg, "errno: 31326") ||
		strings.Contains(msg, "frequency limit"):
		return errs.WrapWithDetail(errs.ErrRateLimited, DriverName, op, "baidu_rate_limit", "百度网盘接口触发限流，请稍后重试", err)
	case strings.Contains(msg, "errno: -9") || strings.Contains(msg, "errno: 31066"):
		return errs.Wrap(errs.ErrNotFound, DriverName, op, err)
	case strings.Contains(msg, "errno: -8"):
		return errs.Wrap(errs.ErrAlreadyExists, DriverName, op, err)
	case strings.Contains(msg, "errno: -10"):
		return errs.Wrap(errs.ErrQuotaExceeded, DriverName, op, err)
	}
	return driver.DefaultMapUpstreamError(DriverName, op, err)
}
