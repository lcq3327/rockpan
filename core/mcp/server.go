package mcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultMaxBodyBytes    = 2 * 1024 * 1024
	defaultMaxSessions     = 128
	defaultSessionTTL      = 2 * time.Hour
	defaultAuthMaxFailures = 10
	defaultAuthWindow      = 5 * time.Minute
	sessionHeaderName      = "MCP-Session-Id"
)

// Config 配置 MCP Streamable HTTP 服务端行为。
type Config struct {
	Name            string
	Version         string
	Instructions    string
	AuthKeyFn       func() string
	AllowLAN        bool
	AllowedHosts    []string
	PreDispatchFn   func(ctx context.Context, method string) *RPCError
	OnRequestFn     func(method, toolName string)
	MaxBodyBytes    int64
	MaxSessions     int
	SessionTTL      time.Duration
	AuthMaxFailures int
	AuthWindow      time.Duration
	Now             func() time.Time
}

// ServerStats 返回 MCP 服务运行期观测指标。
type ServerStats struct {
	RequestCount   int64 `json:"request_count"`
	LastCallAt     int64 `json:"last_call_at"`
	LastTool       string `json:"last_tool,omitempty"`
	ActiveSessions int   `json:"active_sessions"`
}

type registeredTool struct {
	def ToolDef
	fn  ToolHandler
}

type registeredResource struct {
	def ResourceDef
	fn  ResourceHandler
}

type sessionEntry struct {
	id         string
	createdAt  time.Time
	lastSeenAt time.Time
}

type authFailureLimiter struct {
	mu          sync.Mutex
	window      time.Duration
	maxFailures int
	nowFn       func() time.Time
	failures    map[string][]time.Time
}

func newAuthFailureLimiter(window time.Duration, maxFailures int, nowFn func() time.Time) *authFailureLimiter {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &authFailureLimiter{
		window:      window,
		maxFailures: maxFailures,
		nowFn:       nowFn,
		failures:    make(map[string][]time.Time),
	}
}

func (l *authFailureLimiter) checkBlocked(key string) (retryAfterSec int, blocked bool) {
	now := l.nowFn()
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.pruneLocked(key, now)
	if len(kept) < l.maxFailures {
		return 0, false
	}
	rem := kept[0].Add(l.window).Sub(now)
	sec := int(math.Ceil(rem.Seconds()))
	if sec < 1 {
		sec = 1
	}
	return sec, true
}

func (l *authFailureLimiter) recordFailure(key string) {
	now := l.nowFn()
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := append(l.pruneLocked(key, now), now)
	l.failures[key] = kept
	if len(l.failures) > 1024 {
		cutoff := now.Add(-l.window)
		for k, entries := range l.failures {
			f := filterTimesAfter(entries, cutoff)
			if len(f) == 0 {
				delete(l.failures, k)
			} else {
				l.failures[k] = f
			}
		}
	}
}

func (l *authFailureLimiter) reset(key string) {
	l.mu.Lock()
	delete(l.failures, key)
	l.mu.Unlock()
}

func (l *authFailureLimiter) pruneLocked(key string, now time.Time) []time.Time {
	entries := l.failures[key]
	if len(entries) == 0 {
		return nil
	}
	kept := filterTimesAfter(entries, now.Add(-l.window))
	if len(kept) == 0 {
		delete(l.failures, key)
		return nil
	}
	l.failures[key] = kept
	return kept
}

func filterTimesAfter(in []time.Time, cutoff time.Time) []time.Time {
	var out []time.Time
	for _, t := range in {
		if t.After(cutoff) {
			out = append(out, t)
		}
	}
	return out
}

// Server 实现 MCP 2025-03-26 Streamable HTTP 服务端与工具/资源注册表。
type Server struct {
	cfg Config
	now func() time.Time

	regMu     sync.RWMutex
	tools     map[string]registeredTool
	resources map[string]registeredResource

	sessMu   sync.Mutex
	sessions map[string]*sessionEntry
	sessOrder []string

	limiter *authFailureLimiter

	reqCount   atomic.Int64
	lastCallAt atomic.Int64
	lastToolMu sync.RWMutex
	lastTool   string
}

