package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/auth"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/aliyundrive"
	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/cloud189"
	"github.com/lcq3327/rockpan/core/driver/gdrive"
	"github.com/lcq3327/rockpan/core/driver/onedrive"
	"github.com/lcq3327/rockpan/core/driver/pikpak"
	"github.com/lcq3327/rockpan/core/driver/quarkuc"
	"github.com/lcq3327/rockpan/core/driver/s3"
	"github.com/lcq3327/rockpan/core/driver/thunder"
	"github.com/lcq3327/rockpan/core/driver/webdav"
	"github.com/lcq3327/rockpan/core/driver/wopan"
	"github.com/lcq3327/rockpan/core/driver/yun139"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vault"
)

const prefDeveloperMode = "ui.developer_mode"

// NativeCapturedCookie 描述由 Windows WebView2 原生 COM CookieManager 或响应 Set-Cookie 提取的单条 Cookie（含 HttpOnly）。
type NativeCapturedCookie struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Domain   string `json:"domain,omitempty"`
	Path     string `json:"path,omitempty"`
	HTTPOnly bool   `json:"http_only,omitempty"`
	Secure   bool   `json:"secure,omitempty"`
}

// NativeCaptureEvent 描述由 WebView2 原生 COM 引擎捕获的一次完整页面状态（含多域 Cookie 与请求/响应报文）。
type NativeCaptureEvent struct {
	Provider        string                 `json:"provider"`
	SourceURL       string                 `json:"source_url,omitempty"`
	CaptureSource   string                 `json:"capture_source,omitempty"`
	RequestHeaders  map[string]string      `json:"request_headers,omitempty"`
	ResponseHeaders map[string]string      `json:"response_headers,omitempty"`
	ResponseBody    string                 `json:"response_body,omitempty"`
	Cookies         []NativeCapturedCookie `json:"cookies,omitempty"`
}

// NativeCaptureOrigins 返回需要原生 WebView2 CookieManager 主动巡检的官方域名根列表。
func NativeCaptureOrigins(provider string) []string {
	switch provider {
	case yun139.DriverName:
		return []string{
			"https://yun.139.com",
			"https://mail.10086.cn",
			"https://caiyun.feixin.10086.cn",
		}
	case wopan.DriverName:
		return []string{
			"https://pan.wo.cn",
			"https://wopan.com.cn",
		}
	case aliyundrive.DriverName:
		return []string{
			"https://www.alipan.com",
			"https://auth.alipan.com",
			"https://www.aliyundrive.com",
		}
	case quarkuc.QuarkDriverName:
		return []string{"https://pan.quark.cn"}
	case quarkuc.UCDriverName:
		return []string{"https://drive.uc.cn"}
	case baidu.DriverName:
		return []string{
			"https://pan.baidu.com",
			"https://wappass.baidu.com",
			"https://passport.baidu.com",
			"https://openapi.baidu.com",
		}
	case gdrive.DriverName:
		return []string{"https://accounts.google.com"}
	case thunder.DriverName, thunder.ExpertDriverName:
		return []string{"https://pan.xunlei.com"}
	case cloud189.PrimaryDriverName:
		return []string{"https://cloud.189.cn"}
	default:
		return nil
	}
}

// ExtractCredentialFromNativeCapture 从 WebView2 原生 CookieManager 快照与响应/请求头中按网盘协议精准提取有效凭据。
func ExtractCredentialFromNativeCapture(provider string, ev NativeCaptureEvent) (addition map[string]any, loginHint string, ok bool) {
	cookies := mergeNativeAndSetCookies(ev)
	switch provider {
	case yun139.DriverName:
		return extract139FromNative(ev, cookies)
	case wopan.DriverName:
		return extractWoPanFromNative(ev, cookies)
	case aliyundrive.DriverName:
		return extractAliyunFromNative(ev, cookies)
	case quarkuc.QuarkDriverName:
		return extractQuarkUCFromNative(cookies, "quark.cn")
	case quarkuc.UCDriverName:
		return extractQuarkUCFromNative(cookies, "uc.cn")
	case baidu.DriverName:
		if out, hint, ok := extractOAuthRefreshFromNative(provider, ev, cookies); ok {
			return out, hint, true
		}
		return extractBaiduWebFromNative(cookies)
	case gdrive.DriverName:
		return extractOAuthRefreshFromNative(provider, ev, cookies)
	case thunder.DriverName, thunder.ExpertDriverName:
		return extractThunderFromNative(ev)
	default:
		return nil, "", false
	}
}

func mergeNativeAndSetCookies(ev NativeCaptureEvent) []NativeCapturedCookie {
	out := make([]NativeCapturedCookie, 0, len(ev.Cookies)+4)
	seen := make(map[string]int, len(ev.Cookies)+4)

	addOne := func(c NativeCapturedCookie) {
		name := strings.TrimSpace(c.Name)
		val := strings.TrimSpace(c.Value)
		if name == "" || val == "" {
			return
		}
		dom := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(c.Domain), "."))
		c.Name = name
		c.Value = val
		c.Domain = dom
		key := dom + "|" + name
		if idx, exists := seen[key]; exists {
			out[idx] = c
			return
		}
		seen[key] = len(out)
		out = append(out, c)
	}

	for _, c := range ev.Cookies {
		addOne(c)
	}

	var defaultDom string
	if ev.SourceURL != "" {
		if u, err := url.Parse(ev.SourceURL); err == nil {
			defaultDom = strings.ToLower(u.Hostname())
		}
	}
	for k, rawHdr := range ev.ResponseHeaders {
		if !strings.EqualFold(strings.TrimSpace(k), "set-cookie") {
			continue
		}
		for _, line := range strings.Split(rawHdr, "\n") {
			if c, ok := parseSetCookieLine(line, defaultDom); ok {
				addOne(c)
			}
		}
	}
	return out
}

func parseSetCookieLine(line, defaultDom string) (NativeCapturedCookie, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return NativeCapturedCookie{}, false
	}
	parts := strings.Split(trimmed, ";")
	nv := strings.SplitN(strings.TrimSpace(parts[0]), "=", 2)
	if len(nv) != 2 {
		return NativeCapturedCookie{}, false
	}
	c := NativeCapturedCookie{
		Name:   strings.TrimSpace(nv[0]),
		Value:  strings.TrimSpace(nv[1]),
		Domain: defaultDom,
	}
	if c.Name == "" || c.Value == "" {
		return NativeCapturedCookie{}, false
	}
	for _, attr := range parts[1:] {
		a := strings.TrimSpace(attr)
		low := strings.ToLower(a)
		switch {
		case low == "httponly":
			c.HTTPOnly = true
		case low == "secure":
			c.Secure = true
		case strings.HasPrefix(low, "domain="):
			c.Domain = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(a[7:]), "."))
		case strings.HasPrefix(low, "path="):
			c.Path = strings.TrimSpace(a[5:])
		}
	}
	return c, true
}

func matchCookieDomain(dom string, suffixes ...string) bool {
	if dom == "" {
		return true
	}
	d := strings.ToLower(strings.TrimPrefix(dom, "."))
	for _, suf := range suffixes {
		s := strings.ToLower(strings.TrimPrefix(suf, "."))
		if d == s || strings.HasSuffix(d, "."+s) {
			return true
		}
	}
	return false
}

