// Package onedrive 基于上游 drivers/onedrive 接入 Microsoft OneDrive（全球版/世纪互联/SharePoint）：
// 1. 零修改 third_party，通过空白导入触发上游注册 "Onedrive" 驱动构造器；
// 2. 严守 D-010 安全策略：默认关闭第三方在线刷新服务，强制走本机中继保护 Bearer 与 Graph 流量；
// 3. 注册微软登录与 Graph 域名 FallbackDomains，确保无 ctx 后台令牌续期同走账号代理路由。
package onedrive

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	stdpath "path"
	"strings"
	"time"

	// 触发上游 drivers/onedrive 的 init() 注册 "Onedrive" 驱动（零修改 third_party）。
	_ "github.com/OpenListTeam/OpenList/v4/drivers/onedrive"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vault"
)

// DriverName 为上游 OpenList 注册的 OneDrive 驱动标准名称。
const DriverName = "Onedrive"

const (
	defaultOnlineRenewEndpoint = "https://api.oplist.org/onedrive/renewapi"
	defaultLoopbackCallback    = "http://localhost"
)

// Register 向 core/driver 全局适配表注册 OneDrive 驱动规范。
func Register() {
	driver.RegisterAdapter(Spec())
}

// Spec 返回 OneDrive 驱动适配规范（强制本机中继并绑定微软域名代理兜底）。
func Spec() driver.AdapterSpec {
	return driver.AdapterSpec{
		DriverName:        DriverName,
		DefaultLinkPolicy: driver.LinkMustProxy,
		FallbackDomains: []string{
			"microsoftonline.com",
			"microsoft.com",
			"live.com",
			"office.com",
			"sharepoint.com",
			"1drv.com",
			"partner.microsoftonline.cn",
			"microsoftgraph.chinacloudapi.cn",
		},
		SanitizeAddition: SanitizeAddition,
		MapError:         toRockErr,
	}
}

// SanitizeAddition 默认关闭第三方在线刷新服务（D-010），校验区域枚举、refresh_token 与自建 OAuth 凭据。
func SanitizeAddition(rawJSON string, allowOnlineAPI bool) (string, error) {
	m := make(map[string]any)
	if strings.TrimSpace(rawJSON) != "" {
		if err := json.Unmarshal([]byte(rawJSON), &m); err != nil {
			return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "invalid_json", "OneDrive 凭据配置 JSON 格式非法", err)
		}
	}

	if !allowOnlineAPI {
		m["use_online_api"] = false
		m["api_url_address"] = ""
	} else {
		if useOnline, ok := m["use_online_api"].(bool); ok && useOnline {
			if addr, _ := m["api_url_address"].(string); strings.TrimSpace(addr) == "" {
				m["api_url_address"] = defaultOnlineRenewEndpoint
			}
		} else {
			m["use_online_api"] = false
			m["api_url_address"] = ""
		}
	}

	region, _ := m["region"].(string)
	region = strings.ToLower(strings.TrimSpace(region))
	switch region {
	case "global", "cn", "us", "de":
	default:
		region = "global"
	}
	m["region"] = region

	refreshTok, _ := m["refresh_token"].(string)
	refreshTok = strings.TrimSpace(refreshTok)
	if refreshTok == "" {
		return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "missing_refresh_token", "缺少 OneDrive refresh_token，请填写有效的刷新令牌", nil)
	}
	m["refresh_token"] = refreshTok

	useOnlineNow, _ := m["use_online_api"].(bool)
	if !useOnlineNow {
		cid, _ := m["client_id"].(string)
		appSec, _ := m["client_secret"].(string)
		cid = strings.TrimSpace(cid)
		appSec = strings.TrimSpace(appSec)
		if cid == "" || appSec == "" {
			return "", errs.WrapWithDetail(
				errs.ErrNeedRelogin,
				DriverName,
				"sanitize",
				"missing_oauth_credentials",
				"未启用公共授权通道时，请填写自建 Microsoft Entra ID 应用的 Client ID 与 Client Secret",
				nil,
			)
		}
		m["client_id"] = cid
		m["client_secret"] = appSec
		if ruri, _ := m["redirect_uri"].(string); strings.TrimSpace(ruri) == "" {
			m["redirect_uri"] = defaultLoopbackCallback
		} else {
			m["redirect_uri"] = strings.TrimSpace(ruri)
		}
	}

	if sp, _ := m["is_sharepoint"].(bool); sp {
		if siteID, _ := m["site_id"].(string); strings.TrimSpace(siteID) != "" {
			m["site_id"] = strings.TrimSpace(siteID)
		}
	}

	chunkSize := 5
	switch v := m["chunk_size"].(type) {
	case float64:
		chunkSize = int(v)
	case int:
		chunkSize = v
	}
	if chunkSize < 1 || chunkSize > 60 {
		chunkSize = 5
	}
	m["chunk_size"] = chunkSize

	rootPath, _ := m["root_folder_path"].(string)
	rootPath = strings.ReplaceAll(strings.TrimSpace(rootPath), "\\", "/")
	if strings.ContainsRune(rootPath, 0) {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "sanitize", "invalid_root_path", "OneDrive 起始目录包含非法空字符", nil)
	}
	for _, seg := range strings.Split(rootPath, "/") {
		if seg == ".." {
			return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "sanitize", "invalid_root_path", "OneDrive 起始目录不可包含 ..", nil)
		}
	}
	if rootPath == "" || rootPath == "/" || rootPath == "." {
		rootPath = "/"
	} else {
		rootPath = stdpath.Clean("/" + strings.TrimPrefix(rootPath, "/"))
	}
	m["root_folder_path"] = rootPath
	m["enable_direct_upload"] = false

	out, err := json.Marshal(m)
	if err != nil {
		return "", errs.Wrap(errs.ErrNetwork, DriverName, "sanitize", err)
	}
	return string(out), nil
}