// NewServer 创建新的 MCP Server 实例。
func NewServer(cfg Config) *Server {
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = "rockpan"
	}
	if strings.TrimSpace(cfg.Version) == "" {
		cfg.Version = "1.0.0"
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = defaultMaxBodyBytes
	}
	if cfg.MaxSessions <= 0 {
		cfg.MaxSessions = defaultMaxSessions
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = defaultSessionTTL
	}
	if cfg.AuthMaxFailures <= 0 {
		cfg.AuthMaxFailures = defaultAuthMaxFailures
	}
	if cfg.AuthWindow <= 0 {
		cfg.AuthWindow = defaultAuthWindow
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	cfg.Now = nowFn
	return &Server{
		cfg:       cfg,
		now:       nowFn,
		tools:     make(map[string]registeredTool),
		resources: make(map[string]registeredResource),
		sessions:  make(map[string]*sessionEntry),
		limiter:   newAuthFailureLimiter(cfg.AuthWindow, cfg.AuthMaxFailures, nowFn),
	}
}

// RegisterTool 注册一个 MCP 工具。
func (s *Server) RegisterTool(def ToolDef, fn ToolHandler) {
	if s == nil || strings.TrimSpace(def.Name) == "" || fn == nil {
		return
	}
	s.regMu.Lock()
	s.tools[def.Name] = registeredTool{def: def, fn: fn}
	s.regMu.Unlock()
}

// RegisterResource 注册一个只读 MCP 资源。
func (s *Server) RegisterResource(def ResourceDef, fn ResourceHandler) {
	if s == nil || strings.TrimSpace(def.URI) == "" || fn == nil {
		return
	}
	s.regMu.Lock()
	s.resources[def.URI] = registeredResource{def: def, fn: fn}
	s.regMu.Unlock()
}

// ToolCount 返回已注册工具数量。
func (s *Server) ToolCount() int {
	s.regMu.RLock()
	defer s.regMu.RUnlock()
	return len(s.tools)
}

// ResourceCount 返回已注册资源数量。
func (s *Server) ResourceCount() int {
	s.regMu.RLock()
	defer s.regMu.RUnlock()
	return len(s.resources)
}

// HasTool 检查指定工具是否已注册。
func (s *Server) HasTool(name string) bool {
	s.regMu.RLock()
	defer s.regMu.RUnlock()
	_, ok := s.tools[name]
	return ok
}

// Stats 返回运行时统计指标快照。
func (s *Server) Stats() ServerStats {
	s.sessMu.Lock()
	s.pruneSessionsLocked(s.now())
	active := len(s.sessions)
	s.sessMu.Unlock()
	s.lastToolMu.RLock()
	lt := s.lastTool
	s.lastToolMu.RUnlock()
	return ServerStats{
		RequestCount:   s.reqCount.Load(),
		LastCallAt:     s.lastCallAt.Load(),
		LastTool:       lt,
		ActiveSessions: active,
	}
}

