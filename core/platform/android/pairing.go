package android

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

const (
	pairingScheme  = "rockpan"
	pairingHost    = "pair"
	pairingNotice  = "局域网 WebDAV 采用 HTTP + BasicAuth 传输，请仅在家庭或可信局域网/Tailscale 内网中使用"
	cgnatPrefixStr = "100.64.0.0/10"
)

var tailscaleCGNATPrefix = netip.MustParsePrefix(cgnatPrefixStr)

// PairingPayload 表示手机扫描桌面端二维码导入局域网核心连接的配置载荷（设计方案 §11.5）。
type PairingPayload struct {
	Version   int    `json:"v"`
	Label     string `json:"label"`
	WebDAVURL string `json:"dav_url"`
	Username  string `json:"user"`
	AuthCode  string `json:"key"`
	ExpiresAt int64  `json:"exp,omitempty"`
	LANNotice string `json:"lan_notice"`
}

// BuildPairingURI 校验局域网安全边界后生成紧凑 rockpan://pair?... 二维码字符串。
func BuildPairingURI(p PairingPayload) (string, error) {
	cleanURL, err := ValidateTrustedLANEndpoint(p.WebDAVURL)
	if err != nil {
		return "", err
	}
	user := strings.TrimSpace(p.Username)
	code := strings.TrimSpace(p.AuthCode)
	if user == "" || len(code) < 12 {
		return "", errs.WrapWithDetail(errs.ErrPermission, "android", "build_pair_uri", "weak_pair_cred", "局域网配对必须携带用户名与至少 12 位随机鉴权码", nil)
	}
	lbl := strings.TrimSpace(p.Label)
	if lbl == "" {
		lbl = "RockPan 桌面核心"
	}

	q := url.Values{}
	q.Set("v", "1")
	q.Set("label", lbl)
	q.Set("dav_url", cleanURL)
	q.Set("user", user)
	q.Set("key", code)
	if p.ExpiresAt > 0 {
		q.Set("exp", strconv.FormatInt(p.ExpiresAt, 10))
	}
	return fmt.Sprintf("%s://%s?%s", pairingScheme, pairingHost, q.Encode()), nil
}

// ParsePairingInput 解析手机扫码得到的 rockpan://pair?... 链接或紧凑 JSON，并强制校验可信私网边界与有效期。
func ParsePairingInput(raw string, now time.Time) (PairingPayload, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return PairingPayload{}, errs.WrapWithDetail(errs.ErrNotSupported, "android", "parse_pair", "empty_input", "配对二维码内容为空", nil)
	}
	if now.IsZero() {
		now = time.Now()
	}

	var out PairingPayload
	if strings.HasPrefix(trimmed, "{") {
		if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
			return PairingPayload{}, errs.WrapWithDetail(errs.ErrNotSupported, "android", "parse_pair", "bad_json", "配对 JSON 格式非法", err)
		}
	} else {
		u, err := url.Parse(trimmed)
		if err != nil || !strings.EqualFold(u.Scheme, pairingScheme) || !strings.EqualFold(u.Host, pairingHost) {
			return PairingPayload{}, errs.WrapWithDetail(errs.ErrNotSupported, "android", "parse_pair", "bad_scheme", "不是合法的 RockPan 配对二维码（期望 rockpan://pair?...）", err)
		}
		q := u.Query()
		ver, _ := strconv.Atoi(q.Get("v"))
		exp, _ := strconv.ParseInt(q.Get("exp"), 10, 64)
		out = PairingPayload{
			Version:   ver,
			Label:     strings.TrimSpace(q.Get("label")),
			WebDAVURL: strings.TrimSpace(q.Get("dav_url")),
			Username:  strings.TrimSpace(q.Get("user")),
			AuthCode:  strings.TrimSpace(q.Get("key")),
			ExpiresAt: exp,
		}
	}

	if out.Version == 0 {
		out.Version = 1
	}
	if out.Version != 1 {
		return PairingPayload{}, errs.WrapWithDetail(errs.ErrNotSupported, "android", "parse_pair", "unsupported_version", fmt.Sprintf("不支持的配对协议版本 v=%d", out.Version), nil)
	}
	if out.ExpiresAt > 0 && now.Unix() > out.ExpiresAt {
		return PairingPayload{}, errs.WrapWithDetail(errs.ErrPermission, "android", "parse_pair", "pair_expired", "该配对二维码已过期，请在电脑端刷新二维码重试", nil)
	}

	cleanURL, err := ValidateTrustedLANEndpoint(out.WebDAVURL)
	if err != nil {
		return PairingPayload{}, err
	}
	if out.Username == "" || len(out.AuthCode) < 12 {
		return PairingPayload{}, errs.WrapWithDetail(errs.ErrPermission, "android", "parse_pair", "weak_pair_cred", "配对二维码缺少有效鉴权码（至少 12 位）", nil)
	}
	if out.Label == "" {
		out.Label = "RockPan 局域网核心"
	}
	out.WebDAVURL = cleanURL
	out.LANNotice = pairingNotice
	return out, nil
}

// ValidateTrustedLANEndpoint 确保明文 HTTP 配对仅指向可信私网 IP（RFC1918 / 回环 / 链路本地 / Tailscale 100.64/10）；
// 若目标为公网地址或外部域名，必须使用 HTTPS，严禁在公网明文裸奔 BasicAuth 凭据。
func ValidateTrustedLANEndpoint(rawURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, "android", "validate_lan", "invalid_url", "配对服务地址格式非法", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, "android", "validate_lan", "bad_scheme", "配对地址仅支持 http 或 https", nil)
	}
	if u.User != nil {
		return "", errs.WrapWithDetail(errs.ErrPermission, "android", "validate_lan", "userinfo_in_url", "禁止将账号密码直接拼接在 URL 中", nil)
	}

	host := u.Hostname()
	if scheme == "http" {
		addr, parseErr := netip.ParseAddr(host)
		if parseErr != nil {
			if !strings.EqualFold(host, "localhost") && !strings.HasSuffix(strings.ToLower(host), ".local") {
				return "", errs.WrapWithDetail(errs.ErrPermission, "android", "validate_lan", "public_http_blocked", "安全拦截：明文 HTTP 配对仅允许局域网私网 IP 或 .local 主机，公网访问必须启用 HTTPS", nil)
			}
		} else {
			addr = addr.Unmap()
			isSafeLAN := addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || tailscaleCGNATPrefix.Contains(addr)
			if !isSafeLAN {
				return "", errs.WrapWithDetail(errs.ErrPermission, "android", "validate_lan", "wan_http_blocked", "安全拦截：检测到公网 IP 使用明文 HTTP，已拒绝导入以防凭据泄露", nil)
			}
		}
	}

	if _, _, splitErr := net.SplitHostPort(u.Host); splitErr != nil && u.Port() == "" {
		// 允许使用标准默认端口（80/443），保持规范化输出。
	}
	u.RawQuery = ""
	u.Fragment = ""
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}
