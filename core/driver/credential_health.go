package driver

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	// CredentialHealthHealthy 表示凭据当前未检测到过期或老化风险。
	CredentialHealthHealthy = "healthy"
	// CredentialHealthExpiringSoon 表示凭据接近有效期或使用时长较久，建议提前续期。
	CredentialHealthExpiringSoon = "expiring_soon"
	// CredentialHealthExpired 表示凭据格式损坏、明确过期或缺失关键会话字段。
	CredentialHealthExpired = "expired"
	// CredentialHealthUnknown 表示无法从当前凭据元数据判断寿命。
	CredentialHealthUnknown = "unknown"

	daySeconds int64 = 86400
)

// CredentialHealthReport 描述单账号凭据健康评估结果（严格零凭据原文透出）。
type CredentialHealthReport struct {
	Health        string `json:"credential_health"`
	Mode          string `json:"credential_mode,omitempty"`
	UpdatedAt     int64  `json:"credential_updated_at,omitempty"`
	ExpiresAt     int64  `json:"credential_expires_at,omitempty"`
	AgeDays       int    `json:"credential_age_days,omitempty"`
	RemainingDays int    `json:"credential_remaining_days,omitempty"`
	Warning       string `json:"credential_warning,omitempty"`
}

// InspectCredentialHealth 在内存中只读检查网盘凭据结构、JWT exp 或会话使用天数，
// 返回面向用户预警的脱敏健康报告（绝不包含任何 Token/Cookie/口令片段）。
func InspectCredentialHealth(driverName string, additionJSON []byte, credUpdatedAt int64, now time.Time) CredentialHealthReport {
	if now.IsZero() {
		now = time.Now()
	}
	nowUnix := now.Unix()
	rep := CredentialHealthReport{
		Health:    CredentialHealthUnknown,
		UpdatedAt: credUpdatedAt,
	}
	if credUpdatedAt > 0 && nowUnix > credUpdatedAt {
		rep.AgeDays = int((nowUnix - credUpdatedAt) / daySeconds)
	}

	if len(additionJSON) == 0 {
		return rep
	}
	var m map[string]any
	if err := json.Unmarshal(additionJSON, &m); err != nil {
		rep.Health = CredentialHealthExpired
		rep.Warning = "凭据格式异常，请重新登录"
		return rep
	}

	strField := func(key string) string {
		v, _ := m[key].(string)
		return strings.TrimSpace(v)
	}
	evalJWTOrHorizon := func(raw string, warnBeforeDays, softHorizonDays, softWarnDays int, expMsg, soonMsg, ageMsg string) bool {
		if exp := extractJWTExpiry(raw); exp > 0 {
			rep.ExpiresAt = exp
			if exp <= nowUnix {
				rep.Health = CredentialHealthExpired
				rep.RemainingDays = 0
				rep.Warning = expMsg
				return true
			}
			remSec := exp - nowUnix
			remDays := int((remSec + daySeconds - 1) / daySeconds)
			rep.RemainingDays = remDays
			if remSec <= int64(warnBeforeDays)*daySeconds {
				rep.Health = CredentialHealthExpiringSoon
				rep.Warning = fmt.Sprintf(soonMsg, remDays)
				return true
			}
			rep.Health = CredentialHealthHealthy
			return true
		}
		if softHorizonDays > 0 && credUpdatedAt > 0 {
			rep.ExpiresAt = credUpdatedAt + int64(softHorizonDays)*daySeconds
			rem := softHorizonDays - rep.AgeDays
			if rem < 0 {
				rem = 0
			}
			rep.RemainingDays = rem
			if rep.AgeDays >= softWarnDays {
				rep.Health = CredentialHealthExpiringSoon
				rep.Warning = fmt.Sprintf(ageMsg, rep.AgeDays)
				return true
			}
		}
		return false
	}

	switch driverName {
	case "BaiduNetdisk":
		authMode := strings.ToLower(strField("auth_mode"))
		rt := strField("refresh_token")
		bduss := strField("bduss")
		ck := strField("cookie")
		isWeb := authMode == "web_cookie" || (rt == "" && (bduss != "" || ck != ""))
		if isWeb {
			rep.Mode = "web_cookie"
			if bduss == "" && !hasCookieKey(ck, "BDUSS") {
				rep.Health = CredentialHealthExpired
				rep.Warning = "百度网盘网页会话缺少关键登录标识，请重新扫码登录"
				return rep
			}
			if credUpdatedAt > 0 {
				rep.ExpiresAt = credUpdatedAt + 30*daySeconds
				rem := 30 - rep.AgeDays
				if rem < 0 {
					rem = 0
				}
				rep.RemainingDays = rem
				if rep.AgeDays >= 21 {
					rep.Health = CredentialHealthExpiringSoon
					rep.Warning = fmt.Sprintf("百度网盘网页会话已使用 %d 天，建议尽快扫码续期以免浏览或播放中断", rep.AgeDays)
					return rep
				}
			}
			rep.Health = CredentialHealthHealthy
			return rep
		}
		if rt != "" {
			rep.Mode = "oauth_refresh"
			if exp := extractExplicitExpiry(m, "refresh_expires_at", "refresh_token_expires_at"); exp > 0 {
				rep.ExpiresAt = exp
				if exp <= nowUnix {
					rep.Health = CredentialHealthExpired
					rep.Warning = "百度网盘刷新令牌已过期，请重新授权登录"
					return rep
				}
				remDays := int((exp - nowUnix + daySeconds - 1) / daySeconds)
				rep.RemainingDays = remDays
				if exp-nowUnix <= 7*daySeconds {
					rep.Health = CredentialHealthExpiringSoon
					rep.Warning = fmt.Sprintf("百度网盘授权将在约 %d 天后过期，建议提前续期", remDays)
					return rep
				}
			} else if evalJWTOrHorizon(rt, 7, 0, 0,
				"百度网盘刷新令牌已过期，请重新授权登录",
				"百度网盘授权将在约 %d 天后过期，建议提前续期",
				"") {
				return rep
			}
			rep.Health = CredentialHealthHealthy
			return rep
		}
		return rep

	case "Quark", "UC":
		rep.Mode = "cookie_session"
		disp := "夸克网盘"
		if driverName == "UC" {
			disp = "UC 网盘"
		}
		ck := strField("cookie")
		if ck == "" {
			return rep
		}
		if !hasCookieKey(ck, "__puus") {
			rep.Health = CredentialHealthExpiringSoon
			rep.Warning = "会话缺少关键续期标识，建议重新扫码登录"
			return rep
		}
		if credUpdatedAt > 0 {
			rep.ExpiresAt = credUpdatedAt + 30*daySeconds
			rem := 30 - rep.AgeDays
			if rem < 0 {
				rem = 0
			}
			rep.RemainingDays = rem
			if rep.AgeDays >= 21 {
				rep.Health = CredentialHealthExpiringSoon
				rep.Warning = fmt.Sprintf("%s Cookie 会话已使用 %d 天，建议近期扫码续期避免断流", disp, rep.AgeDays)
				return rep
			}
		}
		rep.Health = CredentialHealthHealthy
		return rep

	case "139Yun":
		authVal := strField("authorization")
		mailCk := strField("mail_cookies")
		user := strField("username")
		if authVal != "" {
			rep.Mode = "token"
			if evalJWTOrHorizon(authVal, 5, 30, 24,
				"移动云盘授权会话已过期，请重新扫码登录",
				"移动云盘授权会话将在约 %d 天后过期，建议提前续期",
				"移动云盘授权会话已使用 %d 天，建议适时重新扫码刷新") {
				return rep
			}
			rep.Health = CredentialHealthHealthy
			return rep
		}
		if mailCk != "" {
			rep.Mode = "cookie_session"
			if credUpdatedAt > 0 {
				rep.ExpiresAt = credUpdatedAt + 14*daySeconds
				rem := 14 - rep.AgeDays
				if rem < 0 {
					rem = 0
				}
				rep.RemainingDays = rem
				if rep.AgeDays >= 10 {
					rep.Health = CredentialHealthExpiringSoon
					rep.Warning = fmt.Sprintf("移动云盘网页 Cookie 已使用 %d 天，建议尽快扫码续期", rep.AgeDays)
					return rep
				}
			}
			rep.Health = CredentialHealthHealthy
			return rep
		}
		if user != "" {
			rep.Mode = "password"
			rep.Health = CredentialHealthHealthy
			return rep
		}
		return rep

	case "WoPan":
		rt := strField("refresh_token")
		at := strField("access_token")
		if rt == "" && at == "" {
			return rep
		}
		rep.Mode = "token"
		if rt == "" {
			if evalJWTOrHorizon(at, 2, 7, 5,
				"联通云盘短期访问令牌已过期，请重新扫码绑定",
				"联通云盘短期访问令牌将在约 %d 天后过期，建议重新扫码绑定",
				"联通云盘仅含短期访问令牌，且网页端登录可能互踢会话，已使用 %d 天，建议重新扫码绑定") {
				return rep
			}
			rep.Health = CredentialHealthHealthy
			return rep
		}
		if evalJWTOrHorizon(rt, 5, 30, 25,
			"联通云盘刷新令牌已过期，请重新扫码绑定",
			"联通云盘授权将在约 %d 天后过期，建议提前扫码续期",
			"联通云盘令牌已使用 %d 天，且网页端登录可能互踢会话，建议近期扫码续期") {
			return rep
		}
		rep.Health = CredentialHealthHealthy
		return rep

	case "AliyundriveOpen":
		rt := strField("refresh_token")
		if rt == "" {
			return rep
		}
		rep.Mode = "oauth_refresh"
		if evalJWTOrHorizon(rt, 7, 90, 75,
			"阿里云盘刷新令牌已过期，请立即重新扫码授权",
			"阿里云盘授权将在约 %d 天后过期，建议提前扫码续期",
			"阿里云盘令牌已连续使用 %d 天，建议检查或续期授权") {
			return rep
		}
		rep.Health = CredentialHealthHealthy
		return rep

	case "189CloudPC", "189Cloud":
		rt := strField("refresh_token")
		at := strField("access_token")
		ck := strField("cookie")
		user := strField("username")
		pwd := strField("password")
		hasPwd := user != "" && pwd != ""
		if rt != "" || at != "" {
			rep.Mode = "token"
			if exp := extractExplicitExpiry(m, "refresh_expires_at", "expires_at"); exp > 0 {
				rep.ExpiresAt = exp
				if exp <= nowUnix && !hasPwd {
					rep.Health = CredentialHealthExpired
					rep.Warning = "天翼云盘会话已过期，请重新登录"
					return rep
				}
				if exp > nowUnix && exp-nowUnix <= 5*daySeconds && !hasPwd {
					remDays := int((exp - nowUnix + daySeconds - 1) / daySeconds)
					rep.RemainingDays = remDays
					rep.Health = CredentialHealthExpiringSoon
					rep.Warning = fmt.Sprintf("天翼云盘会话将在约 %d 天后过期，建议提前续期", remDays)
					return rep
				}
			} else if rt != "" && !hasPwd {
				if evalJWTOrHorizon(rt, 5, 0, 0,
					"天翼云盘刷新令牌已过期，请重新扫码登录",
					"天翼云盘授权将在约 %d 天后过期，建议提前续期",
					"") {
					return rep
				}
			}
			rep.Health = CredentialHealthHealthy
			return rep
		}
		if ck != "" {
			rep.Mode = "cookie_session"
			if credUpdatedAt > 0 {
				rep.ExpiresAt = credUpdatedAt + 30*daySeconds
				rem := 30 - rep.AgeDays
				if rem < 0 {
					rem = 0
				}
				rep.RemainingDays = rem
				if rep.AgeDays >= 21 {
					rep.Health = CredentialHealthExpiringSoon
					rep.Warning = fmt.Sprintf("天翼云盘网页 Cookie 已使用 %d 天，建议尽快扫码续期", rep.AgeDays)
					return rep
				}
			}
			rep.Health = CredentialHealthHealthy
			return rep
		}
		if user != "" {
			rep.Mode = "password"
			rep.Health = CredentialHealthHealthy
		}
		return rep

	case "Thunder", "ThunderExpert":
		rt := strField("refresh_token")
		if rt != "" {
			rep.Mode = "token"
			if evalJWTOrHorizon(rt, 5, 30, 25,
				"迅雷云盘刷新令牌已过期，请重新扫码登录",
				"迅雷云盘授权将在约 %d 天后过期，建议提前续期",
				"迅雷云盘令牌已使用 %d 天，建议适时重新扫码刷新") {
				return rep
			}
			rep.Health = CredentialHealthHealthy
			return rep
		}
		if strField("username") != "" {
			rep.Mode = "password"
			rep.Health = CredentialHealthHealthy
		}
		return rep

	case "GoogleDrive", "Onedrive":
		rt := strField("refresh_token")
		if rt == "" {
			return rep
		}
		rep.Mode = "oauth_refresh"
		if exp := extractExplicitExpiry(m, "refresh_expires_at", "refresh_token_expires_at"); exp > 0 {
			rep.ExpiresAt = exp
			if exp <= nowUnix {
				rep.Health = CredentialHealthExpired
				rep.Warning = "云盘 OAuth 刷新令牌已过期，请重新完成浏览器授权"
				return rep
			}
			if exp-nowUnix <= 7*daySeconds {
				remDays := int((exp - nowUnix + daySeconds - 1) / daySeconds)
				rep.RemainingDays = remDays
				rep.Health = CredentialHealthExpiringSoon
				rep.Warning = fmt.Sprintf("云盘 OAuth 授权将在约 %d 天后过期，建议提前续期", remDays)
				return rep
			}
		} else if evalJWTOrHorizon(rt, 7, 0, 0,
			"云盘 OAuth 刷新令牌已过期，请重新完成浏览器授权",
			"云盘 OAuth 授权将在约 %d 天后过期，建议提前续期",
			"") {
			return rep
		}
		rep.Health = CredentialHealthHealthy
		return rep

	case "PikPak":
		rt := strField("refresh_token")
		if rt != "" {
			rep.Mode = "token"
			if evalJWTOrHorizon(rt, 5, 0, 0,
				"PikPak 刷新令牌已过期，请重新登录",
				"PikPak 授权将在约 %d 天后过期，建议提前续期",
				"") {
				return rep
			}
			rep.Health = CredentialHealthHealthy
			return rep
		}
		if strField("username") != "" {
			rep.Mode = "password"
			rep.Health = CredentialHealthHealthy
		}
		return rep

	case "S3":
		rep.Mode = "access_key"
		rep.Health = CredentialHealthHealthy
		return rep

	case "WebDAV":
		rep.Mode = "password"
		rep.Health = CredentialHealthHealthy
		return rep

	default:
		rep.Mode = "password"
		rep.Health = CredentialHealthHealthy
		return rep
	}
}

