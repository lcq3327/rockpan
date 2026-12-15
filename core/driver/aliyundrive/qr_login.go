package aliyundrive

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vault"
	qrcode "github.com/skip2/go-qrcode"
)

const (
	defaultAliyunOpenBase       = "https://openapi.alipan.com"
	aliyunQRCreatePath          = "/oauth/authorize/qrcode"
	aliyunQRStatusPathFmt       = "/oauth/qrcode/%s/status"
	aliyunOAuthCodeExchangePath = "/oauth/access_token"
	aliyunQRMaxJSONBytes        = 64 * 1024
	aliyunQRMaxImgBytes         = 512 * 1024
)

// QREndpoints 允许单元测试注入阿里云盘开放平台二维码服务端点与 HTTP 客户端。
type QREndpoints struct {
	APIBaseURL string
	HTTPClient *http.Client
}

// QRSession 维护单次阿里云盘开放平台纯 Go 二维码登录会话。
type QRSession struct {
	mu           sync.Mutex
	apiBase      string
	clientID     string
	clientSecBuf []byte
	sid          string
	QRCodeURL    string
	QRDataURL    string
	httpCli      *http.Client
}

// QRPollResult 描述单次轮询阿里云盘二维码状态的归一化结果。
type QRPollResult struct {
	State     string         `json:"state"` // waiting | scanned | confirmed | expired | error
	Message   string         `json:"message"`
	LoginName string         `json:"login_name,omitempty"`
	Addition  map[string]any `json:"-"`
}

// Close 立即擦除会话内存中缓存的应用秘钥切片。
func (s *QRSession) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	vault.WipeBytes(s.clientSecBuf)
	s.clientSecBuf = nil
	s.mu.Unlock()
}

// StartQRLogin 请求阿里云盘开放平台创建扫码会话并生成可用于前端内嵌渲染的 DataURL 二维码。
func StartQRLogin(ctx context.Context, clientID, clientSecret string, ep *QREndpoints) (*QRSession, error) {
	cid := strings.TrimSpace(clientID)
	csec := strings.TrimSpace(clientSecret)
	if cid == "" || csec == "" {
		return nil, errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"qr_init",
			"missing_oauth_credentials",
			"请先在应用内配置阿里云盘开放平台应用的 Client ID 与 Client Secret",
			nil,
		)
	}

	apiBase := defaultAliyunOpenBase
	var httpCli *http.Client
	if ep != nil {
		if strings.TrimSpace(ep.APIBaseURL) != "" {
			apiBase = strings.TrimRight(strings.TrimSpace(ep.APIBaseURL), "/")
		}
		if ep.HTTPClient != nil {
			httpCli = ep.HTTPClient
		}
	}
	if httpCli == nil {
		httpCli = &http.Client{
			Transport: driver.NewPolicyTransport(nil),
			Timeout:   20 * time.Second,
		}
	}

	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	reqBody := map[string]any{
		"client_id":     cid,
		"client_secret": csec,
		"scopes":        []string{"user:base", "file:all:read", "file:all:write"},
		"width":         280,
		"height":        280,
	}
	rawReq, err := json.Marshal(reqBody)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "qr_init", err)
	}
	defer vault.WipeBytes(rawReq)

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, apiBase+aliyunQRCreatePath, bytes.NewReader(rawReq))
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "qr_init", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := httpCli.Do(req)
	if err != nil {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, DriverName, "qr_init", "qr_request_failed", sanitizeAliyunErrMsg(err.Error(), csec), err)
	}
	rawResp, readErr := io.ReadAll(io.LimitReader(resp.Body, aliyunQRMaxJSONBytes))
	_ = resp.Body.Close()
	if readErr != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "qr_init", readErr)
	}

	var parsed struct {
		QRCodeURL string `json:"qrCodeUrl"`
		SID       string `json:"sid"`
		Code      string `json:"code"`
		Message   string `json:"message"`
	}
	if uErr := json.Unmarshal(rawResp, &parsed); uErr != nil && resp.StatusCode < 400 {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "qr_init", uErr)
	}

	if mapped := mapAliyunOAuthHTTPError("qr_init", resp.StatusCode, parsed.Code, parsed.Message, csec); mapped != nil {
		return nil, mapped
	}

	sid := strings.TrimSpace(parsed.SID)
	if sid == "" {
		return nil, errs.WrapWithDetail(
			errs.ErrNetwork,
			DriverName,
			"qr_init",
			"empty_sid",
			"阿里云盘开放平台未返回有效的扫码会话标识 sid",
			nil,
		)
	}

	qrCodeURL := strings.TrimSpace(parsed.QRCodeURL)
	qrDataURL, err := resolveAliyunQRDataURL(reqCtx, httpCli, apiBase, qrCodeURL, sid)
	if err != nil {
		return nil, err
	}

	return &QRSession{
		apiBase:      apiBase,
		clientID:     cid,
		clientSecBuf: append([]byte(nil), csec...),
		sid:          sid,
		QRCodeURL:    qrCodeURL,
		QRDataURL:    qrDataURL,
		httpCli:      httpCli,
	}, nil
}

