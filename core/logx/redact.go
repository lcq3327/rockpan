// Package logx 提供符合 AGENTS.md §7 与安全规则的结构化 JSON 日志与凭据/路径脱敏器。
package logx

import (
	"path"
	"regexp"
	"strconv"
	"strings"
)

var (
	// 拦截上游 aliyundrive_open / quark_open 的 "[xxx] token exchange: <old> -> <new>" 明文打印。
	reTokenExchange = regexp.MustCompile(`(?i)(token\s+exchange\s*:\s*)([^\s"']+)(\s*->\s*)([^\s"']+)`)
	// 拦截 Authorization: Bearer <token> 或 Basic <token>。
	reBearerOrBasic = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+([A-Za-z0-9._~+/=-]{6,})`)
	// 拦截 JSON 键值："refresh_token":"..."、"access_token":"..."、"password":"..."、"cookie":"..." 等。
	reJSONSecret = regexp.MustCompile(`(?i)"([A-Za-z0-9_]*(?:token|cookie|password|secret|authorization|sms_code|credit_key)[A-Za-z0-9_]*)"\s*:\s*"([^"]+)"`)
	// 拦截 URL query 或表单键值：access_token=xxx& / refresh_ui=xxx 等。
	reQuerySecret = regexp.MustCompile(`(?i)\b([A-Za-z0-9_]*(?:token|cookie|password|secret|refresh_ui|client_secret|sign_key)[A-Za-z0-9_]*)=([^&\s"';]+)`)
)

// MaskSecret 对单个敏感值脱敏：长度 <= 8 全掩码为 "***"，更长则仅保留前 4 位与后 2 位。
func MaskSecret(secret string) string {
	s := strings.TrimSpace(secret)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "***"
	}
	return s[:4] + "****" + s[len(s)-2:]
}

// RedactString 扫描任意日志文本并自动掩码其中的令牌、Cookie、密码及上游 token exchange 明文。
func RedactString(input string) string {
	if input == "" {
		return ""
	}
	out := reTokenExchange.ReplaceAllStringFunc(input, func(m string) string {
		sub := reTokenExchange.FindStringSubmatch(m)
		if len(sub) != 5 {
			return "[REDACTED_TOKEN_EXCHANGE]"
		}
		return sub[1] + MaskSecret(sub[2]) + sub[3] + MaskSecret(sub[4])
	})
	out = reBearerOrBasic.ReplaceAllStringFunc(out, func(m string) string {
		sub := reBearerOrBasic.FindStringSubmatch(m)
		if len(sub) != 3 {
			return "***"
		}
		return sub[1] + " " + MaskSecret(sub[2])
	})
	out = reJSONSecret.ReplaceAllStringFunc(out, func(m string) string {
		sub := reJSONSecret.FindStringSubmatch(m)
		if len(sub) != 3 {
			return m
		}
		return `"` + sub[1] + `":"` + MaskSecret(sub[2]) + `"`
	})
	out = reQuerySecret.ReplaceAllStringFunc(out, func(m string) string {
		sub := reQuerySecret.FindStringSubmatch(m)
		if len(sub) != 3 {
			return m
		}
		return sub[1] + "=" + MaskSecret(sub[2])
	})
	return out
}

// SafePath 将完整路径转换为 "d=<层级深度>:<basename>"，保护用户目录结构隐私（AGENTS.md §7）。
func SafePath(rawPath string) string {
	p := strings.ReplaceAll(strings.TrimSpace(rawPath), "\\", "/")
	if p == "" || p == "/" || p == "." {
		return "d=0:/"
	}
	cleaned := path.Clean("/" + strings.TrimPrefix(p, "/"))
	if cleaned == "/" {
		return "d=0:/"
	}
	segs := strings.Split(strings.TrimPrefix(cleaned, "/"), "/")
	depth := len(segs)
	base := segs[len(segs)-1]
	return "d=" + strconv.Itoa(depth) + ":" + base
}
