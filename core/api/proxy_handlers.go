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
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

const (
	// PrefNetworkProxy 存储顶层全局代理设置与按网盘路由配置（非敏感元信息，认证口令独立封存在 Vault）。
	PrefNetworkProxy = driver.PrefNetworkProxy
	// VaultProxyGlobalAAD 绑定全局代理可选认证口令的 Vault AAD（D-021）。
	VaultProxyGlobalAAD = driver.VaultProxyGlobalAAD

	// 网盘出站代理路由模式枚举：直连 | 跟随全局代理 | 独立自定义代理。
	ProxyModeDirect = driver.ProxyModeDirect
	ProxyModeGlobal = driver.ProxyModeGlobal
	ProxyModeCustom = driver.ProxyModeCustom

	defaultProxyTestTarget = "https://www.googleapis.com/generate_204"
	proxyTestTimeout       = 10 * time.Second
)

// DriveProxyRouteDTO 描述单网盘当前的代理路由模式及实际生效出口。
type DriveProxyRouteDTO struct {
	DriveID        string `json:"drive_id"`
	Name           string `json:"name"`
	Driver         string `json:"driver"`
	DriverTitle    string `json:"driver_title"`
	ProxyMode      string `json:"proxy_mode"`
	CustomProxy    string `json:"custom_proxy,omitempty"`
	EffectiveProxy string `json:"effective_proxy,omitempty"`
	UseProxy       bool   `json:"use_proxy"`
}

// GlobalProxySettingsDTO 为全局代理设置与各网盘精细化路由详情的接口响应体。
type GlobalProxySettingsDTO struct {
	Enabled         bool                 `json:"enabled"`
	Type            string               `json:"type"` // http | https | socks5 | socks5h
	Host            string               `json:"host"`
	Port            int                  `json:"port"`
	Username        string               `json:"username,omitempty"`
	HasAuthPass     bool                 `json:"has_auth_pass"`
	ProxiedDriveIDs []string             `json:"proxied_drive_ids"`
	EffectiveURL    string               `json:"effective_url,omitempty"`
	Drives          []DriveProxyRouteDTO `json:"drives"`
}

// GlobalProxyUpdateRequest 提交更新顶层全局代理及各盘直连/代理路由策略。
type GlobalProxyUpdateRequest struct {
	Enabled         bool              `json:"enabled"`
	Type            string            `json:"type"`
	Host            string            `json:"host"`
	Port            int               `json:"port"`
	Username        string            `json:"username"`
	AuthPass        string            `json:"auth_pass"`
	ClearAuthPass   bool              `json:"clear_auth_pass"`
	ProxiedDriveIDs []string          `json:"proxied_drive_ids"`
	DriveModes      map[string]string `json:"drive_modes,omitempty"`
}

// ProxyTestRequest 描述设置页或向导中的代理连通性探测参数。
type ProxyTestRequest struct {
	ProxyURL  string `json:"proxy_url,omitempty"`
	Type      string `json:"type,omitempty"`
	Host      string `json:"host,omitempty"`
	Port      int    `json:"port,omitempty"`
	Username  string `json:"username,omitempty"`
	AuthPass  string `json:"auth_pass,omitempty"`
	TargetURL string `json:"target_url,omitempty"`
}

// ProxyTestResponse 返回代理探测可达性、延迟与状态码。
type ProxyTestResponse struct {
	Reachable  bool   `json:"reachable"`
	LatencyMs  int64  `json:"latency_ms"`
	StatusCode int    `json:"status_code"`
	TargetURL  string `json:"target_url"`
	Message    string `json:"message"`
}

func (s *Server) loadProxyEnvelope(ctx context.Context) (driver.NetworkProxyEnvelope, error) {
	return driver.LoadNetworkProxyEnvelope(ctx, s.cfg.Store)
}

