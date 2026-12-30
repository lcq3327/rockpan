package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/mcp"
	"github.com/lcq3327/rockpan/core/version"
)

const (
	prefMCPSettings      = "mcp.settings.v1"
	vaultMCPCredAAD      = "mcp:auth"
	defaultMCPListenAddr = "127.0.0.1:8732"
	mcpMaxTextBytes      = 256 * 1024
	mcpKeyPrefix         = "rpmcp_"

	mcpModeReadOnly  = "read_only"
	mcpModeReadWrite = "read_write"
	mcpModeFull      = "full"

	mcpMaxLocalDirs   = 32
	mcpMaxDriveAllows = 64
)

// MCPRuntimeOverride 允许无头核心（rockpan-core）通过 CLI 参数或环境变量覆盖 MCP 运行配置。
// AuthKey 仅常驻内存，绝不以明文落盘。
type MCPRuntimeOverride struct {
	Enable   *bool
	Addr     string
	AllowLAN *bool
	Mode     string
	AuthKey  string
}

type mcpSettingsEnvelope struct {
	Enabled          bool     `json:"enabled"`
	ListenAddr       string   `json:"listen_addr"`
	AllowLAN         bool     `json:"allow_lan"`
	Mode             string   `json:"mode"`
	RestrictDrives   bool     `json:"restrict_drives"`
	AllowedDriveIDs  []string `json:"allowed_drive_ids"`
	AllowedLocalDirs []string `json:"allowed_local_dirs"`
	AuthCipherB64    string   `json:"auth_cipher_b64,omitempty"`
	AuthNonceB64     string   `json:"auth_nonce_b64,omitempty"`
	UpdatedAt        int64    `json:"updated_at"`
}

type mcpClientSnippetsDTO struct {
	StreamableHTTP string `json:"streamable_http"`
	ClaudeDesktop  string `json:"claude_desktop"`
	Cursor         string `json:"cursor"`
	StdioCommand   string `json:"stdio_command"`
}

// MCPSettingsDTO 为前端「AI / MCP 接入」设置面板提供完整状态与脱敏凭据模型。
type MCPSettingsDTO struct {
	Enabled          bool                 `json:"enabled"`
	Running          bool                 `json:"running"`
	ListenAddr       string               `json:"listen_addr"`
	ActualAddr       string               `json:"actual_addr"`
	EndpointURL      string               `json:"endpoint_url"`
	AllowLAN         bool                 `json:"allow_lan"`
	Mode             string               `json:"mode"`
	RestrictDrives   bool                 `json:"restrict_drives"`
	AllowedDriveIDs  []string             `json:"allowed_drive_ids"`
	AllowedLocalDirs []string             `json:"allowed_local_dirs"`
	AuthConfigured   bool                 `json:"auth_configured"`
	AuthKeyMasked    string               `json:"auth_key_masked"`
	AuthKey          string               `json:"auth_key,omitempty"`
	AuthFromEnv      bool                 `json:"auth_from_env"`
	ToolCount        int                  `json:"tool_count"`
	ResourceCount    int                  `json:"resource_count"`
	VaultLocked      bool                 `json:"vault_locked"`
	RequestCount     int64                `json:"request_count"`
	LastCallAt       int64                `json:"last_call_at"`
	LastTool         string               `json:"last_tool,omitempty"`
	ActiveSessions   int                  `json:"active_sessions"`
	LastError        string               `json:"last_error,omitempty"`
	UpdatedAt        int64                `json:"updated_at"`
	ClientSnippets   mcpClientSnippetsDTO `json:"client_snippets"`
}

type mcpRuntimeState struct {
	mu         sync.Mutex
	httpSrv    *http.Server
	ln         net.Listener
	engine     *mcp.Server
	running    bool
	actualAddr string
	allowLAN   bool
	authKey    string
	lastErr    string
}

func defaultMCPSettingsEnvelope() mcpSettingsEnvelope {
	return mcpSettingsEnvelope{
		Enabled:          false,
		ListenAddr:       defaultMCPListenAddr,
		AllowLAN:         false,
		Mode:             mcpModeReadOnly,
		RestrictDrives:   false,
		AllowedDriveIDs:  []string{},
		AllowedLocalDirs: []string{},
	}
}

func normalizeMCPMode(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", mcpModeReadOnly:
		return mcpModeReadOnly, true
	case mcpModeReadWrite:
		return mcpModeReadWrite, true
	case mcpModeFull:
		return mcpModeFull, true
	default:
		return "", false
	}
}

