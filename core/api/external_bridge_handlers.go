package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	stdpath "path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/share"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

const (
	prefExternalBridgeSettings = "external.bridge.settings"
	vaultExternalRPCAAD        = "external:rpc_auth"
	defaultMotrixRPCEndpoint   = "http://127.0.0.1:16800/jsonrpc"
	defaultAria2RPCEndpoint    = "http://127.0.0.1:6800/jsonrpc"
	externalRPCTimeout         = 10 * time.Second
	defaultExternalStreamTTL   = 6 * time.Hour
)

type externalBridgeEnvelope struct {
	RPCEndpoint     string `json:"rpc_endpoint"`
	DefaultDir      string `json:"default_dir,omitempty"`
	PlayerPath      string `json:"player_path,omitempty"`
	FFmpegPath      string `json:"ffmpeg_path,omitempty"`
	SecretCipherB64 string `json:"secret_cipher_b64,omitempty"`
	SecretNonceB64  string `json:"secret_nonce_b64,omitempty"`
	UpdatedAt       int64  `json:"updated_at,omitempty"`
}

// ExternalRPCPreset 描述内置支持的一键 RPC 端口预设。
type ExternalRPCPreset struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	RPCEndpoint string `json:"rpc_endpoint"`
}

// DetectedPlayer 描述在本机探测到的外部桌面播放器。
type DetectedPlayer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// ExternalBridgeSettingsDTO 为返回给前端的外部联动脱敏配置（绝不含明文 RPC 密钥）。
type ExternalBridgeSettingsDTO struct {
	RPCEndpoint     string              `json:"rpc_endpoint"`
	HasRPCSecret    bool                `json:"has_rpc_secret"`
	DefaultDir      string              `json:"default_dir"`
	PlayerPath      string              `json:"player_path"`
	FFmpegPath      string              `json:"ffmpeg_path"`
	DetectedFFmpeg  string              `json:"detected_ffmpeg"`
	DetectedPlayers []DetectedPlayer    `json:"detected_players"`
	Presets         []ExternalRPCPreset `json:"presets"`
	OS              string              `json:"os"`
}

func defaultExternalPresets() []ExternalRPCPreset {
	return []ExternalRPCPreset{
		{ID: "motrix", Label: "Motrix 默认 (16800)", RPCEndpoint: defaultMotrixRPCEndpoint},
		{ID: "aria2", Label: "Aria2 默认 (6800)", RPCEndpoint: defaultAria2RPCEndpoint},
	}
}

func (s *Server) loadExternalBridgeEnvelope(ctx context.Context) (externalBridgeEnvelope, error) {
	env := externalBridgeEnvelope{
		RPCEndpoint: defaultMotrixRPCEndpoint,
	}
	if s.cfg.Store == nil {
		return env, nil
	}
	raw, err := s.cfg.Store.GetPref(ctx, prefExternalBridgeSettings)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return env, nil
		}
		return env, err
	}
	if strings.TrimSpace(raw) == "" {
		return env, nil
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return externalBridgeEnvelope{RPCEndpoint: defaultMotrixRPCEndpoint}, nil
	}
	if strings.TrimSpace(env.RPCEndpoint) == "" {
		env.RPCEndpoint = defaultMotrixRPCEndpoint
	}
	return env, nil
}

func (s *Server) unsealExternalRPCSecret(env externalBridgeEnvelope) (string, error) {
	if env.SecretCipherB64 == "" || env.SecretNonceB64 == "" {
		return "", nil
	}
	if s.cfg.Vault == nil {
		return "", errs.WrapWithDetail(errs.ErrPermission, "vault", "external_rpc", "vault_unavailable", "保险箱未就绪，无法解封 RPC 密钥", nil)
	}
	cipherBytes, err := base64.RawStdEncoding.DecodeString(env.SecretCipherB64)
	if err != nil {
		return "", err
	}
	nonceBytes, err := base64.RawStdEncoding.DecodeString(env.SecretNonceB64)
	if err != nil {
		return "", err
	}
	plain, err := s.cfg.Vault.OpenCredential(vaultExternalRPCAAD, cipherBytes, nonceBytes)
	if err != nil {
		return "", errs.WrapWithDetail(errs.ErrPermission, "vault", "external_rpc", "decrypt_failed", "解封 RPC 密钥失败", err)
	}
	defer vault.WipeBytes(plain)
	return string(plain), nil
}

