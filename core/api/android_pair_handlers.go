package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/vault"
	qrcode "github.com/skip2/go-qrcode"
)

const (
	prefMobilePairedPeers = "mobile_paired_peers_v1"
	pairCredAADPrefix     = "pair:"
	lanPairNoticeText     = "局域网 WebDAV 采用 HTTP + BasicAuth 传输，请仅在家庭或可信局域网 / Tailscale 内网环境使用"
)

var apiCGNATPrefix = netip.MustParsePrefix("100.64.0.0/10")

// ROMGuideDTO 定义面向前端与移动端的国产机型后台保活分步向导（对齐设计方案 §11.3）。
type ROMGuideDTO struct {
	VendorKey       string   `json:"vendor_key"`
	DisplayName     string   `json:"display_name"`
	Summary         string   `json:"summary"`
	PrimaryIntent   string   `json:"primary_intent"`
	VendorComponent string   `json:"vendor_component,omitempty"`
	Steps           []string `json:"steps"`
}

var apiROMGuides = []ROMGuideDTO{
	{
		VendorKey:       "xiaomi",
		DisplayName:     "小米 / Redmi（MIUI · 澎湃 HyperOS）",
		Summary:         "需将省电策略设为「无限制」并开启后台自启动，防止息屏 5 分钟后断流",
		PrimaryIntent:   "android.settings.REQUEST_IGNORE_BATTERY_OPTIMIZATIONS",
		VendorComponent: "com.miui.securitycenter/com.miui.permcenter.autostart.AutoStartManagementActivity",
		Steps: []string{
			"长按桌面 RockPan 图标 → 点击「应用信息」",
			"进入「省电策略」，由智能限制改为「无限制」",
			"返回应用信息页，打开「自启动」（澎湃 OS 位于「后台启动」权限内）",
			"在最近任务视图下拉锁定 RockPan 卡片，确保大文件传输期间不被一键清理",
		},
	},
	{
		VendorKey:       "huawei",
		DisplayName:     "华为（HarmonyOS · EMUI）",
		Summary:         "需关闭「自动管理」并勾选允许后台活动，避免系统管家冻结挂载进程",
		PrimaryIntent:   "android.settings.REQUEST_IGNORE_BATTERY_OPTIMIZATIONS",
		VendorComponent: "com.huawei.systemmanager/.startupmgr.ui.StartupNormalAppListActivity",
		Steps: []string{
			"打开「系统设置 → 应用和服务 → 应用启动管理」",
			"搜索找到 RockPan，关闭右侧「自动管理」开关",
			"在弹出的手动管理面板中，同时开启「允许自启动」「允许关联启动」「允许后台活动」",
		},
	},
	{
		VendorKey:       "honor",
		DisplayName:     "荣耀（MagicOS）",
		Summary:         "需在应用启动管理中改为手动管理并允许后台持续运行",
		PrimaryIntent:   "android.settings.REQUEST_IGNORE_BATTERY_OPTIMIZATIONS",
		VendorComponent: "com.hihonor.systemmanager/.startupmgr.ui.StartupNormalAppListActivity",
		Steps: []string{
			"进入「设置 → 应用 → 应用启动管理」",
			"找到 RockPan 并关闭「自动管理」",
			"勾选「允许自启动」与「允许后台活动」后保存",
		},
	},
	{
		VendorKey:       "oppo",
		DisplayName:     "OPPO / 一加 / realme（ColorOS）",
		Summary:         "需开启「允许完全后台行为」，防止微信或 WPS 选文件回切时连接中断",
		PrimaryIntent:   "android.settings.REQUEST_IGNORE_BATTERY_OPTIMIZATIONS",
		VendorComponent: "com.coloros.safecenter/com.coloros.safecenter.permission.startup.StartupAppListActivity",
		Steps: []string{
			"长按 RockPan 图标 → 点击「应用详情 → 耗电管理」",
			"开启「允许完全后台行为」与「允许应用自启动」",
			"在多任务视图点击卡片右上角菜单选择「锁定」",
		},
	},
	{
		VendorKey:       "vivo",
		DisplayName:     "vivo / iQOO（OriginOS）",
		Summary:         "需在后台耗电管理中设为「允许后台高耗电」，避免息屏断网",
		PrimaryIntent:   "android.settings.REQUEST_IGNORE_BATTERY_OPTIMIZATIONS",
		VendorComponent: "com.vivo.permissionmanager/.activity.BgStartUpManagerActivity",
		Steps: []string{
			"进入「设置 → 电池 → 后台耗电管理」",
			"找到 RockPan，切换为「允许后台高耗电」",
			"在「应用与权限 → 权限管理 → 自启动」中允许 RockPan 自启动",
		},
	},
	{
		VendorKey:     "samsung",
		DisplayName:   "三星（One UI）",
		Summary:       "需在应用电池选项中切换为「不受限制」，避免进入深度休眠",
		PrimaryIntent: "android.settings.REQUEST_IGNORE_BATTERY_OPTIMIZATIONS",
		Steps: []string{
			"长按 RockPan 图标 → 进入「应用信息 → 电池」",
			"选择「不受限制（Unrestricted）」",
			"确认 RockPan 未被列入「设置 → 电池 → 后台使用限制 → 深度休眠应用」",
		},
	},
	{
		VendorKey:     "generic",
		DisplayName:   "原生 Android / 其他机型",
		Summary:       "建议授予「忽略电池优化」权限并保持通知栏常驻服务开启",
		PrimaryIntent: "android.settings.REQUEST_IGNORE_BATTERY_OPTIMIZATIONS",
		Steps: []string{
			"点击下方按钮在系统弹窗中选择「允许」忽略电池优化",
			"进入「设置 → 应用 → RockPan → 电池」，选择「无限制」",
			"保持通知栏「RockPan 挂载运行中」常驻通知处于开启状态",
		},
	},
}