func (s *Server) loadMCPSettingsEnvelope(ctx context.Context) (mcpSettingsEnvelope, bool) {
	env := defaultMCPSettingsEnvelope()
	if s.cfg.Store == nil {
		return env, false
	}
	raw, err := s.cfg.Store.GetPref(ctx, prefMCPSettings)
	if err != nil || strings.TrimSpace(raw) == "" {
		return env, false
	}
	if json.Unmarshal([]byte(raw), &env) != nil {
		return defaultMCPSettingsEnvelope(), false
	}
	if strings.TrimSpace(env.ListenAddr) == "" {
		env.ListenAddr = defaultMCPListenAddr
	}
	if m, ok := normalizeMCPMode(env.Mode); ok {
		env.Mode = m
	} else {
		env.Mode = mcpModeReadOnly
	}
	if env.AllowedDriveIDs == nil {
		env.AllowedDriveIDs = []string{}
	}
	if env.AllowedLocalDirs == nil {
		env.AllowedLocalDirs = []string{}
	}
	return env, true
}

func (s *Server) mcpEffectiveSettings(ctx context.Context) mcpSettingsEnvelope {
	env, _ := s.loadMCPSettingsEnvelope(ctx)
	ov := s.cfg.MCPOverride
	if ov.Enable != nil {
		env.Enabled = *ov.Enable
	}
	if strings.TrimSpace(ov.Addr) != "" {
		env.ListenAddr = strings.TrimSpace(ov.Addr)
	}
	if ov.AllowLAN != nil {
		env.AllowLAN = *ov.AllowLAN
	}
	if strings.TrimSpace(ov.Mode) != "" {
		if m, ok := normalizeMCPMode(ov.Mode); ok {
			env.Mode = m
		}
	}
	if env.AllowedDriveIDs == nil {
		env.AllowedDriveIDs = []string{}
	}
	if env.AllowedLocalDirs == nil {
		env.AllowedLocalDirs = []string{}
	}
	return env
}

func (s *Server) saveMCPSettingsEnvelope(ctx context.Context, env mcpSettingsEnvelope) error {
	if s.cfg.Store == nil {
		return errors.New("配置存储尚未初始化")
	}
	env.UpdatedAt = time.Now().Unix()
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	return s.cfg.Store.SetPref(ctx, prefMCPSettings, string(raw))
}

func generateMCPAuthKey() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return mcpKeyPrefix + hex.EncodeToString(buf[:]), nil
}

func maskMCPAuthKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if len(trimmed) <= 12 {
		return "****"
	}
	return trimmed[:10] + "…" + trimmed[len(trimmed)-6:]
}

func (s *Server) sealMCPAuthKey(env *mcpSettingsEnvelope, plain string) error {
	if s.cfg.Vault == nil {
		return errors.New("保险箱服务未初始化")
	}
	if s.isVaultLocked() {
		return errors.New("保险箱已锁定，请先解锁后再生成或轮换 MCP 密钥")
	}
	raw := []byte(strings.TrimSpace(plain))
	cBlob, nonce, err := s.cfg.Vault.SealCredential(vaultMCPCredAAD, raw)
	for i := range raw {
		raw[i] = 0
	}
	if err != nil {
		return err
	}
	env.AuthCipherB64 = base64.RawStdEncoding.EncodeToString(cBlob)
	env.AuthNonceB64 = base64.RawStdEncoding.EncodeToString(nonce)
	return nil
}

func (s *Server) unsealMCPAuthBytes(env mcpSettingsEnvelope) ([]byte, error) {
	if env.AuthCipherB64 == "" || env.AuthNonceB64 == "" {
		return nil, nil
	}
	if s.cfg.Vault == nil || s.isVaultLocked() {
		return nil, errors.New("保险箱已锁定，无法解封 MCP 密钥")
	}
	cBlob, err := decodeMigrationB64(env.AuthCipherB64)
	if err != nil {
		return nil, err
	}
	nonce, err := decodeMigrationB64(env.AuthNonceB64)
	if err != nil {
		return nil, err
	}
	return s.cfg.Vault.OpenCredential(vaultMCPCredAAD, cBlob, nonce)
}

