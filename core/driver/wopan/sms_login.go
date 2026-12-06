package wopan

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-resty/resty/v2"
	wosdk "github.com/OpenListTeam/wopan-sdk-go"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

// SMSStartOutcome 表示联通云盘手机号+密码触发短信步骤结果。
type SMSStartOutcome struct {
	NeedSMS bool
	Message string
}

// SendLoginSMS 调用联通云盘官方 PC 登录接口（PcWebLogin）校验手机号密码并触发下发短信验证码。
func SendLoginSMS(ctx context.Context, phone, loginPwd, proxyURL string, customRT http.RoundTripper) (*SMSStartOutcome, error) {
	phone = strings.TrimSpace(phone)
	loginPwd = strings.TrimSpace(loginPwd)
	if phone == "" || loginPwd == "" {
		return nil, errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"sms_send",
			"missing_phone_or_pwd",
			"请填写中国联通云盘手机号与登录密码",
			nil,
		)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	rCtx := driver.WithAccountRoute(reqCtx, driver.AccountRoute{
		DriverName: DriverName,
		ProxyURL:   strings.TrimSpace(proxyURL),
	})

	cli := newWoSDKClient(customRT)
	resp, err := cli.PcWebLogin(phone, loginPwd, func(r *resty.Request) {
		r.SetContext(rCtx)
	})
	if err != nil {
		return nil, mapWoSMSLoginErr("sms_send", err)
	}
	_ = resp
	return &SMSStartOutcome{
		NeedSMS: true,
		Message: "已向手机号发送联通云盘短信验证码，请输入验证码完成登录",
	}, nil
}

// VerifyLoginSMS 调用联通云盘官方短信登录接口（PcLoginVerifyCode）直接换取 access_token 与 refresh_token。
func VerifyLoginSMS(ctx context.Context, phone, loginPwd, smsCode, proxyURL string, customRT http.RoundTripper) (map[string]any, error) {
	phone = strings.TrimSpace(phone)
	loginPwd = strings.TrimSpace(loginPwd)
	smsCode = strings.TrimSpace(smsCode)
	if phone == "" || loginPwd == "" || smsCode == "" {
		return nil, errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"sms_verify",
			"missing_fields",
			"手机号、登录密码与短信验证码均不能为空",
			nil,
		)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	rCtx := driver.WithAccountRoute(reqCtx, driver.AccountRoute{
		DriverName: DriverName,
		ProxyURL:   strings.TrimSpace(proxyURL),
	})

	cli := newWoSDKClient(customRT)
	resp, err := cli.PcLoginVerifyCode(phone, loginPwd, smsCode, func(r *resty.Request) {
		r.SetContext(rCtx)
	})
	if err != nil {
		return nil, mapWoSMSLoginErr("sms_verify", err)
	}
	if resp == nil || len(strings.TrimSpace(resp.AccessToken)) < 16 {
		return nil, errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"sms_verify",
			"empty_tokens",
			"联通云盘未返回有效令牌，请检查验证码是否正确",
			nil,
		)
	}
	return map[string]any{
		"access_token":  strings.TrimSpace(resp.AccessToken),
		"refresh_token": strings.TrimSpace(resp.RefreshToken),
		"sort_rule":     "name_asc",
	}, nil
}

func newWoSDKClient(customRT http.RoundTripper) *wosdk.WoClient {
	rt := customRT
	if rt == nil {
		rt = driver.NewPolicyTransport(nil)
	}
	hc := &http.Client{
		Transport: rt,
		Timeout:   25 * time.Second,
	}
	cli := wosdk.Default()
	cli.SetHttpClient(hc)
	cli.SetUserAgent(wosdk.DefaultUA)
	return cli
}

func mapWoSMSLoginErr(op string, err error) error {
	if err == nil {
		return nil
	}
	raw := err.Error()
	lower := strings.ToLower(raw)
	switch {
	case strings.Contains(lower, "429") || strings.Contains(raw, "频繁") || strings.Contains(lower, "403"):
		return errs.WrapWithDetail(errs.ErrRateLimited, DriverName, op, "sms_rate_limited", "联通短信请求过于频繁，请稍后再试", err)
	default:
		return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, op, "sms_auth_failed", "联通云盘登录校验失败: "+raw, err)
	}
}
