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

	webdavdrv "github.com/lcq3327/rockpan/core/driver/webdav"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
	qrcode "github.com/skip2/go-qrcode"
)

const (
	prefMobilePairedPeers = "mobile_paired_peers_v1"
	prefGatewayLANState   = "gateway.lan.v1"
	pairCredAADPrefix     = "pair:"
	lanGatewayCredAAD     = "gateway:lan"
	lanPairNoticeText     = "局域网 WebDAV 采用 HTTP + BasicAuth 传输，请仅在家庭或可信局域网 / Tailscale 内网环境使用"
	sourceCodeNoticeText  = "AGPL-3.0 合规固定提示（不可关闭）：开启局域网 WebDAV 共享后，根目录将自动暴露只读文件 /SOURCE-CODE.txt（含仓库地址、开源许可与当前版本号）。"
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
	ID        string `json:"id"`
	Label     string `json:"label"`
	WebDAVURL string `json:"dav_url"`
	Username  string `json:"user"`
	VFSPath   string `json:"vfs_path,omitempty"`
	ReadOnly  bool   `json:"read_only"`
	CipherB64 string `json:"cipher_b64"`
	NonceB64  string `json:"nonce_b64"`
	PairedAt  int64  `json:"paired_at"`
	LANNotice string `json:"lan_notice"`
}

// PairedPeerDTO 面向前端展示的脱敏配对节点信息。
type PairedPeerDTO struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	WebDAVURL  string `json:"dav_url"`
	Username   string `json:"user"`
	VFSPath    string `json:"vfs_path"`
	ReadOnly   bool   `json:"read_only"`
	Mounted    bool   `json:"mounted"`
	MountError string `json:"mount_error,omitempty"`
	PairedAt   int64  `json:"paired_at"`
	LANNotice  string `json:"lan_notice"`
}

type lanGatewayPref struct {
	Enabled   bool   `json:"enabled"`
	BindIP    string `json:"bind_ip"`
	Port      int    `json:"port"`
	BasicUser string `json:"basic_user"`
	CipherB64 string `json:"cipher_b64"`
	NonceB64  string `json:"nonce_b64"`
	UpdatedAt int64  `json:"updated_at"`
}

// LANGatewayStatusDTO 面向前端展示的局域网 WebDAV 共享状态与脱敏配置。
type LANGatewayStatusDTO struct {
	Enabled          bool     `json:"enabled"`
	Active           bool     `json:"active"`
	BindIP           string   `json:"bind_ip"`
	Port             int      `json:"port"`
	ListenAddr       string   `json:"listen_addr"`
	BaseURL          string   `json:"base_url"`
	BasicUser        string   `json:"basic_user"`
	HasCredential    bool     `json:"has_credential"`
	CandidateIPs     []string `json:"candidate_ips"`
	SourceCodePath   string   `json:"source_code_path"`
	SourceCodeNotice string   `json:"source_code_notice"`
	LANNotice        string   `json:"lan_notice"`
}

func peerVFSPath(rec PairedPeerRecord) string {
	if strings.TrimSpace(rec.VFSPath) != "" {
		return rec.VFSPath
	}
	return "/" + strings.TrimPrefix(strings.TrimSpace(rec.ID), "/")
}

func (s *Server) handleGetGatewayLAN(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, s.buildLANGatewayDTO(ctx))
}