func (s *Server) resolveMCPAuthKey(ctx context.Context, env mcpSettingsEnvelope) (key string, fromEnv bool, err error) {
	if ovKey := strings.TrimSpace(s.cfg.MCPOverride.AuthKey); ovKey != "" {
		return ovKey, true, nil
	}
	if env.AuthCipherB64 == "" || env.AuthNonceB64 == "" {
		return "", false, nil
	}
	if s.cfg.Vault == nil || s.isVaultLocked() {
		return "", false, nil
	}
	plain, oErr := s.unsealMCPAuthBytes(env)
	if oErr != nil {
		return "", false, oErr
	}
	defer func() {
		for i := range plain {
			plain[i] = 0
		}
	}()
	return strings.TrimSpace(string(plain)), false, nil
}

func validateMCPListenAddr(rawAddr string, allowLAN bool) (string, error) {
	addr := strings.TrimSpace(rawAddr)
	if addr == "" {
		addr = defaultMCPListenAddr
	}
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("MCP 监听地址格式非法（示例 127.0.0.1:8732）: %w", err)
	}
	port, pErr := strconv.Atoi(portStr)
	if pErr != nil || port < 0 || port > 65535 {
		return "", errors.New("MCP 端口必须在 0～65535 范围内")
	}
	if allowLAN {
		normAddr, _, lanErr := gw.ValidateLANListenAddr(net.JoinHostPort(host, strconv.Itoa(port)))
		if lanErr != nil {
			return "", fmt.Errorf("LAN 监听地址校验失败（仅允许私网 IP，禁止全网卡通配监听）: %w", lanErr)
		}
		return normAddr, nil
	}
	h := strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	if h == "localhost" {
		return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), nil
	}
	ip := net.ParseIP(h)
	if ip == nil || !ip.IsLoopback() {
		return "", errors.New("未开启局域网接入时，MCP 仅允许绑定 127.0.0.1 / ::1 本机回环地址（严禁全网卡通配监听）")
	}
	return net.JoinHostPort(ip.String(), strconv.Itoa(port)), nil
}

func (s *Server) buildMCPEngine(allowLAN bool) *mcp.Server {
	eng := mcp.NewServer(mcp.Config{
		Name:         "rockpan",
		Version:      version.Current().Version,
		Instructions: "RockPan 多网盘安全 MCP 服务：严禁访问加密区（Crypt）；严禁彻底清空回收站；所有操作受权限档位、白名单与云端删除保护开关约束。",
		AuthKeyFn: func() string {
			s.mcpState.mu.Lock()
			defer s.mcpState.mu.Unlock()
			return s.mcpState.authKey
		},
		AllowLAN: allowLAN,
		PreDispatchFn: func(ctx context.Context, method string) *mcp.RPCError {
			if s.isVaultLocked() {
				return mcp.NewRPCError(mcp.CodeVaultLocked, "RockPan 保险箱已锁定，请先解锁桌面客户端或无头核心后再调用 MCP", nil)
			}
			return nil
		},
	})
	s.registerMCPTools(eng)
	s.registerMCPResources(eng)
	return eng
}

func (s *Server) initMCPOnStart() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.applyMCPStateFromStore(ctx)
}

func (s *Server) applyMCPStateFromStore(ctx context.Context) {
	if s == nil {
		return
	}
	env := s.mcpEffectiveSettings(ctx)
	authKey, _, err := s.resolveMCPAuthKey(ctx, env)
	if err != nil {
		s.mcpState.mu.Lock()
		s.mcpState.lastErr = err.Error()
		s.mcpState.mu.Unlock()
		return
	}
	if env.Enabled && authKey == "" && s.cfg.Vault != nil && !s.isVaultLocked() {
		if fresh, gErr := generateMCPAuthKey(); gErr == nil {
			if s.sealMCPAuthKey(&env, fresh) == nil {
				_ = s.saveMCPSettingsEnvelope(ctx, env)
				authKey = fresh
			}
		}
	}
	_ = s.reconcileMCPRuntime(env, authKey)
}

