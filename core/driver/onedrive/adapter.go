// Package onedrive 基于上游 drivers/onedrive 接入 Microsoft OneDrive（全球版/世纪互联/SharePoint）：
// 1. 零修改 third_party，通过空白导入触发上游注册 "Onedrive" 驱动构造器；
// 2. 严守 D-010 安全策略：默认关闭第三方在线刷新服务，强制走本机中继保护 Bearer 与 Graph 流量；
// 3. 注册微软登录与 Graph 域名 FallbackDomains，确保无 ctx 后台令牌续期同走账号代理路由。
package onedrive

import (
	"encoding/json"
	stdpath "path"
	"strings"

	// 触发上游 drivers/onedrive 的 init() 注册 "Onedrive" 驱动（零修改 third_party）。
	_ "github.com/OpenListTeam/OpenList/v4/drivers/onedrive"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

// DriverName 为上游 OpenList 注册的 OneDrive 驱动标准名称。
const DriverName = "Onedrive"

const (
	defaultOnlineRenewEndpoint = "https://api.oplist.org/onedrive/renewapi"
	defaultLoopbackCallback    = "http://localhost"
)

// Register 向 core/driver 全局适配表注册 OneDrive 驱动规范。
func Register() {
	driver.RegisterAdapter(Spec())
}

// Spec 返回 OneDrive 驱动适配规范（强制本机中继并绑定微软域名代理兜底）。
func Spec() driver.AdapterSpec {
	return driver.AdapterSpec{
		DriverName:        DriverName,
		DefaultLinkPolicy: driver.LinkMustProxy,
		FallbackDomains: []string{
			"microsoftonline.com",
			"microsoft.com",
			"live.com",
			"office.com",
			"sharepoint.com",
			"1drv.com",
			"partner.microsoftonline.cn",
			"microsoftgraph.chinacloudapi.cn",
		},
		SanitizeAddition: SanitizeAddition,
		MapError:         toRockErr,
	}
}

// SanitizeAddition 默认关闭第三方在线刷新服务（D-010），校验区域枚举、refresh_token 与自建 OAuth 凭据。
func SanitizeAddition(rawJSON string, allowOnlineAPI bool) (string, error) {
	m := make(map[string]any)
	if strings.TrimSpace(rawJSON) != "" {
		if err := json.Unmarshal([]byte(rawJSON), &m); err != nil {
			return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "invalid_json", "OneDrive 凭据配置 JSON 格式非法", err)
		}
	}

	if !allowOnlineAPI {
		m["use_online_api"] = false
		m["api_url_address"] = ""
	} else {
		if useOnline, ok := m["use_online_api"].(bool); ok && useOnline {
			if addr, _ := m["api_url_address"].(string); strings.TrimSpace(addr) == "" {
				m["api_url_address"] = defaultOnlineRenewEndpoint
			}
		} else {
			m["use_online_api"] = false
			m["api_url_address"] = ""
		}
	}

	region, _ := m["region"].(string)
	region = strings.ToLower(strings.TrimSpace(region))
	switch region {
	case "global", "cn", "us", "de":
	default:
		region = "global"
	}
	m["region"] = region

	refreshTok, _ := m["refresh_token"].(string)
	refreshTok = strings.TrimSpace(refreshTok)
	if refreshTok == "" {
		return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "missing_refresh_token", "缺少 OneDrive refresh_token，请填写有效的刷新令牌", nil)
	}
	m["refresh_token"] = refreshTok

	useOnlineNow, _ := m["use_online_api"].(bool)
	if !useOnlineNow {
		cid, _ := m["client_id"].(string)
		appSec, _ := m["client_secret"].(string)
		cid = strings.TrimSpace(cid)
		appSec = strings.TrimSpace(appSec)
		if cid == "" || appSec == "" {
			return "", errs.WrapWithDetail(
				errs.ErrNeedRelogin,
				DriverName,
				"sanitize",
				"missing_oauth_credentials",
				"未启用公共授权通道时，请填写自建 Microsoft Entra ID 应用的 Client ID 与 Client Secret",
				nil,
			)
		}
		m["client_id"] = cid
		m["client_secret"] = appSec
		if ruri, _ := m["redirect_uri"].(string); strings.TrimSpace(ruri) == "" {
			m["redirect_uri"] = defaultLoopbackCallback
		} else {
			m["redirect_uri"] = strings.TrimSpace(ruri)
		}
	}

	if sp, _ := m["is_sharepoint"].(bool); sp {
		if siteID, _ := m["site_id"].(string); strings.TrimSpace(siteID) != "" {
			m["site_id"] = strings.TrimSpace(siteID)
		}
	}

	chunkSize := 5
	switch v := m["chunk_size"].(type) {
	case float64:
		chunkSize = int(v)
	case int:
		chunkSize = v
	}
	if chunkSize < 1 || chunkSize > 60 {
		chunkSize = 5
	}
	m["chunk_size"] = chunkSize

	rootPath, _ := m["root_folder_path"].(string)
	rootPath = strings.ReplaceAll(strings.TrimSpace(rootPath), "\\", "/")
	if strings.ContainsRune(rootPath, 0) {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "sanitize", "invalid_root_path", "OneDrive 起始目录包含非法空字符", nil)
	}
	for _, seg := range strings.Split(rootPath, "/") {
		if seg == ".." {
			return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "sanitize", "invalid_root_path", "OneDrive 起始目录不可包含 ..", nil)
		}
	}
	if rootPath == "" || rootPath == "/" || rootPath == "." {
		rootPath = "/"
	} else {
		rootPath = stdpath.Clean("/" + strings.TrimPrefix(rootPath, "/"))
	}
	m["root_folder_path"] = rootPath
	m["enable_direct_upload"] = false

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
	case strings.Contains(msg, "invalid_grant") ||
		strings.Contains(msg, "invalid_client") ||
		strings.Contains(msg, "aadsts70000") ||
		strings.Contains(msg, "aadsts70008") ||
		strings.Contains(msg, "aadsts700016"):
		return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, op, "onedrive_oauth_revoked", "OneDrive 授权已失效或被撤销，请重新更新 OAuth 凭据", err)
	case strings.Contains(msg, "invalidauthenticationtoken") || strings.Contains(msg, "401") || strings.Contains(msg, "unauthorized"):
		return errs.WrapWithDetail(errs.ErrTokenExpired, DriverName, op, "onedrive_token_expired", "OneDrive 访问令牌已过期，请刷新会话", err)
	case strings.Contains(msg, "activitylimitreached") || strings.Contains(msg, "throttled") || strings.Contains(msg, "429"):
		return errs.WrapWithDetail(errs.ErrRateLimited, DriverName, op, "onedrive_rate_limit", "触发 Microsoft Graph 请求频率限制，请稍后重试", err)
	case strings.Contains(msg, "itemnotfound") || strings.Contains(msg, "404") || strings.Contains(msg, "not found"):
		return errs.Wrap(errs.ErrNotFound, DriverName, op, err)
	case strings.Contains(msg, "quotalimitreached") || strings.Contains(msg, "507") || strings.Contains(msg, "insufficient"):
		return errs.Wrap(errs.ErrQuotaExceeded, DriverName, op, err)
	case strings.Contains(msg, "accessdenied") || strings.Contains(msg, "403") || strings.Contains(msg, "forbidden"):
		return errs.Wrap(errs.ErrPermission, DriverName, op, err)
	}
	return driver.DefaultMapUpstreamError(DriverName, op, err)
}