func (s *Server) toExternalSettingsDTO(env externalBridgeEnvelope) ExternalBridgeSettingsDTO {
	players := detectLocalPlayers()
	if players == nil {
		players = []DetectedPlayer{}
	}
	return ExternalBridgeSettingsDTO{
		RPCEndpoint:     env.RPCEndpoint,
		HasRPCSecret:    env.SecretCipherB64 != "" && env.SecretNonceB64 != "",
		DefaultDir:      env.DefaultDir,
		PlayerPath:      env.PlayerPath,
		FFmpegPath:      env.FFmpegPath,
		DetectedFFmpeg:  gw.DetectFFmpeg(env.FFmpegPath),
		DetectedPlayers: players,
		Presets:         defaultExternalPresets(),
		OS:              runtime.GOOS,
	}
}

func (s *Server) syncExternalFFmpegPath() {
	if s == nil || s.cfg.Store == nil {
		return
	}
	vSigner, ok := s.cfg.StreamSigner.(VideoStreamURLSigner)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if env, err := s.loadExternalBridgeEnvelope(ctx); err == nil {
		vSigner.SetFFmpegPath(env.FFmpegPath)
	}
}

func (s *Server) currentFFmpegPath() string {
	if s == nil {
		return ""
	}
	if s.cfg.Gateway != nil {
		return s.cfg.Gateway.FFmpegPath()
	}
	if s.cfg.Store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if env, err := s.loadExternalBridgeEnvelope(ctx); err == nil {
			return env.FFmpegPath
		}
	}
	return ""
}

func validateRPCEndpoint(raw string) (string, error) {
	ep := strings.TrimSpace(raw)
	if ep == "" {
		return defaultMotrixRPCEndpoint, nil
	}
	u, err := url.Parse(ep)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", errors.New("RPC 地址格式非法，请填写如 http://127.0.0.1:16800/jsonrpc 的完整 URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errors.New("RPC 地址仅支持 http 或 https 协议")
	}
	if u.Path == "" {
		u.Path = "/jsonrpc"
	}
	return u.String(), nil
}

func validateOptionalPlayerPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil
	}
	if strings.ContainsRune(p, 0) {
		return "", errors.New("播放器路径包含非法字符")
	}
	if fi, err := os.Stat(p); err == nil {
		if fi.IsDir() {
			return "", errors.New("播放器路径不能是目录，请指向具体可执行文件")
		}
		return filepath.Clean(p), nil
	}
	if resolved, err := exec.LookPath(p); err == nil {
		return resolved, nil
	}
	return "", errors.New("指定的播放器可执行文件不存在，请检查路径")
}

func (s *Server) handleGetExternalSettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	env, err := s.loadExternalBridgeEnvelope(ctx)
	if err != nil {
		writeJSONError(w, externalBridgeHTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.toExternalSettingsDTO(env))
}