func (s *Server) reconcileMCPRuntime(env mcpSettingsEnvelope, authKey string) error {
	s.mcpState.mu.Lock()
	defer s.mcpState.mu.Unlock()

	if !env.Enabled {
		s.stopMCPLocked(context.Background())
		s.mcpState.lastErr = ""
		s.mcpState.authKey = authKey
		return nil
	}

	normAddr, err := validateMCPListenAddr(env.ListenAddr, env.AllowLAN)
	if err != nil {
		s.stopMCPLocked(context.Background())
		s.mcpState.lastErr = err.Error()
		return err
	}

	if authKey == "" {
		s.stopMCPLocked(context.Background())
		s.mcpState.lastErr = "MCP 已开启，但尚未生成接入密钥（请先解锁保险箱或设置 ROCKPAN_MCP_TOKEN）"
		return errors.New(s.mcpState.lastErr)
	}

	// 若已经在相同地址与 LAN 模式运行，仅原地热更新内存密钥避免中断活跃连接。
	if s.mcpState.running && s.mcpState.actualAddr != "" && s.mcpState.allowLAN == env.AllowLAN &&
		(s.mcpState.actualAddr == normAddr || (strings.HasSuffix(normAddr, ":0") && sameHost(s.mcpState.actualAddr, normAddr))) {
		s.mcpState.authKey = authKey
		s.mcpState.lastErr = ""
		return nil
	}

	s.stopMCPLocked(context.Background())

	eng := s.buildMCPEngine(env.AllowLAN)
	mux := http.NewServeMux()
	mux.Handle("/mcp", eng)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})

	ln, err := net.Listen("tcp", normAddr)
	if err != nil {
		s.mcpState.lastErr = fmt.Sprintf("MCP 监听 %s 失败: %v", normAddr, err)
		return err
	}
	httpSrv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 15 * time.Second,
	}
	s.mcpState.httpSrv = httpSrv
	s.mcpState.ln = ln
	s.mcpState.engine = eng
	s.mcpState.running = true
	s.mcpState.actualAddr = ln.Addr().String()
	s.mcpState.allowLAN = env.AllowLAN
	s.mcpState.authKey = authKey
	s.mcpState.lastErr = ""

	go func() {
		_ = httpSrv.Serve(ln)
	}()
	return nil
}

func sameHost(a, b string) bool {
	ha, _, ea := net.SplitHostPort(a)
	hb, _, eb := net.SplitHostPort(b)
	return ea == nil && eb == nil && strings.EqualFold(ha, hb)
}

func (s *Server) stopMCPServer(ctx context.Context) {
	if s == nil {
		return
	}
	s.mcpState.mu.Lock()
	defer s.mcpState.mu.Unlock()
	s.stopMCPLocked(ctx)
}

func (s *Server) stopMCPLocked(ctx context.Context) {
	if s.mcpState.httpSrv != nil {
		shutCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_ = s.mcpState.httpSrv.Shutdown(shutCtx)
		cancel()
	}
	if s.mcpState.ln != nil {
		_ = s.mcpState.ln.Close()
	}
	s.mcpState.httpSrv = nil
	s.mcpState.ln = nil
	s.mcpState.engine = nil
	s.mcpState.running = false
	s.mcpState.actualAddr = ""
}

// MCPActualAddr 返回 MCP 服务当前实际监听地址（未运行时为空）。
func (s *Server) MCPActualAddr() string {
	s.mcpState.mu.Lock()
	defer s.mcpState.mu.Unlock()
	return s.mcpState.actualAddr
}

func (s *Server) buildMCPSettingsDTO(ctx context.Context, env mcpSettingsEnvelope, reveal bool, forceKey string) MCPSettingsDTO {
	s.mcpState.mu.Lock()
	running := s.mcpState.running
	actualAddr := s.mcpState.actualAddr
	lastErr := s.mcpState.lastErr
	eng := s.mcpState.engine
	s.mcpState.mu.Unlock()

	authKey := forceKey
	fromEnv := strings.TrimSpace(s.cfg.MCPOverride.AuthKey) != ""
	if authKey == "" {
		if resolved, envFlag, err := s.resolveMCPAuthKey(ctx, env); err == nil {
			authKey = resolved
			fromEnv = envFlag
		}
	}

	toolCount := 0
	resCount := 0
	var stats mcp.ServerStats
	if eng != nil {
		toolCount = eng.ToolCount()
		resCount = eng.ResourceCount()
		stats = eng.Stats()
	} else {
		probe := s.buildMCPEngine(env.AllowLAN)
		toolCount = probe.ToolCount()
		resCount = probe.ResourceCount()
	}

	effAddr := actualAddr
	if effAddr == "" {
		effAddr = env.ListenAddr
	}
	endpoint := "http://" + effAddr + "/mcp"

	dto := MCPSettingsDTO{
		Enabled:          env.Enabled,
		Running:          running,
		ListenAddr:       env.ListenAddr,
		ActualAddr:       actualAddr,
		EndpointURL:      endpoint,
		AllowLAN:         env.AllowLAN,
		Mode:             env.Mode,
		RestrictDrives:   env.RestrictDrives,
		AllowedDriveIDs:  append([]string(nil), env.AllowedDriveIDs...),
		AllowedLocalDirs: append([]string(nil), env.AllowedLocalDirs...),
		AuthConfigured:   authKey != "" || (env.AuthCipherB64 != "" && env.AuthNonceB64 != ""),
		AuthKeyMasked:    maskMCPAuthKey(authKey),
		AuthFromEnv:      fromEnv,
		ToolCount:        toolCount,
		ResourceCount:    resCount,
		VaultLocked:      s.isVaultLocked(),
		RequestCount:     stats.RequestCount,
		LastCallAt:       stats.LastCallAt,
		LastTool:         stats.LastTool,
		ActiveSessions:   stats.ActiveSessions,
		LastError:        lastErr,
		UpdatedAt:        env.UpdatedAt,
		ClientSnippets:   buildMCPClientSnippets(endpoint),
	}
	if dto.AllowedDriveIDs == nil {
		dto.AllowedDriveIDs = []string{}
	}
	if dto.AllowedLocalDirs == nil {
		dto.AllowedLocalDirs = []string{}
	}
	if reveal && authKey != "" {
		dto.AuthKey = authKey
	}
	return dto
}

