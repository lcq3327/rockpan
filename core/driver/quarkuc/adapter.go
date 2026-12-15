// Package quarkuc 基于上游 drivers/quark_uc 接入夸克网盘（"Quark"）与 UC 网盘（"UC"）：
// 1. 严守 D-010，仅启用 HTTPS 官方客户端通道（drivers/quark_uc），绝不引入明文 HTTP 的 QuarkTV/UCTV；
// 2. 下载链接包含敏感 Cookie 与特定 Referer/UA，强制设置 DefaultLinkPolicy = LinkMustProxy 由本机网关安全中继；
// 3. 上游每次请求返回新 __puus 时经 SaveDriverStorageHook 自动进入 Vault 加密落库。
package quarkuc

import (
	"encoding/json"
	"strings"

	// 触发上游 drivers/quark_uc 的 init() 注册 "Quark" 与 "UC" 两个驱动构造器（零修改 third_party）。
	_ "github.com/OpenListTeam/OpenList/v4/drivers/quark_uc"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

const (
	// QuarkDriverName 为上游注册的夸克网盘标准名称。
	QuarkDriverName = "Quark"
	// UCDriverName 为上游注册的 UC 网盘标准名称。
	UCDriverName = "UC"
)

// Register 将夸克网盘与 UC 网盘适配规范同时注册到全局驱动表。
func Register() {
	driver.RegisterAdapter(QuarkSpec())
	driver.RegisterAdapter(UCSpec())
}

// QuarkSpec 返回夸克网盘适配规范（强制本机中继以保护 Cookie 不经 302 暴露）。
func QuarkSpec() driver.AdapterSpec {
	return driver.AdapterSpec{
		DriverName:        QuarkDriverName,
		DefaultLinkPolicy: driver.LinkMustProxy,
		SanitizeAddition: func(rawJSON string, _ bool) (string, error) {
			return SanitizeAdditionFor(QuarkDriverName, rawJSON)
		},
		MapError: func(op string, err error) error {
			return toRockErr(QuarkDriverName, op, err)
		},
	}
}

// UCSpec 返回 UC 网盘适配规范（强制本机中继以保护 Cookie 并附带特定客户端 UA）。
func UCSpec() driver.AdapterSpec {
	return driver.AdapterSpec{
		DriverName:        UCDriverName,
		DefaultLinkPolicy: driver.LinkMustProxy,
		SanitizeAddition: func(rawJSON string, _ bool) (string, error) {
			return SanitizeAdditionFor(UCDriverName, rawJSON)
		},
		MapError: func(op string, err error) error {
			return toRockErr(UCDriverName, op, err)
		},
	}
}

// SanitizeAdditionFor 清洗并校验夸克或 UC 网盘凭据配置：
// 自动剥离浏览器抓包可能误带的 "Cookie:" 前缀，并补全安全的默认根目录与排序参数。
func SanitizeAdditionFor(drvName, rawJSON string) (string, error) {
	m := make(map[string]any)
	if strings.TrimSpace(rawJSON) != "" {
		if err := json.Unmarshal([]byte(rawJSON), &m); err != nil {
			return "", errs.WrapWithDetail(
				errs.ErrNeedRelogin,
				drvName,
				"sanitize",
				"invalid_json",
				drvDisplayName(drvName)+"凭据 JSON 格式非法",
				err,
			)
		}
	}

	rawCred, _ := m["cookie"].(string)
	rawCred = strings.TrimSpace(rawCred)
	if len(rawCred) >= 7 && strings.EqualFold(rawCred[:7], "cookie:") {
		rawCred = strings.TrimSpace(rawCred[7:])
	}
	if rawCred == "" || !strings.Contains(rawCred, "=") {
		return "", errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			drvName,
			"sanitize",
			"missing_session",
			"请通过手机 App 扫码登录，或粘贴有效的"+drvDisplayName(drvName)+"会话凭据（需含 key=value）",
			nil,
		)
	}
	m["cookie"] = rawCred

	if rootID, _ := m["root_folder_id"].(string); strings.TrimSpace(rootID) == "" {
		m["root_folder_id"] = "0"
	}
	if orderBy, _ := m["order_by"].(string); strings.TrimSpace(orderBy) == "" {
		m["order_by"] = "none"
	}
	if orderDir, _ := m["order_direction"].(string); strings.TrimSpace(orderDir) == "" {
		m["order_direction"] = "asc"
	}
	// 默认使用原画直连下载接口并由网关安全中继，不强制降级为低码率转码流。
	if _, ok := m["use_transcoding_address"]; !ok {
		m["use_transcoding_address"] = false
	}
	if _, ok := m["only_list_video_file"]; !ok {
		m["only_list_video_file"] = false
	}

	out, err := json.Marshal(m)
	if err != nil {
		return "", errs.Wrap(errs.ErrNetwork, drvName, "sanitize", err)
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
	case strings.Contains(raw, "同名冲突") || strings.Contains(msg, "file is doloading"):
		return errs.Wrap(errs.ErrAlreadyExists, drvName, op, err)

	case strings.Contains(msg, "401") ||
		strings.Contains(msg, "require login") ||
		strings.Contains(msg, "not login") ||
		strings.Contains(msg, "unauthorized") ||
		strings.Contains(raw, "未登录") ||
		strings.Contains(raw, "登录已过期") ||
		strings.Contains(raw, "身份校验失败") ||
		strings.Contains(msg, "invalid session"):
		return errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			drvName,
			op,
			"session_invalid",
			drvDisplayName(drvName)+"登录态已失效，请重新扫码登录",
			err,
		)

	case strings.Contains(msg, "403") || strings.Contains(msg, "expired") || strings.Contains(raw, "过期"):
		return errs.WrapWithDetail(
			errs.ErrTokenExpired,
			drvName,
			op,
			"link_or_session_expired",
			drvDisplayName(drvName)+"访问签名已过期，正在刷新重试",
			err,
		)

	case strings.Contains(msg, "429") ||
		strings.Contains(msg, "too many") ||
		strings.Contains(msg, "rate") ||
		strings.Contains(raw, "频繁") ||
		strings.Contains(raw, "限流"):
		return errs.WrapWithDetail(
			errs.ErrRateLimited,
			drvName,
			op,
			"rate_limited",
			drvDisplayName(drvName)+"请求过于频繁，请稍后重试",
			err,
		)

	case strings.Contains(msg, "capacity") || strings.Contains(msg, "quota") || strings.Contains(raw, "容量"):
		return errs.Wrap(errs.ErrQuotaExceeded, drvName, op, err)
	}

	return driver.DefaultMapUpstreamError(drvName, op, err)
}

func drvDisplayName(drvName string) string {
	if drvName == UCDriverName {
		return "UC 网盘"
	}
	return "夸克网盘"
}
