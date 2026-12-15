// Package s3 实现纯 Go 标准库 AWS Signature V4 协议的 S3 兼容对象存储驱动（AWS S3 / Cloudflare R2 / MinIO / 阿里云 OSS 等）：
// 1. 通过 AdapterSpec.InstantiateCustom 100% 接入 deps.HTTPClient（PolicyTransport）与 deps.Runner（熔断/限速/隔离）；
// 2. 强制端点安全校验：禁止通配地址、云元数据 SSRF 与 URL 内嵌凭据，明文 HTTP 仅限私网/CGNAT/回环/.local；
// 3. 支持 Path-Style 与 Virtual-Hosted 模式、V1/V2 列举分页、Range 流式读取与服务端 CopyObject。
package s3

import (
	"encoding/json"
	"net/netip"
	"net/url"
	stdpath "path"
	"strings"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

// DriverName 为上游 OpenList 注册的标准 S3 兼容对象存储驱动名。
const DriverName = "S3"

var s3CGNATPrefix = netip.MustParsePrefix("100.64.0.0/10")

// Register 向 core/driver 全局适配表注册 S3 驱动规范。
func Register() {
	driver.RegisterAdapter(Spec())
}

// Spec 返回 S3 对象存储驱动适配规范（纯 Go SigV4 自定义驱动，统一本机中继并绑定安全清洗与错误映射）。
func Spec() driver.AdapterSpec {
	return driver.AdapterSpec{
		DriverName:        DriverName,
		DefaultLinkPolicy: driver.LinkMustProxy,
		SanitizeAddition:  SanitizeAddition,
		InstantiateCustom: instantiateS3Driver,
		MapError:          toRockErr,
	}
}

func isCloudMetadataAddr(ip netip.Addr) bool {
	u := ip.Unmap()
	s := u.String()
	return s == "169.254.169.254" || s == "169.254.170.2" || s == "fd00:ec2::254"
}

// ValidateEndpoint 校验 S3 服务端点安全性，仅允许 HTTPS 或受信任私网/CGNAT/回环/.local HTTP，并阻断元数据 SSRF 与内嵌凭据。
func ValidateEndpoint(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "validate_endpoint", "empty_endpoint", "S3 服务端点 Endpoint 不能为空", nil)
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "validate_endpoint", "bad_url", "S3 服务端点 URL 格式非法（请包含 https:// 或内网 http://）", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "validate_endpoint", "bad_scheme", "S3 服务端点仅支持 http 或 https 协议", nil)
	}
	if u.User != nil {
		return "", errs.WrapWithDetail(errs.ErrPermission, DriverName, "validate_endpoint", "userinfo_forbidden", "禁止在 S3 端点 URL 中内嵌 AccessKey 或口令", nil)
	}

	host := strings.Trim(u.Hostname(), "[]")
	if host == "" {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "validate_endpoint", "empty_host", "S3 服务端点缺少主机名", nil)
	}

	if ip, ipErr := netip.ParseAddr(host); ipErr == nil {
		ip = ip.Unmap()
		if ip.IsUnspecified() {
			return "", errs.WrapWithDetail(errs.ErrPermission, DriverName, "validate_endpoint", "unspecified_forbidden", "安全拦截：禁止连接未指定通配地址", nil)
		}
		if isCloudMetadataAddr(ip) {
			return "", errs.WrapWithDetail(errs.ErrOutboundBlocked, DriverName, "validate_endpoint", "ssrf_metadata", "安全拦截：禁止访问云主机元数据地址", nil)
		}
		if scheme == "http" {
			trusted := ip.IsPrivate() || s3CGNATPrefix.Contains(ip) || ip.IsLoopback() || ip.IsLinkLocalUnicast()
			if !trusted {
				return "", errs.WrapWithDetail(errs.ErrPermission, DriverName, "validate_endpoint", "public_http_blocked", "安全拦截：明文 HTTP S3 端点仅限私网 IP、CGNAT 或回环地址，公网端点必须使用 HTTPS", nil)
			}
		}
	} else if scheme == "http" {
		lower := strings.ToLower(host)
		if lower != "localhost" && !strings.HasSuffix(lower, ".local") {
			return "", errs.WrapWithDetail(errs.ErrPermission, DriverName, "validate_endpoint", "wan_http_blocked", "安全拦截：明文 HTTP S3 端点仅限 localhost 或 .local 内网主机，公网域名必须启用 HTTPS", nil)
		}
	}

	u.RawQuery = ""
	u.Fragment = ""
	u.Path = strings.TrimRight(u.Path, "/")
	return strings.TrimRight(u.String(), "/"), nil
}

