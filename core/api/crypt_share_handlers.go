package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	stdpath "path"
	"path/filepath"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/share"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	prefCryptMountPrefix   = "crypt.mount."
	prefShareDirectOptIn   = "share.direct_link_opt_in"
	prefShareTempMountList = "share.temp_mounts"
)

type cryptMountEnvelope struct {
	Enabled      bool   `json:"enabled"`
	EncryptNames bool   `json:"encrypt_names"`
	ScopePrefix  string `json:"scope_prefix,omitempty"`
	SaltB64      string `json:"salt_b64"`
	CipherB64    string `json:"cipher_b64"`
	NonceB64     string `json:"nonce_b64"`
	UpdatedAt    int64  `json:"updated_at"`
}

type apiStatusError struct {
	status int
	msg    string
}

func (e *apiStatusError) Error() string { return e.msg }

func writeAPIStatusError(w http.ResponseWriter, err error) {
	var se *apiStatusError
	if errors.As(err, &se) {
		writeJSONError(w, se.status, se.msg)
		return
	}
	writeJSONError(w, errs.HTTPStatus(err), err.Error())
}

type cachedShareSession struct {
	Provider  string
	AccountID string
	ShareID   string
	CleanURL  string
	Passcode  string
	SToken    string
	Title     string
	Author    string
	NodeMap   map[string]share.ShareNode // fid -> ShareNode
	PathMap   map[string]string          // fid -> relPath inside share
	ExpiresAt time.Time
}

func (s *Server) shareClient() *share.QuarkUCShareClient {
	if s.cfg.ShareEndpoints != nil {
		return share.NewQuarkUCShareClient(*s.cfg.ShareEndpoints)
	}
	return share.NewQuarkUCShareClient(share.Endpoints{})
}

func (s *Server) loadCryptMountEnvelope(ctx context.Context, mountID string) (cryptMountEnvelope, bool) {
	if s.cfg.Store == nil || strings.TrimSpace(mountID) == "" {
		return cryptMountEnvelope{}, false
	}
	raw, err := s.cfg.Store.GetPref(ctx, prefCryptMountPrefix+mountID)
	if err != nil || strings.TrimSpace(raw) == "" {
		return cryptMountEnvelope{}, false
	}
	var env cryptMountEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return cryptMountEnvelope{}, false
	}
	return env, true
}

func (s *Server) maybeWrapCryptDriver(ctx context.Context, mountID string, baseDrv driver.FSDriver) (driver.FSDriver, error) {
	env, ok := s.loadCryptMountEnvelope(ctx, mountID)
	if !ok || !env.Enabled {
		return baseDrv, nil
	}
	if s.cfg.Vault == nil {
		return nil, errs.WrapWithDetail(errs.ErrPermission, "crypt", "wrap", "vault_unavailable", "保险箱未初始化，无法解封加密挂载密钥", nil)
	}
	salt, err := base64.RawStdEncoding.DecodeString(env.SaltB64)
	if err != nil {
		return nil, err
	}
	cipherBytes, err := base64.RawStdEncoding.DecodeString(env.CipherB64)
	if err != nil {
		return nil, err
	}
	nonceBytes, err := base64.RawStdEncoding.DecodeString(env.NonceB64)
	if err != nil {
		return nil, err
	}
	plainPass, err := s.cfg.Vault.OpenCredential("crypt:"+mountID, cipherBytes, nonceBytes)
	if err != nil {
		return nil, errs.WrapWithDetail(errs.ErrPermission, "crypt", "open_key", "decrypt_failed", "解封加密挂载密钥失败", err)
	}
	defer vault.WipeBytes(plainPass)

	var kdf vfs.CryptKDFParams
	if s.cfg.CryptKDF != nil {
		kdf = *s.cfg.CryptKDF
	}
	return vfs.NewCryptDriver(baseDrv, vfs.CryptOptions{
		Passphrase:   string(plainPass),
		Salt:         salt,
		EncryptNames: env.EncryptNames,
		ScopePrefix:  env.ScopePrefix,
		KDF:          kdf,
	})
}