// Poll 查询阿里云盘二维码扫描状态，并在用户点击确认后自动换取持久 refresh_token。
func (s *QRSession) Poll(ctx context.Context) (*QRPollResult, error) {
	if s == nil || s.sid == "" {
		return nil, errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "qr_poll", "empty_session", "阿里云盘扫码会话未初始化", nil)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()

	statusURL := s.apiBase + fmt.Sprintf(aliyunQRStatusPathFmt, url.PathEscape(s.sid))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, statusURL, nil)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "qr_poll", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := s.httpCli.Do(req)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "qr_poll", err)
	}
	rawResp, readErr := io.ReadAll(io.LimitReader(resp.Body, aliyunQRMaxJSONBytes))
	_ = resp.Body.Close()
	if readErr != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "qr_poll", readErr)
	}

	var parsed struct {
		Status   string `json:"status"`
		AuthCode string `json:"authCode"`
		Code     string `json:"code"`
		Message  string `json:"message"`
	}
	_ = json.Unmarshal(rawResp, &parsed)

	if resp.StatusCode == http.StatusTooManyRequests ||
		strings.Contains(parsed.Code, "TooManyRequests") ||
		strings.Contains(parsed.Code, "LimitExceeded") {
		return nil, errs.WrapWithDetail(
			errs.ErrRateLimited,
			DriverName,
			"qr_poll",
			"rate_limited",
			"触发阿里云盘开放平台频率限制，请稍后重试",
			nil,
		)
	}

	status := strings.TrimSpace(parsed.Status)
	code := strings.TrimSpace(parsed.Code)
	switch {
	case status == "QRCodeExpired" || status == "Expired" || code == "QRCodeExpired" || code == "InvalidCode":
		return &QRPollResult{
			State:   "expired",
			Message: "二维码已过期，请点击刷新重新生成",
		}, nil
	case status == "WaitLogin" && code == "":
		return &QRPollResult{
			State:   "waiting",
			Message: "请打开手机「阿里云盘 App」扫一扫上方二维码",
		}, nil
	case status == "ScanSuccess":
		return &QRPollResult{
			State:   "scanned",
			Message: "手机已扫码，请在「阿里云盘 App」点击确认授权",
		}, nil
	case status == "LoginSuccess":
		authCode := strings.TrimSpace(parsed.AuthCode)
		if authCode == "" {
			return &QRPollResult{
				State:   "error",
				Message: "扫码确认成功但未返回授权码 authCode，请刷新二维码重试",
			}, nil
		}
		return s.exchangeAuthCode(reqCtx, authCode)
	default:
		if mapped := mapAliyunOAuthHTTPError("qr_poll", resp.StatusCode, code, parsed.Message, s.copySecretString()); mapped != nil {
			return nil, mapped
		}
		if status == "" {
			return &QRPollResult{
				State:   "waiting",
				Message: "等待「阿里云盘 App」扫码确认...",
			}, nil
		}
		return &QRPollResult{
			State:   "error",
			Message: sanitizeAliyunErrMsg(fmt.Sprintf("阿里云盘扫码状态异常 (%s): %s", status, parsed.Message), s.copySecretString()),
		}, nil
	}
}

func (s *QRSession) copySecretString() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.clientSecBuf)
}

func (s *QRSession) exchangeAuthCode(ctx context.Context, authCode string) (*QRPollResult, error) {
	csec := s.copySecretString()
	if csec == "" {
		return nil, errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"qr_exchange",
			"session_closed",
			"扫码会话密钥已释放，请重新生成二维码",
			nil,
		)
	}

	reqPayload := map[string]any{
		"client_id":     s.clientID,
		"client_secret": csec,
		"grant_type":    "authorization_code",
		"code":          strings.TrimSpace(authCode),
	}
	rawReq, err := json.Marshal(reqPayload)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "qr_exchange", err)
	}
	defer vault.WipeBytes(rawReq)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.apiBase+aliyunOAuthCodeExchangePath, bytes.NewReader(rawReq))
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "qr_exchange", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := s.httpCli.Do(req)
	if err != nil {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, DriverName, "qr_exchange", "exchange_request_failed", sanitizeAliyunErrMsg(err.Error(), csec), err)
	}
	rawResp, readErr := io.ReadAll(io.LimitReader(resp.Body, aliyunQRMaxJSONBytes))
	_ = resp.Body.Close()
	defer vault.WipeBytes(rawResp)
	if readErr != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "qr_exchange", readErr)
	}

	var tokResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		Code         string `json:"code"`
		Message      string `json:"message"`
	}
	if uErr := json.Unmarshal(rawResp, &tokResp); uErr != nil && resp.StatusCode < 400 {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "qr_exchange", uErr)
	}

	if mapped := mapAliyunOAuthHTTPError("qr_exchange", resp.StatusCode, tokResp.Code, tokResp.Message, csec); mapped != nil {
		return nil, mapped
	}

	rt := strings.TrimSpace(tokResp.RefreshToken)
	if rt == "" {
		return nil, errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"qr_exchange",
			"empty_refresh_token",
			"阿里云盘开放平台未返回有效 refresh_token，请重试",
			nil,
		)
	}

	addition := map[string]any{
		"use_online_api": false,
		"client_id":      s.clientID,
		"client_secret":  csec,
		"refresh_token":  rt,
		"root_folder_id": "root",
		"drive_type":     "default",
	}
	if at := strings.TrimSpace(tokResp.AccessToken); at != "" {
		addition["access_token"] = at
	}
	s.Close()

	return &QRPollResult{
		State:    "confirmed",
		Message:  "阿里云盘扫码授权成功",
		Addition: addition,
	}, nil
}