func (s *Server) handleSaveExternalSettings(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未启用")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var req struct {
		RPCEndpoint    string `json:"rpc_endpoint"`
		RPCSecret      string `json:"rpc_secret"`
		ClearRPCSecret bool   `json:"clear_rpc_secret"`
		DefaultDir     string `json:"default_dir"`
		PlayerPath     string `json:"player_path"`
		FFmpegPath     string `json:"ffmpeg_path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}

	ep, err := validateRPCEndpoint(req.RPCEndpoint)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	playerPath, err := validateOptionalPlayerPath(req.PlayerPath)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	ffmpegPath, err := validateOptionalPlayerPath(req.FFmpegPath)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, strings.ReplaceAll(err.Error(), "播放器", "FFmpeg "))
		return
	}

	prev, err := s.loadExternalBridgeEnvelope(ctx)
	if err != nil {
		writeJSONError(w, externalBridgeHTTPStatus(err), err.Error())
		return
	}

	next := externalBridgeEnvelope{
		RPCEndpoint: ep,
		DefaultDir:  strings.TrimSpace(req.DefaultDir),
		PlayerPath:  playerPath,
		FFmpegPath:  ffmpegPath,
		UpdatedAt:   time.Now().Unix(),
	}

	plainSecret := strings.TrimSpace(req.RPCSecret)
	if req.ClearRPCSecret {
		next.SecretCipherB64 = ""
		next.SecretNonceB64 = ""
	} else if plainSecret != "" {
		if s.cfg.Vault == nil {
			writeJSONError(w, http.StatusServiceUnavailable, "保险箱服务不可用，无法加密保存 RPC 密钥")
			return
		}
		secBytes := []byte(plainSecret)
		cipherBlob, nonce, sealErr := s.cfg.Vault.SealCredential(vaultExternalRPCAAD, secBytes)
		vault.WipeBytes(secBytes)
		if sealErr != nil {
			writeJSONError(w, http.StatusInternalServerError, sealErr.Error())
			return
		}
		next.SecretCipherB64 = base64.RawStdEncoding.EncodeToString(cipherBlob)
		next.SecretNonceB64 = base64.RawStdEncoding.EncodeToString(nonce)
	} else {
		next.SecretCipherB64 = prev.SecretCipherB64
		next.SecretNonceB64 = prev.SecretNonceB64
	}

	rawJSON, err := json.Marshal(next)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.cfg.Store.SetPref(ctx, prefExternalBridgeSettings, string(rawJSON)); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if vSigner, ok := s.cfg.StreamSigner.(VideoStreamURLSigner); ok {
		vSigner.SetFFmpegPath(next.FFmpegPath)
	}

	s.RecordAuditEvent("", "external", "save_settings", "/", 0, nil, ep)
	writeJSON(w, http.StatusOK, s.toExternalSettingsDTO(next))
}

func (s *Server) resolveEffectiveRPCAuth(ctx context.Context, overrideEndpoint, overrideSecret string) (string, string, string, error) {
	env, err := s.loadExternalBridgeEnvelope(ctx)
	if err != nil {
		return "", "", "", err
	}
	ep := env.RPCEndpoint
	if strings.TrimSpace(overrideEndpoint) != "" {
		ep, err = validateRPCEndpoint(overrideEndpoint)
		if err != nil {
			return "", "", "", errs.WrapWithDetail(errs.ErrNotSupported, "external", "rpc_endpoint", "invalid_endpoint", err.Error(), err)
		}
	}
	sec := strings.TrimSpace(overrideSecret)
	if sec == "" {
		sec, err = s.unsealExternalRPCSecret(env)
		if err != nil {
			return "", "", "", err
		}
	}
	return ep, sec, env.DefaultDir, nil
}

func sanitizeRPCMessage(msg, secret string) string {
	out := strings.TrimSpace(msg)
	if secret != "" {
		out = strings.ReplaceAll(out, secret, "[REDACTED]")
	}
	return vault.Redact(out)
}

func callAria2RPC(ctx context.Context, endpoint, secret, method string, extraParams []any) (json.RawMessage, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, externalRPCTimeout)
	defer cancel()

	reqID, err := randomHex(6)
	if err != nil {
		reqID = "rp"
	}
	params := make([]any, 0, len(extraParams)+1)
	if secret != "" {
		params = append(params, "token:"+secret)
	}
	params = append(params, extraParams...)

	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      "rp-" + reqID,
		"method":  method,
		"params":  params,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(rpcCtx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, "external", method, "build_request", sanitizeRPCMessage(err.Error(), secret), err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	cli := &http.Client{}
	resp, err := cli.Do(httpReq)
	if err != nil {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, "external", method, "rpc_connect", "无法连接 Aria2/Motrix RPC 服务，请确认客户端已启动且端口一致", err)
	}
	defer resp.Body.Close()

	respRaw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, "external", method, "rpc_read", sanitizeRPCMessage(err.Error(), secret), err)
	}

	var rpcResp struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if jsonErr := json.Unmarshal(respRaw, &rpcResp); jsonErr != nil {
		if resp.StatusCode >= 400 {
			return nil, errs.WrapWithDetail(errs.ErrNetwork, "external", method, "http_error", fmt.Sprintf("RPC 响应异常 (HTTP %d)", resp.StatusCode), nil)
		}
		return nil, errs.WrapWithDetail(errs.ErrNetwork, "external", method, "invalid_json", "RPC 返回了非 JSON-RPC 2.0 响应", jsonErr)
	}
	if rpcResp.Error != nil {
		cleanMsg := sanitizeRPCMessage(rpcResp.Error.Message, secret)
		if strings.Contains(strings.ToLower(cleanMsg), "unauthorized") {
			return nil, errs.WrapWithDetail(errs.ErrPermission, "external", method, "rpc_unauthorized", "Aria2/Motrix RPC 密钥校验失败 (Unauthorized)", nil)
		}
		return nil, errs.WrapWithDetail(errs.ErrNetwork, "external", method, "rpc_error", fmt.Sprintf("RPC 返回错误: %s", cleanMsg), nil)
	}
	if resp.StatusCode >= 400 {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, "external", method, "http_error", fmt.Sprintf("RPC 请求失败 (HTTP %d)", resp.StatusCode), nil)
	}
	return rpcResp.Result, nil
}

func (s *Server) handleTestExternalRPC(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), externalRPCTimeout+2*time.Second)
	defer cancel()

	var req struct {
		RPCEndpoint string `json:"rpc_endpoint"`
		RPCSecret   string `json:"rpc_secret"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req)
	}

	ep, sec, _, err := s.resolveEffectiveRPCAuth(ctx, req.RPCEndpoint, req.RPCSecret)
	if err != nil {
		writeJSONError(w, externalBridgeHTTPStatus(err), err.Error())
		return
	}

	rawRes, rpcErr := callAria2RPC(ctx, ep, sec, "aria2.getVersion", nil)
	s.RecordAuditEvent("", "external", "test_rpc", "/", time.Since(start), rpcErr, ep)
	if rpcErr != nil {
		writeJSONError(w, errs.HTTPStatus(rpcErr), sanitizeRPCMessage(rpcErr.Error(), sec))
		return
	}

	var ver struct {
		Version         string   `json:"version"`
		EnabledFeatures []string `json:"enabledFeatures"`
	}
	_ = json.Unmarshal(rawRes, &ver)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"endpoint":         ep,
		"version":          ver.Version,
		"enabled_features": ver.EnabledFeatures,
	})
}

