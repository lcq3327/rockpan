package baidu

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	qrcode "github.com/skip2/go-qrcode"
)

const (
	baiduDeviceCodeEndpoint = "https://openapi.baidu.com/oauth/2.0/device/code"
	baiduOpenDeviceUA       = "pan.baidu.com"
)

// DeviceQRSession 维护百度网盘开放平台设备码（Device Code Flow）扫码会话。
type DeviceQRSession struct {
	ClientID        string
	ClientSecret    string
	DeviceCode      string
	UserCode        string
	VerificationURL string
	QRDataURL       string
	IntervalSec     int
	tokenEndpoint   string
	httpCli         *http.Client
}

// DevicePollResult 描述百度设备码轮询状态。
type DevicePollResult struct {
	State    string         `json:"state"` // waiting | confirmed | expired | error
	Message  string         `json:"message"`
	Addition map[string]any `json:"-"`
}

// StartDeviceQR 请求百度开放平台设备码并生成页内 PNG DataURL 二维码。
func StartDeviceQR(ctx context.Context, clientID, clientSecret, customDeviceEndpoint, customTokenEndpoint string) (*DeviceQRSession, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	cid := strings.TrimSpace(clientID)
	csec := strings.TrimSpace(clientSecret)
	if cid == "" || csec == "" {
		return nil, errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "device_qr", "missing_app", "设备码扫码模式需填写 Client ID 与 Client Secret", nil)
	}

	devEP := baiduDeviceCodeEndpoint
	if strings.TrimSpace(customDeviceEndpoint) != "" {
		devEP = strings.TrimSpace(customDeviceEndpoint)
	}
	tokEP := baiduOAuthExchangeEndpoint
	if strings.TrimSpace(customTokenEndpoint) != "" {
		tokEP = strings.TrimSpace(customTokenEndpoint)
	}

	q := url.Values{}
	q.Set("response_type", "device_code")
	q.Set("client_id", cid)
	q.Set("scope", "basic,netdisk")

	cli := &http.Client{
		Transport: driver.NewPolicyTransport(nil),
		Timeout:   20 * time.Second,
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, devEP+"?"+q.Encode(), nil)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "device_qr", err)
	}
	req.Header.Set("User-Agent", baiduOpenDeviceUA)
	resp, err := cli.Do(req)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "device_qr", err)
	}
	var payload struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURL string `json:"verification_url"`
		QRCodeURL       string `json:"qrcode_url"`
		Interval        int    `json:"interval"`
		Error           string `json:"error"`
		ErrorDesc       string `json:"error_description"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&payload)
	_ = resp.Body.Close()

	if payload.Error != "" || payload.DeviceCode == "" {
		return nil, errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"device_qr",
			"device_code_failed",
			fmt.Sprintf("获取百度扫码设备码失败: %s (%s)", payload.Error, payload.ErrorDesc),
			nil,
		)
	}

	verifyTarget := payload.VerificationURL
	if verifyTarget == "" {
		verifyTarget = "https://openapi.baidu.com/device"
	}
	if payload.UserCode != "" && !strings.Contains(verifyTarget, "code=") {
		verifyTarget = verifyTarget + "?code=" + url.QueryEscape(payload.UserCode)
	}

	qrDataURL, err := resolveDeviceQRDataURL(reqCtx, cli, devEP, payload.QRCodeURL, verifyTarget)
	if err != nil {
		return nil, err
	}
	interval := payload.Interval
	if interval <= 0 {
		interval = 5
	}

	return &DeviceQRSession{
		ClientID:        cid,
		ClientSecret:    csec,
		DeviceCode:      payload.DeviceCode,
		UserCode:        payload.UserCode,
		VerificationURL: payload.VerificationURL,
		QRDataURL:       qrDataURL,
		IntervalSec:     interval,
		tokenEndpoint:   tokEP,
		httpCli:         cli,
	}, nil
}

func resolveDeviceQRDataURL(ctx context.Context, cli *http.Client, devEP, qrCodeURL, verifyTarget string) (string, error) {
	rawQR := strings.TrimSpace(qrCodeURL)
	if strings.HasPrefix(strings.ToLower(rawQR), "data:image/") {
		return rawQR, nil
	}
	if rawQR != "" && shouldFetchDeviceQRImage(devEP, rawQR) {
		if req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawQR, nil); err == nil {
			req.Header.Set("User-Agent", baiduOpenDeviceUA)
			if resp, doErr := cli.Do(req); doErr == nil {
				imgBytes, rErr := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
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
	pngBytes, err := qrcode.Encode(verifyTarget, qrcode.Medium, 256)
	if err != nil {
		return "", errs.Wrap(errs.ErrNetwork, DriverName, "device_qr_encode", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes), nil
}

func shouldFetchDeviceQRImage(devEP, qrCodeURL string) bool {
	qrU, err := url.Parse(qrCodeURL)
	if err != nil || (qrU.Scheme != "http" && qrU.Scheme != "https") {
		return false
	}
	host := strings.ToLower(qrU.Hostname())
	if (host == "openapi.baidu.com" || strings.HasSuffix(host, ".baidu.com")) && qrU.Scheme == "https" {
		return true
	}
	baseU, bErr := url.Parse(devEP)
	return bErr == nil && strings.EqualFold(qrU.Host, baseU.Host)
}

// Poll 轮询百度设备码是否已在手机端完成扫码确认。
func (s *DeviceQRSession) Poll(ctx context.Context) (DevicePollResult, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	q := url.Values{}
	q.Set("grant_type", "device_token")
	q.Set("code", s.DeviceCode)
	q.Set("client_id", s.ClientID)
	q.Set("client_secret", s.ClientSecret)

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, s.tokenEndpoint+"?"+q.Encode(), nil)
	if err != nil {
		return DevicePollResult{}, errs.Wrap(errs.ErrNetwork, DriverName, "device_poll", err)
	}
	req.Header.Set("User-Agent", baiduOpenDeviceUA)
	resp, err := s.httpCli.Do(req)
	if err != nil {
		return DevicePollResult{}, errs.Wrap(errs.ErrNetwork, DriverName, "device_poll", err)
	}
	var payload struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		Error        string `json:"error"`
		ErrorDesc    string `json:"error_description"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&payload)
	_ = resp.Body.Close()

	switch payload.Error {
	case "":
		if payload.RefreshToken == "" {
			return DevicePollResult{State: "waiting", Message: "等待手机百度网盘 App 扫码确认..."}, nil
		}
		return DevicePollResult{
			State:   "confirmed",
			Message: "百度网盘扫码授权成功",
			Addition: map[string]any{
				"download_api":  "official",
				"client_id":     s.ClientID,
				"client_secret": s.ClientSecret,
				"access_token":  payload.AccessToken,
				"refresh_token": payload.RefreshToken,
			},
		}, nil
	case "authorization_pending", "slow_down":
		msg := "请用手机百度网盘 App 扫码授权"
		if s.UserCode != "" {
			msg = fmt.Sprintf("请用手机扫码授权（设备确认码：%s）", s.UserCode)
		}
		return DevicePollResult{State: "waiting", Message: msg}, nil
	case "expired_token":
		return DevicePollResult{State: "expired", Message: "设备二维码已过期，请点击刷新重扫"}, nil
	default:
		return DevicePollResult{
			State:   "error",
			Message: fmt.Sprintf("百度扫码授权失败: %s (%s)", payload.Error, payload.ErrorDesc),
		}, nil
	}
}
