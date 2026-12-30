// Package cloud189 实现天翼云盘主备双驱动（"189CloudPC" 主 + "189Cloud" 备）适配、二次设备验证归类与自动降级。
package cloud189

import (
	"encoding/json"
	"strings"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

const (
	// PrimaryDriverName 为客户端协议主驱动（支持设备指纹持久化与大文件流式上传）。
	PrimaryDriverName = "189CloudPC"
	// BackupDriverName 为 Web 协议备用驱动（当客户端接口变更故障时自动顶上）。
	BackupDriverName = "189Cloud"
)

// Register 同时注册 189CloudPC 与 189Cloud 两个适配规范。
func Register() {
	driver.RegisterAdapter(PrimarySpec())
	driver.RegisterAdapter(BackupSpec())
}

// PrimarySpec 返回 189CloudPC 主驱动规范。
func PrimarySpec() driver.AdapterSpec {
	return driver.AdapterSpec{
		DriverName:        PrimaryDriverName,
		DefaultLinkPolicy: driver.LinkPreferProxy,
		SanitizeAddition:  SanitizePrimary,
		MapError: func(op string, err error) error {
			return toRockErr(PrimaryDriverName, op, err)
		},
	}
}

// BackupSpec 返回 189Cloud 备用驱动规范。
func BackupSpec() driver.AdapterSpec {
	return driver.AdapterSpec{
		DriverName:        BackupDriverName,
		DefaultLinkPolicy: driver.LinkPreferProxy,
		SanitizeAddition:  SanitizeBackup,
		MapError: func(op string, err error) error {
			return toRockErr(BackupDriverName, op, err)
		},
	}
}

// SanitizePrimary 默认强制禁用外部未知 OCR（no_use_ocr=true），并校验登录参数完整性。
func SanitizePrimary(rawJSON string, _ bool) (string, error) {
	m := make(map[string]any)
	if strings.TrimSpace(rawJSON) != "" {
		if err := json.Unmarshal([]byte(rawJSON), &m); err != nil {
			return "", errs.WrapWithDetail(errs.ErrNeedRelogin, PrimaryDriverName, "sanitize", "invalid_json", "天翼云盘凭据 JSON 格式非法", err)
		}
	}
	if _, ok := m["no_use_ocr"]; !ok {
		m["no_use_ocr"] = true
	}
	loginType, _ := m["login_type"].(string)
	if strings.TrimSpace(loginType) == "" {
		loginType = "password"
		m["login_type"] = loginType
	}
	if _, ok := m["type"]; !ok {
		m["type"] = "personal"
	}
	if _, ok := m["upload_method"]; !ok {
		m["upload_method"] = "stream"
	}

	user, _ := m["username"].(string)
	pwd, _ := m["password"].(string)
	at, _ := m["access_token"].(string)
	rt, _ := m["refresh_token"].(string)
	if loginType != "qrcode" && strings.TrimSpace(at) == "" && strings.TrimSpace(rt) == "" && (strings.TrimSpace(user) == "" || strings.TrimSpace(pwd) == "") {
		return "", errs.WrapWithDetail(errs.ErrNeedRelogin, PrimaryDriverName, "sanitize", "missing_credentials", "请提供天翼云盘账号密码、Token 或切换为扫码登录(qrcode)", nil)
	}

	out, err := json.Marshal(m)
	if err != nil {
		return "", errs.Wrap(errs.ErrNetwork, PrimaryDriverName, "sanitize", err)
	}
	return string(out), nil
}

// SanitizeBackup 校验备用 Web 驱动配置。
func SanitizeBackup(rawJSON string, _ bool) (string, error) {
	m := make(map[string]any)
	if strings.TrimSpace(rawJSON) != "" {
		if err := json.Unmarshal([]byte(rawJSON), &m); err != nil {
			return "", errs.WrapWithDetail(errs.ErrNeedRelogin, BackupDriverName, "sanitize", "invalid_json", "天翼云盘备用驱动凭据 JSON 格式非法", err)
		}
	}
	user, _ := m["username"].(string)
	pwd, _ := m["password"].(string)
	cookie, _ := m["cookie"].(string)
	if strings.TrimSpace(cookie) == "" && (strings.TrimSpace(user) == "" || strings.TrimSpace(pwd) == "") {
		return "", errs.WrapWithDetail(errs.ErrNeedRelogin, BackupDriverName, "sanitize", "missing_credentials", "天翼备用驱动需提供账号密码或 Cookie", nil)
	}
	rootID, _ := m["root_folder_id"].(string)
	rootID = strings.TrimSpace(rootID)
	if rootID == "" || rootID == "/" {
		m["root_folder_id"] = "-11"
	} else {
		m["root_folder_id"] = rootID
	}
	out, err := json.Marshal(m)
	if err != nil {
		return "", errs.Wrap(errs.ErrNetwork, BackupDriverName, "sanitize", err)
	}
	return string(out), nil
}

func toRockErr(drvName, op string, err error) error {
	if err == nil {
		return nil
	}
	raw := err.Error()
	msg := strings.ToLower(raw)

	switch {
	case strings.Contains(msg, "second device verification"):
		return errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			drvName,
			op,
			"second_device_sms",
			"天翼云盘触发新设备二次短信校验，请将收到的验证码填入 sms_code 后重新保存",
			err,
		)
	case strings.Contains(msg, "need img validate code"):
		return errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			drvName,
			op,
			"captcha_required",
			"天翼云盘登录要求输入图形验证码，请填入 validate_code 或改用扫码登录",
			err,
		)
	case strings.Contains(msg, "need verify:") || strings.Contains(msg, "qr code expired") || strings.Contains(msg, "qr code session has expired") || strings.Contains(msg, "qr code login failed"):
		return errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			drvName,
			op,
			"qrcode_verify",
			"请使用天翼云盘 App 扫描二维码完成登录授权（或会话已过期需重扫）",
			err,
		)
	case strings.Contains(msg, "there is a conflict with the target object"):
		return errs.Wrap(errs.ErrAlreadyExists, drvName, op, err)
	case strings.Contains(msg, "cannot get automatically,please input family_id"):
		return errs.WrapWithDetail(errs.ErrNeedRelogin, drvName, op, "missing_family_id", "家庭云模式请显式填写 family_id", err)
	case strings.Contains(msg, "refresh token failed"):
		return errs.WrapWithDetail(errs.ErrTokenExpired, drvName, op, "refresh_failed", "天翼云盘会话刷新失败，请重试或重新登录", err)
	case strings.Contains(msg, "invalidsessionkey") ||
		strings.Contains(msg, "userinvalidopentoken") ||
		strings.Contains(msg, "sessionexpired") ||
		strings.Contains(msg, "401"):
		return errs.WrapWithDetail(errs.ErrNeedRelogin, drvName, op, "session_expired", "天翼云盘登录会话已失效，请重新扫码或授权", err)
	case strings.Contains(msg, "login failed") || strings.Contains(msg, "please fill in the username"):
		return errs.WrapWithDetail(errs.ErrNeedRelogin, drvName, op, "login_failed", "天翼云盘账号密码或登录状态失效，请重新登录", err)
	}
	return driver.DefaultMapUpstreamError(drvName, op, err)
}
