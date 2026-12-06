// Package gdrive 实现谷歌云盘（上游注册名 "GoogleDrive"）自建 OAuth2 合规清洗、Bearer 强制中继、代理预检与错误映射。
package gdrive

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

// DriverName 为上游 OpenList 注册的 Google Drive 驱动名。
const DriverName = "GoogleDrive"

const (
	googleAuthorizeEndpoint     = "https://accounts.google.com/o/oauth2/v2/auth"
	googleOAuthExchangeEndpoint = "https://oauth2.googleapis.com/token"
	defaultGoogleOnlineAPI      = "https://api.oplist.org/googleui/renewapi"
)

// Register 向 core/driver 注册谷歌云盘适配规范。
func Register() {
	driver.RegisterAdapter(Spec())
}

// Spec 返回谷歌云盘适配规范：
// 1. DefaultLinkPolicy=LinkMustProxy（下载请求带 Authorization: Bearer，绝不可经 302 暴露给外部进程）；
// 2. FallbackDomains 覆盖 googleapis.com 与 google.com，确保上游无 ctx 的 refreshToken() 同样走代理；
// 3. 强制关闭第三方在线刷新服务（D-010）。
func Spec() driver.AdapterSpec {
	return driver.AdapterSpec{
		DriverName:        DriverName,
		DefaultLinkPolicy: driver.LinkMustProxy,
		FallbackDomains:   []string{"googleapis.com", "google.com"},
		SanitizeAddition:  SanitizeAddition,
		MapError:          toRockErr,
	}
}

// SanitizeAddition 默认关闭第三方在线刷新服务（D-010），仅当用户显式勾选确认（allowOnlineAPI=true，D-015）时放行 OpenList 官方续期接口。
func SanitizeAddition(rawJSON string, allowOnlineAPI bool) (string, error) {
	m := make(map[string]any)
	if strings.TrimSpace(rawJSON) != "" {
		if err := json.Unmarshal([]byte(rawJSON), &m); err != nil {
			return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "invalid_json", "Google Drive 凭据 JSON 格式非法", err)
		}
	}

	if !allowOnlineAPI {
		m["use_online_api"] = false
		m["api_url_address"] = ""
	} else {
		if useOnline, ok := m["use_online_api"].(bool); ok && useOnline {
			if addr, _ := m["api_url_address"].(string); strings.TrimSpace(addr) == "" {
				m["api_url_address"] = defaultGoogleOnlineAPI
			}
		} else {
			m["use_online_api"] = false
			m["api_url_address"] = ""
		}
	}

	if rootID, _ := m["root_folder_id"].(string); strings.TrimSpace(rootID) == "" {
		m["root_folder_id"] = "root"
	}
	if _, ok := m["chunk_size"]; !ok {
		m["chunk_size"] = 5
	}

	rt, _ := m["refresh_token"].(string)
	if strings.TrimSpace(rt) == "" {
		return "", errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"sanitize",
			"missing_refresh_token",
			"缺少 Google Drive refresh_token，请完成一键授权或粘贴令牌",
			nil,
		)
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
				"missing_oauth_credentials",
				"未启用公共授权通道时，请填写自建 Google Cloud OAuth2 的 client_id 与 client_secret",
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

// BuildAuthorizeURL 生成带 PKCE S256 与离线授权（offline）的 Google OAuth2 授权链接。
func BuildAuthorizeURL(clientID, redirectURI, state, codeChallenge string) string {
	q := url.Values{}
	q.Set("client_id", strings.TrimSpace(clientID))
	q.Set("redirect_uri", strings.TrimSpace(redirectURI))
	q.Set("response_type", "code")
	q.Set("scope", "https://www.googleapis.com/auth/drive")
	q.Set("access_type", "offline")
	q.Set("prompt", "consent")
	if state != "" {
		q.Set("state", state)
	}
	if codeChallenge != "" {
		q.Set("code_challenge", codeChallenge)
		q.Set("code_challenge_method", "S256")
	}
	return googleAuthorizeEndpoint + "?" + q.Encode()
}

// OAuthTokens 承载本地 OAuth2 PKCE 换回的令牌结果。
type OAuthTokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

// ExchangeAuthCode 经指定账号代理将授权码换取 Google OAuth2 refresh_token（带 30s 超时）。
func ExchangeAuthCode(ctx context.Context, proxyURL, clientID, clientSecret, code, redirectURI, codeVerifier string) (*OAuthTokens, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	pt := driver.NewPolicyTransport(nil)
	rCtx := driver.WithAccountRoute(reqCtx, driver.AccountRoute{
		DriverName: DriverName,
		ProxyURL:   strings.TrimSpace(proxyURL),
	})

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", strings.TrimSpace(code))
	form.Set("client_id", strings.TrimSpace(clientID))
	form.Set("client_secret", strings.TrimSpace(clientSecret))
	form.Set("redirect_uri", strings.TrimSpace(redirectURI))
	if codeVerifier != "" {
		form.Set("code_verifier", codeVerifier)
	}

	req, err := http.NewRequestWithContext(rCtx, http.MethodPost, googleOAuthExchangeEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "oauth_exchange", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := (&http.Client{Transport: pt}).Do(req)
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
			fmt.Sprintf("Google OAuth 换取令牌失败: %s (%s)", payload.Error, payload.ErrorDescription),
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
	case strings.Contains(msg, "only files with binary content can be downloaded") ||
		strings.Contains(msg, "filenotdownloadable") ||
		strings.Contains(msg, "cannotdownloadfile") ||
		strings.Contains(msg, "application/vnd.google-apps."):
		return errs.WrapWithDetail(
			errs.ErrNotSupported,
			DriverName,
			op,
			"google_docs_non_binary",
			"Google 在线原生文档不含二进制字节流，无法直接作为普通文件下载",
			err,
		)
	case strings.Contains(msg, "invalid_grant") ||
		strings.Contains(msg, "invalid_client") ||
		strings.Contains(msg, "unauthorized_client") ||
		strings.Contains(msg, "token has been expired or revoked") ||
		strings.Contains(msg, "empty clientid or clientsecret"):
		return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, op, "oauth_revoked", "Google Drive 授权已失效或被撤销，请重新授权", err)
	case strings.Contains(msg, "storagequotaexceeded"):
		return errs.Wrap(errs.ErrQuotaExceeded, DriverName, op, err)
	case strings.Contains(msg, "userratelimitexceeded") ||
		strings.Contains(msg, "ratelimitexceeded") ||
		strings.Contains(msg, "downloadquotaexceeded") ||
		strings.Contains(msg, "quotaexceeded"):
		return errs.WrapWithDetail(errs.ErrRateLimited, DriverName, op, "gdrive_rate_limit", "触发 Google Drive API 速率或下载限额，请稍后重试", err)
	case strings.Contains(msg, "filenotfound") || strings.Contains(msg, "file not found"):
		return errs.Wrap(errs.ErrNotFound, DriverName, op, err)
	case strings.Contains(msg, "invalid credentials") || strings.Contains(msg, "autherror"):
		return errs.Wrap(errs.ErrTokenExpired, DriverName, op, err)
	}
	return driver.DefaultMapUpstreamError(DriverName, op, err)
}
