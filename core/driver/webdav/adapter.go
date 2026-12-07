// Package webdav 基于上游 drivers/webdav 接入标准 WebDAV 节点（供跨端局域网配对挂入 VFS 与外部 HTTPS WebDAV 使用）：
// 1. 零修改 third_party，经空白导入触发上游注册 "WebDav" 驱动构造器；
// 2. 严守安全红线：强制锁死 tls_insecure_skip_verify = false，明文 HTTP 仅允许 RFC1918 私网、Tailscale (100.64/10)、回环与 .local；
// 3. 将上游 gowebdav / HTTP 错误统一归类为 RockPan 四类标准错误与协议状态码。
package webdav

import (
	"encoding/json"
	"net/netip"
	"net/url"
	stdpath "path"
	"strings"

	// 触发上游 drivers/webdav 的 init() 注册 "WebDav" 驱动（零修改 third_party）。
	_ "github.com/OpenListTeam/OpenList/v4/drivers/webdav"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

// DriverName 为上游 OpenList 注册的 WebDAV 驱动标准名称。
const DriverName = "WebDav"

var webdavCGNATPrefix = netip.MustParsePrefix("100.64.0.0/10")

// Register 将 WebDav 适配规范注册到全局驱动表。
func Register() {
	driver.RegisterAdapter(Spec())
}

// Spec 返回 WebDav 驱动适配规范（强制走本机中继，确保 BasicAuth 凭据不经 302 重定向暴露）。
func Spec() driver.AdapterSpec {
	return driver.AdapterSpec{
		DriverName:        DriverName,
		DefaultLinkPolicy: driver.LinkMustProxy,
		SanitizeAddition:  SanitizeAddition,
		MapError:          toRockErr,
	}
}

// ValidateAddress 校验 WebDAV 服务端地址安全性，仅允许 HTTPS 或受信任内网（私网/Tailscale/回环/.local）HTTP，并禁止 URL 内嵌 userinfo。
func ValidateAddress(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "validate_addr", "empty_address", "WebDAV 服务地址不能为空", nil)
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "validate_addr", "bad_url", "WebDAV 服务地址格式非法", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "validate_addr", "bad_scheme", "WebDAV 地址仅支持 http 或 https 协议", nil)
	}
	if u.User != nil {
		return "", errs.WrapWithDetail(errs.ErrPermission, DriverName, "validate_addr", "userinfo_forbidden", "禁止在 WebDAV URL 中内嵌明文账号密码", nil)
	}

	host := strings.Trim(u.Hostname(), "[]")
	if host == "" {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "validate_addr", "empty_host", "WebDAV 地址缺少主机名", nil)
	}

	if ip, ipErr := netip.ParseAddr(host); ipErr == nil {
		ip = ip.Unmap()
		if ip.IsUnspecified() {
			return "", errs.WrapWithDetail(errs.ErrPermission, DriverName, "validate_addr", "unspecified_forbidden", "安全拦截：禁止连接未指定通配地址", nil)
		}
		if ip.String() == "169.254.169.254" {
			return "", errs.WrapWithDetail(errs.ErrOutboundBlocked, DriverName, "validate_addr", "ssrf_metadata", "禁止访问云主机元数据地址", nil)
		}
		if scheme == "http" {
			trusted := ip.IsPrivate() || webdavCGNATPrefix.Contains(ip) || ip.IsLoopback() || ip.IsLinkLocalUnicast()
			if !trusted {
				return "", errs.WrapWithDetail(errs.ErrPermission, DriverName, "validate_addr", "public_http_blocked", "安全拦截：明文 HTTP WebDAV 仅限私网 IP、Tailscale (100.64/10) 或回环地址，公网访问必须使用 HTTPS", nil)
			}
		}
	} else if scheme == "http" {
		lower := strings.ToLower(host)
		if lower != "localhost" && !strings.HasSuffix(lower, ".local") {
			return "", errs.WrapWithDetail(errs.ErrPermission, DriverName, "validate_addr", "wan_http_blocked", "安全拦截：明文 HTTP WebDAV 仅限局域网私网 IP 或 .local 主机，公网域名必须启用 HTTPS", nil)
		}
	}

	u.RawQuery = ""
	u.Fragment = ""
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}

