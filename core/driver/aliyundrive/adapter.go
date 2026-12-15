// Package aliyundrive 基于上游 drivers/aliyundrive_open 接入阿里云盘（"AliyundriveOpen"）：
// 1. 严格执行 D-002 与 D-010：默认禁用第三方在线刷新（use_online_api=false），仅当用户显式知情同意（allowOnlineAPI=true）时放行 OpenList 官方续期通道，UI 标注“实验性”；
// 2. 上游 Link 返回带并发信号量保护的 RangeReader，设置 DefaultLinkPolicy = LinkMustProxy 由本机网关配合 IdleTimeoutReadCloser 流式读取；
// 3. 旋转后的 refresh_token 经 SaveDriverStorageHook 自动重加密写入 Vault，且上游 logrus 输出由 logx 脱敏桥拦截。
package aliyundrive

import (
	"encoding/json"
	"strings"

	// 触发上游 drivers/aliyundrive_open 的 init() 注册 "AliyundriveOpen"（零修改 third_party）。
	_ "github.com/OpenListTeam/OpenList/v4/drivers/aliyundrive_open"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

// DriverName 为上游注册的阿里云盘开放平台驱动标准名。
const DriverName = "AliyundriveOpen"

const defaultAliyunOnlineEndpoint = "https://api.oplist.org/alicloud/renewapi"

// Register 向全局驱动表注册阿里云盘适配规范。
func Register() {
	driver.RegisterAdapter(Spec())
}

// Spec 返回阿里云盘适配规范。
func Spec() driver.AdapterSpec {
	return driver.AdapterSpec{
		DriverName:        DriverName,
		DefaultLinkPolicy: driver.LinkMustProxy,
		SanitizeAddition:  SanitizeAddition,
		MapError:          toRockErr,
	}
}

// SanitizeAddition 按 D-010 清洗阿里云盘配置 JSON：
// 未经用户显式授权（allowOnlineAPI=false）时强制清空在线续期地址并校验自建 OAuth 密钥。
func SanitizeAddition(rawJSON string, allowOnlineAPI bool) (string, error) {
	m := make(map[string]any)
	if strings.TrimSpace(rawJSON) != "" {
		if err := json.Unmarshal([]byte(rawJSON), &m); err != nil {
			return "", errs.WrapWithDetail(
				errs.ErrNeedRelogin,
				DriverName,
				"sanitize",
				"invalid_json",
				"阿里云盘凭据 JSON 格式非法",
				err,
			)
		}
	}

	if !allowOnlineAPI {
		m["use_online_api"] = false
		m["api_url_address"] = ""
	} else {
		if useOnline, ok := m["use_online_api"].(bool); ok && useOnline {
			if addr, _ := m["api_url_address"].(string); strings.TrimSpace(addr) == "" {
				m["api_url_address"] = defaultAliyunOnlineEndpoint
			}
		} else {
			m["use_online_api"] = false
			m["api_url_address"] = ""
		}
	}

	if rootID, _ := m["root_folder_id"].(string); strings.TrimSpace(rootID) == "" {
		m["root_folder_id"] = "root"
	}
	if driveType, _ := m["drive_type"].(string); strings.TrimSpace(driveType) == "" {
		m["drive_type"] = "default"
	}
	if orderBy, _ := m["order_by"].(string); strings.TrimSpace(orderBy) == "" {
		m["order_by"] = "name"
	}
	if orderDir, _ := m["order_direction"].(string); strings.TrimSpace(orderDir) == "" {
		m["order_direction"] = "ASC"
	}
	if rmWay, _ := m["remove_way"].(string); strings.TrimSpace(rmWay) == "" {
		m["remove_way"] = "trash"
	}
	if aliType, _ := m["alipan_type"].(string); strings.TrimSpace(aliType) == "" {
		m["alipan_type"] = "default"
	}
	if livp, _ := m["livp_download_format"].(string); strings.TrimSpace(livp) == "" {
		m["livp_download_format"] = "jpeg"
	}
	if _, ok := m["callback_concurrency"]; !ok {
		m["callback_concurrency"] = 2
	}

	rt, _ := m["refresh_token"].(string)
	rt = strings.TrimSpace(rt)
	if rt == "" {
		return "", errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"sanitize",
			"missing_refresh_token",
			"缺少阿里云盘 refresh_token，请完成扫码授权或粘贴令牌",
			nil,
		)
	}
	m["refresh_token"] = rt

	useOnlineNow, _ := m["use_online_api"].(bool)
	if !useOnlineNow {
		cid, _ := m["client_id"].(string)
		csec, _ := m["client_secret"].(string)
		if strings.TrimSpace(cid) == "" || strings.TrimSpace(csec) == "" {
			return "", errs.WrapWithDetail(
				errs.ErrNeedRelogin,
				DriverName,
				"sanitize",
				"missing_oauth_credentials",
				"未启用公共授权通道时，请填写自建阿里云盘开放平台应用的 client_id 与 client_secret",
				nil,
			)
		}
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
	case strings.Contains(raw, "AccessTokenInvalid") ||
		strings.Contains(raw, "AccessTokenExpired") ||
		strings.Contains(raw, "I400JD"):
		return errs.WrapWithDetail(
			errs.ErrTokenExpired,
			DriverName,
			op,
			"access_token_expired",
			"阿里云盘访问令牌已过期，正在自动续期",
			err,
		)

	case strings.Contains(raw, "RefreshTokenInvalid") ||
		strings.Contains(raw, "RefreshTokenExpired") ||
		strings.Contains(raw, "UserNotAllowedAccessDrive") ||
		strings.Contains(msg, "empty clientid or clientsecret") ||
		strings.Contains(msg, "wrong refresh token") ||
		strings.Contains(msg, "failed to refresh token") ||
		strings.Contains(msg, "sub not match") ||
		strings.Contains(msg, "not a jwt"):
		return errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			op,
			"refresh_token_invalid",
			"阿里云盘授权已失效或过期，请重新扫码授权",
			err,
		)

	case strings.Contains(raw, "TooManyRequests") ||
		strings.Contains(raw, "LimitExceeded") ||
		strings.Contains(msg, "429") ||
		strings.Contains(msg, "too many") ||
		strings.Contains(msg, "rate"):
		return errs.WrapWithDetail(
			errs.ErrRateLimited,
			DriverName,
			op,
			"rate_limited",
			"触发阿里云盘开放平台速率或并发限制，请稍后重试",
			err,
		)

	case strings.Contains(raw, "AlreadyExist"):
		return errs.Wrap(errs.ErrAlreadyExists, DriverName, op, err)

	case strings.Contains(raw, "NotFound.") || strings.Contains(msg, "file not found"):
		return errs.Wrap(errs.ErrNotFound, DriverName, op, err)

	case strings.Contains(raw, "QuotaExhausted") || strings.Contains(msg, "quota"):
		return errs.Wrap(errs.ErrQuotaExceeded, DriverName, op, err)
	}

	return driver.DefaultMapUpstreamError(DriverName, op, err)
}