func resolveAliyunQRDataURL(ctx context.Context, cli *http.Client, apiBase, qrCodeURL, sid string) (string, error) {
	if strings.HasPrefix(strings.ToLower(qrCodeURL), "data:image/") {
		return qrCodeURL, nil
	}

	if qrCodeURL != "" && shouldFetchAliyunQRImage(apiBase, qrCodeURL) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, qrCodeURL, nil)
		if err == nil {
			resp, doErr := cli.Do(req)
			if doErr == nil {
				imgBytes, rErr := io.ReadAll(io.LimitReader(resp.Body, aliyunQRMaxImgBytes))
				ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
				_ = resp.Body.Close()
				if rErr == nil && resp.StatusCode == http.StatusOK && len(imgBytes) > 0 && strings.HasPrefix(ct, "image/") {
					if semi := strings.IndexByte(ct, ';'); semi >= 0 {
						ct = strings.TrimSpace(ct[:semi])
					}
					return fmt.Sprintf("data:%s;base64,%s", ct, base64.StdEncoding.EncodeToString(imgBytes)), nil
				}
			}
		}
	}

	target := qrCodeURL
	if target == "" {
		target = "https://www.alipan.com/o/oauth/authorize?sid=" + url.QueryEscape(sid)
	}
	pngBytes, err := qrcode.Encode(target, qrcode.Medium, 256)
	if err != nil {
		return "", errs.Wrap(errs.ErrNetwork, DriverName, "qr_encode", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes), nil
}

func shouldFetchAliyunQRImage(apiBase, qrCodeURL string) bool {
	qrU, err := url.Parse(qrCodeURL)
	if err != nil || (qrU.Scheme != "http" && qrU.Scheme != "https") {
		return false
	}
	host := strings.ToLower(qrU.Hostname())
	if host == "openapi.alipan.com" || host == "openapi.aliyundrive.com" {
		return true
	}
	baseU, bErr := url.Parse(apiBase)
	return bErr == nil && strings.EqualFold(qrU.Host, baseU.Host)
}

func mapAliyunOAuthHTTPError(op string, statusCode int, code, msg, secretToMask string) error {
	cleanMsg := sanitizeAliyunErrMsg(strings.TrimSpace(msg), secretToMask)
	lowCode := strings.ToLower(strings.TrimSpace(code))

	if statusCode == http.StatusTooManyRequests ||
		strings.Contains(lowCode, "toomanyrequests") ||
		strings.Contains(lowCode, "limitexceeded") {
		detail := "触发阿里云盘开放平台请求频率限制，请稍后重试"
		if cleanMsg != "" {
			detail = cleanMsg
		}
		return errs.WrapWithDetail(errs.ErrRateLimited, DriverName, op, "rate_limited", detail, nil)
	}

	if statusCode == http.StatusUnauthorized ||
		statusCode == http.StatusForbidden ||
		strings.Contains(lowCode, "invalidclient") ||
		strings.Contains(lowCode, "invalid_client") ||
		strings.Contains(lowCode, "unauthorized") {
		detail := "阿里云盘应用 Client ID 或 Client Secret 无效，请检查后重试"
		if cleanMsg != "" {
			detail = detail + "（" + cleanMsg + "）"
		}
		return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, op, "invalid_client", detail, nil)
	}

	if statusCode >= 400 || code != "" {
		raw := fmt.Sprintf("HTTP %d %s: %s", statusCode, code, cleanMsg)
		mapped := toRockErr(op, fmt.Errorf("%s", sanitizeAliyunErrMsg(raw, secretToMask)))
		if errors.Is(mapped, errs.ErrNeedRelogin) || errors.Is(mapped, errs.ErrRateLimited) {
			return mapped
		}
		return errs.WrapWithDetail(errs.ErrNetwork, DriverName, op, "oauth_http_error", sanitizeAliyunErrMsg(raw, secretToMask), nil)
	}
	return nil
}

func sanitizeAliyunErrMsg(msg, secretToMask string) string {
	out := msg
	if secretToMask != "" {
		out = strings.ReplaceAll(out, secretToMask, "***")
	}
	return vault.Redact(out)
}
