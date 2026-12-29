package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/version"
)

const (
	prefUpdateCheckConfig      = "app.update.config.v1"
	defaultUpdateReleaseAPIURL = "https://api.github.com/repos/lcq3327/rockpan/releases/latest"
	updateCheckTimeout         = 15 * time.Second
	updateCheckMaxBodyBytes    = 1 * 1024 * 1024
)

// 单测专用开关（生产构建恒为 false，仅测试本地 httptest.Server 回环桩时临时置 true）。
var updateCheckAllowTestHTTP = false

type updateCheckConfig struct {
	ReleaseAPIURL     string `json:"release_api_url"`
	UseProxy          bool   `json:"use_proxy"`
	LastCheckedAt     int64  `json:"last_checked_at,omitempty"`
	LastStatus        string `json:"last_status,omitempty"`
	LastLatestVersion string `json:"last_latest_version,omitempty"`
	LastReleaseURL    string `json:"last_release_url,omitempty"`
	LastMessage       string `json:"last_message,omitempty"`
}

type ghReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

// UpdateSettingsDTO 描述前端设置页展示的版本更新配置与最近检测状态。
type UpdateSettingsDTO struct {
	CurrentVersion      string              `json:"current_version"`
	GitCommit           string              `json:"git_commit"`
	ReleaseAPIURL       string              `json:"release_api_url"`
	EffectiveURL        string              `json:"effective_url"`
	UseProxy            bool                `json:"use_proxy"`
	LastCheckedAt       int64               `json:"last_checked_at,omitempty"`
	LastStatus          string              `json:"last_status,omitempty"`
	LastLatestVersion   string              `json:"last_latest_version,omitempty"`
	LastReleaseURL      string              `json:"last_release_url,omitempty"`
	LastMessage         string              `json:"last_message,omitempty"`
	SelfUpdateSupported bool                `json:"self_update_supported"`
	StagedUpdate        *StagedUpdateDTO    `json:"staged_update,omitempty"`
	UpdateTask          *SelfUpdateStateDTO `json:"update_task,omitempty"`
}

// UpdateCheckResultDTO 描述单次手动检查更新的结果摘要。
type UpdateCheckResultDTO struct {
	Status         string `json:"status"` // up_to_date | update_available | unreachable_private | error
	CurrentVersion string `json:"current_version"`
	LatestVersion  string `json:"latest_version,omitempty"`
	HasUpdate      bool   `json:"has_update"`
	ReleaseURL     string `json:"release_url,omitempty"`
	ReleaseNotes   string `json:"release_notes,omitempty"`
	PublishedAt    string `json:"published_at,omitempty"`
	CheckedAt      int64  `json:"checked_at"`
	EffectiveURL   string `json:"effective_url"`
	Message        string `json:"message"`
	CanSelfUpdate        bool   `json:"can_self_update"`
	AssetName            string `json:"asset_name,omitempty"`
	AssetURL             string `json:"asset_url,omitempty"`
	AssetSize            int64  `json:"asset_size,omitempty"`
	AssetSHA256          string `json:"asset_sha256,omitempty"`
	ChecksumsURL         string `json:"checksums_url,omitempty"`
	AndroidTVArm64URL    string `json:"android_tv_arm64_url,omitempty"`
	AndroidTVArmeabiURL  string `json:"android_tv_armeabi_url,omitempty"`
}

var updateCGNATPrefix = netip.MustParsePrefix("100.64.0.0/10")

func isBlockedUpdateIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return true
	}
	if addr, ok := netip.AddrFromSlice(ip); ok {
		addr = addr.Unmap()
		if updateCGNATPrefix.Contains(addr) {
			return true
		}
	}
	return false
}

// validateUpdateSourceURL 校验自定义更新源地址（空串代表默认源；生产仅允许安全公网 https://，防止 SSRF 与凭据注入）。
func validateUpdateSourceURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", errors.New("更新源地址格式非法")
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "https" && !(updateCheckAllowTestHTTP && scheme == "http") {
		return "", errors.New("更新源仅支持 https:// 安全协议")
	}
	if u.User != nil {
		return "", errors.New("更新源地址禁止携带用户名或凭据")
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return "", errors.New("更新源缺少有效主机名")
	}
	if !updateCheckAllowTestHTTP {
		if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
			return "", errors.New("禁止将更新源指向本机或内网保留域名")
		}
		if ip := net.ParseIP(host); ip != nil && isBlockedUpdateIP(ip) {
			return "", errors.New("禁止将更新源指向本机回环、内网或云元数据 IP")
		}
	}
	return u.String(), nil
}