type resolvedStreamTarget struct {
	streamURL string
	fileName  string
}

func (s *Server) resolveVFSStreamTarget(ctx context.Context, rawVFSPath string) (resolvedStreamTarget, error) {
	if s.cfg.VFS == nil {
		return resolvedStreamTarget{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "stream_sign", "vfs_unavailable", "虚拟文件系统未初始化", nil)
	}
	if s.cfg.StreamSigner == nil {
		return resolvedStreamTarget{}, errs.WrapWithDetail(errs.ErrNotSupported, "gw", "stream_sign", "stream_signer_unavailable", "本机网关流签发器未启用，无法签发免密流地址", nil)
	}
	trimmed := strings.TrimSpace(rawVFSPath)
	if trimmed == "" || hasDotDotSegment(trimmed) {
		return resolvedStreamTarget{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "stream_sign", "invalid_path", "目标 VFS 文件路径非法", nil)
	}
	cleanP := normalizeBrowserVFSPath(trimmed)
	if cleanP == "/" {
		return resolvedStreamTarget{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "stream_sign", "root_path", "请选择挂载目录内的具体文件", nil)
	}
	ent, err := s.cfg.VFS.Stat(ctx, cleanP)
	if err != nil {
		return resolvedStreamTarget{}, err
	}
	if ent.IsDir {
		return resolvedStreamTarget{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "stream_sign", "is_dir", "文件夹暂不支持直接签发流地址，请进入后选择文件", nil)
	}
	fileName := strings.TrimSpace(ent.Name)
	if fileName == "" {
		fileName = stdpath.Base(cleanP)
	}
	return resolvedStreamTarget{
		streamURL: s.cfg.StreamSigner.SignStreamURL(cleanP, defaultExternalStreamTTL),
		fileName:  fileName,
	}, nil
}

