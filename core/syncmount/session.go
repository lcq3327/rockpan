package syncmount

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// 会话状态枚举。
	StatusPending  = "pending"
	StatusClaimed  = "claimed"
	StatusConsumed = "consumed"
	StatusExpired  = "expired"
	StatusRevoked  = "revoked"

	// HTTP 证明请求头。
	HeaderSID   = "X-RockPan-Sync-Sid"
	HeaderNonce = "X-RockPan-Sync-Nonce"
	HeaderTS    = "X-RockPan-Sync-Ts"
	HeaderProof = "X-RockPan-Sync-Proof"
)

// SessionSnapshot 描述返回给桌面端 UI 轮询的会话脱敏状态。
type SessionSnapshot struct {
	SessionID   string   `json:"session_id"`
	Mode        string   `json:"mode"`
	Status      string   `json:"status"`
	DriveCount  int      `json:"drive_count"`
	Endpoints   []string `json:"endpoints,omitempty"`
	ExpiresAt   int64    `json:"expires_at"`
	SyncedCount int      `json:"synced_count"`
	ClientInfo  string   `json:"client_info,omitempty"`
	FailCount   int      `json:"fail_count"`
}

type managedSession struct {
	id          string
	mode        string
	status      string
	driveCount  int
	endpoints   []string
	expiresAt   int64
	masterKey   []byte
	kAuth       []byte
	lanEnvelope []byte
	claimedBy   string
	claimedAt   time.Time
	syncedCount int
	clientInfo  string
	failCount   int
	servers     []*http.Server
	listeners   []net.Listener
	timer       *time.Timer
}

func (s *managedSession) wipeAndCloseLocked() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	wipe(s.masterKey)
	wipe(s.kAuth)
	wipe(s.lanEnvelope)
	s.masterKey = nil
	s.kAuth = nil
	s.lanEnvelope = nil
	srvs := s.servers
	lns := s.listeners
	s.servers = nil
	s.listeners = nil
	if len(srvs) > 0 || len(lns) > 0 {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			for _, hs := range srvs {
				_ = hs.Shutdown(ctx)
			}
			for _, ln := range lns {
				_ = ln.Close()
			}
		}()
	}
}

// SessionManager 管理桌面临时二维码同步会话与短命私网监听生命周期。
type SessionManager struct {
	mu       sync.Mutex
	nowFn    func() time.Time
	sessions map[string]*managedSession
}

// NewSessionManager 创建新的同步会话管理器。
func NewSessionManager(nowFn func() time.Time) *SessionManager {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &SessionManager{
		nowFn:    nowFn,
		sessions: make(map[string]*managedSession),
	}
}

// CreateOfflineSession 记录离线二维码会话元数据供桌面倒计时与状态查询使用（零密钥落盘、零监听端口）。
func (m *SessionManager) CreateOfflineSession(jti string, driveCount int, expUnix int64) SessionSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneOldLocked()
	s := &managedSession{
		id:         jti,
		mode:       "offline",
		status:     StatusPending,
		driveCount: driveCount,
		expiresAt:  expUnix,
	}
	wait := time.Until(time.Unix(expUnix, 0))
	if wait > 0 {
		s.timer = time.AfterFunc(wait, func() { m.expireSession(jti) })
	}
	m.sessions[jti] = s
	return snapshotLocked(s)
}