func sanitizePublicReleaseLink(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "https" && !(updateCheckAllowTestHTTP && scheme == "http") {
		return ""
	}
	if u.User != nil || strings.TrimSpace(u.Host) == "" {
		return ""
	}
	return u.String()
}

type parsedSemver struct {
	major int
	minor int
	patch int
	pre   string
	valid bool
}

func parseSemverString(raw string) parsedSemver {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	if s == "" {
		return parsedSemver{}
	}
	pre := ""
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = strings.TrimSpace(s[idx+1:])
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return parsedSemver{pre: raw}
	}
	var nums [3]int
	for i, part := range parts {
		if part == "" {
			return parsedSemver{pre: raw}
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return parsedSemver{pre: raw}
		}
		nums[i] = n
	}
	return parsedSemver{
		major: nums[0],
		minor: nums[1],
		patch: nums[2],
		pre:   pre,
		valid: true,
	}
}

// compareSemver 比较 current 与 latest 语义化版本；返回 -1 表示 current < latest（存在更新），0 表示一致，1 表示 current > latest。
func compareSemver(current, latest string) int {
	a := parseSemverString(current)
	b := parseSemverString(latest)
	if !a.valid && !b.valid {
		return strings.Compare(strings.TrimSpace(current), strings.TrimSpace(latest))
	}
	if !a.valid {
		return -1
	}
	if !b.valid {
		return 1
	}
	if a.major != b.major {
		if a.major < b.major {
			return -1
		}
		return 1
	}
	if a.minor != b.minor {
		if a.minor < b.minor {
			return -1
		}
		return 1
	}
	if a.patch != b.patch {
		if a.patch < b.patch {
			return -1
		}
		return 1
	}
	if a.pre == b.pre {
		return 0
	}
	// 同主版本时，正式版（pre == ""）高于任何带 '-' 预发布后缀版本。
	if a.pre == "" {
		return 1
	}
	if b.pre == "" {
		return -1
	}
	return strings.Compare(a.pre, b.pre)
}

func (s *Server) loadUpdateCheckConfig(ctx context.Context) updateCheckConfig {
	if s.cfg.Store == nil {
		return updateCheckConfig{}
	}
	raw, err := s.cfg.Store.GetPref(ctx, prefUpdateCheckConfig)
	if err != nil || strings.TrimSpace(raw) == "" {
		return updateCheckConfig{}
	}
	var cfg updateCheckConfig
	if json.Unmarshal([]byte(raw), &cfg) != nil {
		return updateCheckConfig{}
	}
	return cfg
}

func (s *Server) saveUpdateCheckConfig(ctx context.Context, cfg updateCheckConfig) error {
	if s.cfg.Store == nil {
		return errors.New("存储尚未初始化")
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return s.cfg.Store.SetPref(ctx, prefUpdateCheckConfig, string(raw))
}

func (s *Server) buildUpdateSettingsDTO(cfg updateCheckConfig) UpdateSettingsDTO {
	info := version.Current()
	eff := strings.TrimSpace(cfg.ReleaseAPIURL)
	if eff == "" {
		eff = defaultUpdateReleaseAPIURL
	}
	var (
		staged *StagedUpdateDTO
		task   *SelfUpdateStateDTO
	)
	if s != nil {
		staged, task = s.snapshotSelfUpdateForSettings()
	}
	return UpdateSettingsDTO{
		CurrentVersion:      info.Version,
		GitCommit:           info.Commit,
		ReleaseAPIURL:       strings.TrimSpace(cfg.ReleaseAPIURL),
		EffectiveURL:        eff,
		UseProxy:            cfg.UseProxy,
		LastCheckedAt:       cfg.LastCheckedAt,
		LastStatus:          cfg.LastStatus,
		LastLatestVersion:   cfg.LastLatestVersion,
		LastReleaseURL:      cfg.LastReleaseURL,
		LastMessage:         cfg.LastMessage,
		SelfUpdateSupported: s != nil && s.cfg.SelfUpdateSupported,
		StagedUpdate:        staged,
		UpdateTask:          task,
	}
}

func (s *Server) handleGetUpdateSettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	cfg := s.loadUpdateCheckConfig(ctx)
	writeJSON(w, http.StatusOK, s.buildUpdateSettingsDTO(cfg))
}