func (s *Server) isMountActiveInPlatform(m store.Mount) bool {
	if s.cfg.Platform == nil {
		return false
	}
	for _, am := range s.cfg.Platform.ListActiveMounts() {
		if (m.ID != "" && am.MountID == m.ID) ||
			(m.VFSPath != "" && am.VFSPath == m.VFSPath) ||
			(m.Letter != "" && strings.EqualFold(am.Letter, m.Letter)) {
			return true
		}
	}
	return false
}

func (s *Server) isMountActiveInVFS(vfsPath string) bool {
	if s.cfg.VFS == nil {
		return false
	}
	for _, b := range s.cfg.VFS.ListMounts() {
		if b.Mount.VFSPath == vfsPath {
			return true
		}
	}
	return false
}

func (s *Server) reloadMountBindingIfActive(ctx context.Context, m store.Mount) error {
	wasPlatform := s.isMountActiveInPlatform(m)
	wasVFS := s.isMountActiveInVFS(m.VFSPath)
	if !wasPlatform && !wasVFS {
		return nil
	}
	if wasPlatform && s.cfg.Platform != nil && m.Letter != "" {
		_ = s.cfg.Platform.Unmount(ctx, m.Letter)
	}
	if s.cfg.VFS != nil {
		s.cfg.VFS.Unmount(m.VFSPath)
	}
	if wasPlatform {
		return s.ActivateMount(ctx, m)
	}
	return s.activateVFSOnly(ctx, m)
}

func (s *Server) applyMountCryptConfig(
	ctx context.Context,
	m store.Mount,
	enabled bool,
	encryptNames bool,
	scopePrefix *string,
	passphrase string,
	reloadVFS bool,
) (cryptMountEnvelope, error) {
	if s.cfg.Store == nil || s.cfg.Vault == nil {
		return cryptMountEnvelope{}, &apiStatusError{http.StatusServiceUnavailable, "存储或保险箱服务不可用"}
	}
	prev, hasPrev := s.loadCryptMountEnvelope(ctx, m.ID)

	resolvedScope := ""
	if scopePrefix != nil {
		normScope, err := vfs.NormalizeCryptScopePrefix(*scopePrefix)
		if err != nil {
			return cryptMountEnvelope{}, &apiStatusError{http.StatusBadRequest, err.Error()}
		}
		resolvedScope = normScope
	} else if hasPrev {
		resolvedScope = prev.ScopePrefix
	}

	var env cryptMountEnvelope
	env.Enabled = enabled
	env.EncryptNames = encryptNames
	env.ScopePrefix = resolvedScope
	env.UpdatedAt = time.Now().Unix()

	if hasPrev && prev.SaltB64 != "" {
		env.SaltB64 = prev.SaltB64
	} else {
		salt, err := vfs.GenerateCryptSalt()
		if err != nil {
			return cryptMountEnvelope{}, &apiStatusError{http.StatusInternalServerError, err.Error()}
		}
		env.SaltB64 = base64.RawStdEncoding.EncodeToString(salt)
	}

	if enabled {
		pass := strings.TrimSpace(passphrase)
		if pass == "" {
			if hasPrev && prev.CipherB64 != "" && prev.NonceB64 != "" {
				env.CipherB64 = prev.CipherB64
				env.NonceB64 = prev.NonceB64
			} else {
				return cryptMountEnvelope{}, &apiStatusError{http.StatusBadRequest, "首次开启透明加密视图必须设置至少 6 位加密口令"}
			}
		} else {
			if len(pass) < 6 {
				return cryptMountEnvelope{}, &apiStatusError{http.StatusBadRequest, "加密口令长度至少为 6 个字符"}
			}
			passBytes := []byte(pass)
			cipherBlob, nonce, err := s.cfg.Vault.SealCredential("crypt:"+m.ID, passBytes)
			vault.WipeBytes(passBytes)
			if err != nil {
				return cryptMountEnvelope{}, &apiStatusError{http.StatusInternalServerError, err.Error()}
			}
			env.CipherB64 = base64.RawStdEncoding.EncodeToString(cipherBlob)
			env.NonceB64 = base64.RawStdEncoding.EncodeToString(nonce)
		}
	} else if hasPrev {
		// 关闭透明加密视图时保留原盐与密文信封，便于后续无需重新初始化即可恢复同一加密目录视图。
		env.CipherB64 = prev.CipherB64
		env.NonceB64 = prev.NonceB64
	}

	rawJSON, err := json.Marshal(env)
	if err != nil {
		return cryptMountEnvelope{}, &apiStatusError{http.StatusInternalServerError, err.Error()}
	}
	if err := s.cfg.Store.SetPref(ctx, prefCryptMountPrefix+m.ID, string(rawJSON)); err != nil {
		return cryptMountEnvelope{}, &apiStatusError{http.StatusInternalServerError, err.Error()}
	}

	if reloadVFS {
		if err := s.reloadMountBindingIfActive(ctx, m); err != nil {
			return cryptMountEnvelope{}, &apiStatusError{http.StatusBadGateway, "更新加密配置成功，但热重载挂载失败: " + err.Error()}
		}
	}
	return env, nil
}

