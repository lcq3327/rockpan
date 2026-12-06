package baidu

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	qrcode "github.com/skip2/go-qrcode"
)

const baiduDeviceCodeEndpoint = "https://openapi.baidu.com/oauth/2.0/device/code"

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

	pngBytes, err := qrcode.Encode(verifyTarget, qrcode.Medium, 256)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "device_qr_encode", err)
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
		QRDataURL:       "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes),
		IntervalSec:     interval,
		tokenEndpoint:   tokEP,
		httpCli:         cli,
	}, nil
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