func (s *Server) handleSetGatewayLAN(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	if s.cfg.Gateway == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "WebDAV 网关尚未就绪")
		return
	}

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 8192))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(rawBody)

	var req struct {
		Enabled          bool   `json:"enabled"`
		BindIP           string `json:"bind_ip"`
		Port             *int   `json:"port"`
		BasicUser        string `json:"basic_user"`
		Passphrase       string `json:"passphrase"`
		RotateCredential bool   `json:"rotate_credential"`
	}
	if err := json.Unmarshal(rawBody, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "局域网网关配置 JSON 非法")
		return
	}

	pref, _ := s.loadLANGatewayPref(ctx)
	if !req.Enabled {
		if err := s.cfg.Gateway.DisableLAN(ctx); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		pref.Enabled = false
		pref.UpdatedAt = time.Now().Unix()
		if s.cfg.Store != nil {
			_ = s.saveLANGatewayPref(ctx, pref)
		}
		s.RecordAuditEvent("", "gw", "disable_lan_webdav", "/", 0, nil, "")
		writeJSON(w, http.StatusOK, s.buildLANGatewayDTO(ctx))
		return
	}

	bindIP := strings.TrimSpace(req.BindIP)
	if bindIP == "" {
		bindIP = strings.TrimSpace(pref.BindIP)
	}
	if bindIP == "" {
		if cands := discoverPrivateLANIPs(); len(cands) > 0 {
			bindIP = cands[0]
		}
	}
	if bindIP == "" {
		writeJSONError(w, http.StatusBadRequest, "未发现可用的局域网私网 IP，请手动指定可信内网 IP")
		return
	}

	port := 8730
	if req.Port != nil {
		port = *req.Port
	} else if pref.Port > 0 {
		port = pref.Port
	}
	if port < 0 || port > 65535 {
		writeJSONError(w, http.StatusBadRequest, "局域网 WebDAV 端口必须在 0～65535 之间")
		return
	}

	listenAddr, parsedIP, valErr := gw.ValidateLANListenAddr(net.JoinHostPort(bindIP, strconv.Itoa(port)))
	if valErr != nil {
		writeJSONError(w, errs.HTTPStatus(valErr), valErr.Error())
		return
	}

	user := strings.TrimSpace(req.BasicUser)
	if user == "" {
		user = strings.TrimSpace(pref.BasicUser)
	}
	if user == "" {
		user = "rockpan"
	}

	var credBytes []byte
	defer func() { vault.WipeBytes(credBytes) }()

	if trimmedPass := strings.TrimSpace(req.Passphrase); trimmedPass != "" {
		if len(trimmedPass) < 12 {
			writeJSONError(w, http.StatusBadRequest, "局域网 WebDAV 共享口令长度至少为 12 位")
			return
		}
		credBytes = []byte(trimmedPass)
	} else if !req.RotateCredential && pref.CipherB64 != "" && pref.NonceB64 != "" && s.cfg.Vault != nil && s.cfg.Vault.IsUnlocked() {
		if cBlob, cErr := base64.StdEncoding.DecodeString(pref.CipherB64); cErr == nil {
			if nonce, nErr := base64.StdEncoding.DecodeString(pref.NonceB64); nErr == nil {
				if plain, oErr := s.cfg.Vault.OpenCredential(lanGatewayCredAAD, cBlob, nonce); oErr == nil && len(plain) >= 12 {
					credBytes = plain
				}
			}
		}
	}
	if len(credBytes) == 0 {
		rndHex, rErr := randomHex(16)
		if rErr != nil {
			writeJSONError(w, http.StatusInternalServerError, "生成局域网强凭据失败")
			return
		}
		credBytes = []byte(rndHex)
	}

	if s.cfg.Vault != nil && s.cfg.Vault.IsUnlocked() {
		cipherBlob, nonce, sErr := s.cfg.Vault.SealCredential(lanGatewayCredAAD, credBytes)
		if sErr != nil {
			writeJSONError(w, http.StatusInternalServerError, "加密保存局域网共享凭据失败")
			return
		}
		pref.CipherB64 = base64.StdEncoding.EncodeToString(cipherBlob)
		pref.NonceB64 = base64.StdEncoding.EncodeToString(nonce)
	}

	lanSt, enErr := s.cfg.Gateway.EnableLAN(ctx, listenAddr, user, string(credBytes))
	if enErr != nil {
		writeJSONError(w, errs.HTTPStatus(enErr), enErr.Error())
		return
	}

	pref.Enabled = true
	pref.BindIP = parsedIP.String()
	pref.Port = lanSt.Port
	pref.BasicUser = lanSt.BasicUser
	pref.UpdatedAt = time.Now().Unix()
	if s.cfg.Store != nil {
		if saveErr := s.saveLANGatewayPref(ctx, pref); saveErr != nil {
			writeJSONError(w, http.StatusInternalServerError, saveErr.Error())
			return
		}
	}

	s.RecordAuditEvent("", "gw", "enable_lan_webdav", "/", 0, nil, "addr="+lanSt.ListenAddr)
	writeJSON(w, http.StatusOK, s.buildLANGatewayDTO(ctx))
}

