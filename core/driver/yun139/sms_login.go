package yun139

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vault"
)

// SMSLoginResult 表示移动云盘手机号+密码两阶段登录的中间或最终结果。
type SMSLoginResult struct {
	NeedSMS  bool
	Message  string
	Addition map[string]any
}

// SMSLoginSession 维护单次移动云盘手机号+139邮箱密码+短信验证码两阶段登录上下文。
type SMSLoginSession struct {
	mu      sync.Mutex
	drv     rockpanfacade.Driver
	proxy   string
	spaceTy string
}

// StartSMSLogin 发起移动云盘第 1 步登录：
// 若无需二次校验则直接换回长效 Authorization；若触发 139 邮箱短信校验则自动发送短信并保留会话 Cookie 等待第 2 步提交验证码。
func StartSMSLogin(ctx context.Context, phone, loginPwd, spaceType, proxyURL string) (*SMSLoginSession, *SMSLoginResult, error) {
	phone = strings.TrimSpace(phone)
	loginPwd = strings.TrimSpace(loginPwd)
	if phone == "" || loginPwd == "" {
		return nil, nil, errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"sms_start",
			"missing_phone_or_pwd",
			"请填写中国移动手机号与 139 邮箱密码（未设过可在 139 邮箱重置）",
			nil,
		)
	}
	spaceType = strings.TrimSpace(spaceType)
	if spaceType == "" || spaceType == "personal" {
		spaceType = "personal_new"
	}

	initMap := map[string]any{
		"username":         phone,
		"password":         loginPwd,
		"type":             spaceType,
		"client_type":      "pc",
		"report_real_size": true,
	}
	initBytes, err := json.Marshal(initMap)
	if err != nil {
		return nil, nil, errs.Wrap(errs.ErrNetwork, DriverName, "sms_start", err)
	}
	defer vault.WipeBytes(initBytes)

	d, err := rockpanfacade.NewUninitDriver(DriverName, "", string(initBytes))
	if err != nil {
		return nil, nil, errs.Wrap(errs.ErrNetwork, DriverName, "sms_start", err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rCtx := driver.WithAccountRoute(reqCtx, driver.AccountRoute{
		DriverName: DriverName,
		ProxyURL:   strings.TrimSpace(proxyURL),
	})

	initErr := d.Init(rCtx)
	if initErr == nil {
		addMap, extErr := extractCleanAddition(rCtx, d)
		if extErr != nil {
			return nil, nil, extErr
		}
		return nil, &SMSLoginResult{
			NeedSMS:  false,
			Message:  "移动云盘账号密码验证通过，已获取长效令牌",
			Addition: addMap,
		}, nil
	}

	if strings.Contains(initErr.Error(), "139 Mail SMS verification code sent") {
		sess := &SMSLoginSession{
			drv:     d,
			proxy:   strings.TrimSpace(proxyURL),
			spaceTy: spaceType,
		}
		return sess, &SMSLoginResult{
			NeedSMS: true,
			Message: "已向手机号发送 139 邮箱登录验证码，请输入 6 位短信码完成登录",
		}, nil
	}

	_ = d.Drop(rCtx)
	return nil, nil, toRockErr("sms_start", initErr)
}

// VerifySMS 提交第 2 步短信验证码并换取移动云盘长效客户端凭据。
func (s *SMSLoginSession) VerifySMS(ctx context.Context, smsCode string) (*SMSLoginResult, error) {
	smsCode = strings.TrimSpace(smsCode)
	if smsCode == "" {
		return nil, errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"sms_verify",
			"empty_sms_code",
			"请输入收到的短信验证码",
			nil,
		)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.drv == nil {
		return nil, errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"sms_verify",
			"session_closed",
			"短信验证会话已失效，请重新获取验证码",
			nil,
		)
	}

	patchBytes, _ := json.Marshal(map[string]any{"sms_code": smsCode})
	defer vault.WipeBytes(patchBytes)
	if err := json.Unmarshal(patchBytes, s.drv.GetAddition()); err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "sms_verify", err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rCtx := driver.WithAccountRoute(reqCtx, driver.AccountRoute{
		DriverName: DriverName,
		ProxyURL:   s.proxy,
	})

	if err := s.drv.Init(rCtx); err != nil {
		return nil, toRockErr("sms_verify", err)
	}

	addMap, err := extractCleanAddition(rCtx, s.drv)
	s.drv = nil
	if err != nil {
		return nil, err
	}
	return &SMSLoginResult{
		NeedSMS:  false,
		Message:  "移动云盘短信验证成功，已生成长效令牌",
		Addition: addMap,
	}, nil
}

// Close 主动清理未完成的驱动实例。
func (s *SMSLoginSession) Close(ctx context.Context) {
	if s == nil {
		return
	}
	s.mu.Lock()
	d := s.drv
	s.drv = nil
	s.mu.Unlock()
	if d != nil {
		_ = d.Drop(ctx)
	}
}

func extractCleanAddition(ctx context.Context, d rockpanfacade.Driver) (map[string]any, error) {
	defer func() { _ = d.Drop(ctx) }()

	raw, err := json.Marshal(d.GetAddition())
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "sms_extract", err)
	}
	defer vault.WipeBytes(raw)

	out := make(map[string]any)
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "sms_extract", err)
	}
	// 已经拿到长效 authorization 后，不再保留一次性短信码与明文密码字段，降低攻击面。
	delete(out, "sms_code")
	if auth, _ := out["authorization"].(string); strings.TrimSpace(auth) != "" {
		delete(out, "password")
	}
	return out, nil
}