func (s *Server) resolveShareNodeStreamTarget(ctx context.Context, sessionID, accountID, fid string) (resolvedStreamTarget, error) {
	// 严格守住 D-016 / 知情同意红线：未在分享页确认免转存开关前，绝不放行未挂载分享文件的外部推送或播放。
	if !s.isShareDirectLinkOptIn(ctx) {
		return resolvedStreamTarget{}, errs.WrapWithDetail(errs.ErrPermission, "share", "external_bridge", "opt_in_required", "请先在「加密视图与分享免转存」页面阅读风险提示并开启免转存直链知情同意开关", nil)
	}
	if s.cfg.VFS == nil || s.cfg.StreamSigner == nil {
		return resolvedStreamTarget{}, errs.WrapWithDetail(errs.ErrNotSupported, "gw", "stream_sign", "stream_signer_unavailable", "本机网关流签发器未启用", nil)
	}
	rawSess, ok := s.shareSessions.Load(strings.TrimSpace(sessionID))
	if !ok {
		return resolvedStreamTarget{}, errs.WrapWithDetail(errs.ErrNotFound, "share", "external_bridge", "session_expired", "分享解析会话已过期，请重新解析链接", nil)
	}
	cs := rawSess.(*cachedShareSession)
	node, exists := cs.NodeMap[strings.TrimSpace(fid)]
	if !exists {
		return resolvedStreamTarget{}, errs.WrapWithDetail(errs.ErrNotFound, "share", "external_bridge", "node_not_found", "未找到目标分享文件节点", nil)
	}
	if node.IsDir {
		return resolvedStreamTarget{}, errs.WrapWithDetail(errs.ErrNotSupported, "share", "external_bridge", "is_dir", "文件夹暂不支持直接推送或播放，请进入后选择具体文件", nil)
	}

	accID := strings.TrimSpace(accountID)
	if accID == "" {
		accID = cs.AccountID
	}
	if _, err := s.extractOwnShareCookie(ctx, accID, cs.Provider); err != nil {
		return resolvedStreamTarget{}, err
	}

	vfsMountPath := "/share-" + sanitizeMountSlug(cs.ShareID)
	alreadyMounted := false
	for _, b := range s.cfg.VFS.ListMounts() {
		if b.Mount.VFSPath == vfsMountPath {
			alreadyMounted = true
			break
		}
	}
	if !alreadyMounted {
		meta := share.TempShareMountMeta{
			ID:        "shmnt-" + sanitizeMountSlug(cs.ShareID),
			AccountID: accID,
			Provider:  cs.Provider,
			ShareID:   cs.ShareID,
			CleanURL:  cs.CleanURL,
			Passcode:  cs.Passcode,
			Title:     cs.Title,
			VFSPath:   vfsMountPath,
			CreatedAt: time.Now().Unix(),
			ExpiresAt: time.Now().Add(share.DefaultTempMountTTL).Unix(),
		}
		if err := s.activateTempShareMount(ctx, meta); err != nil {
			return resolvedStreamTarget{}, err
		}
		_ = s.upsertTempShareMountMeta(ctx, meta)
	}

	relPath := cs.PathMap[node.FID]
	if relPath == "" {
		relPath = "/" + node.Name
	}
	fullVFSPath := stdpath.Join(vfsMountPath, strings.TrimPrefix(relPath, "/"))
	return resolvedStreamTarget{
		streamURL: s.cfg.StreamSigner.SignStreamURL(fullVFSPath, defaultExternalStreamTTL),
		fileName:  node.Name,
	}, nil
}

func (s *Server) computePartStreamHMAC(expStr, taskID string) string {
	mac := hmac.New(sha256.New, s.partStreamKey)
	_, _ = mac.Write([]byte(expStr + "\n" + taskID))
	return hex.EncodeToString(mac.Sum(nil))
}

func resolvePlayableLocalFilePath(task store.XferTask) (string, error) {
	var candidates []string
	if task.Status == "done" {
		candidates = []string{task.LocalPath, task.LocalPath + ".part"}
	} else {
		candidates = []string{task.LocalPath + ".part", task.LocalPath}
	}
	for _, p := range candidates {
		if strings.TrimSpace(p) == "" {
			continue
		}
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, nil
		}
	}
	return "", errs.WrapWithDetail(errs.ErrNotFound, "xfer", "part_stream", "file_missing", "本地媒体或临时缓存文件尚未创建", nil)
}

func (s *Server) checkTaskPlayable(task store.XferTask) bool {
	if task.Direction != "download" {
		return false
	}
	if task.Status == "done" {
		return true
	}
	if s.cfg.Xfer == nil {
		return false
	}
	return s.cfg.Xfer.TaskTelemetry(task.ID, task.DoneBytes, task.TotalBytes).Playable
}

func (s *Server) resolvePlayableTaskStreamTarget(ctx context.Context, taskID string) (resolvedStreamTarget, error) {
	if s.cfg.Store == nil {
		return resolvedStreamTarget{}, errs.WrapWithDetail(errs.ErrNotSupported, "store", "part_stream", "store_unavailable", "任务存储未初始化", nil)
	}
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return resolvedStreamTarget{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "part_stream", "missing_task_id", "缺少传输任务 ID", nil)
	}
	task, err := s.cfg.Store.GetXferTask(ctx, tid)
	if err != nil {
		return resolvedStreamTarget{}, err
	}
	if task.Direction != "download" {
		return resolvedStreamTarget{}, errs.WrapWithDetail(errs.ErrNotSupported, "xfer", "part_stream", "not_download", "仅下载任务支持边下边播流式读取", nil)
	}
	if !s.checkTaskPlayable(task) {
		return resolvedStreamTarget{}, errs.WrapWithDetail(errs.ErrConflict, "xfer", "part_stream", "not_playable", "该下载任务尚未达到边下边播就绪状态，请稍候", nil)
	}
	if _, err := resolvePlayableLocalFilePath(task); err != nil {
		return resolvedStreamTarget{}, err
	}

	fileName := filepath.Base(task.LocalPath)
	if fileName == "" || fileName == "." {
		fileName = "media.bin"
	}
	expStr := strconv.FormatInt(time.Now().Add(defaultExternalStreamTTL).Unix(), 10)
	sig := s.computePartStreamHMAC(expStr, task.ID)
	streamURL := fmt.Sprintf("%s/__part_stream/%s/%s/%s/%s",
		s.BaseURL(),
		expStr,
		sig,
		url.PathEscape(task.ID),
		url.PathEscape(fileName),
	)
	return resolvedStreamTarget{
		streamURL: streamURL,
		fileName:  fileName,
	}, nil
}

