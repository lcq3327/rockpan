// Package pikpak 基于上游 drivers/pikpak 接入 PikPak 云盘：
// 1. 零修改 third_party，通过空白导入触发上游注册 "PikPak" 驱动构造器；
// 2. 严守安全红线：强制关闭 skip_verification（绝不自动绕过人机校验风控），默认走本机中继并绑定域名代理兜底；
// 3. 将人机验证、令牌失效、空间满与限流等错误映射为标准 RockPan 协议状态。
package pikpak

import (
	"encoding/json"
	"strings"

	// 触发上游 drivers/pikpak 的 init() 注册 "PikPak" 驱动（零修改 third_party）。
	_ "github.com/OpenListTeam/OpenList/v4/drivers/pikpak"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

// DriverName 为上游 OpenList 注册的 PikPak 云盘标准驱动名。
const DriverName = "PikPak"

// Register 向 core/driver 全局适配表注册 PikPak 驱动规范。
func Register() {
	driver.RegisterAdapter(Spec())
}

// Spec 返回 PikPak 驱动适配规范（绑定代理兜底域名与人机验证合规约束）。
func Spec() driver.AdapterSpec {
	return driver.AdapterSpec{
		DriverName:        DriverName,
		DefaultLinkPolicy: driver.LinkMustProxy,
		FallbackDomains: []string{
			"mypikpak.com",
			"mypikpak.net",
			"pikpakdrive.com",
		},
		SanitizeAddition: SanitizeAddition,
		MapError:         toRockErr,
	}
}

// SanitizeAddition 校验并规范化 PikPak 账号凭据，支持账号密码或 refresh_token，并强制锁死 skip_verification=false。
func SanitizeAddition(rawJSON string, _ bool) (string, error) {
	m := make(map[string]any)
	if strings.TrimSpace(rawJSON) != "" {
		if err := json.Unmarshal([]byte(rawJSON), &m); err != nil {
			return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "invalid_json", "PikPak 配置 JSON 格式非法", err)
		}
	}

	user, _ := m["username"].(string)
	loginPwd, _ := m["password"].(string)
	refreshTok, _ := m["refresh_token"].(string)
	user = strings.TrimSpace(user)
	loginPwd = strings.TrimSpace(loginPwd)
	refreshTok = strings.TrimSpace(refreshTok)

	hasUserPass := user != "" && loginPwd != ""
	hasRefresh := refreshTok != ""
	if !hasUserPass && !hasRefresh {
		return "", errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"sanitize",
			"missing_credentials",
			"请填写 PikPak 账号与密码，或提供有效的 refresh_token",
			nil,
		)
	}
	m["username"] = user
	m["password"] = loginPwd
	if hasRefresh {
		m["refresh_token"] = refreshTok
	}

	platform, _ := m["platform"].(string)
	platform = strings.ToLower(strings.TrimSpace(platform))
	switch platform {
	case "android", "web", "pc":
	default:
		platform = "android"
	}
	m["platform"] = platform

	if rootID, _ := m["root_folder_id"].(string); strings.TrimSpace(rootID) != "" {
		m["root_folder_id"] = strings.TrimSpace(rootID)
	}
	if _, exists := m["disable_media_link"]; !exists {
		m["disable_media_link"] = true
	}

	// 安全合规红线：绝不允许跳过 Captcha/人机风控校验地址，触发时交由用户重新验证登录。
	m["skip_verification"] = false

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
	case strings.Contains(msg, "captcha") || strings.Contains(msg, "verification"):
		return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, op, "pikpak_captcha_required", "PikPak 触发人机安全校验，请在官网完成验证或更新登录凭据后重试", err)
	case strings.Contains(msg, "invalid_grant") || strings.Contains(msg, "unauthenticated") || strings.Contains(msg, "401") || strings.Contains(msg, "unauthorized"):
		return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, op, "pikpak_auth_failed", "PikPak 登录凭据无效或已过期，请重新登录", err)
	case strings.Contains(msg, "file_space_not_enough") || strings.Contains(msg, "quota"):
		return errs.Wrap(errs.ErrQuotaExceeded, DriverName, op, err)
	case strings.Contains(msg, "too_many_requests") || strings.Contains(msg, "429") || strings.Contains(msg, "rate"):
		return errs.WrapWithDetail(errs.ErrRateLimited, DriverName, op, "pikpak_rate_limited", "PikPak 请求过于频繁，请稍后重试", err)
	case strings.Contains(msg, "not_found") || strings.Contains(msg, "404") || strings.Contains(msg, "not found"):
		return errs.Wrap(errs.ErrNotFound, DriverName, op, err)
	}
	return driver.DefaultMapUpstreamError(DriverName, op, err)
}