func lookupHeaderCI(hdrs map[string]string, target string) string {
	for k, v := range hdrs {
		if strings.EqualFold(strings.TrimSpace(k), target) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func decodeBasic139Auth(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if unesc, err := url.QueryUnescape(s); err == nil && unesc != "" {
		s = strings.TrimSpace(unesc)
	}
	if len(s) >= 6 && strings.EqualFold(s[:6], "basic ") {
		s = strings.TrimSpace(s[6:])
	}
	if len(s) < 20 || strings.ContainsAny(s, " \t\r\n") {
		return "", false
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		dec, err := enc.DecodeString(s)
		if err == nil && bytes.IndexByte(dec, ':') > 0 {
			return s, true
		}
	}
	return "", false
}

func extract139FromNative(ev NativeCaptureEvent, cookies []NativeCapturedCookie) (map[string]any, string, bool) {
	var authB64, userDomainID, loginHint string

	if hdrAuth := lookupHeaderCI(ev.RequestHeaders, "authorization"); hdrAuth != "" {
		if b64, ok := decodeBasic139Auth(hdrAuth); ok {
			authB64 = b64
		}
	}

	if authB64 == "" && strings.TrimSpace(ev.ResponseBody) != "" {
		var bodyObj any
		if json.Unmarshal([]byte(ev.ResponseBody), &bodyObj) == nil {
			if found, _ := findJSONStringByKeys(bodyObj, 6, "authorization"); found != "" {
				if b64, ok := decodeBasic139Auth(found); ok {
					authB64 = b64
				}
			}
		}
	}

	var sessionPairs []string
	seenNames := make(map[string]bool)
	hasStrongSessionKey := false

	for _, c := range cookies {
		if !matchCookieDomain(c.Domain, "139.com", "10086.cn") {
			continue
		}
		low := strings.ToLower(c.Name)
		val := c.Value
		if low == "ud_id" && userDomainID == "" {
			if dec, err := url.QueryUnescape(val); err == nil && dec != "" {
				userDomainID = dec
			} else {
				userDomainID = val
			}
		}
		if (low == "orches-c-token" || low == "authorization") && authB64 == "" {
			if b64, ok := decodeBasic139Auth(val); ok {
				authB64 = b64
			}
		}
		if low == "orches-i-account" && loginHint == "" {
			loginHint = maskPhoneHint(val)
		}
		switch low {
		case "rmkey", "coremail", "c_sid", "session", "orches-c-token", "orches-i-account", "orches-c-upper-user-id", "sid":
			hasStrongSessionKey = true
		}
		if !seenNames[c.Name] {
			seenNames[c.Name] = true
			sessionPairs = append(sessionPairs, c.Name+"="+val)
		}
	}

	var mailJar string
	if hasStrongSessionKey && len(sessionPairs) > 0 {
		mailJar = strings.Join(sessionPairs, "; ")
	}
	if authB64 == "" && mailJar == "" {
		return nil, "", false
	}

	out := map[string]any{
		"type": "personal_new",
	}
	if authB64 != "" {
		out["authorization"] = authB64
	}
	if mailJar != "" {
		out["mail_cookies"] = mailJar
	}
	if userDomainID != "" {
		out["user_domain_id"] = userDomainID
	}
	return out, loginHint, true
}

func extractWoPanFromNative(ev NativeCaptureEvent, cookies []NativeCapturedCookie) (map[string]any, string, bool) {
	var accessVal, refreshVal, hint string

	if strings.TrimSpace(ev.ResponseBody) != "" {
		var bodyObj any
		if json.Unmarshal([]byte(ev.ResponseBody), &bodyObj) == nil {
			at, _ := findJSONStringByKeys(bodyObj, 6, "access_token", "accessToken", "ACCESS_TOKEN")
			rt, _ := findJSONStringByKeys(bodyObj, 6, "refresh_token", "refreshToken", "REFRESH_TOKEN")
			if len(at) >= 16 {
				accessVal = at
			}
			if len(rt) >= 8 {
				refreshVal = rt
			}
			if phone, _ := findJSONStringByKeys(bodyObj, 6, "phone", "mobile", "account"); phone != "" {
				hint = maskPhoneHint(phone)
			}
		}
	}

	if accessVal == "" {
		for _, hk := range []string{"accesstoken", "access_token", "authorization"} {
			hv := lookupHeaderCI(ev.RequestHeaders, hk)
			if hv == "" {
				continue
			}
			if len(hv) >= 7 && strings.EqualFold(hv[:7], "bearer ") {
				hv = strings.TrimSpace(hv[7:])
			}
			if len(hv) >= 16 && !strings.Contains(hv, " ") {
				accessVal = hv
				break
			}
		}
	}

	for _, c := range cookies {
		if !matchCookieDomain(c.Domain, "wo.cn", "wopan.com.cn") {
			continue
		}
		low := strings.ToLower(c.Name)
		val := c.Value
		if unesc, err := url.QueryUnescape(val); err == nil && unesc != "" {
			val = strings.TrimSpace(unesc)
		}
		if strings.HasPrefix(val, "{") {
			var obj any
			if json.Unmarshal([]byte(val), &obj) == nil {
				if accessVal == "" {
					if at, _ := findJSONStringByKeys(obj, 4, "access_token", "accessToken"); len(at) >= 16 {
						accessVal = at
					}
				}
				if refreshVal == "" {
					if rt, _ := findJSONStringByKeys(obj, 4, "refresh_token", "refreshToken"); len(rt) >= 8 {
						refreshVal = rt
					}
				}
			}
		}
		switch low {
		case "access_token", "accesstoken", "wopan_access_token":
			if accessVal == "" && len(val) >= 16 {
				accessVal = val
			}
		case "refresh_token", "refreshtoken", "wopan_refresh_token":
			if refreshVal == "" && len(val) >= 8 {
				refreshVal = val
			}
		}
	}

	if refreshVal == "" && len(accessVal) < 16 {
		return nil, "", false
	}
	out := make(map[string]any, 2)
	if accessVal != "" {
		out["access_token"] = accessVal
	}
	if refreshVal != "" {
		out["refresh_token"] = refreshVal
	}
	return out, hint, true
}

func extractAliyunFromNative(ev NativeCaptureEvent, cookies []NativeCapturedCookie) (map[string]any, string, bool) {
	var refreshVal, hint, driveType string

	if strings.TrimSpace(ev.ResponseBody) != "" {
		var bodyObj any
		if json.Unmarshal([]byte(ev.ResponseBody), &bodyObj) == nil {
			if bizExt, _ := findJSONStringByKeys(bodyObj, 6, "bizExt"); bizExt != "" {
				for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding} {
					rawBiz, err := enc.DecodeString(bizExt)
					if err != nil {
						continue
					}
					var bizObj any
					if json.Unmarshal(rawBiz, &bizObj) == nil {
						if rt, _ := findJSONStringByKeys(bizObj, 5, "refreshToken", "refresh_token"); len(rt) >= 24 && !strings.ContainsAny(rt, " \t\r\n") {
							refreshVal = rt
						}
						if nick, _ := findJSONStringByKeys(bizObj, 5, "nickName", "userName", "mobilePhone"); nick != "" && hint == "" {
							hint = maskPhoneHint(nick)
						}
						break
					}
				}
			}
			if refreshVal == "" {
				if rt, _ := findJSONStringByKeys(bodyObj, 6, "refresh_token", "refreshToken"); len(rt) >= 24 && !strings.ContainsAny(rt, " \t\r\n") {
					refreshVal = rt
				}
			}
			if dt, _ := findJSONStringByKeys(bodyObj, 5, "drive_type", "driveType"); dt != "" {
				driveType = dt
			}
		}
	}

	if refreshVal == "" {
		for _, c := range cookies {
			if !matchCookieDomain(c.Domain, "alipan.com", "aliyundrive.com") {
				continue
			}
			low := strings.ToLower(c.Name)
			val := strings.TrimSpace(c.Value)
			if unesc, err := url.QueryUnescape(val); err == nil && unesc != "" {
				val = strings.TrimSpace(unesc)
			}
			if strings.HasPrefix(val, "{") {
				var obj any
				if json.Unmarshal([]byte(val), &obj) == nil {
					if rt, _ := findJSONStringByKeys(obj, 4, "refresh_token", "refreshToken"); len(rt) >= 24 && !strings.ContainsAny(rt, " \t\r\n") {
						refreshVal = rt
						break
					}
				}
			}
			switch low {
			case "refresh_token", "refreshtoken", "pds_refresh_token", "alipan_refresh_token":
				if len(val) >= 24 && !strings.ContainsAny(val, " \t\r\n") {
					refreshVal = val
				}
			}
			if refreshVal != "" {
				break
			}
		}
	}

	if refreshVal == "" {
		return nil, "", false
	}
	out := map[string]any{
		"refresh_token": refreshVal,
	}
	if driveType != "" {
		out["drive_type"] = driveType
	}
	return out, hint, true
}

func extractQuarkUCFromNative(cookies []NativeCapturedCookie, domainSuffix string) (map[string]any, string, bool) {
	var pairs []string
	seen := make(map[string]bool)
	hasPuus := false
	for _, c := range cookies {
		if !matchCookieDomain(c.Domain, domainSuffix) {
			continue
		}
		if strings.EqualFold(c.Name, "__puus") {
			hasPuus = true
		}
		if !seen[c.Name] {
			seen[c.Name] = true
			pairs = append(pairs, c.Name+"="+c.Value)
		}
	}
	if !hasPuus || len(pairs) == 0 {
		return nil, "", false
	}
	return map[string]any{
		"cookie": strings.Join(pairs, "; "),
	}, "", true
}

func extractBaiduWebFromNative(cookies []NativeCapturedCookie) (map[string]any, string, bool) {
	var bdussVal, stokenVal, bdsTokenVal string
	pairs := make([]string, 0, len(cookies))
	seen := make(map[string]bool, len(cookies))
	for _, c := range cookies {
		if !matchCookieDomain(c.Domain, "baidu.com") {
			continue
		}
		name := strings.TrimSpace(c.Name)
		val := strings.TrimSpace(c.Value)
		if name == "" || val == "" {
			continue
		}
		switch strings.ToUpper(name) {
		case "BDUSS":
			if len(val) >= 20 {
				bdussVal = val
			}
		case "STOKEN":
			stokenVal = val
		case "BDSTOKEN":
			bdsTokenVal = val
		}
		if !seen[name] {
			seen[name] = true
			pairs = append(pairs, name+"="+val)
		}
	}
	if bdussVal == "" {
		return nil, "", false
	}
	out := map[string]any{
		"auth_mode":      "web_cookie",
		"bduss":          bdussVal,
		"cookie":         strings.Join(pairs, "; "),
		"download_api":   "official",
		"use_online_api": false,
	}
	if stokenVal != "" {
		out["stoken"] = stokenVal
	}
	if bdsTokenVal != "" {
		out["bdstoken"] = bdsTokenVal
	}
	return out, "", true
}

func extractOAuthRefreshFromNative(provider string, ev NativeCaptureEvent, cookies []NativeCapturedCookie) (map[string]any, string, bool) {
	isValid := func(v string) bool {
		if strings.ContainsAny(v, " \t\r\n") {
			return false
		}
		if provider == gdrive.DriverName {
			return strings.HasPrefix(v, "1//") && len(v) >= 24
		}
		return len(v) >= 32
	}
	var rt string
	if strings.TrimSpace(ev.ResponseBody) != "" {
		var bodyObj any
		if json.Unmarshal([]byte(ev.ResponseBody), &bodyObj) == nil {
			if cand, _ := findJSONStringByKeys(bodyObj, 6, "refresh_token", "refreshToken"); isValid(cand) {
				rt = cand
			}
		}
	}
	if rt == "" {
		for _, c := range cookies {
			low := strings.ToLower(c.Name)
			if low == "refresh_token" || low == "refreshtoken" {
				if isValid(c.Value) {
					rt = c.Value
					break
				}
			}
		}
	}
	if rt == "" {
		return nil, "", false
	}
	return map[string]any{"refresh_token": rt}, "", true
}

func extractThunderFromNative(ev NativeCaptureEvent) (map[string]any, string, bool) {
	if strings.TrimSpace(ev.ResponseBody) == "" {
		return nil, "", false
	}
	var bodyObj any
	if json.Unmarshal([]byte(ev.ResponseBody), &bodyObj) != nil {
		return nil, "", false
	}
	rt, _ := findJSONStringByKeys(bodyObj, 6, "refresh_token", "refreshToken")
	if len(rt) < 16 {
		return nil, "", false
	}
	out := map[string]any{
		"login_type":    "refresh_token",
		"refresh_token": rt,
	}
	if cid, _ := findJSONStringByKeys(bodyObj, 6, "client_id", "clientId"); cid != "" {
		out["client_id"] = cid
	}
	if capTok, _ := findJSONStringByKeys(bodyObj, 6, "captcha_token", "captchaToken"); capTok != "" {
		out["captcha_token"] = capTok
	}
	if devID, _ := findJSONStringByKeys(bodyObj, 6, "device_id", "deviceId"); devID != "" {
		out["device_id"] = devID
	}
	return out, "", true
}

func findJSONStringByKeys(node any, maxDepth int, keys ...string) (string, bool) {
	if maxDepth <= 0 || node == nil {
		return "", false
	}
	switch v := node.(type) {
	case map[string]any:
		for _, target := range keys {
			for k, val := range v {
				if strings.EqualFold(k, target) {
					if s, ok := val.(string); ok && strings.TrimSpace(s) != "" {
						return strings.TrimSpace(s), true
					}
				}
			}
		}
		for _, val := range v {
			if s, ok := findJSONStringByKeys(val, maxDepth-1, keys...); ok {
				return s, true
			}
		}
	case []any:
		for _, item := range v {
			if s, ok := findJSONStringByKeys(item, maxDepth-1, keys...); ok {
				return s, true
			}
		}
	}
	return "", false
}

// NormalizeScanCapturedPayload 统一处理原生 WebView2 COM 事件与历史 JS 钩子回传的载荷，输出清洗前的 driver 加法参数与 D-010 检查。
func NormalizeScanCapturedPayload(
	driverName string,
	captured map[string]any,
	yun139Type string,
	useOnlineAPI bool,
	clientID string,
	clientSecret string,
) (targetDriver string, addition map[string]any, loginHint string, err error) {
	targetDriver = driverName
	addition = make(map[string]any)

	hasNativeFields := false
	for _, k := range []string{"native_capture", "cookies", "request_headers", "response_headers", "response_body"} {
		if _, ok := captured[k]; ok {
			hasNativeFields = true
			break
		}
	}

	if hasNativeFields {
		rawEv, mErr := json.Marshal(captured)
		if mErr == nil {
			defer vault.WipeBytes(rawEv)
			var ev NativeCaptureEvent
			if uErr := json.Unmarshal(rawEv, &ev); uErr == nil {
				if ev.Provider == "" {
					ev.Provider = driverName
				}
				if ext, hint, ok := ExtractCredentialFromNativeCapture(ev.Provider, ev); ok {
					for k, val := range ext {
						addition[k] = val
					}
					loginHint = hint
				}
			}
		}
	}

	// 合入直接字段（仅在未被原生提取填充时兜底，保持安全键）
	for _, directKey := range []string{
		"auth_mode",
		"bduss",
		"stoken",
		"bdstoken",
		"authorization",
		"access_token",
		"refresh_token",
		"mail_cookies",
		"cookie",
		"user_domain_id",
		"client_id",
		"captcha_token",
		"device_id",
		"drive_type",
		"login_type",
	} {
		if v, exists := captured[directKey]; exists && v != nil {
			if _, already := addition[directKey]; !already {
				addition[directKey] = v
			}
		}
	}

	if len(addition) == 0 {
		return targetDriver, nil, "", errors.New("未从扫码窗口捕获到有效网盘会话凭据，请完成登录后重试")
	}

	switch driverName {
	case yun139.DriverName:
		if strings.TrimSpace(yun139Type) == "" || yun139Type == "personal" {
			addition["type"] = "personal_new"
		} else {
			addition["type"] = yun139Type
		}
	case baidu.DriverName, gdrive.DriverName, aliyundrive.DriverName:
		if authMode, _ := addition["auth_mode"].(string); driverName == baidu.DriverName && strings.EqualFold(authMode, "web_cookie") {
			addition["use_online_api"] = false
			addition["download_api"] = "official"
		} else if useOnlineAPI {
			addition["use_online_api"] = true
		} else if strings.TrimSpace(clientID) != "" && strings.TrimSpace(clientSecret) != "" {
			addition["use_online_api"] = false
			addition["client_id"] = strings.TrimSpace(clientID)
			addition["client_secret"] = strings.TrimSpace(clientSecret)
		} else if driverName == aliyundrive.DriverName {
			return targetDriver, nil, "", errs.WrapWithDetail(
				errs.ErrNeedRelogin,
				driverName,
				"normalize_capture",
				"consent_required",
				"未启用知情同意在线续期通道且未填写自建开放平台凭据，按 D-010 安全策略拦截",
				nil,
			)
		}
	case thunder.DriverName, thunder.ExpertDriverName:
		if rt, _ := addition["refresh_token"].(string); strings.TrimSpace(rt) != "" {
			targetDriver = thunder.ExpertDriverName
			addition["login_type"] = "refresh_token"
		}
	}

	return targetDriver, addition, loginHint, nil
}

// normalizePresetRootDir 校验并规范化添加网盘时填写的预设挂载目录。
func normalizePresetRootDir(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "/" || s == `\` {
		return "/", nil
	}
	if len(s) > 256 {
		return "", errors.New("预设挂载目录长度不可超过 256 个字符")
	}
	if strings.ContainsRune(s, '\x00') {
		return "", errors.New("预设挂载目录包含非法空字符")
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("预设挂载目录包含非法控制字符")
		}
	}
	if len(s) >= 2 && s[1] == ':' && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) {
		return "", errors.New("预设目录请填写网盘内云端相对路径，禁止填写本地盘符")
	}
	s = strings.ReplaceAll(s, `\`, `/`)
	for strings.Contains(s, "//") {
		s = strings.ReplaceAll(s, "//", "/")
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	parts := strings.Split(s, "/")
	cleaned := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		if p == "." || p == ".." {
			return "", errors.New("预设挂载目录不可包含 . 或 .. 路径段")
		}
		cleaned = append(cleaned, p)
	}
	if len(cleaned) == 0 {
		return "/", nil
	}
	return "/" + strings.Join(cleaned, "/"), nil
}

// applyRootDirToAddition 将通过校验的预设挂载目录写入对应驱动的配置字段。
func applyRootDirToAddition(driverName, rootDir string, addition map[string]any) {
	if len(addition) == 0 {
		return
	}
	norm, err := normalizePresetRootDir(rootDir)
	if err != nil || norm == "" || norm == "/" {
		return
	}
	switch driverName {
	case baidu.DriverName, s3.DriverName, onedrive.DriverName, webdav.DriverName:
		if cur, _ := addition["root_folder_path"].(string); strings.TrimSpace(cur) == "" {
			addition["root_folder_path"] = norm
		}
	default:
		if cur, _ := addition["root_folder_id"].(string); strings.TrimSpace(cur) == "" {
			addition["root_folder_id"] = norm
		}
	}
}

// DriveConnectMethodOption 描述可切换的备选认证方式。
type DriveConnectMethodOption struct {
	Method        string `json:"method"`
	Label         string `json:"label"`
	Hint          string `json:"hint"`
	StabilityNote string `json:"stability_note,omitempty"`
}

// DriveConnectProviderDTO 为面向消费级添加向导的网盘能力清单（绝不包含任何凭据或 AList 运维术语）。
type DriveConnectProviderDTO struct {
	Driver               string                     `json:"driver"`
	Name                 string                     `json:"name"`
	Tier                 string                     `json:"tier"` // primary | extended
	Tagline              string                     `json:"tagline"`
	Experimental         bool                       `json:"experimental,omitempty"`
	StabilityTier        string                     `json:"stability_tier,omitempty"` // stable | watch | volatile
	CredentialTip        string                     `json:"credential_tip,omitempty"`
	PrimaryMethod        string                     `json:"primary_method"`
	PrimaryLabel         string                     `json:"primary_label"`
	PrimaryHint          string                     `json:"primary_hint"`
	FallbackMethods      []DriveConnectMethodOption `json:"fallback_methods"`
	NeedsProxy           bool                       `json:"needs_proxy"`
	RequiresOnlineOptIn  bool                       `json:"requires_online_opt_in"`
	SupportsRootDir      bool                       `json:"supports_root_dir"`
	SupportsBackupDriver bool                       `json:"supports_backup_driver"`
}

// DriveConnectCatalogResponse 聚合五大主力盘与四大扩展盘的连接选项与环境能力。
type DriveConnectCatalogResponse struct {
	ClientPlatform string                    `json:"client_platform,omitempty"`
	Primary        []DriveConnectProviderDTO `json:"primary"`
	Extended       []DriveConnectProviderDTO `json:"extended"`
	Capabilities   auth.AuthCapabilities     `json:"capabilities"`
	FreeLetters    []string                  `json:"free_letters"`
	DeveloperMode  bool                      `json:"developer_mode"`
}

// DriveConnectSessionDTO 统一表示添加网盘向导状态（零凭据透出）。
type DriveConnectSessionDTO struct {
	ConnectID         string   `json:"connect_id"`
	Kind              string   `json:"kind"` // scan | oauth | sms | direct
	SessionID         string   `json:"session_id,omitempty"`
	Driver            string   `json:"driver"`
	Method            string   `json:"method"`
	State             string   `json:"state"` // waiting | scanned | need_sms | confirmed | expired | error
	Message           string   `json:"message"`
	QRDataURL         string   `json:"qr_data_url,omitempty"`
	AuthURL           string   `json:"auth_url,omitempty"`
	RedirectURI       string   `json:"redirect_uri,omitempty"`
	DeliverURL        string   `json:"deliver_url,omitempty"`
	IPCKey            string   `json:"ipc_key,omitempty"`
	CaptureOrigins    []string `json:"capture_origins,omitempty"`
	ProxyURL          string   `json:"proxy_url,omitempty"`
	ProxyAutoDetected bool     `json:"proxy_auto_detected,omitempty"`
	UsedPrivateOAuth  bool     `json:"used_private_oauth,omitempty"`
	RootDir           string   `json:"root_dir,omitempty"`
	AccountID         string   `json:"account_id,omitempty"`
	MountedLetter     string   `json:"mounted_letter,omitempty"`
}

func (s *Server) isDeveloperModeEnabled(ctx context.Context) bool {
	if s.cfg.Store == nil {
		return false
	}
	v, err := s.cfg.Store.GetPref(ctx, prefDeveloperMode)
	if err != nil {
		return false
	}
	return strings.TrimSpace(v) == "1" || strings.EqualFold(strings.TrimSpace(v), "true")
}

func (s *Server) handleGetDeveloperMode(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": s.isDeveloperModeEnabled(ctx),
	})
}

func (s *Server) handleSetDeveloperMode(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}
	val := "0"
	if req.Enabled {
		val = "1"
	}
	if err := s.cfg.Store.SetPref(ctx, prefDeveloperMode, val); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": req.Enabled,
	})
}

func (s *Server) buildDriveConnectCatalog(ctx context.Context, clientPlatform string) DriveConnectCatalogResponse {
	caps := auth.CurrentCapabilities()
	devMode := s.isDeveloperModeEnabled(ctx)
	baiduApp := s.buildOAuthAppStatusDTO(ctx, baidu.DriverName)

	isAndroidClient := false
	switch strings.ToLower(strings.TrimSpace(clientPlatform)) {
	case "android", "mobile", "phone":
		isAndroidClient = true
	case "desktop", "pc", "windows", "linux", "darwin":
		isAndroidClient = false
	default:
		isAndroidClient = runtime.GOOS == "android"
	}
	platformTag := "desktop"
	if isAndroidClient {
		platformTag = "android"
	}

	var free []string
	if s.cfg.Platform != nil {
		free, _ = s.cfg.Platform.AvailableDriveLetters()
	}

	appendManualFallback := func(list []DriveConnectMethodOption) []DriveConnectMethodOption {
		return append(list, DriveConnectMethodOption{
			Method: "manual_token",
			Label:  "手动输入 Token / 凭据",
			Hint:   "手动粘贴认证令牌或结构化配置参数接入（其他方式不可用或高级配置时使用）",
		})
	}

	baiduPrimaryMethod := "native_qr"
	baiduPrimaryLabel := "手机扫码直登"
	baiduPrimaryHint := "打开手机「百度网盘 App」扫一扫应用内二维码免填密钥直接绑定（若已配置开放平台应用则自动优先走设备码）"
	var baiduFallbacks []DriveConnectMethodOption
	if isAndroidClient {
		// 安卓端统一优先走应用内电脑版官方网页登录（支持手机号免密短信/账号直登，避免开放平台动态回调端口不匹配失效）。
		baiduPrimaryMethod = "android_webview_login"
		baiduPrimaryLabel = "官方网页登录（推荐）"
		baiduPrimaryHint = "在应用内打开百度官方登录页，支持手机号免密短信验证码或账号登录，自动捕获并安全挂载"
		baiduFallbacks = []DriveConnectMethodOption{
			{Method: "native_qr", Label: "二维码登录", Hint: "一键存图并打开「百度网盘 App」扫相册识码登录"},
			{Method: "oauth_browser", Label: "开放平台 OAuth 授权", Hint: "需在百度开放平台精确配置回调地址，否则可能提示链接失效"},
		}
	} else {
		if !baiduApp.Configured && caps.Baidu.Mode == "private_worker" {
			baiduPrimaryMethod = "oauth_browser"
			baiduPrimaryLabel = "浏览器一键授权"
			baiduPrimaryHint = "生成百度官方授权链接与二维码，支持系统浏览器授权或复制链接打开"
			baiduFallbacks = []DriveConnectMethodOption{
				{Method: "native_qr", Label: "手机扫码直登", Hint: "生成百度网盘官方登录二维码"},
			}
		} else {
			baiduFallbacks = []DriveConnectMethodOption{
				{Method: "oauth_browser", Label: "网页授权链接", Hint: "生成百度官方授权链接（支持跳转或复制链接）与授权二维码"},
			}
		}
	}

	c189Primary := "native_qr"
	c189PrimaryLabel := "手机扫码直登"
	c189PrimaryHint := "打开手机「天翼云盘 App」扫一扫应用内二维码即可绑定"
	c189Fallbacks := []DriveConnectMethodOption{
		{Method: "sms", Label: "短信验证码", Hint: "使用绑定手机号与短信验证码登录"},
		{Method: "password", Label: "账号密码登录", Hint: "使用天翼账号与密码直登"},
	}
	if isAndroidClient {
		c189Primary = "native_qr"
		c189PrimaryLabel = "官方二维码（推荐）"
		c189PrimaryHint = "一键保存二维码并打开「天翼云盘 App」扫一扫，免记密码快速绑定"
		c189Fallbacks = []DriveConnectMethodOption{
			{Method: "sms", Label: "账密 + 短信验证", Hint: "输入天翼绑定手机号与登录密码，若触发新设备风控再输入短信验证码"},
			{Method: "password", Label: "账号密码登录", Hint: "使用天翼账号与密码直登"},
		}
	}

	y139Primary := "webview_scan"
	y139PrimaryLabel := "应用内扫码直登"
	y139PrimaryHint := "应用内自动加载中国移动云盘官方二维码，扫码后自动完成绑定"
	y139Fallbacks := []DriveConnectMethodOption{
		{Method: "sms", Label: "短信验证码", Hint: "使用移动手机号与短信验证码登录"},
	}
	if isAndroidClient {
		y139Primary = "android_webview_login"
		y139PrimaryLabel = "官方网页免密登录（推荐）"
		y139PrimaryHint = "在应用内打开中国移动云盘官方页面，直接用手机号收短信验证码免密登录"
		y139Fallbacks = []DriveConnectMethodOption{
			{Method: "sms", Label: "账密 + 短信验证", Hint: "需同时填写移动手机号与 139 邮箱登录密码，触发校验后再填短信码"},
		}
	}

	woPrimary := "native_qr"
	woPrimaryLabel := "手机扫码登录"
	woPrimaryHint := "应用内直出联通云盘二维码，打开手机最新版「联通云盘 App」→「我的」右上角扫一扫免输密码直接挂载"
	woFallbacks := []DriveConnectMethodOption{
		{Method: "sms", Label: "短信验证码", Hint: "使用联通手机号与短信验证码登录"},
	}
	if isAndroidClient {
		woPrimary = "android_webview_login"
		woPrimaryLabel = "官方网页免密登录（推荐）"
		woPrimaryHint = "在应用内打开联通云盘官方页面，直接用手机号收短信验证码免密登录"
		woFallbacks = []DriveConnectMethodOption{
			{Method: "native_qr", Label: "官方二维码", Hint: "一键存图并打开「联通云盘 App」扫码登录"},
			{Method: "sms", Label: "账密 + 短信验证", Hint: "需同时填写联通手机号与登录密码以触发短信验证码"},
		}
	}

	quarkPrimary := "native_qr"
	quarkPrimaryLabel := "手机扫码直登"
	quarkPrimaryHint := "打开手机「夸克 App」扫一扫应用内二维码直接绑定"
	var quarkFallbacks []DriveConnectMethodOption
	ucPrimary := "native_qr"
	ucPrimaryLabel := "手机扫码直登"
	ucPrimaryHint := "打开手机「UC 浏览器 App」扫一扫应用内二维码直接绑定"
	var ucFallbacks []DriveConnectMethodOption
	aliPrimary := "native_qr"
	aliPrimaryLabel := "手机扫码直登"
	aliPrimaryHint := "打开手机「阿里云盘 App」扫描应用内官方二维码完成绑定"
	var aliFallbacks []DriveConnectMethodOption
	thunderPrimary := "webview_scan"
	thunderPrimaryLabel := "应用内扫码直登"
	thunderPrimaryHint := "应用内自动加载迅雷官方二维码，手机「迅雷 App」扫码即完成绑定"
	thunderFallbacks := []DriveConnectMethodOption{
		{Method: "password", Label: "账号密码登录", Hint: "输入迅雷手机号/账号与密码直登"},
	}

	if isAndroidClient {
		quarkPrimary = "android_webview_login"
		quarkPrimaryLabel = "应用内网页登录"
		quarkPrimaryHint = "应用内电脑版官方登录页，支持手机号短信或扫码登录（防跳转下载页）"
		quarkFallbacks = []DriveConnectMethodOption{
			{Method: "native_qr", Label: "二维码登录", Hint: "一键存图并打开「夸克 App」扫相册识码登录"},
		}

		ucPrimary = "android_webview_login"
		ucPrimaryLabel = "应用内网页登录"
		ucPrimaryHint = "应用内电脑版官方登录页，支持手机号短信或扫码登录（防跳转下载页）"
		ucFallbacks = []DriveConnectMethodOption{
			{Method: "native_qr", Label: "二维码登录", Hint: "一键存图并打开「UC 浏览器 App」扫相册识码登录"},
		}

		aliPrimary = "android_webview_login"
		aliPrimaryLabel = "应用内网页登录"
		aliPrimaryHint = "应用内电脑版官方登录页，支持手机号短信或扫码登录"
		aliFallbacks = []DriveConnectMethodOption{
			{Method: "native_qr", Label: "二维码登录", Hint: "一键存图并打开「阿里云盘 App」扫相册识码登录"},
		}

		thunderPrimary = "password"
		thunderPrimaryLabel = "账号密码登录"
		thunderPrimaryHint = "输入迅雷手机号/账号与登录密码直接连接挂载"
		thunderFallbacks = []DriveConnectMethodOption{
			{Method: "android_webview_login", Label: "应用内网页登录", Hint: "在应用内打开迅雷官方网页登录"},
		}
	}

	googlePrimaryHint := "跳转系统浏览器完成 Google 官方登录授权并自动回环挂盘（支持复制链接；可按需开启代理）"
	if isAndroidClient {
		googlePrimaryHint = "拉起手机系统浏览器（Chrome Custom Tabs）选号完成 Google 授权并自动返回（无需电脑与手填 Token）"
	}
	odPrimaryHint := "跳转浏览器完成 Microsoft 账号登录授权（支持全球版 / 世纪互联与复制授权链接）"
	if isAndroidClient {
		odPrimaryHint = "拉起手机系统浏览器一键完成 Microsoft 授权并自动返回挂载"
	}

	primary := []DriveConnectProviderDTO{
		{
			Driver:              baidu.DriverName,
			Name:                "百度网盘",
			Tier:                "primary",
			Tagline:             "高速直链下载与官方分片上传",
			StabilityTier:       "watch",
			CredentialTip:       "网页扫码会话建议每 30 天续期；配置开放平台应用后可长期自动刷新",
			PrimaryMethod:       baiduPrimaryMethod,
			PrimaryLabel:        baiduPrimaryLabel,
			PrimaryHint:         baiduPrimaryHint,
			FallbackMethods:     appendManualFallback(baiduFallbacks),
			NeedsProxy:          false,
			RequiresOnlineOptIn: false,
			SupportsRootDir:     true,
		},
		{
			Driver:               cloud189.PrimaryDriverName,
			Name:                 "天翼云盘",
			Tier:                 "primary",
			Tagline:              "高速家庭个人云，支持双线路自动容灾",
			StabilityTier:        "stable",
			CredentialTip:        "支持主备双线路自动容灾，新设备首次登录可能需短信校验",
			PrimaryMethod:        c189Primary,
			PrimaryLabel:         c189PrimaryLabel,
			PrimaryHint:          c189PrimaryHint,
			FallbackMethods:      appendManualFallback(c189Fallbacks),
			SupportsRootDir:      true,
			SupportsBackupDriver: true,
		},
		{
			Driver:          yun139.DriverName,
			Name:            "移动云盘",
			Tier:            "primary",
			Tagline:         "原生支持本地流媒体直连播与快速挂载",
			StabilityTier:   "watch",
			CredentialTip:   "优先使用扫码或网页免密通道，避免高频重登触发 139 邮箱风控",
			PrimaryMethod:   y139Primary,
			PrimaryLabel:    y139PrimaryLabel,
			PrimaryHint:     y139PrimaryHint,
			FallbackMethods: appendManualFallback(y139Fallbacks),
			SupportsRootDir: true,
		},
		{
			Driver:          wopan.DriverName,
			Name:            "联通云盘",
			Tier:            "primary",
			Tagline:         "稳定低延迟大文件读写，支持短信直登",
			StabilityTier:   "volatile",
			CredentialTip:   "网页端重新登录会踢掉旧会话令牌，建议优先扫码并避免多端网页频繁重登",
			PrimaryMethod:   woPrimary,
			PrimaryLabel:    woPrimaryLabel,
			PrimaryHint:     woPrimaryHint,
			FallbackMethods: appendManualFallback(woFallbacks),
			SupportsRootDir: true,
		},
		{
			Driver:              gdrive.DriverName,
			Name:                "谷歌云盘",
			Tier:                "primary",
			Tagline:             "官方浏览器一键授权，支持独立代理开关",
			StabilityTier:       "stable",
			CredentialTip:       "官方 OAuth 长期刷新令牌，建议保持代理连通以防续期超时",
			PrimaryMethod:       "oauth_browser",
			PrimaryLabel:        "浏览器网页授权",
			PrimaryHint:         googlePrimaryHint,
			FallbackMethods:     appendManualFallback(nil),
			NeedsProxy:          true,
			RequiresOnlineOptIn: false,
			SupportsRootDir:     true,
		},
	}

	extended := []DriveConnectProviderDTO{
		{
			Driver:          quarkuc.QuarkDriverName,
			Name:            "夸克网盘",
			Tier:            "extended",
			Tagline:         "高清音视频流畅中继，支持免转存分享挂载",
			StabilityTier:   "watch",
			CredentialTip:   "网页 Cookie 会话约 30 天需续期，系统将在到期前主动预警提醒",
			PrimaryMethod:   quarkPrimary,
			PrimaryLabel:    quarkPrimaryLabel,
			PrimaryHint:     quarkPrimaryHint,
			FallbackMethods: appendManualFallback(quarkFallbacks),
			SupportsRootDir: true,
		},
		{
			Driver:          quarkuc.UCDriverName,
			Name:            "UC 网盘",
			Tier:            "extended",
			Tagline:         "原画直连中继，支持会话自动刷新",
			StabilityTier:   "watch",
			CredentialTip:   "网页 Cookie 会话约 30 天需续期，系统将在到期前主动预警提醒",
			PrimaryMethod:   ucPrimary,
			PrimaryLabel:    ucPrimaryLabel,
			PrimaryHint:     ucPrimaryHint,
			FallbackMethods: appendManualFallback(ucFallbacks),
			SupportsRootDir: true,
		},
		{
			Driver:              aliyundrive.DriverName,
			Name:                "阿里云盘",
			Tier:                "extended",
			Tagline:             "开放平台官方接入，支持浏览器/扫码授权",
			Experimental:        true,
			StabilityTier:       "watch",
			CredentialTip:       "开放平台令牌到期前 7 天自动预警，扫码即可无感续期",
			PrimaryMethod:       aliPrimary,
			PrimaryLabel:        aliPrimaryLabel,
			PrimaryHint:         aliPrimaryHint,
			FallbackMethods:     appendManualFallback(aliFallbacks),
			RequiresOnlineOptIn: false,
			SupportsRootDir:     true,
		},
		{
			Driver:          thunder.DriverName,
			Name:            "迅雷云盘",
			Tier:            "extended",
			Tagline:         "应用内扫码或账密直登，自动提取设备信任态",
			StabilityTier:   "watch",
			CredentialTip:   "优先扫码绑定设备指纹，减少账号密码触发安全风控概率",
			PrimaryMethod:   thunderPrimary,
			PrimaryLabel:    thunderPrimaryLabel,
			PrimaryHint:     thunderPrimaryHint,
			FallbackMethods: appendManualFallback(thunderFallbacks),
			SupportsRootDir: true,
		},
		{
			Driver:              onedrive.DriverName,
			Name:                "OneDrive",
			Tier:                "extended",
			Tagline:             "支持 Microsoft OneDrive 国际版、世纪互联与 SharePoint",
			StabilityTier:       "stable",
			CredentialTip:       "官方 OAuth 长期刷新令牌，建议保持代理连通以防续期超时",
			PrimaryMethod:       "oauth_browser",
			PrimaryLabel:        "浏览器网页授权",
			PrimaryHint:         odPrimaryHint,
			FallbackMethods:     appendManualFallback([]DriveConnectMethodOption{{Method: "onedrive_token", Label: "手动 OAuth 凭据", Hint: "填写 Entra ID Client ID、Secret 与 refresh_token 接入（含 SharePoint）"}}),
			NeedsProxy:          true,
			RequiresOnlineOptIn: false,
			SupportsRootDir:     true,
		},
		{
			Driver:              pikpak.DriverName,
			Name:                "PikPak 云盘",
			Tier:                "extended",
			Tagline:             "海外高速云存储，支持独立代理通道",
			StabilityTier:       "stable",
			CredentialTip:       "支持账号密码直登与独立代理路由，建议开启稳定代理通道",
			PrimaryMethod:       "password",
			PrimaryLabel:        "账号密码登录",
			PrimaryHint:         "输入 PikPak 邮箱/手机号与登录密码挂载（可按需开启代理）",
			FallbackMethods:     appendManualFallback(nil),
			NeedsProxy:          true,
			RequiresOnlineOptIn: false,
			SupportsRootDir:     true,
		},
		{
			Driver:              s3.DriverName,
			Name:                "S3 对象存储",
			Tier:                "extended",
			Tagline:             "兼容 Cloudflare R2 / MinIO / 阿里云 OSS / AWS S3",
			StabilityTier:       "stable",
			CredentialTip:       "静态 AccessKey 长期有效，如在服务端轮换密钥请同步更新配置",
			PrimaryMethod:       "s3_config",
			PrimaryLabel:        "密钥配置接入",
			PrimaryHint:         "填写 Endpoint、存储桶 Bucket 与 AccessKey 安全接入本机中继",
			FallbackMethods:     nil,
			NeedsProxy:          false,
			RequiresOnlineOptIn: false,
			SupportsRootDir:     true,
		},
	}

	return DriveConnectCatalogResponse{
		ClientPlatform: platformTag,
		Primary:        primary,
		Extended:       extended,
		Capabilities:   caps,
		FreeLetters:    free,
		DeveloperMode:  devMode,
	}
}

func (s *Server) handleDriveConnectCatalog(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	clientPlatform := strings.TrimSpace(r.URL.Query().Get("client"))
	writeJSON(w, http.StatusOK, s.buildDriveConnectCatalog(ctx, clientPlatform))
}

func (s *Server) handleValidatePresetDir(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	var req struct {
		Driver    string `json:"driver"`
		RootDir   string `json:"root_dir"`
		AccountID string `json:"account_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}
	norm, err := normalizePresetRootDir(req.RootDir)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	resp := map[string]any{
		"valid":           true,
		"normalized_path": norm,
		"message":         "目录格式校验通过",
	}
	accID := strings.TrimSpace(req.AccountID)
	if accID != "" && s.cfg.DriverMgr != nil {
		drv, oErr := s.cfg.DriverMgr.OpenAccount(ctx, accID)
		if oErr != nil {
			writeJSONError(w, errs.HTTPStatus(oErr), vault.Redact(oErr.Error()))
			return
		}
		st, sErr := drv.Stat(ctx, norm)
		if sErr != nil {
			if errors.Is(sErr, errs.ErrNotFound) {
				resp["exists"] = false
				resp["is_dir"] = false
				resp["message"] = "云端暂未找到该路径，确认后将在有效目录生效"
			} else {
				writeJSONError(w, errs.HTTPStatus(sErr), vault.Redact(sErr.Error()))
				return
			}
		} else if !st.IsDir {
			resp["valid"] = false
			resp["exists"] = true
			resp["is_dir"] = false
			resp["message"] = "目标路径指向单个文件而非文件夹，请重新指定目录"
			writeJSON(w, http.StatusBadRequest, resp)
			return
		} else {
			resp["exists"] = true
			resp["is_dir"] = true
			resp["message"] = "云端目录已存在且可作为挂载根目录"
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

type driveConnectStartRequest struct {
	Driver         string         `json:"driver"`
	Method         string         `json:"method"`
	Label          string         `json:"label"`
	RootDir        string         `json:"root_dir"`
	Proxy          string         `json:"proxy"`
	UseProxy       *bool          `json:"use_proxy"`
	UseOnlineAPI   bool           `json:"use_online_api"`
	UseWebFallback bool           `json:"use_web_fallback"`
	HeadlessQR     *bool          `json:"headless_qr"`
	EnableBackup   *bool          `json:"enable_backup"`
	AutoMount      *bool          `json:"auto_mount"`
	Letter         string         `json:"letter"`
	Profile        string         `json:"profile"`
	Region         string         `json:"region"`
	Yun139Type     string         `json:"yun139_type"`
	Phone          string         `json:"phone"`
	Username       string         `json:"username"`
	Password       string         `json:"password"`
	ClientID       string         `json:"client_id"`
	ClientSec      string         `json:"client_secret"`
	OpenBrowser    bool           `json:"open_browser"`
	PastedInput    string         `json:"pasted_input"`
	Addition       map[string]any `json:"addition"`
}

func (s *Server) findProviderSpecInCatalog(ctx context.Context, drvName string) (DriveConnectProviderDTO, bool) {
	cat := s.buildDriveConnectCatalog(ctx, "")
	for _, p := range cat.Primary {
		if p.Driver == drvName {
			return p, true
		}
	}
	for _, p := range cat.Extended {
		if p.Driver == drvName {
			return p, true
		}
	}
	return DriveConnectProviderDTO{}, false
}

func (s *Server) handleDriveConnectStart(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()

	rawReq, err := io.ReadAll(io.LimitReader(r.Body, 32*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(rawReq)

	var req driveConnectStartRequest
	if err := json.Unmarshal(rawReq, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}

	drvName := strings.TrimSpace(req.Driver)
	if drvName == "" {
		writeJSONError(w, http.StatusBadRequest, "请选择需要连接的网盘")
		return
	}
	normRootDir, rErr := normalizePresetRootDir(req.RootDir)
	if rErr != nil {
		writeJSONError(w, http.StatusBadRequest, rErr.Error())
		return
	}

	autoMount := true
	if req.AutoMount != nil {
		autoMount = *req.AutoMount
	}
	enableBackup := true
	if req.EnableBackup != nil {
		enableBackup = *req.EnableBackup
	}
	profile := strings.TrimSpace(req.Profile)
	if profile == "" {
		profile = "stream"
	}
	yun139Type := strings.TrimSpace(req.Yun139Type)
	if yun139Type == "" || yun139Type == "personal" {
		yun139Type = "personal_new"
	}

	method := strings.TrimSpace(req.Method)
	if method == "" {
		if spec, ok := s.findProviderSpecInCatalog(ctx, drvName); ok {
			method = spec.PrimaryMethod
		} else {
			method = "webview_scan"
		}
	}

	switch method {
	case "native_qr", "device_qr", "webview_scan", "android_webview_login":
		scanMode := method
		useWebFB := req.UseWebFallback || (drvName == aliyundrive.DriverName && method == "webview_scan")
		sess, code, startErr := s.startScanSessionInternal(ctx, scanStartRequest{
			Driver:         drvName,
			Mode:           scanMode,
			Label:          req.Label,
			RootDir:        normRootDir,
			Proxy:          req.Proxy,
			UseProxy:       req.UseProxy,
			UseOnlineAPI:   req.UseOnlineAPI,
			UseWebFallback: useWebFB,
			HeadlessQR:     req.HeadlessQR,
			EnableBackup:   enableBackup,
			AutoMount:      autoMount,
			Letter:         req.Letter,
			Profile:        profile,
			Yun139Type:     yun139Type,
			ClientID:       req.ClientID,
			ClientSec:      req.ClientSec,
		})
		if startErr != nil {
			writeJSONError(w, code, startErr.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.scanSessionToConnectDTO(sess, method))

	case "oauth_browser":
		payload, _ := json.Marshal(oauthLinkStartRequest{
			Driver:       drvName,
			Label:        req.Label,
			Proxy:        req.Proxy,
			UseProxy:     req.UseProxy,
			UseOnlineAPI: req.UseOnlineAPI,
			EnableBackup: enableBackup,
			AutoMount:    autoMount,
			Letter:       req.Letter,
			Profile:      profile,
			Region:       req.Region,
			Yun139Type:   yun139Type,
			ClientID:     req.ClientID,
			ClientSec:    req.ClientSec,
			OpenBrowser:  req.OpenBrowser,
		})
		defer vault.WipeBytes(payload)
		code, respMap, rawErr := s.invokeJSONHandler(ctx, http.MethodPost, "/api/oauth-link/start", payload, s.handleOAuthLinkStart)
		if code >= 400 {
			if rawErr != "" {
				writeJSONError(w, code, rawErr)
			} else {
				writeJSON(w, code, respMap)
			}
			return
		}
		sid, _ := respMap["session_id"].(string)
		if sid != "" && normRootDir != "" && normRootDir != "/" {
			s.connectRootDirs.Store(sid, normRootDir)
		}
		dto := oauthMapToConnectDTO(respMap, drvName, method, normRootDir)
		if dto.State == "confirmed" && dto.AccountID != "" && normRootDir != "" && normRootDir != "/" {
			s.applyAccountRootDirIfNeeded(ctx, dto.AccountID, normRootDir)
		}
		writeJSON(w, http.StatusOK, dto)

	case "sms":
		phone := strings.TrimSpace(req.Phone)
		if phone == "" {
			phone = strings.TrimSpace(req.Username)
		}
		payload, _ := json.Marshal(smsStartRequest{
			Driver:       drvName,
			Phone:        phone,
			LoginPwd:     req.Password,
			Label:        req.Label,
			Proxy:        req.Proxy,
			EnableBackup: enableBackup,
			AutoMount:    autoMount,
			Letter:       req.Letter,
			Profile:      profile,
			Yun139Type:   yun139Type,
		})
		defer vault.WipeBytes(payload)
		code, respMap, rawErr := s.invokeJSONHandler(ctx, http.MethodPost, "/api/sms-login/start", payload, s.handleSMSLoginStart)
		if code >= 400 {
			if rawErr != "" {
				writeJSONError(w, code, rawErr)
			} else {
				writeJSON(w, code, respMap)
			}
			return
		}
		sid, _ := respMap["session_id"].(string)
		state, _ := respMap["state"].(string)
		accID, _ := respMap["account_id"].(string)
		if sid != "" && normRootDir != "" && normRootDir != "/" {
			s.connectRootDirs.Store(sid, normRootDir)
		}
		if state == "confirmed" && accID != "" && normRootDir != "" && normRootDir != "/" {
			s.applyAccountRootDirIfNeeded(ctx, accID, normRootDir)
		}
		writeJSON(w, http.StatusOK, DriveConnectSessionDTO{
			ConnectID:     sid,
			Kind:          "sms",
			SessionID:     sid,
			Driver:        drvName,
			Method:        "sms",
			State:         state,
			Message:       stringFromMap(respMap, "message"),
			RootDir:       normRootDir,
			AccountID:     accID,
			MountedLetter: stringFromMap(respMap, "mounted_letter"),
		})

	case "password":
		user := strings.TrimSpace(req.Username)
		if user == "" {
			user = strings.TrimSpace(req.Phone)
		}
		pwd := strings.TrimSpace(req.Password)
		if user == "" || pwd == "" {
			writeJSONError(w, http.StatusBadRequest, "请输入账号与密码")
			return
		}
		var addMap map[string]any
		if drvName == pikpak.DriverName {
			plat := "android"
			if pVal, ok := req.Addition["platform"].(string); ok && strings.TrimSpace(pVal) != "" {
				plat = strings.TrimSpace(pVal)
			}
			addMap = map[string]any{
				"username":           user,
				"password":           pwd,
				"platform":           plat,
				"disable_media_link": true,
				"skip_verification":  false,
			}
		} else {
			addMap = map[string]any{
				"login_type": "password",
				"username":   user,
				"password":   pwd,
			}
			if drvName == cloud189.PrimaryDriverName {
				addMap["type"] = "personal"
			}
		}
		proxyVal := strings.TrimSpace(req.Proxy)
		if req.UseProxy != nil && !*req.UseProxy {
			proxyVal = ""
		}
		accID, mounted, msg, sealErr := s.sealAndMountAccount(ctx, sealAccountParams{
			DriverName:   drvName,
			Label:        req.Label,
			LoginHint:    maskPhoneHint(user),
			ProxyURL:     proxyVal,
			UseOnlineAPI: req.UseOnlineAPI,
			EnableBackup: enableBackup,
			AutoMount:    autoMount,
			Letter:       strings.TrimSpace(req.Letter),
			Profile:      profile,
			RootDir:      normRootDir,
			Addition:     addMap,
		})
		if sealErr != nil {
			writeJSONError(w, http.StatusBadRequest, vault.Redact(sealErr.Error()))
			return
		}
		writeJSON(w, http.StatusOK, DriveConnectSessionDTO{
			ConnectID:     "direct-" + accID,
			Kind:          "direct",
			Driver:        drvName,
			Method:        "password",
			State:         "confirmed",
			Message:       msg,
			RootDir:       normRootDir,
			AccountID:     accID,
			MountedLetter: mounted,
		})

	case "s3_config":
		if drvName != s3.DriverName {
			writeJSONError(w, http.StatusBadRequest, "s3_config 仅适用于 S3 对象存储")
			return
		}
		if len(req.Addition) == 0 {
			writeJSONError(w, http.StatusBadRequest, "请填写 S3 服务端点、Bucket 与密钥参数")
			return
		}
		addMap := make(map[string]any)
		for _, k := range []string{
			"endpoint",
			"bucket",
			"region",
			"access_key_id",
			"secret_access_key",
			"session_token",
			"custom_host",
			"list_object_version",
			"root_folder_path",
		} {
			if v, exists := req.Addition[k]; exists && v != nil {
				addMap[k] = v
			}
		}
		if v, exists := req.Addition["force_path_style"]; exists {
			addMap["force_path_style"] = v
		}
		hint := ""
		if bkt, _ := addMap["bucket"].(string); strings.TrimSpace(bkt) != "" {
			hint = strings.TrimSpace(bkt)
		}
		accID, mounted, msg, sealErr := s.sealAndMountAccount(ctx, sealAccountParams{
			DriverName:   drvName,
			Label:        req.Label,
			LoginHint:    hint,
			ProxyURL:     strings.TrimSpace(req.Proxy),
			UseOnlineAPI: false,
			EnableBackup: enableBackup,
			AutoMount:    autoMount,
			Letter:       strings.TrimSpace(req.Letter),
			Profile:      profile,
			RootDir:      normRootDir,
			Addition:     addMap,
		})
		if sealErr != nil {
			writeJSONError(w, http.StatusBadRequest, vault.Redact(sealErr.Error()))
			return
		}
		writeJSON(w, http.StatusOK, DriveConnectSessionDTO{
			ConnectID:     "direct-" + accID,
			Kind:          "direct",
			Driver:        drvName,
			Method:        "s3_config",
			State:         "confirmed",
			Message:       msg,
			RootDir:       normRootDir,
			AccountID:     accID,
			MountedLetter: mounted,
		})

	case "onedrive_token":
		if drvName != onedrive.DriverName {
			writeJSONError(w, http.StatusBadRequest, "onedrive_token 仅适用于 OneDrive")
			return
		}
		if len(req.Addition) == 0 {
			writeJSONError(w, http.StatusBadRequest, "请填写 OneDrive Client ID、Client Secret 与 Refresh Token")
			return
		}
		addMap := make(map[string]any)
		for _, k := range []string{
			"region",
			"client_id",
			"client_secret",
			"refresh_token",
			"redirect_uri",
			"site_id",
			"root_folder_path",
		} {
			if v, exists := req.Addition[k]; exists && v != nil {
				addMap[k] = v
			}
		}
		if v, exists := req.Addition["is_sharepoint"]; exists {
			addMap["is_sharepoint"] = v
		}
		proxyVal := strings.TrimSpace(req.Proxy)
		if req.UseProxy != nil && !*req.UseProxy {
			proxyVal = ""
		}
		accID, mounted, msg, sealErr := s.sealAndMountAccount(ctx, sealAccountParams{
			DriverName:   drvName,
			Label:        req.Label,
			ProxyURL:     proxyVal,
			UseOnlineAPI: false,
			EnableBackup: enableBackup,
			AutoMount:    autoMount,
			Letter:       strings.TrimSpace(req.Letter),
			Profile:      profile,
			RootDir:      normRootDir,
			Addition:     addMap,
		})
		if sealErr != nil {
			writeJSONError(w, http.StatusBadRequest, vault.Redact(sealErr.Error()))
			return
		}
		writeJSON(w, http.StatusOK, DriveConnectSessionDTO{
			ConnectID:     "direct-" + accID,
			Kind:          "direct",
			Driver:        drvName,
			Method:        "onedrive_token",
			State:         "confirmed",
			Message:       msg,
			RootDir:       normRootDir,
			AccountID:     accID,
			MountedLetter: mounted,
		})

	case "manual_token":
		addMap := req.Addition
		if len(addMap) == 0 && strings.TrimSpace(req.PastedInput) != "" {
			parsedAdd, parseErr := parsePastedCredentialForDriver(drvName, strings.TrimSpace(req.PastedInput), yun139Type, req.UseOnlineAPI)
			if parseErr != nil {
				writeJSONError(w, http.StatusBadRequest, parseErr.Error())
				return
			}
			addMap = parsedAdd
		}
		if len(addMap) == 0 {
			writeJSONError(w, http.StatusBadRequest, "请填写网盘所需的 Token、Cookie 或 JSON 凭据参数")
			return
		}
		proxyVal := strings.TrimSpace(req.Proxy)
		if req.UseProxy != nil && !*req.UseProxy {
			proxyVal = ""
		}
		accID, mounted, msg, sealErr := s.sealAndMountAccount(ctx, sealAccountParams{
			DriverName:   drvName,
			Label:        req.Label,
			ProxyURL:     proxyVal,
			UseOnlineAPI: req.UseOnlineAPI,
			EnableBackup: enableBackup,
			AutoMount:    autoMount,
			Letter:       strings.TrimSpace(req.Letter),
			Profile:      profile,
			RootDir:      normRootDir,
			Addition:     addMap,
		})
		if sealErr != nil {
			writeJSONError(w, http.StatusBadRequest, vault.Redact(sealErr.Error()))
			return
		}
		writeJSON(w, http.StatusOK, DriveConnectSessionDTO{
			ConnectID:     "direct-" + accID,
			Kind:          "direct",
			Driver:        drvName,
			Method:        "manual_token",
			State:         "confirmed",
			Message:       msg,
			RootDir:       normRootDir,
			AccountID:     accID,
			MountedLetter: mounted,
		})

	default:
		writeJSONError(w, http.StatusBadRequest, "不支持的连接方式: "+method)
	}
}

func (s *Server) handleDriveConnectStatus(w http.ResponseWriter, r *http.Request, connectID string) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	switch {
	case strings.HasPrefix(connectID, "scan-"):
		sess, code, err := s.pollScanSession(ctx, connectID)
		if err != nil {
			writeJSONError(w, code, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.scanSessionToConnectDTO(sess, ""))

	case strings.HasPrefix(connectID, "olink-"):
		code, respMap, rawErr := s.invokeJSONHandler(ctx, http.MethodGet, "/api/oauth-link/"+connectID+"/status", nil, func(rw http.ResponseWriter, req *http.Request) {
			s.handleOAuthLinkStatus(rw, req, connectID)
		})
		if code >= 400 {
			if rawErr != "" {
				writeJSONError(w, code, rawErr)
			} else {
				writeJSON(w, code, respMap)
			}
			return
		}
		rootDir := ""
		if v, ok := s.connectRootDirs.Load(connectID); ok {
			rootDir, _ = v.(string)
		}
		dto := oauthMapToConnectDTO(respMap, "", "oauth_browser", rootDir)
		if dto.State == "confirmed" && dto.AccountID != "" {
			if v, ok := s.connectRootDirs.LoadAndDelete(connectID); ok {
				if rd, _ := v.(string); rd != "" && rd != "/" {
					s.applyAccountRootDirIfNeeded(ctx, dto.AccountID, rd)
					dto.RootDir = rd
				}
			}
		}
		writeJSON(w, http.StatusOK, dto)

	default:
		writeJSONError(w, http.StatusNotFound, "连接会话不存在或已过期")
	}
}

func (s *Server) handleDriveConnectVerify(w http.ResponseWriter, r *http.Request, connectID string) {
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()

	rawReq, err := io.ReadAll(io.LimitReader(r.Body, 32*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(rawReq)

	var in struct {
		SMSCode     string `json:"sms_code"`
		PastedInput string `json:"pasted_input"`
	}
	if err := json.Unmarshal(rawReq, &in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}

	switch {
	case strings.HasPrefix(connectID, "sms-"):
		payload, _ := json.Marshal(map[string]string{
			"session_id": connectID,
			"sms_code":   in.SMSCode,
		})
		defer vault.WipeBytes(payload)
		code, respMap, rawErr := s.invokeJSONHandler(ctx, http.MethodPost, "/api/sms-login/verify", payload, s.handleSMSLoginVerify)
		if code >= 400 {
			if rawErr != "" {
				writeJSONError(w, code, rawErr)
			} else {
				writeJSON(w, code, respMap)
			}
			return
		}
		accID := stringFromMap(respMap, "account_id")
		var rootDir string
		if v, ok := s.connectRootDirs.LoadAndDelete(connectID); ok {
			rootDir, _ = v.(string)
			if accID != "" && rootDir != "" && rootDir != "/" {
				s.applyAccountRootDirIfNeeded(ctx, accID, rootDir)
			}
		}
		writeJSON(w, http.StatusOK, DriveConnectSessionDTO{
			ConnectID:     connectID,
			Kind:          "sms",
			SessionID:     connectID,
			Method:        "sms",
			State:         stringFromMap(respMap, "state"),
			Message:       stringFromMap(respMap, "message"),
			RootDir:       rootDir,
			AccountID:     accID,
			MountedLetter: stringFromMap(respMap, "mounted_letter"),
		})

	case strings.HasPrefix(connectID, "olink-"):
		payload, _ := json.Marshal(map[string]string{
			"session_id":   connectID,
			"pasted_input": in.PastedInput,
		})
		defer vault.WipeBytes(payload)
		code, respMap, rawErr := s.invokeJSONHandler(ctx, http.MethodPost, "/api/oauth-link/exchange", payload, s.handleOAuthLinkExchange)
		if code >= 400 {
			if rawErr != "" {
				writeJSONError(w, code, rawErr)
			} else {
				writeJSON(w, code, respMap)
			}
			return
		}
		accID := stringFromMap(respMap, "account_id")
		var rootDir string
		if v, ok := s.connectRootDirs.LoadAndDelete(connectID); ok {
			rootDir, _ = v.(string)
			if accID != "" && rootDir != "" && rootDir != "/" {
				s.applyAccountRootDirIfNeeded(ctx, accID, rootDir)
			}
		}
		writeJSON(w, http.StatusOK, DriveConnectSessionDTO{
			ConnectID:     connectID,
			Kind:          "oauth",
			SessionID:     connectID,
			Method:        "oauth_browser",
			State:         stringFromMap(respMap, "state"),
			Message:       stringFromMap(respMap, "message"),
			RootDir:       rootDir,
			AccountID:     accID,
			MountedLetter: stringFromMap(respMap, "mounted_letter"),
		})

	default:
		writeJSONError(w, http.StatusNotFound, "验证会话不存在或已过期")
	}
}

func (s *Server) applyAccountRootDirIfNeeded(ctx context.Context, accountID, rootDir string) {
	if s.cfg.Store == nil || s.cfg.Vault == nil {
		return
	}
	norm, err := normalizePresetRootDir(rootDir)
	if err != nil || norm == "" || norm == "/" {
		return
	}
	acc, err := s.cfg.Store.GetAccount(ctx, accountID)
	if err != nil {
		return
	}
	cred, err := s.cfg.Store.GetCredential(ctx, accountID)
	if err != nil {
		return
	}
	plain, err := s.cfg.Vault.OpenCredential(accountID, cred.Cipher, cred.Nonce)
	if err != nil {
		return
	}
	defer vault.WipeBytes(plain)

	addMap := make(map[string]any)
	if json.Unmarshal(plain, &addMap) != nil {
		return
	}
	fieldName := "root_folder_id"
	if acc.Driver == baidu.DriverName || acc.Driver == s3.DriverName || acc.Driver == onedrive.DriverName || acc.Driver == webdav.DriverName {
		fieldName = "root_folder_path"
	}
	if cur, _ := addMap[fieldName].(string); cur == norm {
		return
	}
	addMap[fieldName] = norm
	updatedRaw, err := json.Marshal(addMap)
	if err != nil {
		return
	}
	defer vault.WipeBytes(updatedRaw)

	cleanStr := string(updatedRaw)
	if spec, ok := driver.LookupAdapter(acc.Driver); ok && spec.SanitizeAddition != nil {
		if cStr, sErr := spec.SanitizeAddition(cleanStr, acc.UseOnlineAPI); sErr == nil {
			cleanStr = cStr
		}
	}
	cleanBytes := []byte(cleanStr)
	defer vault.WipeBytes(cleanBytes)

	cipherBlob, nonce, err := s.cfg.Vault.SealCredential(accountID, cleanBytes)
	if err != nil {
		return
	}
	if err := s.cfg.Store.UpdateCredential(ctx, accountID, cipherBlob, nonce); err != nil {
		return
	}
	if s.cfg.DriverMgr != nil {
		_ = s.cfg.DriverMgr.CloseAccount(ctx, accountID)
	}
	if mnts, lErr := s.cfg.Store.ListMounts(ctx); lErr == nil {
		for _, m := range mnts {
			if m.AccountID == accountID {
				_ = s.reloadMountBindingIfActive(ctx, m)
			}
		}
	}
}

func (s *Server) scanSessionToConnectDTO(sess *scanSession, overrideMethod string) DriveConnectSessionDTO {
	sess.mu.Lock()
	defer sess.mu.Unlock()

	method := overrideMethod
	if method == "" {
		method = sess.mode
	}
	dto := DriveConnectSessionDTO{
		ConnectID:        sess.id,
		Kind:             "scan",
		SessionID:        sess.id,
		Driver:           sess.driverName,
		Method:           method,
		State:            sess.state,
		Message:          sess.message,
		QRDataURL:        sess.qrDataURL,
		AuthURL:          sess.authURL,
		ProxyURL:         sess.proxyURL,
		UsedPrivateOAuth: sess.usedPrivate,
		RootDir:          sess.rootDir,
		AccountID:        sess.accountID,
		MountedLetter:    sess.mountedLetter,
	}
	if sess.mode == "android_webview_login" {
		dto.DeliverURL = s.BaseURL() + "/__scan_ipc/" + sess.id
		dto.IPCKey = sess.ipcKey
		dto.CaptureOrigins = NativeCaptureOrigins(sess.driverName)
	}
	return dto
}

func oauthMapToConnectDTO(m map[string]any, drvName, method, rootDir string) DriveConnectSessionDTO {
	sid := stringFromMap(m, "session_id")
	if method == "" {
		method = "oauth_browser"
	}
	return DriveConnectSessionDTO{
		ConnectID:         sid,
		Kind:              "oauth",
		SessionID:         sid,
		Driver:            drvName,
		Method:            method,
		State:             stringFromMap(m, "state"),
		Message:           stringFromMap(m, "message"),
		QRDataURL:         stringFromMap(m, "qr_data_url"),
		AuthURL:           stringFromMap(m, "auth_url"),
		RedirectURI:       stringFromMap(m, "redirect_uri"),
		ProxyURL:          stringFromMap(m, "proxy_url"),
		ProxyAutoDetected: boolFromMap(m, "proxy_auto_detected"),
		UsedPrivateOAuth:  boolFromMap(m, "used_private_oauth"),
		RootDir:           rootDir,
		AccountID:         stringFromMap(m, "account_id"),
		MountedLetter:     stringFromMap(m, "mounted_letter"),
	}
}

func stringFromMap(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return v
}

func boolFromMap(m map[string]any, key string) bool {
	v, _ := m[key].(bool)
	return v
}

type apiMemRecorder struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (r *apiMemRecorder) Header() http.Header {
	if r.header == nil {
		r.header = make(http.Header)
	}
	return r.header
}

func (r *apiMemRecorder) Write(p []byte) (int, error) {
	if r.code == 0 {
		r.code = http.StatusOK
	}
	return r.body.Write(p)
}

func (r *apiMemRecorder) WriteHeader(statusCode int) {
	if r.code == 0 {
		r.code = statusCode
	}
}

func (s *Server) invokeJSONHandler(
	ctx context.Context,
	method string,
	targetPath string,
	body []byte,
	fn func(http.ResponseWriter, *http.Request),
) (int, map[string]any, string) {
	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.BaseURL()+targetPath, bodyReader)
	if err != nil {
		return http.StatusInternalServerError, nil, err.Error()
	}
	req.Header.Set("X-RockPan-Client", "webview")
	req.Header.Set("Content-Type", "application/json")
	rec := &apiMemRecorder{}
	fn(rec, req)
	if rec.code == 0 {
		rec.code = http.StatusOK
	}
	var out map[string]any
	if err := json.Unmarshal(rec.body.Bytes(), &out); err != nil {
		return rec.code, nil, strings.TrimSpace(rec.body.String())
	}
	if errMsg, _ := out["error"].(string); errMsg != "" {
		return rec.code, out, errMsg
	}
	return rec.code, out, ""
}