func (s *Server) handleSignedPartStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	trimmed := strings.TrimPrefix(r.URL.Path, "/__part_stream/")
	parts := strings.SplitN(trimmed, "/", 4)
	if len(parts) < 3 {
		http.Error(w, "Bad Stream URL", http.StatusBadRequest)
		return
	}
	expStr, sigHex, rawTaskID := parts[0], parts[1], parts[2]
	taskID, unescErr := url.PathUnescape(rawTaskID)
	if unescErr != nil || strings.TrimSpace(taskID) == "" {
		http.Error(w, "Bad Task ID", http.StatusBadRequest)
		return
	}
	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > expUnix {
		http.Error(w, "Stream Link Expired", http.StatusForbidden)
		return
	}
	expectedSig := s.computePartStreamHMAC(expStr, taskID)
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(sigHex)), []byte(expectedSig)) != 1 {
		http.Error(w, "Invalid Stream Signature", http.StatusForbidden)
		return
	}

	if s.cfg.Store == nil {
		http.Error(w, "Store Unavailable", http.StatusServiceUnavailable)
		return
	}
	task, err := s.cfg.Store.GetXferTask(r.Context(), taskID)
	if err != nil {
		http.Error(w, "Task Not Found", http.StatusNotFound)
		return
	}
	if !s.checkTaskPlayable(task) {
		http.Error(w, "Task Not Playable Yet", http.StatusConflict)
		return
	}
	localPath, err := resolvePlayableLocalFilePath(task)
	if err != nil {
		http.Error(w, "Stream File Not Found", http.StatusNotFound)
		return
	}

	f, err := os.Open(localPath)
	if err != nil {
		http.Error(w, "Open Stream File Failed", http.StatusInternalServerError)
		return
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		http.Error(w, "Stat Stream File Failed", http.StatusInternalServerError)
		return
	}

	fileName := filepath.Base(task.LocalPath)
	if ct := mime.TypeByExtension(filepath.Ext(fileName)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Accept-Ranges", "bytes")
	http.ServeContent(w, r, fileName, fi.ModTime(), f)
}

func externalBridgeHTTPStatus(err error) int {
	var re *errs.RockError
	if errors.As(err, &re) {
		switch re.Code {
		case "not_playable":
			return http.StatusConflict
		case "invalid_path", "root_path", "is_dir", "missing_task_id", "not_download", "invalid_endpoint":
			return http.StatusBadRequest
		}
	}
	return errs.HTTPStatus(err)
}

