// Package thunder 基于上游 drivers/thunder 接入迅雷云盘（"Thunder" 与 "ThunderExpert"）：
// 1. "Thunder" 支持迅雷手机号/账号 + 密码直登，自动生成并持久化 32 位设备指纹与验证码信任票据；
// 2. "ThunderExpert" 支持网页端扫码捕获或手动填入 refresh_token 模式；
// 3. 下载直链要求特定客户端 User-Agent，设置 DefaultLinkPolicy = LinkPreferProxy 由本机网关自动补齐。
package thunder

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"strings"

	// 触发上游 drivers/thunder 的 init() 注册 "Thunder" 与 "ThunderExpert"（零修改 third_party）。
	_ "github.com/OpenListTeam/OpenList/v4/drivers/thunder"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

const (
	// DriverName 为迅雷云盘账号密码标准驱动名。
	DriverName = "Thunder"
	// ExpertDriverName 为迅雷云盘支持 refresh_token / 自定义客户端的高级驱动名。
	ExpertDriverName = "ThunderExpert"

	defaultWebAppID = "Xqp0kJBXWhwaTpB6"
	defaultDLUA     = "Dalvik/2.1.0 (Linux; U; Android 12; M2004J7AC Build/SP1A.210812.016)"
)

// Register 将 Thunder 与 ThunderExpert 同时注册到全局驱动适配表。
func Register() {
	driver.RegisterAdapter(Spec())
	driver.RegisterAdapter(ExpertSpec())
}

// Spec 返回迅雷云盘标准驱动适配规范。
func Spec() driver.AdapterSpec {
	return driver.AdapterSpec{
		DriverName:        DriverName,
		DefaultLinkPolicy: driver.LinkPreferProxy,
		SanitizeAddition:  SanitizeStandardAddition,
		MapError:          toRockErr,
	}
}

// ExpertSpec 返回迅雷云盘高级/令牌驱动适配规范。
func ExpertSpec() driver.AdapterSpec {
	return driver.AdapterSpec{
		DriverName:        ExpertDriverName,
		DefaultLinkPolicy: driver.LinkPreferProxy,
		SanitizeAddition:  SanitizeExpertAddition,
		MapError:          toRockErr,
	}
}

// SanitizeStandardAddition 清洗并校验迅雷账号密码模式配置，保留已生成的 device_id 与信任票据。
func SanitizeStandardAddition(rawJSON string, _ bool) (string, error) {
	m := make(map[string]any)
	if strings.TrimSpace(rawJSON) != "" {
		if err := json.Unmarshal([]byte(rawJSON), &m); err != nil {
			return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "invalid_json", "迅雷云盘凭据 JSON 格式非法", err)
		}
	}

	user, _ := m["username"].(string)
	pwd, _ := m["password"].(string)
	user = strings.TrimSpace(user)
	if user == "" || strings.TrimSpace(pwd) == "" {
		return "", errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"sanitize",
			"missing_credentials",
			"请提供迅雷手机号/账号与登录密码，或使用扫码/Refresh Token 模式",
			nil,
		)
	}
	m["username"] = user

	devID, _ := m["device_id"].(string)
	devID = normalize32HexDeviceID(devID, user)
	m["device_id"] = devID

	out, err := json.Marshal(m)
	if err != nil {
		return "", errs.Wrap(errs.ErrNetwork, DriverName, "sanitize", err)
	}
	return string(out), nil
}