func toRockErr(op string, err error) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())

	switch {
	case strings.Contains(msg, "invalid_grant") ||
		strings.Contains(msg, "invalid_client") ||
		strings.Contains(msg, "aadsts70000") ||
		strings.Contains(msg, "aadsts70008") ||
		strings.Contains(msg, "aadsts700016"):
		return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, op, "onedrive_oauth_revoked", "OneDrive 授权已失效或被撤销，请重新更新 OAuth 凭据", err)
	case strings.Contains(msg, "invalidauthenticationtoken") || strings.Contains(msg, "401") || strings.Contains(msg, "unauthorized"):
		return errs.WrapWithDetail(errs.ErrTokenExpired, DriverName, op, "onedrive_token_expired", "OneDrive 访问令牌已过期，请刷新会话", err)
	case strings.Contains(msg, "activitylimitreached") || strings.Contains(msg, "throttled") || strings.Contains(msg, "429"):
		return errs.WrapWithDetail(errs.ErrRateLimited, DriverName, op, "onedrive_rate_limit", "触发 Microsoft Graph 请求频率限制，请稍后重试", err)
	case strings.Contains(msg, "itemnotfound") || strings.Contains(msg, "404") || strings.Contains(msg, "not found"):
		return errs.Wrap(errs.ErrNotFound, DriverName, op, err)
	case strings.Contains(msg, "quotalimitreached") || strings.Contains(msg, "507") || strings.Contains(msg, "insufficient"):
		return errs.Wrap(errs.ErrQuotaExceeded, DriverName, op, err)
	case strings.Contains(msg, "accessdenied") || strings.Contains(msg, "403") || strings.Contains(msg, "forbidden"):
		return errs.Wrap(errs.ErrPermission, DriverName, op, err)
	}
	return driver.DefaultMapUpstreamError(DriverName, op, err)
}

func normalizeOneDriveRegion(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "cn":
		return "cn"
	case "us":
		return "us"
	case "de":
		return "de"
	default:
		return "global"
	}
}

func oauthAuthorityHost(region string) string {
	switch normalizeOneDriveRegion(region) {
	case "cn":
		return "https://login.chinacloudapi.cn"
	case "us":
		return "https://login.microsoftonline.us"
	case "de":
		return "https://login.microsoftonline.de"
	default:
		return "https://login.microsoftonline.com"
	}
}

// GeneratePKCE 生成符合 RFC 7636 的 S256 PKCE verifier 与 challenge。
func GeneratePKCE() (verifier string, challenge string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	verifier = base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

// BuildAuthorizeURL 生成带 PKCE S256 与离线授权（offline_access）的 Microsoft OneDrive OAuth2 授权链接。
func BuildAuthorizeURL(region, clientID, redirectURI, state, codeChallenge string) string {
	q := url.Values{}
	q.Set("client_id", strings.TrimSpace(clientID))
	q.Set("response_type", "code")
	q.Set("redirect_uri", strings.TrimSpace(redirectURI))
	q.Set("response_mode", "query")
	q.Set("scope", "offline_access Files.ReadWrite.All")
	if state != "" {
		q.Set("state", state)
	}
	if codeChallenge != "" {
		q.Set("code_challenge", codeChallenge)
		q.Set("code_challenge_method", "S256")
	}
	return oauthAuthorityHost(region) + "/common/oauth2/v2.0/authorize?" + q.Encode()
}

// OAuthTokens 承载 Microsoft Entra ID 本地 OAuth2 PKCE 换回的令牌结果。
type OAuthTokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

// ExchangeAuthCode 经指定账号代理将授权码换取 OneDrive OAuth2 refresh_token（支持 custom endpoint 覆盖供单测使用）。
func ExchangeAuthCode(ctx context.Context, httpCli *http.Client, endpointOverride, proxyURL, region, clientID, clientSecret, code, redirectURI, codeVerifier string) (*OAuthTokens, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	rCtx := driver.WithAccountRoute(reqCtx, driver.AccountRoute{
		DriverName: DriverName,
		ProxyURL:   strings.TrimSpace(proxyURL),
	})

	if httpCli == nil {
		httpCli = &http.Client{Transport: driver.NewPolicyTransport(nil)}
	}
	endpoint := strings.TrimSpace(endpointOverride)
	if endpoint == "" {
		endpoint = oauthAuthorityHost(region) + "/common/oauth2/v2.0/token"
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", strings.TrimSpace(clientID))
	if strings.TrimSpace(clientSecret) != "" {
		form.Set("client_secret", strings.TrimSpace(clientSecret))
	}
	form.Set("code", strings.TrimSpace(code))
	form.Set("redirect_uri", strings.TrimSpace(redirectURI))
	if strings.TrimSpace(codeVerifier) != "" {
		form.Set("code_verifier", strings.TrimSpace(codeVerifier))
	}

	req, err := http.NewRequestWithContext(rCtx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "oauth_exchange", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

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
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&payload); err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "oauth_exchange", err)
	}
	if payload.Error != "" || strings.TrimSpace(payload.RefreshToken) == "" {
		return nil, errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"oauth_exchange",
			"oauth_exchange_failed",
			vault.Redact(fmt.Sprintf("OneDrive OAuth 换取令牌失败: %s (%s)", payload.Error, payload.ErrorDescription)),
			nil,
		)
	}
	return &OAuthTokens{
		AccessToken:  strings.TrimSpace(payload.AccessToken),
		RefreshToken: strings.TrimSpace(payload.RefreshToken),
	}, nil
}
