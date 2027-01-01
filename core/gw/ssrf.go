// Package gw 实现监听于 127.0.0.1:8730 的本机鉴权 WebDAV Class 2 网关、SSRF 安全 302 签发与流式 Range 中继。
package gw

import (
	"net"
	"net/url"
	"strings"

	"github.com/lcq3327/rockpan/core/errs"
)

// ValidateRedirectURL 校验即将通过 302 签发给客户端的直链地址安全性，拦截内网、回环与链路本地地址以防 SSRF。
func ValidateRedirectURL(rawURL string, allowHTTPForTest bool) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "redirect_check", "invalid_url", "直链 URL 非法", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && !(allowHTTPForTest && scheme == "http") {
		return errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "redirect_check", "insecure_scheme", "直链 302 仅允许签发 HTTPS 目标地址", nil)
	}

	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		if !allowHTTPForTest {
			return errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "redirect_check", "local_hostname", "禁止将本机或内网主机名通过 302 暴露", nil)
		}
	}

	if ip := net.ParseIP(host); ip != nil {
		if isBlockedRedirectIP(ip, allowHTTPForTest) {
			return errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "redirect_check", "private_ip", "禁止向内网或保留地址签发 302 重定向", nil)
		}
	}
	return nil
}

func isBlockedRedirectIP(ip net.IP, allowLoopbackForTest bool) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsPrivate() {
		return true
	}
	if ip.IsLoopback() && !allowLoopbackForTest {
		return true
	}
	// 拦截 RFC 6598 运营商级 NAT 地址段 100.64.0.0/10。
	if ip4 := ip.To4(); ip4 != nil {
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return true
		}
	}
	return false
}