func (s *Server) handleConfigureMountCrypt(w http.ResponseWriter, r *http.Request, mntID string) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	if s.cfg.Store == nil || s.cfg.Vault == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储或保险箱服务不可用")
		return
	}
	m, err := s.cfg.Store.GetMount(ctx, mntID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), "目标挂载配置不存在")
		return
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, 8*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(bodyBytes)

	var req struct {
		Enabled      bool    `json:"enabled"`
		Passphrase   string  `json:"passphrase"`
		EncryptNames bool    `json:"encrypt_names"`
		ScopePrefix  *string `json:"scope_prefix"`
	}
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}

	env, err := s.applyMountCryptConfig(ctx, m, req.Enabled, req.EncryptNames, req.ScopePrefix, req.Passphrase, true)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"crypt_enabled":       env.Enabled,
		"crypt_encrypt_names": env.EncryptNames,
		"crypt_scope_prefix":  env.ScopePrefix,
	})
}

func (s *Server) isShareDirectLinkOptIn(ctx context.Context) bool {
	if s.cfg.Store == nil {
		return false
	}
	val, err := s.cfg.Store.GetPref(ctx, prefShareDirectOptIn)
	return err == nil && strings.TrimSpace(val) == "1"
}

func (s *Server) extractOwnShareCookie(ctx context.Context, accountID, expectedProvider string) (string, error) {
	if strings.TrimSpace(accountID) == "" {
		return "", errs.WrapWithDetail(errs.ErrNeedRelogin, expectedProvider, "share_auth", "missing_account_id", "请先选择一个本机已登录的"+expectedProvider+"账号", nil)
	}
	acc, err := s.cfg.Store.GetAccount(ctx, accountID)
	if err != nil {
		return "", err
	}
	if expectedProvider != "" && acc.Driver != expectedProvider {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, acc.Driver, "share_auth", "driver_mismatch", "所选账号类型与分享链接所属网盘不匹配，请选择"+expectedProvider+"账号", nil)
	}
	cred, err := s.cfg.Store.GetCredential(ctx, acc.ID)
	if err != nil {
		return "", err
	}
	plain, err := s.cfg.Vault.OpenCredential(acc.ID, cred.Cipher, cred.Nonce)
	if err != nil {
		return "", err
	}
	defer vault.WipeBytes(plain)

	var m map[string]any
	if err := json.Unmarshal(plain, &m); err != nil {
		return "", errs.Wrap(errs.ErrNeedRelogin, acc.Driver, "share_cookie_parse", err)
	}
	ck, _ := m["cookie"].(string)
	ck = strings.TrimSpace(ck)
	if ck == "" {
		return "", errs.WrapWithDetail(errs.ErrNeedRelogin, acc.Driver, "share_cookie_empty", "empty_cookie", "该账号缺少有效会话 Cookie，请重新扫码登录", nil)
	}
	return ck, nil
}