func buildMCPClientSnippets(endpointURL string) mcpClientSnippetsDTO {
	exeHint := "RockPan.exe"
	if runtime.GOOS != "windows" {
		if selfExe, err := os.Executable(); err == nil && selfExe != "" {
			exeHint = filepath.Base(selfExe)
		} else {
			exeHint = "rockpan-core"
		}
	}
	const placeholder = "<YOUR_KEY>"
	httpSnippet, _ := json.MarshalIndent(map[string]any{
		"mcpServers": map[string]any{
			"rockpan": map[string]any{
				"url": endpointURL,
				"headers": map[string]any{
					"Authorization": "Bearer " + placeholder,
				},
			},
		},
	}, "", "  ")
	stdioSnippet, _ := json.MarshalIndent(map[string]any{
		"mcpServers": map[string]any{
			"rockpan": map[string]any{
				"command": exeHint,
				"args":    []string{"--mcp-stdio", "--mcp-url", endpointURL},
				"env": map[string]any{
					"ROCKPAN_MCP_TOKEN": placeholder,
				},
			},
		},
	}, "", "  ")
	return mcpClientSnippetsDTO{
		StreamableHTTP: string(httpSnippet),
		ClaudeDesktop:  string(stdioSnippet),
		Cursor:         string(httpSnippet),
		StdioCommand:   fmt.Sprintf(`ROCKPAN_MCP_TOKEN="%s" %s --mcp-stdio --mcp-url %s`, placeholder, exeHint, endpointURL),
	}
}