// CreateLANSession 注册局域网备选模式一次性会话并接管临时 HTTP 服务与监听器生命周期。
func (m *SessionManager) CreateLANSession(
	sid string,
	driveCount int,
	expUnix int64,
	masterKey []byte,
	lanEnvelope []byte,
	endpoints []string,
	servers []*http.Server,
	listeners []net.Listener,
) (SessionSnapshot, error) {
	keys, err := DeriveLANSubkeys(masterKey)
	if err != nil {
		return SessionSnapshot{}, err
	}
	wipe(keys.Sig)
	wipe(keys.Enc)

	mkCopy := append([]byte(nil), masterKey...)
	envCopy := append([]byte(nil), lanEnvelope...)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneOldLocked()
	s := &managedSession{
		id:          sid,
		mode:        "lan",
		status:      StatusPending,
		driveCount:  driveCount,
		endpoints:   append([]string(nil), endpoints...),
		expiresAt:   expUnix,
		masterKey:   mkCopy,
		kAuth:       keys.Auth,
		lanEnvelope: envCopy,
		servers:     servers,
		listeners:   listeners,
	}
	wait := time.Unix(expUnix, 0).Sub(m.nowFn())
	if wait <= 0 {
		wait = time.Millisecond
	}
	s.timer = time.AfterFunc(wait, func() { m.expireSession(sid) })
	m.sessions[sid] = s
	return snapshotLocked(s), nil
}

// GetStatus 返回指定会话状态快照。
func (m *SessionManager) GetStatus(id string) (SessionSnapshot, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return SessionSnapshot{}, false
	}
	if s.status == StatusPending || s.status == StatusClaimed {
		if m.nowFn().Unix() > s.expiresAt+ClockSkewToleranceSec {
			s.status = StatusExpired
			s.wipeAndCloseLocked()
		}
	}
	return snapshotLocked(s), true
}

// Revoke 主动吊销并销毁指定会话、清空内存密文并关闭临时监听端口。
func (m *SessionManager) Revoke(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return false
	}
	if s.status == StatusPending || s.status == StatusClaimed {
		s.status = StatusRevoked
	}
	s.wipeAndCloseLocked()
	return true
}

// CloseAll 优雅停止全部活动会话并清零所有敏感内存。
func (m *SessionManager) CloseAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if s.status == StatusPending || s.status == StatusClaimed {
			s.status = StatusRevoked
		}
		s.wipeAndCloseLocked()
	}
}

func (m *SessionManager) expireSession(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return
	}
	if s.status == StatusPending || s.status == StatusClaimed {
		s.status = StatusExpired
	}
	s.wipeAndCloseLocked()
}

func (m *SessionManager) pruneOldLocked() {
	if len(m.sessions) <= 32 {
		return
	}
	cutoff := m.nowFn().Unix() - 3600
	for k, s := range m.sessions {
		if s.expiresAt < cutoff && s.status != StatusPending && s.status != StatusClaimed {
			delete(m.sessions, k)
		}
	}
}

func snapshotLocked(s *managedSession) SessionSnapshot {
	return SessionSnapshot{
		SessionID:   s.id,
		Mode:        s.mode,
		Status:      s.status,
		DriveCount:  s.driveCount,
		Endpoints:   append([]string(nil), s.endpoints...),
		ExpiresAt:   s.expiresAt,
		SyncedCount: s.syncedCount,
		ClientInfo:  s.clientInfo,
		FailCount:   s.failCount,
	}
}