// RestoreLANGateway 在核心启动或保险箱解锁后自动恢复持久化开启的局域网 WebDAV 监听。
func (s *Server) RestoreLANGateway(ctx context.Context) {
	if s.cfg.Store == nil || s.cfg.Gateway == nil || s.cfg.Vault == nil || !s.cfg.Vault.IsUnlocked() {
		return
	}
	pref, ok := s.loadLANGatewayPref(ctx)
	if !ok || !pref.Enabled || strings.TrimSpace(pref.BindIP) == "" || pref.CipherB64 == "" || pref.NonceB64 == "" {
		return
	}
	cBlob, err := base64.StdEncoding.DecodeString(pref.CipherB64)
	if err != nil {
		return
	}
	nonce, err := base64.StdEncoding.DecodeString(pref.NonceB64)
	if err != nil {
		return
	}
	plain, err := s.cfg.Vault.OpenCredential(lanGatewayCredAAD, cBlob, nonce)
	if err != nil {
		return
	}
	defer vault.WipeBytes(plain)

	port := pref.Port
	if port <= 0 {
		port = 8730
	}
	addr := net.JoinHostPort(strings.TrimSpace(pref.BindIP), strconv.Itoa(port))
	_, _ = s.cfg.Gateway.EnableLAN(ctx, addr, pref.BasicUser, string(plain))
}

func (s *Server) buildLANGatewayDTO(ctx context.Context) LANGatewayStatusDTO {
	pref, _ := s.loadLANGatewayPref(ctx)
	var live gw.LANStatus
	if s.cfg.Gateway != nil {
		live = s.cfg.Gateway.LANStatus()
	}
	cands := discoverPrivateLANIPs()
	bindIP := live.BindIP
	if bindIP == "" {
		bindIP = pref.BindIP
	}
	if bindIP == "" && len(cands) > 0 {
		bindIP = cands[0]
	}
	port := live.Port
	if port <= 0 {
		port = pref.Port
	}
	if port <= 0 {
		port = 8730
	}
	user := live.BasicUser
	if user == "" {
		user = pref.BasicUser
	}
	if user == "" {
		user = "rockpan"
	}
	return LANGatewayStatusDTO{
		Enabled:          live.Enabled || pref.Enabled,
		Active:           live.Enabled,
		BindIP:           bindIP,
		Port:             port,
		ListenAddr:       live.ListenAddr,
		BaseURL:          live.BaseURL,
		BasicUser:        user,
		HasCredential:    live.Enabled || (pref.CipherB64 != "" && pref.NonceB64 != ""),
		CandidateIPs:     cands,
		SourceCodePath:   gw.SourceCodeVFSPath,
		SourceCodeNotice: sourceCodeNoticeText,
		LANNotice:        lanPairNoticeText,
	}
}

func (s *Server) loadLANGatewayPref(ctx context.Context) (lanGatewayPref, bool) {
	if s.cfg.Store == nil {
		return lanGatewayPref{}, false
	}
	raw, err := s.cfg.Store.GetPref(ctx, prefGatewayLANState)
	if err != nil || strings.TrimSpace(raw) == "" {
		return lanGatewayPref{}, false
	}
	var pref lanGatewayPref
	if err := json.Unmarshal([]byte(raw), &pref); err != nil {
		return lanGatewayPref{}, false
	}
	return pref, true
}

func (s *Server) saveLANGatewayPref(ctx context.Context, pref lanGatewayPref) error {
	if s.cfg.Store == nil {
		return errors.New("store is nil")
	}
	b, err := json.Marshal(pref)
	if err != nil {
		return err
	}
	return s.cfg.Store.SetPref(ctx, prefGatewayLANState, string(b))
}