// BuildCredentialExpiryAdvice 为即将过期或已过期的凭据生成三条人话续期指引。
func BuildCredentialExpiryAdvice(driverName string, rep CredentialHealthReport) ProbeAdvice {
	if rep.Health == CredentialHealthExpired {
		title := "登录凭据已过期，请重新授权"
		if rep.Warning != "" {
			title = rep.Warning
		}
		return ProbeAdvice{
			Title: title,
			Reasons: []string{
				fmt.Sprintf("怎么了：%s 当前保存的会话凭据已失效或过期。", driverName),
				"影响什么：后续目录浏览、视频直连播放与传输任务可能会失败或中断。",
				"建议操作：点击「去续期 / 重登」重新扫码或授权即可无缝恢复。",
			},
			Action: "relogin",
		}
	}
	title := "登录凭据即将到期，建议提前续期"
	if rep.RemainingDays > 0 {
		title = fmt.Sprintf("登录凭据约 %d 天后到期，建议提前续期", rep.RemainingDays)
	}
	detail := rep.Warning
	if detail == "" {
		detail = fmt.Sprintf("%s 的当前会话已接近建议续期周期。", driverName)
	}
	return ProbeAdvice{
		Title: title,
		Reasons: []string{
			"怎么了：" + detail,
			"影响什么：目前仍可正常访问，但到期后可能会突然断流或需要重新绑定。",
			"建议操作：趁当前空闲点击「去续期 / 重登」刷新会话即可延长稳定性。",
		},
		Action: "relogin",
	}
}

