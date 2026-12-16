package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	stdpath "path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

// ConsoleStatusDTO 描述无头 Web 控制台运行态、监听边界与有效外链计数（对齐 ui/src/api/p6.ts）。
type ConsoleStatusDTO struct {
	Headless          bool     `json:"headless"`
	WebConsoleEnabled bool     `json:"web_console_enabled"`
	APIAddr           string   `json:"api_addr"`
	GatewayAddr       string   `json:"gateway_addr"`
	AllowedHosts      []string `json:"allowed_hosts"`
	TrustedProxies    []string `json:"trusted_proxies"`
	ActiveShares      int      `json:"active_shares"`
}

func (s *Server) consoleNowUnix() int64 {
	if s.webConsole != nil && s.webConsole.nowFn != nil {
		return s.webConsole.nowFn().Unix()
	}
	return time.Now().Unix()
}

func (s *Server) handleGetConsoleStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	activeShares := 0
	if s.cfg.Store != nil {
		if cnt, err := s.cfg.Store.CountActiveConsoleShareLinks(ctx, s.consoleNowUnix()); err == nil {
			activeShares = cnt
		}
	}

	gatewayAddr := ""
	if s.webConsole != nil && s.webConsole.gatewayAddr != "" {
		gatewayAddr = s.webConsole.gatewayAddr
	} else if s.cfg.Gateway != nil {
		gatewayAddr = s.cfg.Gateway.Addr()
	}

	allowedHosts := make([]string, 0)
	trustedProxies := make([]string, 0)
	headless := false
	if s.webConsole != nil {
		headless = s.webConsole.headless
		if len(s.webConsole.allowedHostsRaw) > 0 {
			allowedHosts = append(allowedHosts, s.webConsole.allowedHostsRaw...)
		}
		if len(s.webConsole.trustedRaw) > 0 {
			trustedProxies = append(trustedProxies, s.webConsole.trustedRaw...)
		}
	}

	writeJSON(w, http.StatusOK, ConsoleStatusDTO{
		Headless:          headless,
		WebConsoleEnabled: s.webConsoleEnabled(),
		APIAddr:           s.Addr(),
		GatewayAddr:       gatewayAddr,
		AllowedHosts:      allowedHosts,
		TrustedProxies:    trustedProxies,
		ActiveShares:      activeShares,
	})
}

func (s *Server) handleListConsoleShares(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "数据库存储尚未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	shares, err := s.cfg.Store.ListConsoleShareLinks(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if shares == nil {
		shares = make([]store.ConsoleShareLink, 0)
	}
	writeJSON(w, http.StatusOK, map[string]any{"shares": shares})
}

func (s *Server) handleCreateConsoleShare(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储或虚拟文件系统尚未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer cancel()

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 16*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取分享创建请求失败")
		return
	}
	defer vault.WipeBytes(rawBody)

	var req struct {
		AccountID    string  `json:"account_id"`
		VFSPath      string  `json:"vfs_path"`
		Title        string  `json:"title"`
		PassCode     string  `json:"pass_code"`
		ExpiresHours float64 `json:"expires_hours"`
		MaxDownloads int     `json:"max_downloads"`
	}
	if err := json.Unmarshal(rawBody, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "创建只读外链参数格式非法")
		return
	}

	passBytes := []byte(strings.TrimSpace(req.PassCode))
	defer vault.WipeBytes(passBytes)

	accID := strings.TrimSpace(req.AccountID)
	if accID == "" || strings.ContainsAny(accID, `/\`) {
		writeJSONError(w, http.StatusBadRequest, "目标网盘账号标识非法")
		return
	}
	if _, accErr := s.cfg.Store.GetAccount(ctx, accID); accErr != nil {
		writeJSONError(w, errs.HTTPStatus(accErr), "目标网盘账号不存在")
		return
	}

	cleanVFS, pathErr := sanitizeConsoleCreateVFSPath(req.VFSPath)
	if pathErr != nil {
		writeJSONError(w, http.StatusBadRequest, pathErr.Error())
		return
	}
	if req.MaxDownloads < 0 {
		writeJSONError(w, http.StatusBadRequest, "下载次数上限不能为负数")
		return
	}
	if req.ExpiresHours < 0 || math.IsNaN(req.ExpiresHours) || math.IsInf(req.ExpiresHours, 0) {
		writeJSONError(w, http.StatusBadRequest, "有效期小时数非法")
		return
	}
	if utf8.RuneCount(passBytes) > 128 {
		writeJSONError(w, http.StatusBadRequest, "提取码长度不能超过 128 个字符")
		return
	}

	if binding, _, resErr := s.cfg.VFS.Resolve(cleanVFS); resErr == nil {
		if binding.Mount.AccountID != "" && binding.Mount.AccountID != accID {
			writeJSONError(w, http.StatusBadRequest, "目标路径所属账号与 account_id 不匹配")
			return
		}
	}

	if s.cfg.VFS.IsEncryptedPath(cleanVFS) || s.isPathCryptConfiguredInStore(ctx, cleanVFS) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "安全拦截：禁止为私密保险箱（Crypt）加密路径创建只读分享外链",
			"code":  "crypt_share_forbidden",
		})
		return
	}

	ent, statErr := s.cfg.VFS.Stat(ctx, cleanVFS)
	if statErr != nil {
		writeJSONError(w, errs.HTTPStatus(statErr), statErr.Error())
		return
	}

	shareKey, err := randomHex(24)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "生成只读分享密钥失败")
		return
	}
	sum := sha256.Sum256([]byte(shareKey))
	keyHash := hex.EncodeToString(sum[:])

	hasPass := false
	passHash := ""
	if len(passBytes) > 0 {
		hashed, hashErr := hashPassphraseArgon2id(passBytes)
		if hashErr != nil {
			writeJSONError(w, http.StatusInternalServerError, "派生提取码哈希失败")
			return
		}
		hasPass = true
		passHash = hashed
	}

	nowUnix := s.consoleNowUnix()
	var expiresAt int64
	if req.ExpiresHours > 0 {
		sec := int64(math.Round(req.ExpiresHours * 3600))
		if sec <= 0 {
			sec = 1
		}
		expiresAt = nowUnix + sec
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = strings.TrimSpace(ent.Name)
		if title == "" {
			title = stdpath.Base(cleanVFS)
		}
	}

	saved, err := s.cfg.Store.SaveConsoleShareLink(ctx, store.ConsoleShareLink{
		ShareKeyHash: keyHash,
		AccountID:    accID,
		VFSPath:      cleanVFS,
		Title:        title,
		IsDir:        ent.IsDir,
		HasPass:      hasPass,
		PassHash:     passHash,
		ExpiresAt:    expiresAt,
		MaxDownloads: req.MaxDownloads,
		Enabled:      true,
		CreatedAt:    nowUnix,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"share":     saved,
		"share_key": shareKey,
		"share_url": "/share/" + shareKey,
	})
}

func sanitizeConsoleCreateVFSPath(raw string) (string, error) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if s == "" || strings.ContainsRune(s, 0) {
		return "", errors.New("分享路径不能为空或包含非法空字符")
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return "", errors.New("禁止分享路径包含越界段 (..)")
		}
	}
	clean := stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
	if clean == "" || clean == "/" || clean == "." {
		return "", errors.New("禁止直接分享虚拟根目录，请选择具体网盘目录或文件")
	}
	return clean, nil
}

func (s *Server) handleDeleteConsoleShare(w http.ResponseWriter, r *http.Request, id string) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "数据库存储尚未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	if err := s.cfg.Store.DeleteConsoleShareLink(ctx, id); err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "分享外链不存在")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