// ServeHTTP 实现 MCP 2025-03-26 Streamable HTTP 端点。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	// 1. Host 与 Origin 防 DNS Rebinding 校验。
	if !s.isAllowedHost(r.Host) {
		writeMCPRPCError(w, http.StatusForbidden, nil, CodePermissionDenied, "禁止访问的 Host 头")
		return
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && !s.isAllowedOrigin(origin) {
		writeMCPRPCError(w, http.StatusForbidden, nil, CodePermissionDenied, "禁止跨域 Origin 访问 MCP 端点")
		return
	}

	// 2. 鉴权失败滑动窗口限流检查。
	clientIP := remoteHostOnly(r.RemoteAddr)
	if retrySec, blocked := s.limiter.checkBlocked(clientIP); blocked {
		w.Header().Set("Retry-After", strconv.Itoa(retrySec))
		writeMCPRPCError(w, http.StatusTooManyRequests, nil, CodeRateLimited, "鉴权失败次数过多，请稍后重试")
		return
	}

	// 3. 常量时间 Bearer 鉴权。
	if !s.verifyBearer(r.Header.Get("Authorization")) {
		s.limiter.recordFailure(clientIP)
		w.Header().Set("WWW-Authenticate", `Bearer realm="rockpan-mcp"`)
		writeMCPRPCError(w, http.StatusUnauthorized, nil, CodePermissionDenied, "MCP Bearer 密钥无效或缺失")
		return
	}
	s.limiter.reset(clientIP)

	// 4. 方法分派：POST（请求/通知/批处理）、DELETE（结束会话）、GET（405 不开启独立 SSE）。
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Allow", "POST, DELETE")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	case http.MethodDelete:
		sid := strings.TrimSpace(r.Header.Get(sessionHeaderName))
		if sid == "" || !s.deleteSession(sid) {
			writeMCPRPCError(w, http.StatusNotFound, nil, CodeInvalidRequest, "未找到对应的 MCP 会话")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodPost:
		s.handlePost(w, r)
		return
	default:
		w.Header().Set("Allow", "POST, DELETE")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
}

func (s *Server) handlePost(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, s.cfg.MaxBodyBytes+1))
	if err != nil {
		writeMCPRPCError(w, http.StatusBadRequest, nil, CodeParseError, "读取请求体失败")
		return
	}
	if int64(len(body)) > s.cfg.MaxBodyBytes {
		writeMCPRPCError(w, http.StatusRequestEntityTooLarge, nil, CodeInvalidRequest, "MCP 请求体超过大小上限")
		return
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		writeMCPRPCError(w, http.StatusBadRequest, nil, CodeParseError, "请求体不能为空")
		return
	}

	reqSID := strings.TrimSpace(r.Header.Get(sessionHeaderName))

	if trimmed[0] == '[' {
		var batch []RPCRequest
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			writeMCPRPCError(w, http.StatusBadRequest, nil, CodeParseError, "JSON-RPC 批处理格式非法")
			return
		}
		if len(batch) == 0 {
			writeMCPRPCError(w, http.StatusBadRequest, nil, CodeInvalidRequest, "JSON-RPC 批处理不能为空")
			return
		}
		hasInit := false
		for _, item := range batch {
			if item.Method == "initialize" {
				hasInit = true
				break
			}
		}
		if !hasInit && reqSID != "" && !s.touchSession(reqSID) {
			writeMCPRPCError(w, http.StatusNotFound, nil, CodeInvalidRequest, "MCP 会话不存在或已过期")
			return
		}
		var newSID string
		resps := make([]RPCResponse, 0, len(batch))
		for _, item := range batch {
			resp := s.HandleRPCMessage(r.Context(), item)
			if item.Method == "initialize" && resp != nil && resp.Error == nil && newSID == "" {
				newSID = s.createSession()
			}
			if resp != nil {
				resps = append(resps, *resp)
			}
		}
		if newSID != "" {
			w.Header().Set(sessionHeaderName, newSID)
		}
		if len(resps) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeMCPJSON(w, http.StatusOK, resps)
		return
	}

	var req RPCRequest
	if err := json.Unmarshal(trimmed, &req); err != nil {
		writeMCPRPCError(w, http.StatusBadRequest, nil, CodeParseError, "JSON-RPC 格式非法")
		return
	}

	if req.Method != "initialize" && reqSID != "" && !s.touchSession(reqSID) {
		writeMCPRPCError(w, http.StatusNotFound, req.ID, CodeInvalidRequest, "MCP 会话不存在或已过期")
		return
	}

	resp := s.HandleRPCMessage(r.Context(), req)
	if req.Method == "initialize" && resp != nil && resp.Error == nil {
		w.Header().Set(sessionHeaderName, s.createSession())
	}
	if resp == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeMCPJSON(w, http.StatusOK, resp)
}

