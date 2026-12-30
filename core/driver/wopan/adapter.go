// Package wopan 实现中国联通云盘（上游注册名 "WoPan"）的配置清洗与 401 令牌冲突精准映射。
package wopan

import (
	"encoding/json"
	"strings"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

// DriverName 为上游 OpenList 注册的标准名称（注意大小写为 "WoPan"）。
const DriverName = "WoPan"

// Spec 返回联通云盘适配规范。
func Spec() driver.AdapterSpec {
	return driver.AdapterSpec{
		DriverName:        DriverName,
		DefaultLinkPolicy: driver.LinkAuto,
		SanitizeAddition:  SanitizeAddition,
		MapError:          toRockErr,
	}
}

// Register 将 WoPan 适配规范注册到全局驱动表。
func Register() {
	driver.RegisterAdapter(Spec())
}

// SanitizeAddition 校验联通云盘令牌（上游要求 access_token >= 16 字符或提供 refresh_token），
// 并将空白或 "/" 的 root_folder_id 兜底为 "0"，使新账号入库与既有 Vault 账号打开时均能正常列出根目录。
func SanitizeAddition(rawJSON string, _ bool) (string, error) {
	m := make(map[string]any)
	if strings.TrimSpace(rawJSON) != "" {
		if err := json.Unmarshal([]byte(rawJSON), &m); err != nil {
			return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "invalid_json", "联通云盘凭据 JSON 格式非法", err)
		}
	}
	rt, _ := m["refresh_token"].(string)
	at, _ := m["access_token"].(string)
	if strings.TrimSpace(rt) == "" && len(strings.TrimSpace(at)) < 16 {
		return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "missing_token", "请提供有效的联通云盘 refresh_token 或至少 16 位的 access_token", nil)
	}
	if _, ok := m["sort_rule"]; !ok {
		m["sort_rule"] = "name_asc"
	}
	rootID, _ := m["root_folder_id"].(string)
	rootID = strings.TrimSpace(rootID)
	if rootID == "" || rootID == "/" {
		m["root_folder_id"] = "0"
	} else {
		m["root_folder_id"] = rootID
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
	// 设计方案 §6.5：联通网页端重新登录会踢掉客户端令牌，返回 401 或刷新无效令牌时给出精准中文指引。
	case strings.Contains(msg, "401") ||
		strings.Contains(msg, "refresh access token") ||
		strings.Contains(msg, "invalid access token") ||
		strings.Contains(msg, "invalid key size") ||
		strings.Contains(raw, "令牌") ||
		strings.Contains(raw, "登录"):
		return errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			op,
			"token_kicked_or_invalid",
			"联通云盘令牌已失效（可能因网页端登录导致单点互踢），请重新获取令牌",
			err,
		)
	case (op == "range_read" || op == "link") && strings.Contains(msg, "403"):
		return errs.WrapWithDetail(
			errs.ErrTokenExpired,
			DriverName,
			op,
			"link_expired",
			"联通云盘下载直链已失效，正在重新签发",
			err,
		)
	case strings.Contains(msg, "403 forbidden") || strings.Contains(msg, "429") || strings.Contains(msg, "rate"):
		return errs.WrapWithDetail(
			errs.ErrRateLimited,
			DriverName,
			op,
			"edge_throttled",
			"联通云盘边缘网关限流或拒绝请求，请稍后重试",
			err,
		)
	case strings.Contains(msg, "token expired"):
		return errs.Wrap(errs.ErrTokenExpired, DriverName, op, err)
	}
	return driver.DefaultMapUpstreamError(DriverName, op, err)
}