func (s *Server) handlePushExternalRPC(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	var req struct {
		VFSPath        string   `json:"vfs_path"`
		VFSPaths       []string `json:"vfs_paths"`
		ShareSessionID string   `json:"share_session_id"`
		ShareAccountID string   `json:"share_account_id"`
		ShareFID       string   `json:"share_fid"`
		Dir            string   `json:"dir"`
		Out            string   `json:"out"`
		RPCEndpoint    string   `json:"rpc_endpoint"`
		RPCSecret      string   `json:"rpc_secret"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}

	ep, sec, defaultDir, err := s.resolveEffectiveRPCAuth(ctx, req.RPCEndpoint, req.RPCSecret)
	if err != nil {
		writeJSONError(w, externalBridgeHTTPStatus(err), err.Error())
		return
	}
	saveDir := strings.TrimSpace(req.Dir)
	if saveDir == "" {
		saveDir = defaultDir
	}

	var targets []resolvedStreamTarget
	if strings.TrimSpace(req.ShareSessionID) != "" && strings.TrimSpace(req.ShareFID) != "" {
		t, resErr := s.resolveShareNodeStreamTarget(ctx, req.ShareSessionID, req.ShareAccountID, req.ShareFID)
		if resErr != nil {
			writeJSONError(w, externalBridgeHTTPStatus(resErr), resErr.Error())
			return
		}
		targets = append(targets, t)
	} else {
		var paths []string
		if strings.TrimSpace(req.VFSPath) != "" {
			paths = append(paths, req.VFSPath)
		}
		paths = append(paths, req.VFSPaths...)
		seen := make(map[string]struct{}, len(paths))
		for _, p := range paths {
			clean := strings.TrimSpace(p)
			if clean == "" {
				continue
			}
			if _, ok := seen[clean]; ok {
				continue
			}
			seen[clean] = struct{}{}
			t, resErr := s.resolveVFSStreamTarget(ctx, clean)
			if resErr != nil {
				writeJSONError(w, externalBridgeHTTPStatus(resErr), resErr.Error())
				return
			}
			targets = append(targets, t)
		}
	}

	if len(targets) == 0 {
		writeJSONError(w, http.StatusBadRequest, "请指定至少一个待推送的云端文件或分享文件")
		return
	}
	if len(targets) == 1 && strings.TrimSpace(req.Out) != "" {
		customOut := filepath.Base(strings.TrimSpace(req.Out))
		if customOut != "" && customOut != "." && customOut != string(filepath.Separator) {
			targets[0].fileName = customOut
		}
	}

	type pushedItem struct {
		FileName  string `json:"file_name"`
		StreamURL string `json:"stream_url"`
		GID       string `json:"gid"`
	}
	items := make([]pushedItem, 0, len(targets))
	for _, tgt := range targets {
		opts := map[string]any{
			"out": tgt.fileName,
		}
		if saveDir != "" {
			opts["dir"] = saveDir
		}
		rawRes, rpcErr := callAria2RPC(ctx, ep, sec, "aria2.addUri", []any{
			[]string{tgt.streamURL},
			opts,
		})
		s.RecordAuditEvent("", "external", "push_rpc", tgt.fileName, time.Since(start), rpcErr, ep)
		if rpcErr != nil {
			writeJSONError(w, errs.HTTPStatus(rpcErr), sanitizeRPCMessage(rpcErr.Error(), sec))
			return
		}
		var gid string
		_ = json.Unmarshal(rawRes, &gid)
		items = append(items, pushedItem{
			FileName:  tgt.fileName,
			StreamURL: tgt.streamURL,
			GID:       gid,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"pushed_count": len(items),
		"endpoint":     ep,
		"items":        items,
	})
}

func (s *Server) handleOpenExternalPlayer(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	var req struct {
		VFSPath        string `json:"vfs_path"`
		XferTaskID     string `json:"xfer_task_id"`
		ShareSessionID string `json:"share_session_id"`
		ShareAccountID string `json:"share_account_id"`
		ShareFID       string `json:"share_fid"`
		PlayerPath     string `json:"player_path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}

	var (
		tgt resolvedStreamTarget
		err error
	)
	switch {
	case strings.TrimSpace(req.XferTaskID) != "":
		tgt, err = s.resolvePlayableTaskStreamTarget(ctx, req.XferTaskID)
	case strings.TrimSpace(req.ShareSessionID) != "" && strings.TrimSpace(req.ShareFID) != "":
		tgt, err = s.resolveShareNodeStreamTarget(ctx, req.ShareSessionID, req.ShareAccountID, req.ShareFID)
	case strings.TrimSpace(req.VFSPath) != "":
		tgt, err = s.resolveVFSStreamTarget(ctx, req.VFSPath)
	default:
		writeJSONError(w, http.StatusBadRequest, "请指定待播放的云端文件、分享条目或传输任务")
		return
	}
	if err != nil {
		writeJSONError(w, externalBridgeHTTPStatus(err), err.Error())
		return
	}

	if runtime.GOOS == "android" {
		s.RecordAuditEvent("", "external", "open_player", tgt.fileName, time.Since(start), nil, "android_stream_url")
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"mode":       "stream_url",
			"launched":   false,
			"stream_url": tgt.streamURL,
			"file_name":  tgt.fileName,
			"message":    "已签发本机免密流地址，请在移动设备播放器中打开",
		})
		return
	}

	playerExe := strings.TrimSpace(req.PlayerPath)
	if playerExe != "" {
		validated, valErr := validateOptionalPlayerPath(playerExe)
		if valErr != nil {
			writeJSONError(w, http.StatusBadRequest, valErr.Error())
			return
		}
		playerExe = validated
	}
	if playerExe == "" {
		env, _ := s.loadExternalBridgeEnvelope(ctx)
		if strings.TrimSpace(env.PlayerPath) != "" {
			if validated, valErr := validateOptionalPlayerPath(env.PlayerPath); valErr == nil {
				playerExe = validated
			}
		}
	}
	if playerExe == "" {
		detected := detectLocalPlayers()
		if len(detected) > 0 {
			playerExe = detected[0].Path
		}
	}

	if playerExe == "" {
		s.RecordAuditEvent("", "external", "open_player", tgt.fileName, time.Since(start), nil, "no_desktop_player_found")
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"mode":       "stream_url",
			"launched":   false,
			"stream_url": tgt.streamURL,
			"file_name":  tgt.fileName,
			"message":    "未检测到本机 PotPlayer / VLC / MPV，已签发 6 小时本机免密流地址",
		})
		return
	}

	launchFn := s.cfg.LaunchPlayerFn
	if launchFn == nil {
		launchFn = defaultLaunchPlayer
	}
	if launchErr := launchFn(playerExe, tgt.streamURL); launchErr != nil {
		s.RecordAuditEvent("", "external", "open_player", tgt.fileName, time.Since(start), launchErr, playerExe)
		writeJSONError(w, http.StatusInternalServerError, "唤起外部播放器失败: "+launchErr.Error())
		return
	}

	s.RecordAuditEvent("", "external", "open_player", tgt.fileName, time.Since(start), nil, filepath.Base(playerExe))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"mode":        "desktop_exec",
		"launched":    true,
		"player_path": playerExe,
		"stream_url":  tgt.streamURL,
		"file_name":   tgt.fileName,
		"message":     "已调用 " + filepath.Base(playerExe) + " 播放「" + tgt.fileName + "」",
	})
}