// HandleRPCMessage 执行单条 JSON-RPC 2.0 消息分派。
// 对于通知（无 id）返回 nil。
func (s *Server) HandleRPCMessage(ctx context.Context, req RPCRequest) *RPCResponse {
	if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
		if req.IsNotification() {
			return nil
		}
		return &RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   NewRPCError(CodeInvalidRequest, "非法的 JSON-RPC 2.0 请求", nil),
		}
	}

	// 全局前置拦截（如 Vault 锁定时拒绝所有 MCP 调用并返回 -32001）。
	if s.cfg.PreDispatchFn != nil {
		if rpcErr := s.cfg.PreDispatchFn(ctx, req.Method); rpcErr != nil {
			if req.IsNotification() {
				return nil
			}
			return &RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   rpcErr,
			}
		}
	}

	s.reqCount.Add(1)
	s.lastCallAt.Store(s.now().Unix())

	switch req.Method {
	case "notifications/initialized", "notifications/cancelled":
		s.notifyObs(req.Method, "")
		return nil

	case "initialize":
		s.notifyObs(req.Method, "")
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 {
			_ = json.Unmarshal(req.Params, &params)
		}
		proto := ProtocolVersion
		if params.ProtocolVersion == LegacyProtocolVersion || params.ProtocolVersion == ProtocolVersion {
			proto = params.ProtocolVersion
		}
		result := map[string]any{
			"protocolVersion": proto,
			"capabilities": map[string]any{
				"tools":     map[string]any{"listChanged": false},
				"resources": map[string]any{"subscribe": false, "listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    s.cfg.Name,
				"version": s.cfg.Version,
			},
		}
		if strings.TrimSpace(s.cfg.Instructions) != "" {
			result["instructions"] = s.cfg.Instructions
		}
		return s.okResp(req, result)

	case "ping":
		s.notifyObs(req.Method, "")
		return s.okResp(req, map[string]any{})

	case "tools/list":
		s.notifyObs(req.Method, "")
		s.regMu.RLock()
		list := make([]ToolDef, 0, len(s.tools))
		for _, t := range s.tools {
			list = append(list, t.def)
		}
		s.regMu.RUnlock()
		sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
		return s.okResp(req, map[string]any{"tools": list})

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.Name) == "" {
			return s.errResp(req, NewRPCError(CodeInvalidParams, "tools/call 参数非法，需包含工具名称 name", nil))
		}
		s.regMu.RLock()
		tool, ok := s.tools[params.Name]
		s.regMu.RUnlock()
		if !ok {
			return s.errResp(req, NewRPCError(CodeInvalidParams, "未知或不可用的 MCP 工具: "+params.Name, nil))
		}
		s.recordLastTool(params.Name)
		s.notifyObs(req.Method, params.Name)

		args := params.Arguments
		if len(bytes.TrimSpace(args)) == 0 || string(bytes.TrimSpace(args)) == "null" {
			args = json.RawMessage(`{}`)
		}
		res, err := tool.fn(ctx, args)
		if err != nil {
			var rpcErr *RPCError
			if errors.As(err, &rpcErr) && rpcErr != nil {
				return s.errResp(req, rpcErr)
			}
			return s.okResp(req, ToolError(err.Error()))
		}
		return s.okResp(req, res)

	case "resources/list":
		s.notifyObs(req.Method, "")
		s.regMu.RLock()
		list := make([]ResourceDef, 0, len(s.resources))
		for _, res := range s.resources {
			list = append(list, res.def)
		}
		s.regMu.RUnlock()
		sort.Slice(list, func(i, j int) bool { return list[i].URI < list[j].URI })
		return s.okResp(req, map[string]any{"resources": list})

	case "resources/read":
		s.notifyObs(req.Method, "")
		var params struct {
			URI string `json:"uri"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.URI) == "" {
			return s.errResp(req, NewRPCError(CodeInvalidParams, "resources/read 参数非法，需包含 uri", nil))
		}
		s.regMu.RLock()
		resEntry, ok := s.resources[params.URI]
		s.regMu.RUnlock()
		if !ok {
			return s.errResp(req, NewRPCError(CodeNotAllowed, "未知或不可访问的资源: "+params.URI, nil))
		}
		contents, err := resEntry.fn(ctx, params.URI)
		if err != nil {
			var rpcErr *RPCError
			if errors.As(err, &rpcErr) && rpcErr != nil {
				return s.errResp(req, rpcErr)
			}
			return s.errResp(req, NewRPCError(CodeInternalError, err.Error(), nil))
		}
		return s.okResp(req, map[string]any{"contents": contents})

	default:
		s.notifyObs(req.Method, "")
		return s.errResp(req, NewRPCError(CodeMethodNotFound, "不支持的 MCP 方法: "+req.Method, nil))
	}
}

func (s *Server) okResp(req RPCRequest, result any) *RPCResponse {
	if req.IsNotification() {
		return nil
	}
	return &RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result}
}

func (s *Server) errResp(req RPCRequest, rpcErr *RPCError) *RPCResponse {
	if req.IsNotification() {
		return nil
	}
	return &RPCResponse{JSONRPC: "2.0", ID: req.ID, Error: rpcErr}
}

func (s *Server) recordLastTool(name string) {
	s.lastToolMu.Lock()
	s.lastTool = name
	s.lastToolMu.Unlock()
}

func (s *Server) notifyObs(method, toolName string) {
	if s.cfg.OnRequestFn != nil {
		s.cfg.OnRequestFn(method, toolName)
	}
}

func (s *Server) verifyBearer(hdr string) bool {
	if s.cfg.AuthKeyFn == nil {
		return false
	}
	expected := strings.TrimSpace(s.cfg.AuthKeyFn())
	if expected == "" {
		return false
	}
	fields := strings.SplitN(strings.TrimSpace(hdr), " ", 2)
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") {
		return false
	}
	provided := strings.TrimSpace(fields[1])
	if provided == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}

func (s *Server) createSession() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return ""
	}
	id := hex.EncodeToString(raw[:])
	now := s.now()
	s.sessMu.Lock()
	defer s.sessMu.Unlock()
	s.pruneSessionsLocked(now)
	for len(s.sessions) >= s.cfg.MaxSessions && len(s.sessOrder) > 0 {
		oldest := s.sessOrder[0]
		s.sessOrder = s.sessOrder[1:]
		delete(s.sessions, oldest)
	}
	s.sessions[id] = &sessionEntry{id: id, createdAt: now, lastSeenAt: now}
	s.sessOrder = append(s.sessOrder, id)
	return id
}

func (s *Server) touchSession(id string) bool {
	now := s.now()
	s.sessMu.Lock()
	defer s.sessMu.Unlock()
	s.pruneSessionsLocked(now)
	ent, ok := s.sessions[id]
	if !ok {
		return false
	}
	ent.lastSeenAt = now
	s.moveToTailLocked(id)
	return true
}

func (s *Server) deleteSession(id string) bool {
	s.sessMu.Lock()
	defer s.sessMu.Unlock()
	if _, ok := s.sessions[id]; !ok {
		return false
	}
	delete(s.sessions, id)
	s.removeOrderLocked(id)
	return true
}

func (s *Server) pruneSessionsLocked(now time.Time) {
	cutoff := now.Add(-s.cfg.SessionTTL)
	kept := s.sessOrder[:0]
	for _, id := range s.sessOrder {
		ent, ok := s.sessions[id]
		if !ok {
			continue
		}
		if ent.lastSeenAt.Before(cutoff) {
			delete(s.sessions, id)
			continue
		}
		kept = append(kept, id)
	}
	s.sessOrder = kept
}

func (s *Server) moveToTailLocked(id string) {
	s.removeOrderLocked(id)
	s.sessOrder = append(s.sessOrder, id)
}

func (s *Server) removeOrderLocked(id string) {
	for i, existing := range s.sessOrder {
		if existing == id {
			s.sessOrder = append(s.sessOrder[:i], s.sessOrder[i+1:]...)
			return
		}
	}
}

func (s *Server) isAllowedHost(rawHost string) bool {
	host := extractHostname(rawHost)
	if host == "" {
		return false
	}
	if isLoopbackHostname(host) {
		return true
	}
	for _, allowed := range s.cfg.AllowedHosts {
		if strings.EqualFold(host, extractHostname(allowed)) {
			return true
		}
	}
	if s.cfg.AllowLAN && isPrivateOrCGNATIP(host) {
		return true
	}
	return false
}

func (s *Server) isAllowedOrigin(rawOrigin string) bool {
	u, err := url.Parse(rawOrigin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return s.isAllowedHost(u.Host)
}

func extractHostname(hostPort string) string {
	h := strings.TrimSpace(hostPort)
	if h == "" {
		return ""
	}
	if parsedHost, _, err := net.SplitHostPort(h); err == nil {
		return strings.Trim(strings.ToLower(parsedHost), "[]")
	}
	return strings.Trim(strings.ToLower(h), "[]")
}

func remoteHostOnly(remoteAddr string) string {
	h := extractHostname(remoteAddr)
	if h == "" {
		return "unknown"
	}
	return h
}

func isLoopbackHostname(host string) bool {
	if host == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Unmap().IsLoopback()
}

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

func isPrivateOrCGNATIP(host string) bool {
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	a := addr.Unmap()
	return a.IsLoopback() || a.IsPrivate() || cgnatPrefix.Contains(a)
}

func writeMCPJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeMCPRPCError(w http.ResponseWriter, status int, id json.RawMessage, code int, msg string) {
	writeMCPJSON(w, status, RPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   NewRPCError(code, msg, nil),
	})
}
