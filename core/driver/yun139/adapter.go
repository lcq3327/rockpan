// Package yun139 实现中国移动云盘（上游注册名 "139Yun"）的配置清洗与统一错误归类。
package yun139

import (
	"encoding/json"
	"strings"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

// DriverName 为上游 OpenList 注册的标准名称（注意不是 "Yun139"）。
const DriverName = "139Yun"

// Spec 返回移动云盘适配规范。
func Spec() driver.AdapterSpec {
	return driver.AdapterSpec{
		DriverName:        DriverName,
		DefaultLinkPolicy: driver.LinkAuto,
		SanitizeAddition:  SanitizeAddition,
		MapError:          toRockErr,
	}
}

// Register 将 139Yun 适配规范注册到全局驱动表。
func Register() {
	driver.RegisterAdapter(Spec())
}

// SanitizeAddition 校验并补齐 139Yun 默认配置（默认使用新个人云 personal_new 与 pc 客户端上传限额）。
func SanitizeAddition(rawJSON string, _ bool) (string, error) {
	m := make(map[string]any)
	if strings.TrimSpace(rawJSON) != "" {
		if err := json.Unmarshal([]byte(rawJSON), &m); err != nil {
			return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "invalid_json", "139 云盘凭据 JSON 格式非法", err)
		}
	}
	typ, _ := m["type"].(string)
	typ = strings.TrimSpace(typ)
	if typ == "" || typ == "personal" {
		m["type"] = "personal_new"
	}
	if _, ok := m["client_type"]; !ok {
		m["client_type"] = "pc"
	}
	if _, ok := m["report_real_size"]; !ok {
		m["report_real_size"] = true
	}

	auth, _ := m["authorization"].(string)
	auth = strings.TrimSpace(auth)
	if len(auth) >= 6 && strings.EqualFold(auth[:6], "basic ") {
		auth = strings.TrimSpace(auth[6:])
	}
	if auth != "" {
		m["authorization"] = auth
	}
	user, _ := m["username"].(string)
	cookies, _ := m["mail_cookies"].(string)
	if m["type"] != "share" && strings.TrimSpace(auth) == "" && strings.TrimSpace(user) == "" && strings.TrimSpace(cookies) == "" {
		return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "missing_credentials", "请提供 Authorization 令牌、139 邮箱账号密码或已登录 Cookie", nil)
	}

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
	raw := err.Error()
	msg := strings.ToLower(raw)

	switch {
	case strings.Contains(raw, "139 Mail SMS verification code sent"):
		return errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			op,
			"sms_required",
			"已向绑定手机发送 139 邮箱短信验证码，请填入 sms_code 后重新保存",
			err,
		)
	case strings.Contains(raw, "139 Mail risk control triggered"):
		return errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			op,
			"risk_control",
			"触发 139 邮箱登录风控，请改用网页端提取 Authorization 或稍后再试",
			err,
		)
	case strings.Contains(msg, "authorization is invalid") ||
		strings.Contains(msg, "authorization decode failed") ||
		strings.Contains(msg, "authorization expiration is invalid") ||
		strings.Contains(msg, "failed to extract sid") ||
		strings.Contains(msg, "token invalid") ||
		strings.Contains(msg, "401") ||
		strings.Contains(raw, "会话已失效") ||
		strings.Contains(raw, "登录已失效"):
		return errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			op,
			"invalid_authorization",
			"移动云盘凭据无效或登录失败，请重新登录",
			err,
		)
	case strings.Contains(msg, "authorization has expired") || strings.Contains(msg, "authtokenrefresh"):
		return errs.WrapWithDetail(
			errs.ErrTokenExpired,
			DriverName,
			op,
			"token_expired",
			"移动云盘令牌已过期，需刷新或重登",
			err,
		)
	case strings.Contains(msg, "cloud_id is required") || strings.Contains(msg, "link_id is empty"):
		return errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			op,
			"missing_cloud_id",
			"家庭云或共享群模式必须填写对应的 cloud_id",
			err,
		)
	case strings.Contains(msg, "429") || strings.Contains(msg, "too frequent") || strings.Contains(msg, "rate") || strings.Contains(raw, "频繁"):
		return errs.WrapWithDetail(
			errs.ErrRateLimited,
			DriverName,
			op,
			"rate_limited",
			"移动云盘请求过于频繁，请稍后重试",
			err,
		)
	}
	return driver.DefaultMapUpstreamError(DriverName, op, err)
}