// SanitizeAddition 校验并规范化 S3 兼容存储配置：强制端点安全、填充默认 Region/ListV2 并禁止直传绕过。
func SanitizeAddition(rawJSON string, _ bool) (string, error) {
	m := make(map[string]any)
	if strings.TrimSpace(rawJSON) != "" {
		if err := json.Unmarshal([]byte(rawJSON), &m); err != nil {
			return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "invalid_json", "S3 存储配置 JSON 格式非法", err)
		}
	}

	bucket, _ := m["bucket"].(string)
	bucket = strings.TrimSpace(bucket)
	if bucket == "" || strings.ContainsAny(bucket, " \t\r\n/\\") || strings.Contains(bucket, "..") || strings.ContainsRune(bucket, 0) {
		return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "invalid_bucket", "请填写合法的 S3 存储桶名称（Bucket），不可包含空格或路径斜杠", nil)
	}
	m["bucket"] = bucket

	rawEndpoint, _ := m["endpoint"].(string)
	cleanEndpoint, err := ValidateEndpoint(rawEndpoint)
	if err != nil {
		return "", err
	}
	m["endpoint"] = cleanEndpoint

	accessID, _ := m["access_key_id"].(string)
	accessSec, _ := m["secret_access_key"].(string)
	accessID = strings.TrimSpace(accessID)
	accessSec = strings.TrimSpace(accessSec)
	if accessID == "" || accessSec == "" {
		return "", errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "sanitize", "missing_credentials", "S3 AccessKey ID 与 SecretAccessKey 不能为空", nil)
	}
	m["access_key_id"] = accessID
	m["secret_access_key"] = accessSec

	if sessTok, _ := m["session_token"].(string); strings.TrimSpace(sessTok) != "" {
		m["session_token"] = strings.TrimSpace(sessTok)
	}

	if rawCustomHost, _ := m["custom_host"].(string); strings.TrimSpace(rawCustomHost) != "" {
		trimmedCH := strings.TrimSpace(rawCustomHost)
		lowerCH := strings.ToLower(trimmedCH)
		if strings.HasPrefix(lowerCH, "http://") || strings.HasPrefix(lowerCH, "https://") {
			cleanCH, chErr := ValidateEndpoint(trimmedCH)
			if chErr != nil {
				return "", chErr
			}
			m["custom_host"] = cleanCH
		} else {
			if _, chErr := ValidateEndpoint("https://" + trimmedCH); chErr != nil {
				return "", chErr
			}
			m["custom_host"] = trimmedCH
		}
	}

	region, _ := m["region"].(string)
	region = strings.TrimSpace(region)
	if region == "" {
		region = "us-east-1"
	}
	m["region"] = region

	listVer, _ := m["list_object_version"].(string)
	listVer = strings.ToLower(strings.TrimSpace(listVer))
	if listVer != "v1" && listVer != "v2" {
		listVer = "v2"
	}
	m["list_object_version"] = listVer

	signExpire := 4
	switch v := m["sign_url_expire"].(type) {
	case float64:
		signExpire = int(v)
	case int:
		signExpire = v
	}
	if signExpire < 1 {
		signExpire = 4
	} else if signExpire > 24 {
		signExpire = 24
	}
	m["sign_url_expire"] = signExpire

	rootPath, _ := m["root_folder_path"].(string)
	rootPath = strings.ReplaceAll(strings.TrimSpace(rootPath), "\\", "/")
	if strings.ContainsRune(rootPath, 0) {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "sanitize", "invalid_root_path", "S3 挂载前缀路径包含非法空字符", nil)
	}
	for _, seg := range strings.Split(rootPath, "/") {
		if seg == ".." {
			return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "sanitize", "invalid_root_path", "S3 挂载前缀路径不可包含 ..", nil)
		}
	}
	if rootPath == "" || rootPath == "/" || rootPath == "." {
		rootPath = "/"
	} else {
		rootPath = stdpath.Clean("/" + strings.TrimPrefix(rootPath, "/"))
	}
	m["root_folder_path"] = rootPath

	// 强制走本机中继，禁止直传暴露存储桶写凭据或绕过限流。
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
	case strings.Contains(msg, "invalidaccesskeyid") ||
		strings.Contains(msg, "signaturedoesnotmatch") ||
		strings.Contains(msg, "invalidtoken") ||
		strings.Contains(msg, "401") ||
		strings.Contains(msg, "unauthorized"):
		return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, op, "s3_auth_failed", "S3 AccessKey 或签名校验失败，请检查密钥配置", err)
	case strings.Contains(msg, "expiredtoken") || strings.Contains(msg, "tokenexpired"):
		return errs.WrapWithDetail(errs.ErrTokenExpired, DriverName, op, "s3_token_expired", "S3 临时访问凭据已过期，请更新配置", err)
	case strings.Contains(msg, "accessdenied") || strings.Contains(msg, "403") || strings.Contains(msg, "forbidden"):
		return errs.WrapWithDetail(errs.ErrPermission, DriverName, op, "s3_access_denied", "S3 存储桶拒绝当前操作或密钥权限不足", err)
	case strings.Contains(msg, "nosuchbucket") || strings.Contains(msg, "nosuchkey") || strings.Contains(msg, "404") || strings.Contains(msg, "not found"):
		return errs.Wrap(errs.ErrNotFound, DriverName, op, err)
	case strings.Contains(msg, "slowdown") || strings.Contains(msg, "requestlimitexceeded") || strings.Contains(msg, "429") || strings.Contains(msg, "503"):
		return errs.WrapWithDetail(errs.ErrRateLimited, DriverName, op, "s3_rate_limited", "S3 服务端触发并发或速率限制，请稍后重试", err)
	case strings.Contains(msg, "entitytoolarge") || strings.Contains(msg, "quota"):
		return errs.Wrap(errs.ErrQuotaExceeded, DriverName, op, err)
	}
	return driver.DefaultMapUpstreamError(DriverName, op, err)
}