func (s *Server) loadAndSweepTempShareMounts(ctx context.Context) ([]share.TempShareMountMeta, error) {
	if s.cfg.Store == nil {
		return []share.TempShareMountMeta{}, nil
	}
	raw, err := s.cfg.Store.GetPref(ctx, prefShareTempMountList)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return []share.TempShareMountMeta{}, nil
		}
		return nil, err
	}
	var list []share.TempShareMountMeta
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &list)
	}

	now := time.Now()
	kept := make([]share.TempShareMountMeta, 0, len(list))
	changed := false
	for _, it := range list {
		if it.IsExpired(now) {
			changed = true
			if s.cfg.Platform != nil && it.Letter != "" {
				_ = s.cfg.Platform.Unmount(ctx, it.Letter)
			}
			if s.cfg.VFS != nil && it.VFSPath != "" {
				s.cfg.VFS.Unmount(it.VFSPath)
			}
			continue
		}
		kept = append(kept, it)
	}
	if changed {
		_ = s.saveTempShareMountList(ctx, kept)
	}
	return kept, nil
}

func (s *Server) saveTempShareMountList(ctx context.Context, list []share.TempShareMountMeta) error {
	if list == nil {
		list = []share.TempShareMountMeta{}
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return s.cfg.Store.SetPref(ctx, prefShareTempMountList, string(raw))
}

// RestoreTempShareMounts 在进程启动时自动清理超过 7 天的过期临时分享挂载，并重新激活未过期挂载。
func (s *Server) RestoreTempShareMounts(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	list, err := s.loadAndSweepTempShareMounts(ctx)
	if err != nil {
		return
	}
	for _, meta := range list {
		if ctx.Err() != nil {
			return
		}
		_ = s.activateTempShareMount(ctx, meta)
	}
}

func (s *Server) activateTempShareMount(ctx context.Context, meta share.TempShareMountMeta) error {
	if s.cfg.VFS == nil {
		return nil
	}
	shareDrv, err := share.NewShareFSDriver(share.ShareFSConfig{
		AccountID: meta.AccountID,
		Provider:  meta.Provider,
		ShareID:   meta.ShareID,
		Passcode:  meta.Passcode,
		Client:    s.shareClient(),
		CookieFn: func(callCtx context.Context) (string, error) {
			return s.extractOwnShareCookie(callCtx, meta.AccountID, meta.Provider)
		},
		OptInGateFn: func(callCtx context.Context) bool {
			return s.isShareDirectLinkOptIn(callCtx)
		},
	})
	if err != nil {
		return err
	}
	m := store.Mount{
		ID:        meta.ID,
		AccountID: meta.AccountID,
		VFSPath:   meta.VFSPath,
		Letter:    meta.Letter,
		Profile:   "transfer",
		ReadOnly:  true,
		LinkMode:  "proxy",
		CreatedAt: meta.CreatedAt,
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := s.cfg.VFS.Mount(m, shareDrv); err != nil {
		return err
	}
	if s.cfg.Platform != nil && s.cfg.Gateway != nil && meta.Letter != "" {
		if ctx.Err() != nil {
			s.cfg.VFS.Unmount(meta.VFSPath)
			return ctx.Err()
		}
		user, key := s.cfg.Gateway.Credentials()
		if _, err := s.cfg.Platform.Mount(ctx, platform.MountRequest{
			MountID:          meta.ID,
			Letter:           meta.Letter,
			GatewayURL:       s.cfg.Gateway.BaseURL(),
			VFSPath:          meta.VFSPath,
			Username:         user,
			AuthKey:          key,
			MountToken:       s.cfg.Gateway.MountToken(),
			ReadOnly:         true,
			PreferredBackend: platform.BackendAuto,
			VolumeName:       platform.SanitizeMountVolumeName(meta.Title, "RockPan-Share"),
			VFS:              s.cfg.VFS,
		}); err != nil {
			s.cfg.VFS.Unmount(meta.VFSPath)
			return err
		}
	}
	return nil
}

func (s *Server) handleGetShareSettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	mounts, _ := s.loadAndSweepTempShareMounts(ctx)
	activeVFS := make(map[string]bool)
	if s.cfg.VFS != nil {
		for _, b := range s.cfg.VFS.ListMounts() {
			activeVFS[b.Mount.VFSPath] = true
		}
	}
	type tempMountDTO struct {
		share.TempShareMountMeta
		Active bool `json:"active"`
	}
	dtos := make([]tempMountDTO, len(mounts))
	for i, m := range mounts {
		dtos[i] = tempMountDTO{
			TempShareMountMeta: m,
			Active:             activeVFS[m.VFSPath],
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"direct_link_opt_in": s.isShareDirectLinkOptIn(ctx),
		"temp_mounts":        dtos,
	})
}

func (s *Server) handleSaveShareSettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var req struct {
		DirectLinkOptIn bool `json:"direct_link_opt_in"`
		ConfirmToSRisk  bool `json:"confirm_tos_risk"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}
	if req.DirectLinkOptIn && !req.ConfirmToSRisk {
		writeJSONError(w, http.StatusBadRequest, "开启免转存直链必须显式确认已阅读服务条款风险提示")
		return
	}
	val := "0"
	if req.DirectLinkOptIn {
		val = "1"
	}
	if err := s.cfg.Store.SetPref(ctx, prefShareDirectOptIn, val); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"direct_link_opt_in": req.DirectLinkOptIn})
}

func (s *Server) handleDecodeShareQR(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	_, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	// 允许最多 10MiB 图片外加 256KiB multipart 边界头开销，全程纯内存流式读取不写临时盘。
	r.Body = http.MaxBytesReader(w, r.Body, share.MaxQRImageBytes+256*1024)

	var (
		imgReader        io.Reader
		explicitPasscode = strings.TrimSpace(r.URL.Query().Get("passcode"))
		contentType      = strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	)

	if strings.HasPrefix(contentType, "multipart/form-data") {
		mr, err := r.MultipartReader()
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "解析 multipart 二维码图片表单失败")
			return
		}
		var imgBytes []byte
		for partCount := 0; partCount < 8; partCount++ {
			part, pErr := mr.NextPart()
			if errors.Is(pErr, io.EOF) {
				break
			}
			if pErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(pErr, &maxBytesErr) {
					writeJSONError(w, http.StatusRequestEntityTooLarge, "二维码图片大小超过 10 MiB 安全上限")
					return
				}
				writeJSONError(w, http.StatusBadRequest, "读取上传的二维码图片分段失败")
				return
			}
			formName := strings.TrimSpace(part.FormName())
			if formName == "passcode" {
				pwBytes, _ := io.ReadAll(io.LimitReader(part, 64))
				if pw := strings.TrimSpace(string(pwBytes)); pw != "" {
					explicitPasscode = pw
				}
				_ = part.Close()
				continue
			}
			if imgBytes == nil && (formName == "file" || formName == "image" || part.FileName() != "") {
				data, rdErr := io.ReadAll(io.LimitReader(part, share.MaxQRImageBytes+1))
				_ = part.Close()
				if rdErr != nil {
					var maxBytesErr *http.MaxBytesError
					if errors.As(rdErr, &maxBytesErr) {
						writeJSONError(w, http.StatusRequestEntityTooLarge, "二维码图片大小超过 10 MiB 安全上限")
						return
					}
					writeJSONError(w, http.StatusBadRequest, "读取二维码图片内容失败")
					return
				}
				imgBytes = data
				continue
			}
			_ = part.Close()
		}
		if len(imgBytes) == 0 {
			writeJSONError(w, http.StatusBadRequest, "未在表单中找到有效的二维码图片字段 (file)")
			return
		}
		imgReader = bytes.NewReader(imgBytes)
	} else {
		imgReader = r.Body
	}

	decoded, err := share.DecodeShareQR(imgReader, explicitPasscode)
	s.RecordAuditEvent("", "share", "decode_qr", "/", time.Since(start), err, "")
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "二维码图片大小超过 10 MiB 安全上限")
			return
		}
		status := http.StatusBadRequest
		msg := err.Error()
		var re *errs.RockError
		if errors.As(err, &re) {
			if re.Message != "" {
				msg = re.Message
			}
			switch re.Code {
			case "image_too_large":
				status = http.StatusRequestEntityTooLarge
			case "qr_not_found", "no_url", "unknown_domain", "missing_share_id", "invalid_url":
				status = http.StatusUnprocessableEntity
			default:
				status = http.StatusBadRequest
			}
		} else if errors.Is(err, errs.ErrNotFound) {
			status = http.StatusUnprocessableEntity
		}
		writeJSONError(w, status, msg)
		return
	}

	writeJSON(w, http.StatusOK, decoded)
}

func (s *Server) handleParseShare(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	var req struct {
		SessionID string `json:"session_id"`
		RawText   string `json:"raw_text"`
		Passcode  string `json:"passcode"`
		AccountID string `json:"account_id"`
		ParentFID string `json:"parent_fid"`
		ParentDir string `json:"parent_dir"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}

	// 支持在已解析会话中下钻浏览子文件夹。
	if strings.TrimSpace(req.SessionID) != "" && strings.TrimSpace(req.ParentFID) != "" {
		rawSess, ok := s.shareSessions.Load(strings.TrimSpace(req.SessionID))
		if !ok {
			writeJSONError(w, http.StatusNotFound, "分享解析会话已过期，请重新解析链接")
			return
		}
		cs := rawSess.(*cachedShareSession)
		var cookieStr string
		if cs.AccountID != "" {
			cookieStr, _ = s.extractOwnShareCookie(ctx, cs.AccountID, cs.Provider)
		}
		entries, err := s.shareClient().ListDir(ctx, cs.Provider, cookieStr, cs.ShareID, cs.SToken, req.ParentFID)
		if err != nil {
			writeJSONError(w, errs.HTTPStatus(err), err.Error())
			return
		}
		baseDir := cleanVFSPathOrRoot(req.ParentDir)
		for _, n := range entries {
			cs.NodeMap[n.FID] = n
			cs.PathMap[n.FID] = stdpath.Join(baseDir, n.Name)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"supported":  true,
			"session_id": strings.TrimSpace(req.SessionID),
			"title":      cs.Title,
			"author":     cs.Author,
			"entries":    entries,
		})
		return
	}

	det, err := share.DetectShareLink(req.RawText, req.Passcode)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if !det.SupportsParse {
		writeJSON(w, http.StatusOK, map[string]any{
			"detected":  det,
			"supported": false,
			"entries":   []share.ShareNode{},
		})
		return
	}

	var cookieStr string
	if strings.TrimSpace(req.AccountID) != "" {
		ck, ckErr := s.extractOwnShareCookie(ctx, req.AccountID, det.Provider)
		if ckErr != nil {
			writeJSONError(w, errs.HTTPStatus(ckErr), ckErr.Error())
			return
		}
		cookieStr = ck
	}

	parsed, err := s.shareClient().ParseRoot(ctx, det.Provider, cookieStr, det.CleanURL, det.ShareID, det.Passcode)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	sidHex, _ := randomHex(10)
	sid := "shs-" + sidHex
	nodeMap := make(map[string]share.ShareNode, len(parsed.Entries))
	pathMap := make(map[string]string, len(parsed.Entries))
	for _, n := range parsed.Entries {
		nodeMap[n.FID] = n
		pathMap[n.FID] = "/" + n.Name
	}
	s.shareSessions.Store(sid, &cachedShareSession{
		Provider:  det.Provider,
		AccountID: strings.TrimSpace(req.AccountID),
		ShareID:   det.ShareID,
		CleanURL:  det.CleanURL,
		Passcode:  det.Passcode,
		SToken:    parsed.SToken,
		Title:     parsed.Title,
		Author:    parsed.Author,
		NodeMap:   nodeMap,
		PathMap:   pathMap,
		ExpiresAt: time.Now().Add(30 * time.Minute),
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"detected":   det,
		"supported":  true,
		"session_id": sid,
		"title":      parsed.Title,
		"author":     parsed.Author,
		"entries":    parsed.Entries,
	})
}