func defaultLaunchPlayer(playerExe, streamURL string) error {
	// 严格使用直接参数传值拉起可执行文件，禁止经过任何 shell 字符串拼接。
	return exec.Command(playerExe, streamURL).Start()
}

func detectLocalPlayers() []DetectedPlayer {
	if runtime.GOOS == "android" {
		return nil
	}
	var candidates []struct {
		id    string
		name  string
		paths []string
	}
	if runtime.GOOS == "windows" {
		pf := os.Getenv("ProgramFiles")
		pf86 := os.Getenv("ProgramFiles(x86)")
		localApp := os.Getenv("LOCALAPPDATA")
		candidates = []struct {
			id    string
			name  string
			paths []string
		}{
			{
				id:   "potplayer",
				name: "PotPlayer",
				paths: []string{
					"PotPlayerMini64.exe",
					"PotPlayerMini.exe",
					filepath.Join(pf, "DAUM", "PotPlayer", "PotPlayerMini64.exe"),
					filepath.Join(pf, "DAUM", "PotPlayer", "PotPlayerMini.exe"),
					filepath.Join(pf86, "DAUM", "PotPlayer", "PotPlayerMini.exe"),
					filepath.Join(localApp, "Programs", "PotPlayer", "PotPlayerMini64.exe"),
				},
			},
			{
				id:   "vlc",
				name: "VLC media player",
				paths: []string{
					"vlc.exe",
					filepath.Join(pf, "VideoLAN", "VLC", "vlc.exe"),
					filepath.Join(pf86, "VideoLAN", "VLC", "vlc.exe"),
				},
			},
			{
				id:   "mpv",
				name: "mpv",
				paths: []string{
					"mpv.exe",
					filepath.Join(pf, "mpv", "mpv.exe"),
					filepath.Join(localApp, "Programs", "mpv", "mpv.exe"),
				},
			},
		}
	} else {
		candidates = []struct {
			id    string
			name  string
			paths []string
		}{
			{id: "mpv", name: "mpv", paths: []string{"mpv", "/usr/bin/mpv", "/usr/local/bin/mpv"}},
			{id: "vlc", name: "VLC media player", paths: []string{"vlc", "/usr/bin/vlc", "/usr/local/bin/vlc"}},
		}
	}

	var found []DetectedPlayer
	seenPath := make(map[string]struct{})
	for _, cand := range candidates {
		for _, p := range cand.paths {
			if strings.TrimSpace(p) == "" {
				continue
			}
			var resolved string
			if filepath.IsAbs(p) {
				if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
					resolved = filepath.Clean(p)
				}
			} else if lp, err := exec.LookPath(p); err == nil {
				resolved = filepath.Clean(lp)
			}
			if resolved == "" {
				continue
			}
			key := strings.ToLower(resolved)
			if _, dup := seenPath[key]; dup {
				continue
			}
			seenPath[key] = struct{}{}
			found = append(found, DetectedPlayer{
				ID:   cand.id,
				Name: cand.name,
				Path: resolved,
			})
			break
		}
	}
	return found
}