func (s *Server) openLANGatewayPassphrase(ctx context.Context) string {
	if s.cfg.Vault == nil || !s.cfg.Vault.IsUnlocked() {
		return ""
	}
	pref, ok := s.loadLANGatewayPref(ctx)
	if !ok || pref.CipherB64 == "" || pref.NonceB64 == "" {
		return ""
	}
	cBlob, err := base64.StdEncoding.DecodeString(pref.CipherB64)
	if err != nil {
		return ""
	}
	nonce, err := base64.StdEncoding.DecodeString(pref.NonceB64)
	if err != nil {
		return ""
	}
	plain, err := s.cfg.Vault.OpenCredential(lanGatewayCredAAD, cBlob, nonce)
	if err != nil {
		return ""
	}
	defer vault.WipeBytes(plain)
	return string(plain)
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
	var lanSt gw.LANStatus
	if s.cfg.Gateway != nil {
		lanSt = s.cfg.Gateway.LANStatus()
		if lanSt.Enabled && lanSt.ListenAddr != "" {
			gwAddr = lanSt.ListenAddr
		} else {
			gwAddr = s.cfg.Gateway.Addr()
		}
		if _, p, err := net.SplitHostPort(gwAddr); err == nil && p != "" {
			port = p
		}
	}

	candidates := discoverPrivateLANURLs(port)
	if len(candidates) == 0 {
		candidates = []string{"http://127.0.0.1:" + port + "/"}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"gateway_addr":     gwAddr,
		"candidates":       candidates,
		"lan_notice":       lanPairNoticeText,
		"lan_enabled":      lanSt.Enabled,
		"lan_base_url":     lanSt.BaseURL,
		"source_code_path": gw.SourceCodeVFSPath,
	})
}