// SanitizeAddition 清洗并校验 WebDAV 驱动配置 JSON：
// 1. 校验 address 符合可信私网 HTTP 或 HTTPS 安全边界；
// 2. 校验 username / password 非空；
// 3. 无条件锁死 tls_insecure_skip_verify = false，严禁跳过 TLS 证书校验。
func SanitizeAddition(rawJSON string, _ bool) (string, error) {
	m := make(map[string]any)
	if strings.TrimSpace(rawJSON) != "" {
		if err := json.Unmarshal([]byte(rawJSON), &m); err != nil {
			return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "invalid_json", "WebDAV 配置 JSON 格式非法", err)
		}
	}

	rawAddr, _ := m["address"].(string)
	cleanAddr, err := ValidateAddress(rawAddr)
	if err != nil {
		return "", err
	}
	m["address"] = cleanAddr

	user, _ := m["username"].(string)
	pass, _ := m["password"].(string)
	user = strings.TrimSpace(user)
	if user == "" || strings.TrimSpace(pass) == "" {
		return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "missing_credentials", "WebDAV 用户名与密码不能为空", nil)
	}
	m["username"] = user
	m["password"] = pass

	vendor, _ := m["vendor"].(string)
	vendor = strings.ToLower(strings.TrimSpace(vendor))
	if vendor != "sharepoint" {
		vendor = "other"
	}
	m["vendor"] = vendor

	rootPath, _ := m["root_folder_path"].(string)
	rootPath = strings.ReplaceAll(strings.TrimSpace(rootPath), "\\", "/")
	if rootPath == "" || rootPath == "/" {
		rootPath = "/"
	} else {
		rootPath = stdpath.Clean("/" + strings.TrimPrefix(rootPath, "/"))
	}
	m["root_folder_path"] = rootPath

	// 安全红线：严禁允许任何途径开启跳过 TLS 证书验证。
	m["tls_insecure_skip_verify"] = false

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
	case strings.Contains(msg, "tls:") || strings.Contains(msg, "x509:"):
		return errs.WrapWithDetail(
			errs.ErrNetwork,
			DriverName,
			op,
			"tls_verify_failed",
			"WebDAV HTTPS 证书校验失败（已安全锁死禁用跳过证书验证）",
			err,
		)
	case strings.Contains(msg, "401") || strings.Contains(msg, "unauthorized") || strings.Contains(msg, "authentication"):
		return errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			op,
			"auth_failed",
			"WebDAV 账号或配对密钥认证失败，请重新配对或检查凭据",
			err,
		)
	case strings.Contains(msg, "403") || strings.Contains(msg, "forbidden") || strings.Contains(msg, "expired"):
		return errs.WrapWithDetail(
			errs.ErrTokenExpired,
			DriverName,
			op,
			"forbidden_or_expired",
			"WebDAV 访问被拒绝或凭据已失效",
			err,
		)
	case strings.Contains(msg, "429") || strings.Contains(msg, "too many") || strings.Contains(msg, "rate"):
		return errs.WrapWithDetail(
			errs.ErrRateLimited,
			DriverName,
			op,
			"rate_limited",
			"WebDAV 服务端请求过于频繁，请稍后重试",
			err,
		)
	case strings.Contains(msg, "405") || strings.Contains(msg, "501") || strings.Contains(msg, "not supported") || strings.Contains(msg, "not implemented"):
		return errs.WrapWithDetail(
			errs.ErrNotSupported,
			DriverName,
			op,
			"method_not_supported",
			"对端 WebDAV 服务不支持当前操作",
			err,
		)
	case strings.Contains(msg, "404") || strings.Contains(msg, "not found") || strings.Contains(msg, "no such file"):
		return errs.Wrap(errs.ErrNotFound, DriverName, op, err)
	case strings.Contains(msg, "409") || strings.Contains(msg, "412") || strings.Contains(msg, "precondition"):
		return errs.Wrap(errs.ErrConflict, DriverName, op, err)
	case strings.Contains(msg, "507") || strings.Contains(msg, "insufficient storage"):
		return errs.Wrap(errs.ErrQuotaExceeded, DriverName, op, err)
	}
	return driver.DefaultMapUpstreamError(DriverName, op, err)
}