func (s *Server) saveProxyEnvelope(ctx context.Context, env driver.NetworkProxyEnvelope) error {
	if s.cfg.Store == nil {
		return &apiStatusError{http.StatusServiceUnavailable, "存储服务未初始化"}
	}
	if env.DriveModes == nil {
		env.DriveModes = make(map[string]string)
	}
	if env.ProxiedDriveIDs == nil {
		env.ProxiedDriveIDs = []string{}
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	return s.cfg.Store.SetPref(ctx, PrefNetworkProxy, string(raw))
}

func (s *Server) buildGlobalProxyEffectiveURLRedacted(env driver.NetworkProxyEnvelope) string {
	if !env.Enabled {
		return ""
	}
	hasPass := env.AuthPassCipherB64 != "" && env.AuthPassNonceB64 != ""
	return driver.BuildRedactedProxyURL(env.Type, env.Host, env.Port, env.Username, hasPass)
}

func (s *Server) buildGlobalProxySettingsDTO(ctx context.Context, env driver.NetworkProxyEnvelope) (GlobalProxySettingsDTO, error) {
	hasPass := env.AuthPassCipherB64 != "" && env.AuthPassNonceB64 != ""
	effGlobal := s.buildGlobalProxyEffectiveURLRedacted(env)
	drives := make([]DriveProxyRouteDTO, 0)
	proxiedIDs := make([]string, 0)

	if s.cfg.Store != nil {
		accs, err := s.cfg.Store.ListAccounts(ctx)
		if err != nil {
			return GlobalProxySettingsDTO{}, err
		}
		for _, acc := range accs {
			mode := driver.ResolveDriveProxyMode(env, acc)
			effProxy := ""
			switch mode {
			case ProxyModeGlobal:
				effProxy = effGlobal
				proxiedIDs = append(proxiedIDs, acc.ID)
			case ProxyModeCustom:
				effProxy = redactProxyURL(acc.Proxy)
			}
			drives = append(drives, DriveProxyRouteDTO{
				DriveID:        acc.ID,
				Name:           acc.Label,
				Driver:         acc.Driver,
				DriverTitle:    friendlyDriverTitle(acc.Driver),
				ProxyMode:      mode,
				CustomProxy:    redactProxyURL(acc.Proxy),
				EffectiveProxy: effProxy,
				UseProxy:       effProxy != "",
			})
		}
	} else if len(env.ProxiedDriveIDs) > 0 {
		proxiedIDs = append(proxiedIDs, env.ProxiedDriveIDs...)
	}

	return GlobalProxySettingsDTO{
		Enabled:         env.Enabled,
		Type:            env.Type,
		Host:            env.Host,
		Port:            env.Port,
		Username:        env.Username,
		HasAuthPass:     hasPass,
		ProxiedDriveIDs: proxiedIDs,
		EffectiveURL:    effGlobal,
		Drives:          drives,
	}, nil
}

func (s *Server) syncDriverProxyRouting(ctx context.Context, changedAccountIDs []string) {
	if s.cfg.DriverMgr == nil {
		return
	}
	if len(changedAccountIDs) == 0 {
		_ = s.cfg.DriverMgr.RefreshProxyRouting(ctx)
		return
	}

	mountedAccs := make(map[string]bool)
	if s.cfg.VFS != nil {
		for _, b := range s.cfg.VFS.ListMounts() {
			if b.Mount.AccountID != "" {
				mountedAccs[b.Mount.AccountID] = true
			}
		}
	}

	evictIDs := make([]string, 0, len(changedAccountIDs))
	for _, rawID := range changedAccountIDs {
		id := strings.TrimSpace(rawID)
		if id == "" || mountedAccs[id] {
			continue
		}
		evictIDs = append(evictIDs, id)
	}
	if len(evictIDs) > 0 {
		_ = s.cfg.DriverMgr.RefreshAccountRoutes(ctx, evictIDs...)
		return
	}
	_ = s.cfg.DriverMgr.RefreshProxyRouting(ctx)
}

func rebuildProxiedDriveIDs(accs []store.Account, env driver.NetworkProxyEnvelope) []string {
	seen := make(map[string]bool, len(accs))
	out := make([]string, 0, len(accs))
	for _, acc := range accs {
		if driver.ResolveDriveProxyMode(env, acc) == ProxyModeGlobal && !seen[acc.ID] {
			seen[acc.ID] = true
			out = append(out, acc.ID)
		}
	}
	if len(accs) == 0 {
		for id, mode := range env.DriveModes {
			if mode == ProxyModeGlobal && !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	sort.Strings(out)
	return out
}

func (s *Server) fillDriveProxyInfo(ctx context.Context, acc store.Account, dto *DriveEntityDTO) {
	if dto == nil {
		return
	}
	env, err := s.loadProxyEnvelope(ctx)
	if err != nil {
		if strings.TrimSpace(acc.Proxy) != "" {
			dto.ProxyMode = ProxyModeCustom
			dto.EffectiveProxy = redactProxyURL(acc.Proxy)
			return
		}
		dto.ProxyMode = ProxyModeDirect
		dto.EffectiveProxy = ""
		return
	}
	mode := driver.ResolveDriveProxyMode(env, acc)
	dto.ProxyMode = mode
	switch mode {
	case ProxyModeGlobal:
		dto.EffectiveProxy = s.buildGlobalProxyEffectiveURLRedacted(env)
	case ProxyModeCustom:
		dto.EffectiveProxy = redactProxyURL(acc.Proxy)
	default:
		dto.EffectiveProxy = ""
	}
}

func (s *Server) applyDriveProxyPatch(ctx context.Context, acc *store.Account, proxyMode *string) (changed bool, err error) {
	if proxyMode == nil {
		return false, nil
	}
	mode := strings.ToLower(strings.TrimSpace(*proxyMode))
	switch mode {
	case ProxyModeDirect, ProxyModeGlobal, ProxyModeCustom:
	default:
		return false, fmt.Errorf("不支持的代理路由模式 %q，仅允许 direct / global / custom", mode)
	}
	if acc == nil {
		return false, nil
	}
	if mode == ProxyModeCustom && strings.TrimSpace(acc.Proxy) == "" {
		return false, fmt.Errorf("启用自定义代理模式前请先填写有效的代理地址")
	}

	env, err := s.loadProxyEnvelope(ctx)
	if err != nil {
		return false, err
	}
	prevMode := driver.ResolveDriveProxyMode(env, *acc)
	if env.DriveModes == nil {
		env.DriveModes = make(map[string]string)
	}
	env.DriveModes[acc.ID] = mode

	var accs []store.Account
	if s.cfg.Store != nil {
		accs, _ = s.cfg.Store.ListAccounts(ctx)
	}
	env.ProxiedDriveIDs = rebuildProxiedDriveIDs(accs, env)
	env.UpdatedAt = time.Now().Unix()

	if s.cfg.Store != nil {
		if err := s.saveProxyEnvelope(ctx, env); err != nil {
			return false, err
		}
	}
	if prevMode != mode && s.cfg.DriverMgr != nil {
		_ = s.cfg.DriverMgr.RefreshProxyRouting(ctx)
	}
	return prevMode != mode, nil
}

func (s *Server) resolveEffectiveLoginProxy(ctx context.Context, driverName string, explicitProxy string, useProxy *bool) (proxyURL string, direct bool) {
	if useProxy != nil && !*useProxy {
		return "", true
	}
	if trimmed := strings.TrimSpace(explicitProxy); trimmed != "" {
		return trimmed, false
	}

	env, err := s.loadProxyEnvelope(ctx)
	if err == nil {
		globalRaw, _, uErr := driver.UnsealGlobalProxyURL(env, s.cfg.Vault)
		if uErr == nil && env.Enabled && strings.TrimSpace(globalRaw) != "" {
			cleanGlobal := strings.TrimSpace(globalRaw)
			if useProxy != nil && *useProxy {
				return cleanGlobal, false
			}
			drv := strings.TrimSpace(driverName)
			spec, hasSpec := driver.LookupAdapter(drv)
			if strings.EqualFold(drv, "GoogleDrive") || (hasSpec && len(spec.FallbackDomains) > 0) {
				return cleanGlobal, false
			}
			return "", true
		}
	}
	return "", false
}

func validateProxyHostAndPort(host string, port int, required bool) (string, error) {
	cleanHost := strings.TrimSpace(host)
	if strings.Contains(cleanHost, "://") || strings.ContainsAny(cleanHost, " \t\r\n/@?#") {
		return "", errors.New("代理主机格式非法，请仅填写主机名或 IP 地址")
	}
	strippedBrackets := strings.TrimPrefix(strings.TrimSuffix(cleanHost, "]"), "[")
	if strings.Contains(strippedBrackets, ":") && net.ParseIP(strippedBrackets) == nil {
		return "", errors.New("代理主机名包含非法冒号，请将端口单独填入端口栏")
	}
	if port < 0 || port > 65535 {
		return "", errors.New("代理端口必须在 1～65535 之间")
	}
	if required {
		if strippedBrackets == "" || port <= 0 {
			return "", errors.New("启用全局代理时必须填写有效的主机地址与端口 (1～65535)")
		}
	} else if strippedBrackets != "" && port == 0 {
		return "", errors.New("填写代理主机时请同时提供有效端口 (1～65535)")
	}
	return strippedBrackets, nil
}

func (s *Server) handleGetProxySettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	env, err := s.loadProxyEnvelope(ctx)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	dto, err := s.buildGlobalProxySettingsDTO(ctx, env)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleSaveProxySettings(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, 32*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(bodyBytes)

	var req GlobalProxyUpdateRequest
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "代理设置参数格式非法")
		return
	}
	passBytes := []byte(req.AuthPass)
	defer vault.WipeBytes(passBytes)

	normType := "http"
	if strings.TrimSpace(req.Type) != "" {
		var ok bool
		normType, ok = driver.NormalizeProxyType(req.Type)
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "仅支持 http / https / socks5 / socks5h 代理协议")
			return
		}
	}
	cleanHost, hostErr := validateProxyHostAndPort(req.Host, req.Port, req.Enabled)
	if hostErr != nil {
		writeJSONError(w, http.StatusBadRequest, hostErr.Error())
		return
	}

	prev, err := s.loadProxyEnvelope(ctx)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	accs, err := s.cfg.Store.ListAccounts(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	accMap := make(map[string]store.Account, len(accs))
	for _, acc := range accs {
		accMap[acc.ID] = acc
	}

	prevGlobalRaw, _, _ := driver.UnsealGlobalProxyURL(prev, s.cfg.Vault)

	next := prev
	next.Enabled = req.Enabled
	next.Type = normType
	next.Host = cleanHost
	next.Port = req.Port
	next.Username = strings.TrimSpace(req.Username)
	next.UpdatedAt = time.Now().Unix()

	trimmedPass := strings.TrimSpace(req.AuthPass)
	if req.ClearAuthPass {
		next.AuthPassCipherB64 = ""
		next.AuthPassNonceB64 = ""
	} else if trimmedPass != "" {
		if s.cfg.Vault == nil || !s.cfg.Vault.IsUnlocked() {
			writeJSONError(w, http.StatusServiceUnavailable, "凭据保险箱未解锁，无法加密保存代理认证口令")
			return
		}
		plain := []byte(trimmedPass)
		cipherBlob, nonce, sealErr := s.cfg.Vault.SealCredential(VaultProxyGlobalAAD, plain)
		vault.WipeBytes(plain)
		if sealErr != nil {
			writeJSONError(w, http.StatusInternalServerError, "加密保存代理认证口令失败")
			return
		}
		next.AuthPassCipherB64 = base64.RawStdEncoding.EncodeToString(cipherBlob)
		next.AuthPassNonceB64 = base64.RawStdEncoding.EncodeToString(nonce)
	}

	nextModes := make(map[string]string, len(prev.DriveModes)+len(accs))
	for k, v := range prev.DriveModes {
		nextModes[k] = v
	}

	if req.ProxiedDriveIDs != nil {
		wantProxied := make(map[string]bool, len(req.ProxiedDriveIDs))
		for _, id := range req.ProxiedDriveIDs {
			trimmedID := strings.TrimSpace(id)
			if trimmedID != "" {
				wantProxied[trimmedID] = true
			}
		}
		for _, acc := range accs {
			if wantProxied[acc.ID] {
				nextModes[acc.ID] = ProxyModeGlobal
				continue
			}
			curMode := driver.ResolveDriveProxyMode(prev, acc)
			if curMode == ProxyModeGlobal {
				nextModes[acc.ID] = ProxyModeDirect
			}
		}
		for id := range wantProxied {
			if _, ok := accMap[id]; ok {
				nextModes[id] = ProxyModeGlobal
			}
		}
	}

	for rawID, rawMode := range req.DriveModes {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		mode := strings.ToLower(strings.TrimSpace(rawMode))
		switch mode {
		case ProxyModeDirect, ProxyModeGlobal:
			nextModes[id] = mode
		case ProxyModeCustom:
			acc, exists := accMap[id]
			if !exists || strings.TrimSpace(acc.Proxy) == "" {
				writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("网盘 %s 未配置自定义代理地址，无法切换为 custom 模式", id))
				return
			}
			nextModes[id] = ProxyModeCustom
		default:
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("不支持的代理路由模式 %q，仅允许 direct / global / custom", mode))
			return
		}
	}

	next.DriveModes = nextModes
	next.ProxiedDriveIDs = rebuildProxiedDriveIDs(accs, next)

	if err := s.saveProxyEnvelope(ctx, next); err != nil {
		writeAPIStatusError(w, err)
		return
	}

	nextGlobalRaw, _, _ := driver.UnsealGlobalProxyURL(next, s.cfg.Vault)
	changedIDs := make([]string, 0, len(accs))
	for _, acc := range accs {
		oldURL, oldDirect, _ := driver.ResolveAccountEffectiveProxy(prev, prevGlobalRaw, acc)
		newURL, newDirect, _ := driver.ResolveAccountEffectiveProxy(next, nextGlobalRaw, acc)
		if oldURL != newURL || oldDirect != newDirect {
			changedIDs = append(changedIDs, acc.ID)
		}
	}

	s.syncDriverProxyRouting(ctx, changedIDs)
	s.RecordAuditEvent("", "proxy", "save_proxy_settings", "/", 0, nil, s.buildGlobalProxyEffectiveURLRedacted(next))

	dto, err := s.buildGlobalProxySettingsDTO(ctx, next)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func sanitizeProxyErrorMessage(rawErr, fullProxyURL, rawAuthPass string) string {
	msg := strings.TrimSpace(rawErr)
	if fullProxyURL != "" {
		if u, err := url.Parse(fullProxyURL); err == nil {
			msg = strings.ReplaceAll(msg, fullProxyURL, u.Redacted())
			if u.User != nil {
				if p, has := u.User.Password(); has && p != "" {
					msg = strings.ReplaceAll(msg, p, "[REDACTED]")
					msg = strings.ReplaceAll(msg, url.QueryEscape(p), "[REDACTED]")
				}
			}
		}
	}
	if rawAuthPass != "" {
		msg = strings.ReplaceAll(msg, rawAuthPass, "[REDACTED]")
		msg = strings.ReplaceAll(msg, url.QueryEscape(rawAuthPass), "[REDACTED]")
	}
	return vault.Redact(msg)
}