// ServeLANHTTP 处理临时私网端口上的 /sync/v1/{ping,pull,ack} 一次性拉取协议。
func (m *SessionManager) ServeLANHTTP(sid string, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	body, err := io.ReadAll(io.LimitReader(r.Body, 64*1024))
	if err != nil {
		writeSyncJSON(w, http.StatusBadRequest, CodeInvalidQRFormat, "读取请求体失败")
		return
	}
	reqSID := strings.TrimSpace(r.Header.Get(HeaderSID))
	nonce := strings.TrimSpace(r.Header.Get(HeaderNonce))
	tsStr := strings.TrimSpace(r.Header.Get(HeaderTS))
	proof := strings.TrimSpace(r.Header.Get(HeaderProof))

	now := m.nowFn()

	m.mu.Lock()
	s, ok := m.sessions[sid]
	if !ok || s.mode != "lan" {
		m.mu.Unlock()
		writeSyncJSON(w, http.StatusGone, CodeTicketAlreadyUsed, "同步会话不存在或已销毁")
		return
	}
	if s.status == StatusConsumed {
		m.mu.Unlock()
		writeSyncJSON(w, http.StatusGone, CodeTicketAlreadyUsed, "此同步码已完成同步并自动失效")
		return
	}
	if s.status == StatusRevoked {
		m.mu.Unlock()
		writeSyncJSON(w, http.StatusGone, CodeTicketAlreadyUsed, "此同步码已被桌面端手动关闭或吊销")
		return
	}
	if s.status == StatusExpired || now.Unix() > s.expiresAt+ClockSkewToleranceSec {
		s.status = StatusExpired
		s.wipeAndCloseLocked()
		m.mu.Unlock()
		writeSyncJSON(w, http.StatusGone, CodeTicketExpired, "此同步码已过期，请在桌面端重新生成")
		return
	}
	if reqSID != sid || nonce == "" {
		s.failCount++
		if s.failCount >= MaxAuthFailures {
			s.status = StatusRevoked
			s.wipeAndCloseLocked()
			m.mu.Unlock()
			writeSyncJSON(w, http.StatusTooManyRequests, CodeRateLimited, "校验失败次数过多，同步会话已自动销毁")
			return
		}
		m.mu.Unlock()
		writeSyncJSON(w, http.StatusUnauthorized, CodeSignatureMismatch, "同步请求头不完整或会话不匹配")
		return
	}
	if vErr := VerifyLANRequest(s.kAuth, r.Method, r.URL.Path, reqSID, nonce, tsStr, body, proof, now.Unix()); vErr != nil {
		var se *SyncError
		code := CodeSignatureMismatch
		msg := vErr.Error()
		if se, ok = vErr.(*SyncError); ok {
			code = se.Code
			msg = se.Message
		}
		s.failCount++
		if s.failCount >= MaxAuthFailures {
			s.status = StatusRevoked
			s.wipeAndCloseLocked()
			m.mu.Unlock()
			writeSyncJSON(w, http.StatusTooManyRequests, CodeRateLimited, "校验失败次数过多，同步会话已自动销毁")
			return
		}
		m.mu.Unlock()
		writeSyncJSONWithTime(w, http.StatusUnauthorized, code, msg, now.Unix())
		return
	}

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/sync/v1/ping":
		drCnt := s.driveCount
		exp := s.expiresAt
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":          true,
			"drive_count": drCnt,
			"expires_at":  exp,
			"server_time": now.Unix(),
		})
		return

	case r.Method == http.MethodPost && r.URL.Path == "/sync/v1/pull":
		if s.status == StatusPending {
			s.status = StatusClaimed
			s.claimedBy = nonce
			s.claimedAt = now
			s.clientInfo = remoteIPOnly(r.RemoteAddr)
		} else if s.status == StatusClaimed {
			if s.claimedBy != nonce || now.Sub(s.claimedAt) > ClaimGraceWindow {
				m.mu.Unlock()
				writeSyncJSON(w, http.StatusGone, CodeTicketAlreadyUsed, "此同步码已被其他设备使用，请在桌面端重新生成")
				return
			}
		}
		payload := append([]byte(nil), s.lanEnvelope...)
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
		return

	case r.Method == http.MethodPost && r.URL.Path == "/sync/v1/ack":
		if s.status != StatusClaimed || s.claimedBy != nonce {
			m.mu.Unlock()
			writeSyncJSON(w, http.StatusGone, CodeTicketAlreadyUsed, "同步确认与已占用客户端不匹配")
			return
		}
		var ack struct {
			SyncedCount int `json:"synced_count"`
		}
		_ = json.Unmarshal(body, &ack)
		s.syncedCount = ack.SyncedCount
		s.status = StatusConsumed
		s.wipeAndCloseLocked()
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": StatusConsumed})
		return

	default:
		m.mu.Unlock()
		writeSyncJSON(w, http.StatusNotFound, CodeInvalidQRFormat, "未知的同步端点")
		return
	}
}

func remoteIPOnly(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}

func writeSyncJSON(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": code, "error": msg})
}

func writeSyncJSONWithTime(w http.ResponseWriter, status int, code, msg string, serverUnix int64) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": code, "error": msg, "server_time": serverUnix})
}