func matchROMGuideDTO(manufacturer, brand string) ROMGuideDTO {
	combined := strings.ToLower(strings.TrimSpace(manufacturer) + " " + strings.TrimSpace(brand))
	key := "generic"
	switch {
	case strings.Contains(combined, "xiaomi") || strings.Contains(combined, "redmi") || strings.Contains(combined, "poco"):
		key = "xiaomi"
	case strings.Contains(combined, "hihonor") || strings.Contains(combined, "honor"):
		key = "honor"
	case strings.Contains(combined, "huawei"):
		key = "huawei"
	case strings.Contains(combined, "oppo") || strings.Contains(combined, "oneplus") || strings.Contains(combined, "realme"):
		key = "oppo"
	case strings.Contains(combined, "vivo") || strings.Contains(combined, "iqoo"):
		key = "vivo"
	case strings.Contains(combined, "samsung"):
		key = "samsung"
	}
	for _, g := range apiROMGuides {
		if g.VendorKey == key {
			return g
		}
	}
	return apiROMGuides[len(apiROMGuides)-1]
}

// PairedPeerRecord 持久化在 pref 中的已配对桌面核心记录（鉴权码经 Vault AES-256-GCM 密文存储，绝不明文落库）。
type PairedPeerRecord struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	WebDAVURL  string `json:"dav_url"`
	Username   string `json:"user"`
	CipherB64  string `json:"cipher_b64"`
	NonceB64   string `json:"nonce_b64"`
	PairedAt   int64  `json:"paired_at"`
	LANNotice  string `json:"lan_notice"`
}

// PairedPeerDTO 面向前端展示的脱敏配对节点信息。
type PairedPeerDTO struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	WebDAVURL string `json:"dav_url"`
	Username  string `json:"user"`
	PairedAt  int64  `json:"paired_at"`
	LANNotice string `json:"lan_notice"`
}

func (s *Server) handleGetROMGuides(w http.ResponseWriter, r *http.Request) {
	mfr := r.URL.Query().Get("manufacturer")
	brand := r.URL.Query().Get("brand")
	matched := matchROMGuideDTO(mfr, brand)
	writeJSON(w, http.StatusOK, map[string]any{
		"matched": matched,
		"guides":  apiROMGuides,
	})
}