func (s *Server) handleTestProxySettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), proxyTestTimeout)
	defer cancel()

	var bodyBytes []byte
	if r.Body != nil {
		var rErr error
		bodyBytes, rErr = io.ReadAll(io.LimitReader(r.Body, 16*1024))
		if rErr != nil {
			writeJSONError(w, http.StatusBadRequest, "读取请求失败")
			return
		}
		defer vault.WipeBytes(bodyBytes)
	}

	var req ProxyTestRequest
	if len(strings.TrimSpace(string(bodyBytes))) > 0 {
		if err := json.Unmarshal(bodyBytes, &req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "代理测试参数格式非法")
			return
		}
	}
	passBytes := []byte(req.AuthPass)
	defer vault.WipeBytes(passBytes)

	target := strings.TrimSpace(req.TargetURL)
	if target == "" {
		target = defaultProxyTestTarget
	}
	targetU, tErr := url.Parse(target)
	if tErr != nil || targetU.Host == "" {
		writeJSONError(w, http.StatusBadRequest, "探测目标地址格式非法")
		return
	}
	targetScheme := strings.ToLower(strings.TrimSpace(targetU.Scheme))
	if targetScheme != "http" && targetScheme != "https" {
		writeJSONError(w, http.StatusBadRequest, "探测目标地址仅支持 http / https 协议")
		return
	}

	var (
		testProxyURL string
		rawAuthPass  string
	)
	switch {
	case strings.TrimSpace(req.ProxyURL) != "":
		rawURL := strings.TrimSpace(req.ProxyURL)
		pu, pErr := url.Parse(rawURL)
		if pErr != nil || pu.Host == "" {
			writeJSONError(w, http.StatusBadRequest, "代理地址格式非法")
			return
		}
		if _, ok := driver.NormalizeProxyType(pu.Scheme); !ok {
			writeJSONError(w, http.StatusBadRequest, "仅支持 http / https / socks5 / socks5h 代理协议")
			return
		}
		testProxyURL = pu.String()
		if pu.User != nil {
			rawAuthPass, _ = pu.User.Password()
		}

	case strings.TrimSpace(req.Host) != "" || req.Port != 0 || strings.TrimSpace(req.Type) != "":
		normType := "http"
		if strings.TrimSpace(req.Type) != "" {
			var ok bool
			normType, ok = driver.NormalizeProxyType(req.Type)
			if !ok {
				writeJSONError(w, http.StatusBadRequest, "仅支持 http / https / socks5 / socks5h 代理协议")
				return
			}
		}
		cleanHost, hostErr := validateProxyHostAndPort(req.Host, req.Port, true)
		if hostErr != nil {
			writeJSONError(w, http.StatusBadRequest, hostErr.Error())
			return
		}
		authUser := strings.TrimSpace(req.Username)
		rawAuthPass = strings.TrimSpace(req.AuthPass)
		if rawAuthPass == "" && s.cfg.Store != nil && s.cfg.Vault != nil && s.cfg.Vault.IsUnlocked() {
			if env, lErr := s.loadProxyEnvelope(ctx); lErr == nil && env.AuthPassCipherB64 != "" {
				if strings.EqualFold(cleanHost, env.Host) && req.Port == env.Port && authUser == env.Username {
					tmpEnv := env
					tmpEnv.Enabled = true
					if unsealedURL, _, uErr := driver.UnsealGlobalProxyURL(tmpEnv, s.cfg.Vault); uErr == nil && unsealedURL != "" {
						testProxyURL = unsealedURL
						if pu, pErr := url.Parse(unsealedURL); pErr == nil && pu.User != nil {
							rawAuthPass, _ = pu.User.Password()
						}
					}
				}
			}
		}
		if testProxyURL == "" {
			testProxyURL = driver.BuildProxyURL(normType, cleanHost, req.Port, authUser, rawAuthPass)
		}

	default:
		env, lErr := s.loadProxyEnvelope(ctx)
		if lErr != nil {
			writeAPIStatusError(w, lErr)
			return
		}
		if strings.TrimSpace(env.Host) == "" || env.Port <= 0 {
			writeJSONError(w, http.StatusBadRequest, "请先填写或保存代理地址后再测试连通性")
			return
		}
		tmpEnv := env
		tmpEnv.Enabled = true
		unsealedURL, needsVault, uErr := driver.UnsealGlobalProxyURL(tmpEnv, s.cfg.Vault)
		if needsVault {
			writeJSONError(w, http.StatusServiceUnavailable, "凭据保险箱未解锁，无法读取已保存代理口令")
			return
		}
		if uErr != nil {
			writeJSONError(w, http.StatusInternalServerError, "解封已保存代理认证口令失败")
			return
		}
		testProxyURL = unsealedURL
		if pu, pErr := url.Parse(unsealedURL); pErr == nil && pu.User != nil {
			rawAuthPass, _ = pu.User.Password()
		}
	}

	pt := driver.NewPolicyTransport(nil)
	rCtx := driver.WithAccountRoute(ctx, driver.AccountRoute{
		DriverName: "proxy_test",
		ProxyURL:   testProxyURL,
	})
	httpReq, err := http.NewRequestWithContext(rCtx, http.MethodGet, target, nil)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "构造探测请求失败")
		return
	}

	start := time.Now()
	resp, err := (&http.Client{Transport: pt, Timeout: proxyTestTimeout}).Do(httpReq)
	latencyMs := time.Since(start).Milliseconds()

	if err != nil {
		if errors.Is(err, errs.ErrOutboundBlocked) {
			s.RecordAuditEvent("", "proxy", "test_proxy", "/", time.Since(start), err, "")
			writeJSONError(w, errs.HTTPStatus(err), vault.Redact(err.Error()))
			return
		}
		safeMsg := sanitizeProxyErrorMessage(err.Error(), testProxyURL, rawAuthPass)
		s.RecordAuditEvent("", "proxy", "test_proxy", "/", time.Since(start), err, safeMsg)
		writeJSON(w, http.StatusOK, ProxyTestResponse{
			Reachable:  false,
			LatencyMs:  latencyMs,
			StatusCode: 0,
			TargetURL:  target,
			Message:    "代理连接失败: " + safeMsg,
		})
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	_ = resp.Body.Close()

	if resp.StatusCode == http.StatusProxyAuthRequired {
		s.RecordAuditEvent("", "proxy", "test_proxy", "/", time.Since(start), nil, "407")
		writeJSON(w, http.StatusOK, ProxyTestResponse{
			Reachable:  false,
			LatencyMs:  latencyMs,
			StatusCode: resp.StatusCode,
			TargetURL:  target,
			Message:    "代理服务器认证失败 (HTTP 407)，请检查用户名与口令",
		})
		return
	}
	if resp.StatusCode >= 500 {
		s.RecordAuditEvent("", "proxy", "test_proxy", "/", time.Since(start), nil, fmt.Sprintf("http=%d", resp.StatusCode))
		writeJSON(w, http.StatusOK, ProxyTestResponse{
			Reachable:  false,
			LatencyMs:  latencyMs,
			StatusCode: resp.StatusCode,
			TargetURL:  target,
			Message:    fmt.Sprintf("代理返回异常状态码 (HTTP %d)", resp.StatusCode),
		})
		return
	}

	s.RecordAuditEvent("", "proxy", "test_proxy", "/", time.Since(start), nil, fmt.Sprintf("http=%d", resp.StatusCode))
	writeJSON(w, http.StatusOK, ProxyTestResponse{
		Reachable:  true,
		LatencyMs:  latencyMs,
		StatusCode: resp.StatusCode,
		TargetURL:  target,
		Message:    fmt.Sprintf("代理连通正常 (HTTP %d · %d ms)", resp.StatusCode, latencyMs),
	})
}