func (s *Server) handleGetMCPSettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	env := s.mcpEffectiveSettings(ctx)
	reveal := r.URL.Query().Get("reveal") == "1" || strings.EqualFold(r.URL.Query().Get("reveal"), "true")
	dto := s.buildMCPSettingsDTO(ctx, env, reveal, "")
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleSaveMCPSettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var req struct {
		Enabled          *bool    `json:"enabled"`
		ListenAddr       *string  `json:"listen_addr"`
		AllowLAN         *bool    `json:"allow_lan"`
		Mode             *string  `json:"mode"`
		RestrictDrives   *bool    `json:"restrict_drives"`
		AllowedDriveIDs  []string `json:"allowed_drive_ids"`
		AllowedLocalDirs []string `json:"allowed_local_dirs"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "MCP 配置参数格式非法")
		return
	}

	env, _ := s.loadMCPSettingsEnvelope(ctx)
	if req.Enabled != nil {
		env.Enabled = *req.Enabled
	}
	if req.AllowLAN != nil {
		env.AllowLAN = *req.AllowLAN
	}
	if req.ListenAddr != nil {
		env.ListenAddr = strings.TrimSpace(*req.ListenAddr)
	}
	normAddr, err := validateMCPListenAddr(env.ListenAddr, env.AllowLAN)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	env.ListenAddr = normAddr

	if req.Mode != nil {
		m, ok := normalizeMCPMode(*req.Mode)
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "mode 仅支持 read_only、read_write 或 full")
			return
		}
		env.Mode = m
	}
	if req.RestrictDrives != nil {
		env.RestrictDrives = *req.RestrictDrives
	}
	if req.AllowedDriveIDs != nil {
		seen := make(map[string]bool)
		cleanIDs := make([]string, 0, len(req.AllowedDriveIDs))
		for _, raw := range req.AllowedDriveIDs {
			id := strings.TrimSpace(raw)
			if id == "" || seen[id] {
				continue
			}
			if s.mcpIsDriveCrypt(ctx, id) {
				writeJSONError(w, http.StatusForbidden, "加密网盘（Crypt）永久禁止接入 MCP 白名单: "+id)
				return
			}
			seen[id] = true
			cleanIDs = append(cleanIDs, id)
			if len(cleanIDs) >= mcpMaxDriveAllows {
				break
			}
		}
		sort.Strings(cleanIDs)
		env.AllowedDriveIDs = cleanIDs
	}
	if req.AllowedLocalDirs != nil {
		seen := make(map[string]bool)
		cleanDirs := make([]string, 0, len(req.AllowedLocalDirs))
		for _, raw := range req.AllowedLocalDirs {
			if strings.TrimSpace(raw) == "" {
				continue
			}
			cleanDir, stCode, errMsg := validateAutoRuleLocalSafePath(raw)
			if errMsg != "" {
				if stCode == 0 {
					stCode = http.StatusBadRequest
				}
				writeJSONError(w, stCode, errMsg)
				return
			}
			absDir, aErr := filepath.Abs(cleanDir)
			if aErr != nil {
				writeJSONError(w, http.StatusBadRequest, "无法解析本地白名单目录: "+raw)
				return
			}
			if resolved, eErr := filepath.EvalSymlinks(absDir); eErr == nil {
				absDir = resolved
			}
			if fi, sErr := os.Stat(absDir); sErr == nil && !fi.IsDir() {
				writeJSONError(w, http.StatusBadRequest, "本地白名单路径必须是文件夹: "+raw)
				return
			}
			if seen[absDir] {
				continue
			}
			seen[absDir] = true
			cleanDirs = append(cleanDirs, absDir)
			if len(cleanDirs) >= mcpMaxLocalDirs {
				break
			}
		}
		env.AllowedLocalDirs = cleanDirs
	}

	var generatedKey string
	authKey, _, _ := s.resolveMCPAuthKey(ctx, env)
	if env.Enabled && authKey == "" {
		if s.isVaultLocked() {
			writeJSONError(w, http.StatusLocked, "保险箱已锁定，请先解锁后再开启 MCP 并生成密钥")
			return
		}
		fresh, gErr := generateMCPAuthKey()
		if gErr != nil {
			writeJSONError(w, http.StatusInternalServerError, gErr.Error())
			return
		}
		if sErr := s.sealMCPAuthKey(&env, fresh); sErr != nil {
			writeJSONError(w, http.StatusInternalServerError, sErr.Error())
			return
		}
		authKey = fresh
		generatedKey = fresh
	}

	if err := s.saveMCPSettingsEnvelope(ctx, env); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	effEnv := s.mcpEffectiveSettings(ctx)
	if err := s.reconcileMCPRuntime(effEnv, authKey); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.RecordAuditEvent("", "mcp", "save_settings", effEnv.ListenAddr, 0, nil, fmt.Sprintf("enabled=%v mode=%s lan=%v", effEnv.Enabled, effEnv.Mode, effEnv.AllowLAN))
	writeJSON(w, http.StatusOK, s.buildMCPSettingsDTO(ctx, effEnv, generatedKey != "", generatedKey))
}

func (s *Server) handleRotateMCPAuth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	if s.isVaultLocked() {
		writeJSONError(w, http.StatusLocked, "保险箱已锁定，请先解锁后再轮换 MCP 密钥")
		return
	}
	if strings.TrimSpace(s.cfg.MCPOverride.AuthKey) != "" {
		writeJSONError(w, http.StatusConflict, "当前由环境变量 ROCKPAN_MCP_TOKEN 接管密钥，请在外部修改环境变量后重启服务")
		return
	}
	env, _ := s.loadMCPSettingsEnvelope(ctx)
	fresh, err := generateMCPAuthKey()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.sealMCPAuthKey(&env, fresh); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.saveMCPSettingsEnvelope(ctx, env); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	effEnv := s.mcpEffectiveSettings(ctx)
	_ = s.reconcileMCPRuntime(effEnv, fresh)
	s.RecordAuditEvent("", "mcp", "rotate_auth", effEnv.ListenAddr, 0, nil, "rotated")
	writeJSON(w, http.StatusOK, s.buildMCPSettingsDTO(ctx, effEnv, true, fresh))
}