func (s *Server) handleListLANCandidates(w http.ResponseWriter, _ *http.Request) {
	port := "8730"
	gwAddr := gw.DefaultListenAddr
	if s.cfg.Gateway != nil {
		gwAddr = s.cfg.Gateway.Addr()
		if _, p, err := net.SplitHostPort(gwAddr); err == nil && p != "" {
			port = p
		}
	}

	candidates := discoverPrivateLANURLs(port)
	if len(candidates) == 0 {
		candidates = []string{"http://127.0.0.1:" + port + "/"}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"gateway_addr": gwAddr,
		"candidates":   candidates,
		"lan_notice":   lanPairNoticeText,
	})
}

func (s *Server) handleCreatePairQR(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TargetURL  string `json:"target_url"`
		Label      string `json:"label"`
		TTLMinutes int    `json:"ttl_minutes"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "配对请求格式非法")
		return
	}
	if s.cfg.Gateway == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "WebDAV 网关尚未就绪")
		return
	}

	rawTarget := strings.TrimSpace(req.TargetURL)
	if rawTarget == "" {
		port := "8730"
		if _, p, err := net.SplitHostPort(s.cfg.Gateway.Addr()); err == nil && p != "" {
			port = p
		}
		cands := discoverPrivateLANURLs(port)
		if len(cands) > 0 {
			rawTarget = cands[0]
		} else {
			rawTarget = s.cfg.Gateway.BaseURL() + "/"
		}
	}

	cleanURL, err := validateTrustedLANURL(rawTarget)
	if err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}

	user, authCode := s.cfg.Gateway.Credentials()
	if len(authCode) < 12 {
		writeJSONError(w, http.StatusForbidden, "网关鉴权凭据长度不足 12 位，拒绝生成局域网配对二维码")
		return
	}
	ttlMin := req.TTLMinutes
	if ttlMin <= 0 || ttlMin > 120 {
		ttlMin = 15
	}
	lbl := strings.TrimSpace(req.Label)
	if lbl == "" {
		lbl = "RockPan 桌面端核心"
	}
	expUnix := time.Now().Add(time.Duration(ttlMin) * time.Minute).Unix()

	q := url.Values{}
	q.Set("v", "1")
	q.Set("label", lbl)
	q.Set("dav_url", cleanURL)
	q.Set("user", user)
	q.Set("key", authCode)
	q.Set("exp", strconv.FormatInt(expUnix, 10))
	pairURI := "rockpan://pair?" + q.Encode()

	pngBytes, err := qrcode.Encode(pairURI, qrcode.Medium, 256)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "生成配对二维码图像失败")
		return
	}
	qrDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)

	s.RecordAuditEvent("", "api", "create_lan_pair_qr", "/", 0, nil, "dav_url="+cleanURL)
	writeJSON(w, http.StatusOK, map[string]any{
		"pair_uri":    pairURI,
		"qr_data_url": qrDataURL,
		"dav_url":     cleanURL,
		"label":       lbl,
		"expires_at":  expUnix,
		"lan_notice":  lanPairNoticeText,
	})
}

func (s *Server) handleImportPairQR(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 8192))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(rawBody)

	var req struct {
		QRText string `json:"qr_text"`
	}
	if err := json.Unmarshal(rawBody, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求 JSON 非法")
		return
	}

	label, cleanURL, user, authCode, parseErr := parseAndValidatePairText(req.QRText, time.Now())
	if parseErr != nil {
		writeJSONError(w, errs.HTTPStatus(parseErr), parseErr.Error())
		return
	}
	if s.cfg.Store == nil || s.cfg.Vault == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "保险箱或存储尚未就绪")
		return
	}

	suf, _ := randomHex(4)
	peerID := "peer-" + suf
	codeBytes := []byte(authCode)
	defer vault.WipeBytes(codeBytes)

	cipherBlob, nonce, err := s.cfg.Vault.SealCredential(pairCredAADPrefix+peerID, codeBytes)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "加密保存配对凭据失败")
		return
	}

	peers := s.loadPairedPeers(ctx)
	filtered := make([]PairedPeerRecord, 0, len(peers)+1)
	for _, existing := range peers {
		if existing.WebDAVURL != cleanURL {
			filtered = append(filtered, existing)
		}
	}
	rec := PairedPeerRecord{
		ID:        peerID,
		Label:     label,
		WebDAVURL: cleanURL,
		Username:  user,
		CipherB64: base64.StdEncoding.EncodeToString(cipherBlob),
		NonceB64:  base64.StdEncoding.EncodeToString(nonce),
		PairedAt:  time.Now().Unix(),
		LANNotice: lanPairNoticeText,
	}
	filtered = append([]PairedPeerRecord{rec}, filtered...)
	if err := s.savePairedPeers(ctx, filtered); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.RecordAuditEvent(peerID, "lan_pair", "import_pair_qr", "/", 0, nil, "dav_url="+cleanURL)
	writeJSON(w, http.StatusOK, map[string]any{
		"peer": PairedPeerDTO{
			ID:        rec.ID,
			Label:     rec.Label,
			WebDAVURL: rec.WebDAVURL,
			Username:  rec.Username,
			PairedAt:  rec.PairedAt,
			LANNotice: rec.LANNotice,
		},
	})
}

func (s *Server) handleListPairedPeers(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	records := s.loadPairedPeers(ctx)
	dtos := make([]PairedPeerDTO, len(records))
	for i, rec := range records {
		dtos[i] = PairedPeerDTO{
			ID:        rec.ID,
			Label:     rec.Label,
			WebDAVURL: rec.WebDAVURL,
			Username:  rec.Username,
			PairedAt:  rec.PairedAt,
			LANNotice: rec.LANNotice,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"peers": dtos})
}

func (s *Server) handleDeletePairedPeer(w http.ResponseWriter, r *http.Request, id string) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	records := s.loadPairedPeers(ctx)
	next := make([]PairedPeerRecord, 0, len(records))
	for _, rec := range records {
		if rec.ID != id {
			next = append(next, rec)
		}
	}
	if err := s.savePairedPeers(ctx, next); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) loadPairedPeers(ctx context.Context) []PairedPeerRecord {
	if s.cfg.Store == nil {
		return nil
	}
	raw, err := s.cfg.Store.GetPref(ctx, prefMobilePairedPeers)
	if err != nil || strings.TrimSpace(raw) == "" {
		return nil
	}
	var list []PairedPeerRecord
	_ = json.Unmarshal([]byte(raw), &list)
	return list
}

func (s *Server) savePairedPeers(ctx context.Context, list []PairedPeerRecord) error {
	if s.cfg.Store == nil {
		return errors.New("store is nil")
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return s.cfg.Store.SetPref(ctx, prefMobilePairedPeers, string(b))
}

func parseAndValidatePairText(raw string, now time.Time) (label, cleanURL, user, authCode string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", "", "", errs.WrapWithDetail(errs.ErrNotSupported, "api", "parse_pair", "empty", "配对内容不能为空", nil)
	}
	var ver int
	var exp int64

	if strings.HasPrefix(trimmed, "{") {
		var obj struct {
			V      int    `json:"v"`
			Label  string `json:"label"`
			DavURL string `json:"dav_url"`
			User   string `json:"user"`
			Key    string `json:"key"`
			Exp    int64  `json:"exp"`
		}
		if jErr := json.Unmarshal([]byte(trimmed), &obj); jErr != nil {
			return "", "", "", "", errs.WrapWithDetail(errs.ErrNotSupported, "api", "parse_pair", "bad_json", "配对 JSON 格式非法", jErr)
		}
		ver, label, cleanURL, user, authCode, exp = obj.V, obj.Label, obj.DavURL, obj.User, obj.Key, obj.Exp
	} else {
		u, uErr := url.Parse(trimmed)
		if uErr != nil || !strings.EqualFold(u.Scheme, "rockpan") || !strings.EqualFold(u.Host, "pair") {
			return "", "", "", "", errs.WrapWithDetail(errs.ErrNotSupported, "api", "parse_pair", "bad_uri", "不是合法的 rockpan://pair 二维码", uErr)
		}
		q := u.Query()
		ver, _ = strconv.Atoi(q.Get("v"))
		exp, _ = strconv.ParseInt(q.Get("exp"), 10, 64)
		label = strings.TrimSpace(q.Get("label"))
		cleanURL = strings.TrimSpace(q.Get("dav_url"))
		user = strings.TrimSpace(q.Get("user"))
		authCode = strings.TrimSpace(q.Get("key"))
	}

	if ver != 0 && ver != 1 {
		return "", "", "", "", errs.WrapWithDetail(errs.ErrNotSupported, "api", "parse_pair", "bad_ver", fmt.Sprintf("不支持的配对版本 %d", ver), nil)
	}
	if exp > 0 && now.Unix() > exp {
		return "", "", "", "", errs.WrapWithDetail(errs.ErrPermission, "api", "parse_pair", "expired", "该配对二维码已过期，请在电脑端重新生成", nil)
	}
	normURL, vErr := validateTrustedLANURL(cleanURL)
	if vErr != nil {
		return "", "", "", "", vErr
	}
	if strings.TrimSpace(user) == "" || len(strings.TrimSpace(authCode)) < 12 {
		return "", "", "", "", errs.WrapWithDetail(errs.ErrPermission, "api", "parse_pair", "weak_cred", "配对凭据无效或长度不足 12 位", nil)
	}
	if strings.TrimSpace(label) == "" {
		label = "RockPan 局域网核心"
	}
	return strings.TrimSpace(label), normURL, strings.TrimSpace(user), strings.TrimSpace(authCode), nil
}

func validateTrustedLANURL(rawURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, "api", "validate_lan", "bad_url", "配对地址格式非法", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, "api", "validate_lan", "bad_scheme", "仅支持 http 或 https 协议", nil)
	}
	if u.User != nil {
		return "", errs.WrapWithDetail(errs.ErrPermission, "api", "validate_lan", "userinfo_forbidden", "禁止在 URL 中内嵌明文账号密码", nil)
	}
	host := u.Hostname()
	if scheme == "http" {
		addr, pErr := netip.ParseAddr(host)
		if pErr != nil {
			if !strings.EqualFold(host, "localhost") && !strings.HasSuffix(strings.ToLower(host), ".local") {
				return "", errs.WrapWithDetail(errs.ErrPermission, "api", "validate_lan", "wan_http_blocked", "安全拦截：明文 HTTP 配对仅限局域网私网 IP 或 .local 主机，公网访问必须启用 HTTPS", nil)
			}
		} else {
			addr = addr.Unmap()
			safe := addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || apiCGNATPrefix.Contains(addr)
			if !safe {
				return "", errs.WrapWithDetail(errs.ErrPermission, "api", "validate_lan", "public_ip_http_blocked", "安全拦截：禁止对公网 IP 使用明文 HTTP 配对", nil)
			}
		}
	}
	u.RawQuery = ""
	u.Fragment = ""
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}

func discoverPrivateLANURLs(port string) []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var urls []string
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, aErr := ifc.Addrs()
		if aErr != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil {
				continue
			}
			v4 := ip.To4()
			if v4 == nil {
				continue
			}
			na, ok := netip.AddrFromSlice(v4)
			if !ok {
				continue
			}
			if na.IsPrivate() || apiCGNATPrefix.Contains(na) {
				u := fmt.Sprintf("http://%s:%s/", na.String(), port)
				if !seen[u] {
					seen[u] = true
					urls = append(urls, u)
				}
			}
		}
	}
	sort.Strings(urls)
	return urls
}
