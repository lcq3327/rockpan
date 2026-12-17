package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/auth"
	"github.com/lcq3327/rockpan/core/driver/aliyundrive"
	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/gdrive"
	"github.com/lcq3327/rockpan/core/driver/onedrive"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vault"
)

const (
	// PrefOAuthAppPrefix 存储自建 OAuth 应用的非敏元数据键前缀（完整凭据密钥写入 Vault）。
	PrefOAuthAppPrefix = "oauth.app."
	// VaultOAuthAppAADPrefix 为应用内保存的网盘 OAuth 凭据在 Vault 中的域绑定 AAD 前缀（S8-03）。
	VaultOAuthAppAADPrefix = "oauth_app:"

	maxOAuthAppFieldLen = 512
)

// OAuthAppStatusDTO 描述各网盘自建 OAuth 开放平台应用在本地的配置状态（绝不回传明文秘钥）。
type OAuthAppStatusDTO struct {
	Driver       string `json:"driver"`
	DriverTitle  string `json:"driver_title"`
	Configured   bool   `json:"configured"`
	BuiltIn      bool   `json:"built_in"`
	ClientIDMask string `json:"client_id_mask,omitempty"`
	UpdatedAt    int64  `json:"updated_at,omitempty"`
}

// OAuthAppSaveRequest 定义应用内保存/更新自建 OAuth 应用参数的请求体（加密入 Vault）。
type OAuthAppSaveRequest struct {
	Driver       string `json:"driver"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

type oauthAppPrefEnvelope struct {
	Driver       string `json:"driver"`
	ClientIDMask string `json:"client_id_mask"`
	CipherB64    string `json:"cipher_b64"`
	NonceB64     string `json:"nonce_b64"`
	UpdatedAt    int64  `json:"updated_at"`
}

type oauthAppSealedPayload struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

type resolvedOAuthApp struct {
	ClientID     string
	ClientSecBuf []byte
	WorkerURL    string
	Source       string // request | vault | builtin | ""
}

func (r *resolvedOAuthApp) Wipe() {
	if r == nil {
		return
	}
	vault.WipeBytes(r.ClientSecBuf)
	r.ClientSecBuf = nil
}

func (r *resolvedOAuthApp) HasDirect() bool {
	return r != nil && strings.TrimSpace(r.ClientID) != "" && len(r.ClientSecBuf) > 0
}

func (r *resolvedOAuthApp) HasWorker() bool {
	return r != nil && strings.TrimSpace(r.ClientID) != "" && strings.TrimSpace(r.WorkerURL) != ""
}

var supportedOAuthAppDrivers = []string{
	baidu.DriverName,
	aliyundrive.DriverName,
	gdrive.DriverName,
	onedrive.DriverName,
}

func normalizeOAuthAppDriver(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	for _, d := range supportedOAuthAppDrivers {
		if strings.EqualFold(trimmed, d) {
			return d, true
		}
	}
	return "", false
}

func validateOAuthCredentialField(val, label string) error {
	if val == "" {
		return errors.New("请填写有效的 " + label)
	}
	if len(val) > maxOAuthAppFieldLen {
		return errors.New(label + " 长度不可超过 512 个字符")
	}
	for _, r := range val {
		if r <= 0x20 || r == 0x7f {
			return errors.New(label + " 不可包含空格或控制字符")
		}
	}
	return nil
}

func maskOAuthClientID(id string) string {
	s := strings.TrimSpace(id)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "***"
	}
	return vault.Redact(s[:2] + "****" + s[len(s)-2:])
}

func (s *Server) loadOAuthAppEnvelope(ctx context.Context, drvName string) (oauthAppPrefEnvelope, bool) {
	if s.cfg.Store == nil {
		return oauthAppPrefEnvelope{}, false
	}
	raw, err := s.cfg.Store.GetPref(ctx, PrefOAuthAppPrefix+drvName)
	if err != nil || strings.TrimSpace(raw) == "" {
		return oauthAppPrefEnvelope{}, false
	}
	var env oauthAppPrefEnvelope
	if json.Unmarshal([]byte(raw), &env) != nil {
		return oauthAppPrefEnvelope{}, false
	}
	if env.CipherB64 == "" || env.NonceB64 == "" {
		return oauthAppPrefEnvelope{}, false
	}
	return env, true
}

func (s *Server) loadVaultOAuthApp(ctx context.Context, drvName string) (clientID string, clientSecBuf []byte, ok bool) {
	if s.cfg.Store == nil || s.cfg.Vault == nil {
		return "", nil, false
	}
	env, exists := s.loadOAuthAppEnvelope(ctx, drvName)
	if !exists {
		return "", nil, false
	}
	cipherBlob, cErr := base64.RawStdEncoding.DecodeString(env.CipherB64)
	if cErr != nil {
		return "", nil, false
	}
	nonce, nErr := base64.RawStdEncoding.DecodeString(env.NonceB64)
	if nErr != nil {
		return "", nil, false
	}
	plain, oErr := s.cfg.Vault.OpenCredential(VaultOAuthAppAADPrefix+drvName, cipherBlob, nonce)
	if oErr != nil {
		return "", nil, false
	}
	defer vault.WipeBytes(plain)

	var payload oauthAppSealedPayload
	if json.Unmarshal(plain, &payload) != nil {
		return "", nil, false
	}
	cid := strings.TrimSpace(payload.ClientID)
	csec := strings.TrimSpace(payload.ClientSecret)
	if cid == "" || csec == "" {
		return "", nil, false
	}
	return cid, []byte(csec), true
}

// resolveOAuthAppCredentials 按「显式请求参数 -> 应用内 Vault 加密配置 -> 构建期 .env.release 默认注入」优先级解析 OAuth 应用凭据。
func (s *Server) resolveOAuthAppCredentials(ctx context.Context, drvName, reqClientID, reqClientSecret string) resolvedOAuthApp {
	cid := strings.TrimSpace(reqClientID)
	csec := strings.TrimSpace(reqClientSecret)
	if cid != "" && csec != "" {
		return resolvedOAuthApp{
			ClientID:     cid,
			ClientSecBuf: []byte(csec),
			Source:       "request",
		}
	}

	if vCID, vSecBuf, ok := s.loadVaultOAuthApp(ctx, drvName); ok {
		return resolvedOAuthApp{
			ClientID:     vCID,
			ClientSecBuf: vSecBuf,
			Source:       "vault",
		}
	}

	defaults := auth.CurrentOAuthDefaults()
	var appCfg auth.OAuthAppConfig
	switch drvName {
	case baidu.DriverName:
		appCfg = defaults.Baidu
	case gdrive.DriverName:
		appCfg = defaults.Google
	case onedrive.DriverName:
		appCfg = defaults.OneDrive
	default:
		return resolvedOAuthApp{}
	}

	switch {
	case appCfg.HasDirectCredentials():
		return resolvedOAuthApp{
			ClientID:     appCfg.ClientID,
			ClientSecBuf: []byte(appCfg.ClientSecret),
			Source:       "builtin",
		}
	case appCfg.HasWorkerFlow():
		return resolvedOAuthApp{
			ClientID:  appCfg.ClientID,
			WorkerURL: appCfg.WorkerURL,
			Source:    "builtin",
		}
	default:
		return resolvedOAuthApp{}
	}
}

func (s *Server) buildOAuthAppStatusDTO(ctx context.Context, drvName string) OAuthAppStatusDTO {
	dto := OAuthAppStatusDTO{
		Driver:      drvName,
		DriverTitle: friendlyDriverTitle(drvName),
	}
	if env, ok := s.loadOAuthAppEnvelope(ctx, drvName); ok {
		dto.Configured = true
		dto.ClientIDMask = vault.Redact(env.ClientIDMask)
		dto.UpdatedAt = env.UpdatedAt
	}

	caps := auth.CurrentCapabilities()
	var builtInCap *auth.ProviderCapability
	switch drvName {
	case baidu.DriverName:
		builtInCap = &caps.Baidu
	case gdrive.DriverName:
		builtInCap = &caps.Google
	case onedrive.DriverName:
		builtInCap = &caps.OneDrive
	}
	if builtInCap != nil && builtInCap.PrivateOAuthReady {
		dto.BuiltIn = true
		if dto.ClientIDMask == "" {
			dto.ClientIDMask = builtInCap.ClientIDMask
		}
	}
	return dto
}

func (s *Server) handleListOAuthApps(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	apps := make([]OAuthAppStatusDTO, 0, len(supportedOAuthAppDrivers))
	for _, drv := range supportedOAuthAppDrivers {
		apps = append(apps, s.buildOAuthAppStatusDTO(ctx, drv))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"apps": apps,
	})
}

func (s *Server) handleSaveOAuthApp(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil || s.cfg.Vault == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储或凭据保险箱未就绪")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 8*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(rawBody)

	var req OAuthAppSaveRequest
	if err := json.Unmarshal(rawBody, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数 JSON 格式非法")
		return
	}

	drv, ok := normalizeOAuthAppDriver(req.Driver)
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "仅支持配置百度网盘、阿里云盘、谷歌云盘或 OneDrive 的 OAuth 应用凭据")
		return
	}

	cid := strings.TrimSpace(req.ClientID)
	csec := strings.TrimSpace(req.ClientSecret)
	if err := validateOAuthCredentialField(cid, "Client ID"); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateOAuthCredentialField(csec, "Client Secret"); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	plain, err := json.Marshal(oauthAppSealedPayload{
		ClientID:     cid,
		ClientSecret: csec,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "序列化应用凭据失败")
		return
	}
	defer vault.WipeBytes(plain)

	cipherBlob, nonce, err := s.cfg.Vault.SealCredential(VaultOAuthAppAADPrefix+drv, plain)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "保险箱加密保存 OAuth 凭据失败")
		return
	}

	mask := maskOAuthClientID(cid)
	envBytes, err := json.Marshal(oauthAppPrefEnvelope{
		Driver:       drv,
		ClientIDMask: mask,
		CipherB64:    base64.RawStdEncoding.EncodeToString(cipherBlob),
		NonceB64:     base64.RawStdEncoding.EncodeToString(nonce),
		UpdatedAt:    time.Now().Unix(),
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "序列化凭据信封失败")
		return
	}

	if err := s.cfg.Store.SetPref(ctx, PrefOAuthAppPrefix+drv, string(envBytes)); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	s.RecordAuditEvent("", drv, "save_oauth_app", "/", 0, nil, "client="+mask)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":  true,
		"app": s.buildOAuthAppStatusDTO(ctx, drv),
	})
}

func (s *Server) handleDeleteOAuthApp(w http.ResponseWriter, r *http.Request, drvRaw string) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未就绪")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	drv, ok := normalizeOAuthAppDriver(drvRaw)
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "不支持的 OAuth 应用驱动标识")
		return
	}

	if err := s.cfg.Store.SetPref(ctx, PrefOAuthAppPrefix+drv, ""); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	s.RecordAuditEvent("", drv, "delete_oauth_app", "/", 0, nil, "cleared")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":  true,
		"app": s.buildOAuthAppStatusDTO(ctx, drv),
	})
}