func (s *Server) handleSaveShareToCloud(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	var req struct {
		SessionID string   `json:"session_id"`
		AccountID string   `json:"account_id"`
		ToPdirFID string   `json:"to_pdir_fid"`
		FIDs      []string `json:"fids"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}
	rawSess, ok := s.shareSessions.Load(strings.TrimSpace(req.SessionID))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "分享解析会话已过期，请重新解析")
		return
	}
	cs := rawSess.(*cachedShareSession)
	accID := strings.TrimSpace(req.AccountID)
	if accID == "" {
		accID = cs.AccountID
	}
	cookieStr, err := s.extractOwnShareCookie(ctx, accID, cs.Provider)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	var nodes []share.ShareNode
	for _, fid := range req.FIDs {
		if n, exists := cs.NodeMap[fid]; exists {
			nodes = append(nodes, n)
		}
	}
	taskID, err := s.shareClient().SaveToCloud(ctx, cs.Provider, cookieStr, cs.ShareID, cs.SToken, req.ToPdirFID, nodes)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"task_id": taskID,
	})
}

func (s *Server) handleShareDirectLink(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	var req struct {
		SessionID        string `json:"session_id"`
		AccountID        string `json:"account_id"`
		FID              string `json:"fid"`
		EnqueueLocalPath string `json:"enqueue_local_path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}
	rawSess, ok := s.shareSessions.Load(strings.TrimSpace(req.SessionID))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "分享解析会话已过期，请重新解析")
		return
	}
	cs := rawSess.(*cachedShareSession)
	node, exists := cs.NodeMap[strings.TrimSpace(req.FID)]
	if !exists {
		writeJSONError(w, http.StatusNotFound, "未找到目标分享文件节点")
		return
	}
	accID := strings.TrimSpace(req.AccountID)
	if accID == "" {
		accID = cs.AccountID
	}
	cookieStr, err := s.extractOwnShareCookie(ctx, accID, cs.Provider)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	optIn := s.isShareDirectLinkOptIn(ctx)
	lk, err := s.shareClient().ResolveDirectLink(ctx, cs.Provider, cookieStr, cs.ShareID, cs.SToken, node, optIn)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	exp := share.FormatExportCommands(node.Name, lk)

	resp := map[string]any{
		"export": exp,
	}
	// 若指定了本地保存路径，自动确保该分享已挂入 VFS 并投递到 core/xfer 断点下载队列。
	if localDst := strings.TrimSpace(req.EnqueueLocalPath); localDst != "" && s.cfg.Xfer != nil && s.cfg.VFS != nil {
		vfsMountPath := "/share-" + sanitizeMountSlug(cs.ShareID)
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
		if err := s.activateTempShareMount(ctx, meta); err == nil {
			_ = s.upsertTempShareMountMeta(ctx, meta)
			relPath := cs.PathMap[node.FID]
			if relPath == "" {
				relPath = "/" + node.Name
			}
			xferTask, enqErr := s.cfg.Xfer.Enqueue(ctx, accID, "download", localDst, stdpath.Join(vfsMountPath, strings.TrimPrefix(relPath, "/")))
			if enqErr == nil {
				s.recordLastDownloadDir(ctx, filepath.Dir(localDst))
				resp["xfer_task"] = xferTask
			}
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCreateTempShareMount(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	var req struct {
		SessionID string `json:"session_id"`
		RawText   string `json:"raw_text"`
		Passcode  string `json:"passcode"`
		AccountID string `json:"account_id"`
		Letter    string `json:"letter"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}

	var provider, shareID, cleanURL, passcode, title string
	if strings.TrimSpace(req.SessionID) != "" {
		if rawSess, ok := s.shareSessions.Load(strings.TrimSpace(req.SessionID)); ok {
			cs := rawSess.(*cachedShareSession)
			provider = cs.Provider
			shareID = cs.ShareID
			cleanURL = cs.CleanURL
			passcode = cs.Passcode
			title = cs.Title
			if req.AccountID == "" {
				req.AccountID = cs.AccountID
			}
		}
	}
	if shareID == "" {
		det, err := share.DetectShareLink(req.RawText, req.Passcode)
		if err != nil {
			writeJSONError(w, errs.HTTPStatus(err), err.Error())
			return
		}
		if !det.SupportsTempMount {
			writeJSONError(w, http.StatusBadRequest, det.Notice)
			return
		}
		provider = det.Provider
		shareID = det.ShareID
		cleanURL = det.CleanURL
		passcode = det.Passcode
	}

	cookieStr, err := s.extractOwnShareCookie(ctx, req.AccountID, provider)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if title == "" {
		_, parsedTitle, _, tokErr := s.shareClient().ExchangeSToken(ctx, provider, shareID, passcode)
		if tokErr != nil {
			writeJSONError(w, errs.HTTPStatus(tokErr), tokErr.Error())
			return
		}
		title = parsedTitle
	}
	_ = cookieStr

	var normLetter string
	if strings.TrimSpace(req.Letter) != "" {
		l, lErr := platform.NormalizeDriveLetter(req.Letter)
		if lErr != nil {
			writeJSONError(w, http.StatusBadRequest, lErr.Error())
			return
		}
		normLetter = l
	}

	suf, _ := randomHex(3)
	slug := sanitizeMountSlug(shareID)
	now := time.Now()
	meta := share.TempShareMountMeta{
		ID:        "shmnt-" + suf,
		AccountID: strings.TrimSpace(req.AccountID),
		Provider:  provider,
		ShareID:   shareID,
		CleanURL:  cleanURL,
		Passcode:  passcode,
		Title:     title,
		VFSPath:   "/share-" + slug + "-" + suf,
		Letter:    normLetter,
		CreatedAt: now.Unix(),
		ExpiresAt: now.Add(share.DefaultTempMountTTL).Unix(),
	}

	if err := s.activateTempShareMount(ctx, meta); err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := s.upsertTempShareMountMeta(ctx, meta); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, meta)
}

func (s *Server) upsertTempShareMountMeta(ctx context.Context, meta share.TempShareMountMeta) error {
	list, _ := s.loadAndSweepTempShareMounts(ctx)
	replaced := false
	for i := range list {
		if list[i].ID == meta.ID || list[i].VFSPath == meta.VFSPath {
			list[i] = meta
			replaced = true
			break
		}
	}
	if !replaced {
		list = append(list, meta)
	}
	return s.saveTempShareMountList(ctx, list)
}

func (s *Server) handleDeleteTempShareMount(w http.ResponseWriter, r *http.Request, id string) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	list, err := s.loadAndSweepTempShareMounts(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	kept := make([]share.TempShareMountMeta, 0, len(list))
	found := false
	for _, it := range list {
		if it.ID == id {
			found = true
			if s.cfg.Platform != nil && it.Letter != "" {
				_ = s.cfg.Platform.Unmount(ctx, it.Letter)
			}
			if s.cfg.VFS != nil && it.VFSPath != "" {
				s.cfg.VFS.Unmount(it.VFSPath)
			}
			continue
		}
		kept = append(kept, it)
	}
	if !found {
		writeJSONError(w, http.StatusNotFound, "临时分享挂载不存在")
		return
	}
	if err := s.saveTempShareMountList(ctx, kept); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func sanitizeMountSlug(s string) string {
	var b strings.Builder
	for _, ch := range strings.ToLower(strings.TrimSpace(s)) {
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			b.WriteRune(ch)
		}
		if b.Len() >= 8 {
			break
		}
	}
	if b.Len() == 0 {
		return "link"
	}
	return b.String()
}

func cleanVFSPathOrRoot(p string) string {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if s == "" || s == "/" {
		return "/"
	}
	return stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
}