func hasCookieKey(rawCookie, key string) bool {
	if strings.TrimSpace(rawCookie) == "" || strings.TrimSpace(key) == "" {
		return false
	}
	for _, part := range strings.Split(rawCookie, ";") {
		nv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(nv) == 2 && strings.EqualFold(strings.TrimSpace(nv[0]), key) && strings.TrimSpace(nv[1]) != "" {
			return true
		}
	}
	return false
}

func extractJWTExpiry(raw string) int64 {
	s := strings.TrimSpace(raw)
	if len(s) >= 7 && strings.EqualFold(s[:7], "bearer ") {
		s = strings.TrimSpace(s[7:])
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 || parts[1] == "" {
		return 0
	}
	dec, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return 0
	}
	var claims struct {
		Exp float64 `json:"exp"`
	}
	if json.Unmarshal(dec, &claims) != nil {
		return 0
	}
	exp := int64(claims.Exp)
	if exp > 1_500_000_000 && exp < 4_100_000_000 {
		return exp
	}
	return 0
}

func extractExplicitExpiry(m map[string]any, keys ...string) int64 {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case float64:
			n := int64(t)
			if n > 1_000_000_000_000 {
				n /= 1000
			}
			if n > 1_500_000_000 && n < 4_100_000_000 {
				return n
			}
		case int64:
			n := t
			if n > 1_000_000_000_000 {
				n /= 1000
			}
			if n > 1_500_000_000 && n < 4_100_000_000 {
				return n
			}
		case string:
			if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(t)); err == nil {
				u := parsed.Unix()
				if u > 1_500_000_000 && u < 4_100_000_000 {
					return u
				}
			}
		}
	}
	return 0
}