// SanitizeExpertAddition 清洗并补全迅雷 refresh_token / 扫码捕获模式配置。
func SanitizeExpertAddition(rawJSON string, _ bool) (string, error) {
	m := make(map[string]any)
	if strings.TrimSpace(rawJSON) != "" {
		if err := json.Unmarshal([]byte(rawJSON), &m); err != nil {
			return "", errs.WrapWithDetail(errs.ErrNeedRelogin, ExpertDriverName, "sanitize", "invalid_json", "迅雷云盘高级凭据 JSON 格式非法", err)
		}
	}

	rt, _ := m["refresh_token"].(string)
	rt = strings.TrimSpace(rt)
	user, _ := m["username"].(string)
	user = strings.TrimSpace(user)

	loginType, _ := m["login_type"].(string)
	if loginType == "" {
		if rt != "" {
			loginType = "refresh_token"
		} else {
			loginType = "user"
		}
	}
	m["login_type"] = loginType

	if loginType == "refresh_token" && rt == "" {
		return "", errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			ExpertDriverName,
			"sanitize",
			"missing_refresh_token",
			"缺少迅雷云盘 refresh_token，请完成扫码或填入令牌",
			nil,
		)
	}
	if loginType == "user" && user == "" {
		return "", errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			ExpertDriverName,
			"sanitize",
			"missing_user",
			"缺少迅雷账号与密码",
			nil,
		)
	}

	if cid, _ := m["client_id"].(string); strings.TrimSpace(cid) == "" {
		m["client_id"] = defaultWebAppID
	}
	if cver, _ := m["client_version"].(string); strings.TrimSpace(cver) == "" {
		m["client_version"] = "1.0.0"
	}
	if pkg, _ := m["package_name"].(string); strings.TrimSpace(pkg) == "" {
		m["package_name"] = "pan.xunlei.com"
	}
	if signTy, _ := m["sign_type"].(string); strings.TrimSpace(signTy) == "" {
		if cs, _ := m["captcha_sign"].(string); strings.TrimSpace(cs) != "" {
			m["sign_type"] = "captcha_sign"
		} else {
			m["sign_type"] = "algorithms"
		}
	}
	if dlUA, _ := m["download_user_agent"].(string); strings.TrimSpace(dlUA) == "" {
		m["download_user_agent"] = defaultDLUA
	}
	devID, _ := m["device_id"].(string)
	m["device_id"] = normalize32HexDeviceID(devID, rt+user)

	out, err := json.Marshal(m)
	if err != nil {
		return "", errs.Wrap(errs.ErrNetwork, ExpertDriverName, "sanitize", err)
	}
	return string(out), nil
}

func normalize32HexDeviceID(raw, seed string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexByte(s, '.'); idx >= 0 && len(s) > idx+32 {
		candidate := s[idx+1 : idx+33]
		if isHexString(candidate) {
			return strings.ToLower(candidate)
		}
	}
	if len(s) == 32 && isHexString(s) {
		return strings.ToLower(s)
	}
	sum := md5.Sum([]byte("rockpan-xl-" + seed))
	return hex.EncodeToString(sum[:])
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return len(s) > 0
}

func toRockErr(op string, err error) error {
	if err == nil {
		return nil
	}
	raw := err.Error()
	msg := strings.ToLower(raw)

	switch {
	case strings.Contains(msg, "need verify") ||
		strings.Contains(msg, "review_panel") ||
		strings.Contains(msg, "empty captchatoken"):
		return errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			op,
			"device_verify_required",
			"迅雷触发安全风控验证，请优先使用「弹窗扫码」登录或在手机迅雷确认设备信任",
			err,
		)

	case strings.Contains(msg, "invalid_grant") ||
		strings.Contains(msg, "invalidate refresh token") ||
		strings.Contains(msg, "unauthenticated") ||
		strings.Contains(msg, "bad_username_or_password") ||
		strings.Contains(msg, "account or password") ||
		strings.Contains(raw, "ErrorCode: 4126") ||
		strings.Contains(raw, "ErrorCode: 4122") ||
		strings.Contains(raw, "ErrorCode: 4121") ||
		strings.Contains(raw, "ErrorCode: 10") ||
		strings.Contains(msg, "401"):
		return errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			op,
			"auth_invalid",
			"迅雷云盘登录凭据无效或已过期，请重新扫码或核对账号密码",
			err,
		)

	case strings.Contains(raw, "ErrorCode: 9") || strings.Contains(msg, "token expired"):
		return errs.WrapWithDetail(
			errs.ErrTokenExpired,
			DriverName,
			op,
			"captcha_or_token_expired",
			"迅雷访问令牌已过期，正在自动续期",
			err,
		)

	case strings.Contains(msg, "429") ||
		strings.Contains(msg, "too frequent") ||
		strings.Contains(msg, "over limit") ||
		strings.Contains(msg, "rate") ||
		strings.Contains(raw, "频繁"):
		return errs.WrapWithDetail(
			errs.ErrRateLimited,
			DriverName,
			op,
			"rate_limited",
			"迅雷云盘接口请求过于频繁，请稍后重试",
			err,
		)

	case strings.Contains(msg, "already_exists") || strings.Contains(msg, "conflict"):
		return errs.Wrap(errs.ErrAlreadyExists, DriverName, op, err)

	case strings.Contains(msg, "file_not_found") || strings.Contains(msg, "not found"):
		return errs.Wrap(errs.ErrNotFound, DriverName, op, err)
	}

	return driver.DefaultMapUpstreamError(DriverName, op, err)
}