func (s *Server) handleCreatePairQR(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TargetURL  string `json:"target_url"`
		Label      string `json:"label"`
		TTLMinutes int    `json:"ttl_minutes"`
		ReadOnly   *bool  `json:"read_only"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "配对请求格式非法")
		return
	}
	if s.cfg.Gateway == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "WebDAV 网关尚未就绪")
		return
	}

	lanSt := s.cfg.Gateway.LANStatus()
	rawTarget := strings.TrimSpace(req.TargetURL)
	if rawTarget == "" {
		if lanSt.Enabled && lanSt.BaseURL != "" {
			rawTarget = lanSt.BaseURL + "/"
		} else {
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
	}

	cleanURL, err := validateTrustedLANURL(rawTarget)
	if err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}

	user, authCode, hasLAN := s.cfg.Gateway.LANCredentials()
	if !hasLAN {
		user, authCode = s.cfg.Gateway.Credentials()
	}
	if len(authCode) < 12 {
		writeJSONError(w, http.StatusForbidden, "网关鉴权凭据长度不足 12 位，拒绝生成局域网配对二维码")
		return
	}
	readOnly := true
	if req.ReadOnly != nil {
		readOnly = *req.ReadOnly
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
	if readOnly {
		q.Set("ro", "1")
	} else {
		q.Set("ro", "0")
	}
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
		"pair_uri":         pairURI,
		"qr_data_url":      qrDataURL,
		"dav_url":          cleanURL,
		"label":            lbl,
		"expires_at":       expUnix,
		"lan_notice":       lanPairNoticeText,
		"lan_enabled":      lanSt.Enabled,
		"read_only":        readOnly,
		"source_code_path": gw.SourceCodeVFSPath,
	})
}

func (s *Server) handleImportPairQR(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 8192))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(rawBody)

	var req struct {
		QRText   string `json:"qr_text"`
		ReadOnly *bool  `json:"read_only"`
	}
	if err := json.Unmarshal(rawBody, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求 JSON 非法")
		return
	}

	label, cleanURL, user, authCode, readOnly, parseErr := parseAndValidatePairText(req.QRText, time.Now())
	if parseErr != nil {
		writeJSONError(w, errs.HTTPStatus(parseErr), parseErr.Error())
		return
	}
	if req.ReadOnly != nil {
		readOnly = *req.ReadOnly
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
			continue
		}
		if s.cfg.VFS != nil {
			s.cfg.VFS.Unmount(peerVFSPath(existing))
		}
		if s.cfg.DriverMgr != nil {
			_ = s.cfg.DriverMgr.CloseAccount(ctx, existing.ID)
		}
	}
	rec := PairedPeerRecord{
		ID:        peerID,
		Label:     label,
		WebDAVURL: cleanURL,
		Username:  user,
		VFSPath:   "/" + peerID,
		ReadOnly:  readOnly,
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

	var mounted bool
	var mountErrMsg string
	if s.cfg.DriverMgr != nil && s.cfg.VFS != nil {
		if mErr := s.mountPairedPeer(ctx, rec); mErr != nil {
			mountErrMsg = mErr.Error()
		} else {
			mounted = true
		}
	}

	s.RecordAuditEvent(peerID, "lan_pair", "import_pair_qr", peerVFSPath(rec), 0, nil, "dav_url="+cleanURL)
	writeJSON(w, http.StatusOK, map[string]any{
		"peer": PairedPeerDTO{
			ID:         rec.ID,
			Label:      rec.Label,
			WebDAVURL:  rec.WebDAVURL,
			Username:   rec.Username,
			VFSPath:    peerVFSPath(rec),
			ReadOnly:   rec.ReadOnly,
			Mounted:    mounted,
			MountError: mountErrMsg,
			PairedAt:   rec.PairedAt,
			LANNotice:  rec.LANNotice,
		},
	})
}

func (s *Server) handleListPairedPeers(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	activeVFS := make(map[string]bool)
	if s.cfg.VFS != nil {
		for _, b := range s.cfg.VFS.ListMounts() {
			activeVFS[b.Mount.VFSPath] = true
		}
	}

	records := s.loadPairedPeers(ctx)
	dtos := make([]PairedPeerDTO, len(records))
	for i, rec := range records {
		vp := peerVFSPath(rec)
		dtos[i] = PairedPeerDTO{
			ID:        rec.ID,
			Label:     rec.Label,
			WebDAVURL: rec.WebDAVURL,
			Username:  rec.Username,
			VFSPath:   vp,
			ReadOnly:  rec.ReadOnly,
			Mounted:   activeVFS[vp],
			PairedAt:  rec.PairedAt,
			LANNotice: rec.LANNotice,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"peers": dtos})
}

func (s *Server) handleDeletePairedPeer(w http.ResponseWriter, r *http.Request, id string) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	records := s.loadPairedPeers(ctx)
	next := make([]PairedPeerRecord, 0, len(records))
	for _, rec := range records {
		if rec.ID == id {
			if s.cfg.VFS != nil {
				s.cfg.VFS.Unmount(peerVFSPath(rec))
			}
			if s.cfg.DriverMgr != nil {
				_ = s.cfg.DriverMgr.CloseAccount(ctx, rec.ID)
			}
			continue
		}
		next = append(next, rec)
	}
	if err := s.savePairedPeers(ctx, next); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// RestorePairedPeerMounts 在核心启动或解锁后自动将已保存的局域网配对节点经 WebDav 驱动挂入本机 VFS（/peer-<id>）。
func (s *Server) RestorePairedPeerMounts(ctx context.Context) {
	if ctx.Err() != nil || s.cfg.Store == nil || s.cfg.Vault == nil || !s.cfg.Vault.IsUnlocked() {
		return
	}
	for _, rec := range s.loadPairedPeers(ctx) {
		if ctx.Err() != nil {
			return
		}
		_ = s.mountPairedPeer(ctx, rec)
	}
}

func (s *Server) mountPairedPeer(ctx context.Context, rec PairedPeerRecord) error {
	if s.cfg.DriverMgr == nil || s.cfg.VFS == nil || s.cfg.Vault == nil {
		return nil
	}
	if !s.cfg.Vault.IsUnlocked() {
		return errs.WrapWithDetail(errs.ErrPermission, "lan_pair", "mount", "vault_locked", "凭据保险箱尚未解锁", nil)
	}
	cBlob, err := base64.StdEncoding.DecodeString(rec.CipherB64)
	if err != nil {
		return err
	}
	nonce, err := base64.StdEncoding.DecodeString(rec.NonceB64)
	if err != nil {
		return err
	}
	plainKey, err := s.cfg.Vault.OpenCredential(pairCredAADPrefix+rec.ID, cBlob, nonce)
	if err != nil {
		return errs.WrapWithDetail(errs.ErrPermission, "lan_pair", "open_cred", "decrypt_failed", "解封配对节点凭据失败", err)
	}
	defer vault.WipeBytes(plainKey)

	addJSON, err := json.Marshal(map[string]any{
		"vendor":                   "other",
		"address":                  rec.WebDAVURL,
		"username":                 rec.Username,
		"password":                 string(plainKey),
		"root_folder_path":         "/",
		"tls_insecure_skip_verify": false,
	})
	if err != nil {
		return err
	}
	defer vault.WipeBytes(addJSON)

	drv, err := s.cfg.DriverMgr.InstantiateRaw(ctx, store.Account{
		ID:            rec.ID,
		Driver:        webdavdrv.DriverName,
		Label:         rec.Label,
		PrimaryDriver: webdavdrv.DriverName,
		Status:        "ok",
	}, string(addJSON))
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = drv.Close(closeCtx)
		closeCancel()
		return ctx.Err()
	}
	if regErr := s.cfg.DriverMgr.RegisterCustomDriver(rec.ID, drv); regErr != nil {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = drv.Close(closeCtx)
		closeCancel()
		return regErr
	}

	return s.cfg.VFS.Mount(store.Mount{
		ID:        rec.ID,
		AccountID: rec.ID,
		VFSPath:   peerVFSPath(rec),
		Profile:   vfs.ProfileDocs,
		ReadOnly:  rec.ReadOnly,
		AutoMount: true,
		LinkMode:  "proxy",
		CreatedAt: rec.PairedAt,
	}, drv)
}

func (s *Server) loadPairedPeersStrict(ctx context.Context) ([]PairedPeerRecord, error) {
	if s.cfg.Store == nil {
		return nil, nil
	}
	raw, err := s.cfg.Store.GetPref(ctx, prefMobilePairedPeers)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var list []PairedPeerRecord
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, err
	}
	return list, nil
}

func (s *Server) loadPairedPeers(ctx context.Context) []PairedPeerRecord {
	list, err := s.loadPairedPeersStrict(ctx)
	if err != nil {
		return nil
	}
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

func parseAndValidatePairText(raw string, now time.Time) (label, cleanURL, user, authCode string, readOnly bool, err error) {
	readOnly = true
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", "", "", true, errs.WrapWithDetail(errs.ErrNotSupported, "api", "parse_pair", "empty", "配对内容不能为空", nil)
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
			RO     *bool  `json:"ro"`
			Exp    int64  `json:"exp"`
		}
		if jErr := json.Unmarshal([]byte(trimmed), &obj); jErr != nil {
			return "", "", "", "", true, errs.WrapWithDetail(errs.ErrNotSupported, "api", "parse_pair", "bad_json", "配对 JSON 格式非法", jErr)
		}
		ver, label, cleanURL, user, authCode, exp = obj.V, obj.Label, obj.DavURL, obj.User, obj.Key, obj.Exp
		if obj.RO != nil {
			readOnly = *obj.RO
		}
	} else {
		u, uErr := url.Parse(trimmed)
		if uErr != nil || !strings.EqualFold(u.Scheme, "rockpan") || !strings.EqualFold(u.Host, "pair") {
			return "", "", "", "", true, errs.WrapWithDetail(errs.ErrNotSupported, "api", "parse_pair", "bad_uri", "不是合法的 rockpan://pair 二维码", uErr)
		}
		q := u.Query()
		ver, _ = strconv.Atoi(q.Get("v"))
		exp, _ = strconv.ParseInt(q.Get("exp"), 10, 64)
		label = strings.TrimSpace(q.Get("label"))
		cleanURL = strings.TrimSpace(q.Get("dav_url"))
		user = strings.TrimSpace(q.Get("user"))
		authCode = strings.TrimSpace(q.Get("key"))
		roRaw := strings.TrimSpace(q.Get("ro"))
		if roRaw == "0" || strings.EqualFold(roRaw, "false") {
			readOnly = false
		}
	}

	if ver != 0 && ver != 1 {
		return "", "", "", "", true, errs.WrapWithDetail(errs.ErrNotSupported, "api", "parse_pair", "bad_ver", fmt.Sprintf("不支持的配对版本 %d", ver), nil)
	}
	if exp > 0 && now.Unix() > exp {
		return "", "", "", "", true, errs.WrapWithDetail(errs.ErrPermission, "api", "parse_pair", "expired", "该配对二维码已过期，请在电脑端重新生成", nil)
	}
	normURL, vErr := validateTrustedLANURL(cleanURL)
	if vErr != nil {
		return "", "", "", "", true, vErr
	}
	if strings.TrimSpace(user) == "" || len(strings.TrimSpace(authCode)) < 12 {
		return "", "", "", "", true, errs.WrapWithDetail(errs.ErrPermission, "api", "parse_pair", "weak_cred", "配对凭据无效或长度不足 12 位", nil)
	}
	if strings.TrimSpace(label) == "" {
		label = "RockPan 局域网核心"
	}
	return strings.TrimSpace(label), normURL, strings.TrimSpace(user), strings.TrimSpace(authCode), readOnly, nil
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

// LANInterfaceInfoDTO 描述本机可用于局域网同步与共享的私网网卡结构化信息。
type LANInterfaceInfoDTO struct {
	IP        string `json:"ip"`
	Name      string `json:"name"`
	Kind      string `json:"kind"` // "lan" | "cgnat" | "virtual"
	Label     string `json:"label"`
	Preferred bool   `json:"preferred"`
}

type rawLANInterface struct {
	Name string
	IP   netip.Addr
}

var virtualInterfaceNameHints = []string{
	"docker",
	"veth",
	"br-",
	"virbr",
	"wsl",
	"hyper-v",
	"vethernet",
	"vmware",
	"vmnet",
	"vbox",
	"virtualbox",
	"default switch",
	"podman",
	"cni",
	"flannel",
	"kube",
	"lxc",
	"lxd",
	"loopback",
	"teredo",
	"isatap",
	"hamachi",
	"wintun",
	"clash",
	"mihomo",
	"sing-tun",
	"local area connection*",
}

var physicalLANNameHints = []string{
	"wi-fi",
	"wifi",
	"wlan",
	"以太网",
	"ethernet",
	"en0",
	"en1",
	"eth",
	"eno",
	"enp",
	"wlp",
}

var cgnatInterfaceNameHints = []string{
	"tailscale",
	"ts0",
	"utun",
	"wireguard",
	"wg",
	"zerotier",
	"zt",
}

func isVirtualInterfaceName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, hint := range virtualInterfaceNameHints {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	// 安全词元匹配 tun/tap（支持 tun、tap、tun0、tap1、TAP-Windows），避免误伤 utun3 或物理网卡名。
	tokens := strings.FieldsFunc(lower, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
	for _, tok := range tokens {
		if tok == "tun" || tok == "tap" {
			return true
		}
		for _, pfx := range []string{"tun", "tap"} {
			if strings.HasPrefix(tok, pfx) && len(tok) > len(pfx) {
				allDigits := true
				for i := len(pfx); i < len(tok); i++ {
					if tok[i] < '0' || tok[i] > '9' {
						allDigits = false
						break
					}
				}
				if allDigits {
					return true
				}
			}
		}
	}
	return false
}

func isCGNATInterfaceName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, hint := range cgnatInterfaceNameHints {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}

func isPreferredPhysicalName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, hint := range physicalLANNameHints {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}

func privateIPv4SubnetRank(na netip.Addr) int {
	b := na.As4()
	switch {
	case b[0] == 192 && b[1] == 168:
		return 0
	case b[0] == 10:
		return 1
	case b[0] == 172 && b[1] >= 16 && b[1] <= 31:
		return 2
	default:
		return 3
	}
}

func classifyLANInterface(name string, na netip.Addr) (kind string, tier int, label string) {
	if isVirtualInterfaceName(name) {
		return "virtual", 2, "虚拟网卡"
	}
	if apiCGNATPrefix.Contains(na) || isCGNATInterfaceName(name) {
		return "cgnat", 1, "Tailscale / 组网"
	}
	if isPreferredPhysicalName(name) {
		return "lan", 0, "局域网（推荐）"
	}
	return "lan", 0, "局域网"
}

func rankPrivateLANInterfaces(raw []rawLANInterface) []LANInterfaceInfoDTO {
	type ranked struct {
		dto      LANInterfaceInfoDTO
		tier     int
		subRank  int
		nameHint int
	}

	seen := make(map[string]int, len(raw))
	items := make([]ranked, 0, len(raw))
	for _, r := range raw {
		na := r.IP.Unmap()
		if !na.Is4() || na.IsLoopback() || na.IsLinkLocalUnicast() || na.IsMulticast() {
			continue
		}
		if !na.IsPrivate() && !apiCGNATPrefix.Contains(na) {
			continue
		}
		ipStr := na.String()
		kind, tier, kindLabel := classifyLANInterface(r.Name, na)
		subRank := privateIPv4SubnetRank(na)
		nameHint := 1
		if isPreferredPhysicalName(r.Name) {
			nameHint = 0
		}
		displayLabel := kindLabel
		if cleanName := strings.TrimSpace(r.Name); cleanName != "" {
			displayLabel = fmt.Sprintf("%s · %s", cleanName, kindLabel)
		}
		cand := ranked{
			dto: LANInterfaceInfoDTO{
				IP:        ipStr,
				Name:      strings.TrimSpace(r.Name),
				Kind:      kind,
				Label:     displayLabel,
				Preferred: tier == 0,
			},
			tier:     tier,
			subRank:  subRank,
			nameHint: nameHint,
		}
		if prevIdx, dup := seen[ipStr]; dup {
			prev := items[prevIdx]
			if cand.tier < prev.tier || (cand.tier == prev.tier && cand.nameHint < prev.nameHint) {
				items[prevIdx] = cand
			}
			continue
		}
		seen[ipStr] = len(items)
		items = append(items, cand)
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].tier != items[j].tier {
			return items[i].tier < items[j].tier
		}
		if items[i].tier == 0 && items[i].nameHint != items[j].nameHint {
			return items[i].nameHint < items[j].nameHint
		}
		if items[i].subRank != items[j].subRank {
			return items[i].subRank < items[j].subRank
		}
		if items[i].nameHint != items[j].nameHint {
			return items[i].nameHint < items[j].nameHint
		}
		return items[i].dto.IP < items[j].dto.IP
	})

	out := make([]LANInterfaceInfoDTO, len(items))
	for i, it := range items {
		out[i] = it.dto
	}
	return out
}

// discoverPrivateLANInterfaces 发现并按「真实物理局域网 > Tailscale/CGNAT > 虚拟网卡」排序本机私网 IPv4 网卡。
func discoverPrivateLANInterfaces() []LANInterfaceInfoDTO {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var raw []rawLANInterface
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
			raw = append(raw, rawLANInterface{Name: ifc.Name, IP: na})
		}
	}
	return rankPrivateLANInterfaces(raw)
}

// discoverPreferredPrivateLANIPs 返回过滤掉虚拟网卡后的优先局域网私网 IP 列表（物理 LAN 在前、Tailscale/CGNAT 在后）。
func discoverPreferredPrivateLANIPs() []string {
	ifaces := discoverPrivateLANInterfaces()
	preferred := make([]string, 0, len(ifaces))
	for _, ifc := range ifaces {
		if ifc.Kind == "lan" || ifc.Kind == "cgnat" {
			preferred = append(preferred, ifc.IP)
		}
	}
	return preferred
}

func discoverPrivateLANIPs() []string {
	ifaces := discoverPrivateLANInterfaces()
	if len(ifaces) == 0 {
		return nil
	}
	nonVirtual := make([]string, 0, len(ifaces))
	virtual := make([]string, 0, len(ifaces))
	for _, ifc := range ifaces {
		if ifc.Kind == "virtual" {
			virtual = append(virtual, ifc.IP)
		} else {
			nonVirtual = append(nonVirtual, ifc.IP)
		}
	}
	if len(nonVirtual) > 0 {
		return append(nonVirtual, virtual...)
	}
	return virtual
}

func discoverPrivateLANURLs(port string) []string {
	ips := discoverPreferredPrivateLANIPs()
	if len(ips) == 0 {
		ips = discoverPrivateLANIPs()
	}
	urls := make([]string, 0, len(ips))
	for _, ip := range ips {
		urls = append(urls, fmt.Sprintf("http://%s:%s/", ip, port))
	}
	return urls
}