func (s *Server) handleSaveUpdateConfig(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	var req struct {
		ReleaseAPIURL string `json:"release_api_url"`
		UseProxy      bool   `json:"use_proxy"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "更新配置参数 JSON 格式非法")
		return
	}
	cleanURL, err := validateUpdateSourceURL(req.ReleaseAPIURL)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	cfg := s.loadUpdateCheckConfig(ctx)
	cfg.ReleaseAPIURL = cleanURL
	cfg.UseProxy = req.UseProxy
	if sErr := s.saveUpdateCheckConfig(ctx, cfg); sErr != nil {
		writeJSONError(w, http.StatusInternalServerError, sErr.Error())
		return
	}
	s.RecordAuditEvent("", "settings", "save_update_config", cleanURL, 0, nil, "")
	writeJSON(w, http.StatusOK, s.buildUpdateSettingsDTO(cfg))
}

func buildUpdateHTTPClient(useProxy bool, proxyURL string) *http.Client {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	baseDirect := &http.Transport{
		Proxy:                 nil,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	if !updateCheckAllowTestHTTP {
		baseDirect.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if isBlockedUpdateIP(ip) {
					return nil, errs.WrapWithDetail(errs.ErrOutboundBlocked, "update_check", "http", "ssrf_blocked", "更新源解析到受禁的内网或回环地址", nil)
				}
			}
			for _, ip := range ips {
				conn, dErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if dErr == nil {
					return conn, nil
				}
				err = dErr
			}
			if err == nil {
				err = errors.New("未解析到可用目标 IP")
			}
			return nil, err
		}
	}

	pt := driver.NewPolicyTransport(baseDirect)
	return &http.Client{
		Transport: pt,
		Timeout:   updateCheckTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("更新源重定向次数过多")
			}
			_, err := validateUpdateSourceURL(req.URL.String())
			return err
		},
	}
}

func (s *Server) handleCheckForUpdates(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), updateCheckTimeout+3*time.Second)
	defer cancel()

	cfg := s.loadUpdateCheckConfig(ctx)
	var req struct {
		ReleaseAPIURL *string `json:"release_api_url"`
		UseProxy      *bool   `json:"use_proxy"`
	}
	if r.Body != nil {
		rawBody, rErr := io.ReadAll(io.LimitReader(r.Body, 8*1024))
		if rErr != nil {
			writeJSONError(w, http.StatusBadRequest, "读取检查更新参数失败")
			return
		}
		if len(strings.TrimSpace(string(rawBody))) > 0 {
			if err := json.Unmarshal(rawBody, &req); err != nil {
				writeJSONError(w, http.StatusBadRequest, "检查更新参数 JSON 格式非法")
				return
			}
		}
	}

	rawURL := cfg.ReleaseAPIURL
	if req.ReleaseAPIURL != nil {
		rawURL = *req.ReleaseAPIURL
	}
	cleanURL, vErr := validateUpdateSourceURL(rawURL)
	if vErr != nil {
		writeJSONError(w, http.StatusBadRequest, vErr.Error())
		return
	}
	useProxy := cfg.UseProxy
	if req.UseProxy != nil {
		useProxy = *req.UseProxy
	}

	effURL := cleanURL
	if effURL == "" {
		effURL = defaultUpdateReleaseAPIURL
	}

	var proxyURL string
	direct := true
	if useProxy {
		proxyURL, direct = s.resolveEffectiveLoginProxy(ctx, "", "", &useProxy)
		if proxyURL != "" {
			direct = false
		} else {
			direct = true
		}
	}

	rCtx := driver.WithAccountRoute(ctx, driver.AccountRoute{
		DriverName: "update_check",
		ProxyURL:   proxyURL,
		Direct:     direct,
	})
	httpReq, err := http.NewRequestWithContext(rCtx, http.MethodGet, effURL, nil)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "构造更新检查请求失败")
		return
	}
	httpReq.Header.Set("Accept", "application/vnd.github+json, application/json")
	httpReq.Header.Set("User-Agent", "RockPan/"+strings.TrimSpace(version.Current().Version))

	nowSec := time.Now().Unix()
	curVer := version.Current().Version

	cli := buildUpdateHTTPClient(useProxy, proxyURL)
	resp, err := cli.Do(httpReq)
	if err != nil {
		safeMsg := sanitizeProxyErrorMessage(err.Error(), proxyURL, "")
		res := UpdateCheckResultDTO{
			Status:         "error",
			CurrentVersion: curVer,
			CheckedAt:      nowSec,
			EffectiveURL:   effURL,
			Message:        "检查更新失败：" + safeMsg,
		}
		s.persistUpdateCheckResult(ctx, &cfg, cleanURL, useProxy, res)
		s.RecordAuditEvent("", "settings", "update_check", effURL, time.Since(start), err, res.Status)
		writeJSON(w, http.StatusOK, res)
		return
	}
	bodyBytes, rdErr := io.ReadAll(io.LimitReader(resp.Body, updateCheckMaxBodyBytes))
	_ = resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		res := UpdateCheckResultDTO{
			Status:         "unreachable_private",
			CurrentVersion: curVer,
			CheckedAt:      nowSec,
			EffectiveURL:   effURL,
			Message:        "未检测到公开 Release（若主仓为私有仓库，可在上方「自定义更新源」填入自托管 HTTPS latest.json 地址后重试）",
		}
		s.persistUpdateCheckResult(ctx, &cfg, cleanURL, useProxy, res)
		s.RecordAuditEvent("", "settings", "update_check", effURL, time.Since(start), nil, res.Status)
		writeJSON(w, http.StatusOK, res)
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		res := UpdateCheckResultDTO{
			Status:         "error",
			CurrentVersion: curVer,
			CheckedAt:      nowSec,
			EffectiveURL:   effURL,
			Message:        fmt.Sprintf("更新源返回异常状态码 HTTP %d", resp.StatusCode),
		}
		s.persistUpdateCheckResult(ctx, &cfg, cleanURL, useProxy, res)
		s.RecordAuditEvent("", "settings", "update_check", effURL, time.Since(start), fmt.Errorf("http %d", resp.StatusCode), res.Status)
		writeJSON(w, http.StatusOK, res)
		return
	}
	if rdErr != nil {
		res := UpdateCheckResultDTO{
			Status:         "error",
			CurrentVersion: curVer,
			CheckedAt:      nowSec,
			EffectiveURL:   effURL,
			Message:        "读取更新清单响应失败：" + rdErr.Error(),
		}
		s.persistUpdateCheckResult(ctx, &cfg, cleanURL, useProxy, res)
		s.RecordAuditEvent("", "settings", "update_check", effURL, time.Since(start), rdErr, res.Status)
		writeJSON(w, http.StatusOK, res)
		return
	}

	var manifest struct {
		TagName         string           `json:"tag_name"`
		Version         string           `json:"version"`
		HTMLURL         string           `json:"html_url"`
		ReleaseURL      string           `json:"release_url"`
		DownloadURL     string           `json:"download_url"`
		Body            string           `json:"body"`
		Notes           string           `json:"notes"`
		PublishedAt     string           `json:"published_at"`
		Draft           bool             `json:"draft"`
		Assets          []ghReleaseAsset `json:"assets"`
		WindowsAssetURL string           `json:"windows_asset_url"`
		AssetURL        string           `json:"asset_url"`
		AssetName       string           `json:"asset_name"`
		AssetSize       int64            `json:"asset_size"`
		AssetSHA256     string           `json:"asset_sha256"`
		ChecksumsURL    string           `json:"checksums_url"`
	}
	if uErr := json.Unmarshal(bodyBytes, &manifest); uErr != nil {
		res := UpdateCheckResultDTO{
			Status:         "error",
			CurrentVersion: curVer,
			CheckedAt:      nowSec,
			EffectiveURL:   effURL,
			Message:        "解析更新清单 JSON 失败",
		}
		s.persistUpdateCheckResult(ctx, &cfg, cleanURL, useProxy, res)
		s.RecordAuditEvent("", "settings", "update_check", effURL, time.Since(start), uErr, res.Status)
		writeJSON(w, http.StatusOK, res)
		return
	}

	latestVer := strings.TrimSpace(manifest.TagName)
	if latestVer == "" {
		latestVer = strings.TrimSpace(manifest.Version)
	}
	if latestVer == "" || manifest.Draft {
		res := UpdateCheckResultDTO{
			Status:         "error",
			CurrentVersion: curVer,
			CheckedAt:      nowSec,
			EffectiveURL:   effURL,
			Message:        "更新清单缺少有效发布版本号",
		}
		s.persistUpdateCheckResult(ctx, &cfg, cleanURL, useProxy, res)
		s.RecordAuditEvent("", "settings", "update_check", effURL, time.Since(start), nil, res.Status)
		writeJSON(w, http.StatusOK, res)
		return
	}

	relURL := sanitizePublicReleaseLink(manifest.HTMLURL)
	if relURL == "" {
		relURL = sanitizePublicReleaseLink(manifest.ReleaseURL)
	}
	if relURL == "" {
		relURL = sanitizePublicReleaseLink(manifest.DownloadURL)
	}
	notes := strings.TrimSpace(manifest.Body)
	if notes == "" {
		notes = strings.TrimSpace(manifest.Notes)
	}
	if len(notes) > 4096 {
		notes = notes[:4096] + "\n..."
	}

	assetName, assetURL, assetSize, assetSHA, checksumsURL := selectWindowsPortableUpdateAsset(
		manifest.Assets,
		manifest.WindowsAssetURL,
		manifest.AssetURL,
		manifest.AssetName,
		manifest.AssetSize,
		manifest.AssetSHA256,
		manifest.ChecksumsURL,
	)
	tvArm64URL, tvArmeabiURL := selectAndroidTVApkURLs(manifest.Assets)

	cmp := compareSemver(curVer, latestVer)
	hasUpdate := cmp < 0
	status := "up_to_date"
	msg := fmt.Sprintf("当前版本 %s 已是最新（远端最新：%s）", curVer, latestVer)
	if hasUpdate {
		status = "update_available"
		msg = fmt.Sprintf("发现新版本 %s（当前版本：%s）", latestVer, curVer)
	}
	canSelfUpdate := hasUpdate && s.cfg.SelfUpdateSupported && assetURL != ""

	if hasUpdate && assetURL != "" {
		s.storeCheckedUpdateCandidate(&cachedUpdateCandidate{
			TargetVersion: latestVer,
			AssetName:     assetName,
			AssetURL:      assetURL,
			AssetSize:     assetSize,
			AssetSHA256:   assetSHA,
			ChecksumsURL:  checksumsURL,
			UseProxy:      useProxy,
			CheckedAt:     nowSec,
		})
	} else {
		s.storeCheckedUpdateCandidate(nil)
	}

	res := UpdateCheckResultDTO{
		Status:         status,
		CurrentVersion: curVer,
		LatestVersion:  latestVer,
		HasUpdate:      hasUpdate,
		ReleaseURL:     relURL,
		ReleaseNotes:   notes,
		PublishedAt:    strings.TrimSpace(manifest.PublishedAt),
		CheckedAt:      nowSec,
		EffectiveURL:   effURL,
		Message:        msg,
		CanSelfUpdate:  canSelfUpdate,
		AssetName:      assetName,
		AssetURL:       assetURL,
		AssetSize:      assetSize,
		AssetSHA256:         assetSHA,
		ChecksumsURL:        checksumsURL,
		AndroidTVArm64URL:   tvArm64URL,
		AndroidTVArmeabiURL: tvArmeabiURL,
	}
	s.persistUpdateCheckResult(ctx, &cfg, cleanURL, useProxy, res)
	s.RecordAuditEvent("", "settings", "update_check", effURL, time.Since(start), nil, res.Status)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) persistUpdateCheckResult(ctx context.Context, cfg *updateCheckConfig, cleanURL string, useProxy bool, res UpdateCheckResultDTO) {
	if s.cfg.Store == nil || cfg == nil {
		return
	}
	cfg.ReleaseAPIURL = cleanURL
	cfg.UseProxy = useProxy
	cfg.LastCheckedAt = res.CheckedAt
	cfg.LastStatus = res.Status
	cfg.LastLatestVersion = res.LatestVersion
	cfg.LastReleaseURL = res.ReleaseURL
	cfg.LastMessage = res.Message
	_ = s.saveUpdateCheckConfig(ctx, *cfg)
}
