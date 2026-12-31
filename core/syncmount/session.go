package syncmount

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// 会话状态枚举。
	StatusPending   = "pending"
	StatusClaimed   = "claimed"
	StatusReceiving = "receiving"
	StatusConsumed  = "consumed"
	StatusExpired   = "expired"
	StatusRevoked   = "revoked"

	// HTTP 证明请求头。
	HeaderSID      = "X-RockPan-Sync-Sid"
	HeaderNonce    = "X-RockPan-Sync-Nonce"
	HeaderTS       = "X-RockPan-Sync-Ts"
	HeaderProof    = "X-RockPan-Sync-Proof"
	HeaderAuthMode = "X-RockPan-Sync-Mode"
)

// ReceiveApplyResult 描述接收端完成推送导入与自动挂载后的脱敏汇总结果。
type ReceiveApplyResult struct {
	SyncedCount      int `json:"synced_count"`
	MountedCount     int `json:"mounted_count"`
	SkippedCount     int `json:"skipped_count"`
	FailedMountCount int `json:"failed_mount_count"`
	Results          any `json:"results,omitempty"`
}

// SessionSnapshot 描述返回给发送端/接收端 UI 轮询的会话脱敏状态。
type SessionSnapshot struct {
	SessionID        string   `json:"session_id"`
	Mode             string   `json:"mode"`
	Status           string   `json:"status"`
	DriveCount       int      `json:"drive_count"`
	Endpoints        []string `json:"endpoints,omitempty"`
	ExpiresAt        int64    `json:"expires_at"`
	SyncedCount      int      `json:"synced_count"`
	ClientInfo       string   `json:"client_info,omitempty"`
	FailCount        int      `json:"fail_count"`
	AllowCrypt       bool     `json:"allow_crypt,omitempty"`
	TargetDevice     string   `json:"target_device,omitempty"`
	SourceDevice     string   `json:"source_device,omitempty"`
	MountedCount     int      `json:"mounted_count,omitempty"`
	SkippedCount     int      `json:"skipped_count,omitempty"`
	FailedMountCount int      `json:"failed_mount_count,omitempty"`
	Results          any      `json:"results,omitempty"`
}

type managedSession struct {
	id               string
	mode             string
	status           string
	driveCount       int
	endpoints        []string
	expiresAt        int64
	masterKey        []byte
	kAuth            []byte
	lanEnvelope      []byte
	claimedBy        string
	claimedAt        time.Time
	syncedCount      int
	clientInfo       string
	failCount        int
	allowCrypt       bool
	targetDevice     string
	sourceDevice     string
	dfp              string
	kdf              KDFParams
	salt             []byte
	pinAuthKey       []byte
	pinEncKey        []byte
	qrPinAuthKey     []byte
	qrPinEncKey      []byte
	mountedCount     int
	skippedCount     int
	failedMountCount int
	results          any
	onReceive        func(context.Context, SyncMountBundle) (ReceiveApplyResult, error)
	servers          []*http.Server
	listeners        []net.Listener
	timer            *time.Timer
}

func (s *managedSession) wipeKeysOnlyLocked() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	wipe(s.masterKey)
	wipe(s.kAuth)
	wipe(s.lanEnvelope)
	wipe(s.salt)
	wipe(s.pinAuthKey)
	wipe(s.pinEncKey)
	wipe(s.qrPinAuthKey)
	wipe(s.qrPinEncKey)
	s.masterKey = nil
	s.kAuth = nil
	s.lanEnvelope = nil
	s.salt = nil
	s.pinAuthKey = nil
	s.pinEncKey = nil
	s.qrPinAuthKey = nil
	s.qrPinEncKey = nil
	s.onReceive = nil
}

func (s *managedSession) detachServersLocked() ([]*http.Server, []net.Listener) {
	srvs := s.servers
	lns := s.listeners
	s.servers = nil
	s.listeners = nil
	return srvs, lns
}

func shutdownSessionServers(srvs []*http.Server, lns []net.Listener, delay time.Duration) {
	if len(srvs) == 0 && len(lns) == 0 {
		return
	}
	if delay > 0 {
		time.Sleep(delay)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, hs := range srvs {
		_ = hs.Shutdown(ctx)
	}
	for _, ln := range lns {
		_ = ln.Close()
	}
}

func (s *managedSession) wipeAndCloseLocked() {
	s.wipeKeysOnlyLocked()
	srvs, lns := s.detachServersLocked()
	if len(srvs) > 0 || len(lns) > 0 {
		go shutdownSessionServers(srvs, lns, 0)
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

// CreateReceiveSession 注册接收端（如电视端）推送配对会话并预派生双模式正交密钥。
func (m *SessionManager) CreateReceiveSession(
	sid string,
	expUnix int64,
	allowCrypt bool,
	targetDevice string,
	dfp string,
	kdf KDFParams,
	salt []byte,
	masterKey []byte,
	pinKey []byte,
	endpoints []string,
	servers []*http.Server,
	listeners []net.Listener,
	onReceive func(context.Context, SyncMountBundle) (ReceiveApplyResult, error),
) (SessionSnapshot, error) {
	pinKeys, err := DerivePushSessionKeys(pinKey, salt, nil, AuthModePIN)
	if err != nil {
		return SessionSnapshot{}, err
	}
	qrPinKeys, err := DerivePushSessionKeys(pinKey, salt, masterKey, AuthModeQRPIN)
	if err != nil {
		pinKeys.Wipe()
		return SessionSnapshot{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneOldLocked()
	s := &managedSession{
		id:           sid,
		mode:         "push",
		status:       StatusPending,
		endpoints:    append([]string(nil), endpoints...),
		expiresAt:    expUnix,
		allowCrypt:   allowCrypt,
		targetDevice: targetDevice,
		dfp:          dfp,
		kdf:          kdf,
		salt:         append([]byte(nil), salt...),
		pinAuthKey:   pinKeys.Auth,
		pinEncKey:    pinKeys.Enc,
		qrPinAuthKey: qrPinKeys.Auth,
		qrPinEncKey:  qrPinKeys.Enc,
		onReceive:    onReceive,
		servers:      servers,
		listeners:    listeners,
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
	if s.status == StatusPending || s.status == StatusClaimed || s.status == StatusReceiving {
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
		if s.status == StatusPending || s.status == StatusClaimed || s.status == StatusReceiving {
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
		s.wipeAndCloseLocked()
	}
}

func (m *SessionManager) pruneOldLocked() {
	if len(m.sessions) <= 32 {
		return
	}
	cutoff := m.nowFn().Unix() - 3600
	for k, s := range m.sessions {
		if s.expiresAt < cutoff && s.status != StatusPending && s.status != StatusClaimed && s.status != StatusReceiving {
			delete(m.sessions, k)
		}
	}
}

func snapshotLocked(s *managedSession) SessionSnapshot {
	return SessionSnapshot{
		SessionID:        s.id,
		Mode:             s.mode,
		Status:           s.status,
		DriveCount:       s.driveCount,
		Endpoints:        append([]string(nil), s.endpoints...),
		ExpiresAt:        s.expiresAt,
		SyncedCount:      s.syncedCount,
		ClientInfo:       s.clientInfo,
		FailCount:        s.failCount,
		AllowCrypt:       s.allowCrypt,
		TargetDevice:     s.targetDevice,
		SourceDevice:     s.sourceDevice,
		MountedCount:     s.mountedCount,
		SkippedCount:     s.skippedCount,
		FailedMountCount: s.failedMountCount,
		Results:          s.results,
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
			// 同一设备在宽限窗内安全重拉时刷新活跃时间，避免预览停留后误报失效。
			s.claimedAt = now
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

// ServeReceiveHTTP 处理临时私网端口上的 /sync/v1/{receive-info,push} 推送接收协议。
func (m *SessionManager) ServeReceiveHTTP(sid string, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	now := m.nowFn()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/sync/v1/receive-info":
		m.mu.Lock()
		s, ok := m.sessions[sid]
		if !ok || s.mode != "push" {
			m.mu.Unlock()
			writeSyncJSON(w, http.StatusGone, CodeTicketAlreadyUsed, "接收会话不存在或已销毁")
			return
		}
		if s.status == StatusConsumed || s.status == StatusRevoked {
			m.mu.Unlock()
			writeSyncJSON(w, http.StatusGone, CodeTicketAlreadyUsed, "此配对会话已完成或已失效")
			return
		}
		if s.status == StatusExpired || now.Unix() > s.expiresAt+ClockSkewToleranceSec {
			s.status = StatusExpired
			s.wipeAndCloseLocked()
			m.mu.Unlock()
			writeSyncJSON(w, http.StatusGone, CodeTicketExpired, "此配对码已过期，请在电视端刷新重新生成")
			return
		}
		if s.status == StatusReceiving {
			m.mu.Unlock()
			writeSyncJSON(w, http.StatusConflict, CodeTicketAlreadyUsed, "正在接收其他设备推送，请稍候")
			return
		}
		resp := map[string]any{
			"ok":            true,
			"sid":           sid,
			"target_device": s.targetDevice,
			"dfp":           s.dfp,
			"allow_crypt":   s.allowCrypt,
			"expires_at":    s.expiresAt,
			"server_time":   now.Unix(),
			"kdf":           s.kdf,
			"salt":          base64.RawURLEncoding.EncodeToString(s.salt),
		}
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(resp)
		return

	case r.Method == http.MethodPost && r.URL.Path == "/sync/v1/push":
		body, err := io.ReadAll(io.LimitReader(r.Body, MaxBundleBytes+4096))
		if err != nil {
			writeSyncJSON(w, http.StatusBadRequest, CodeInvalidQRFormat, "读取推送数据失败")
			return
		}
		reqSID := strings.TrimSpace(r.Header.Get(HeaderSID))
		nonce := strings.TrimSpace(r.Header.Get(HeaderNonce))
		tsStr := strings.TrimSpace(r.Header.Get(HeaderTS))
		proof := strings.TrimSpace(r.Header.Get(HeaderProof))
		authMode := strings.ToLower(strings.TrimSpace(r.Header.Get(HeaderAuthMode)))
		if authMode == "" {
			authMode = AuthModePIN
		}
		if authMode != AuthModePIN && authMode != AuthModeQRPIN {
			writeSyncJSON(w, http.StatusBadRequest, CodeInvalidQRFormat, "不支持的推送认证模式")
			return
		}

		m.mu.Lock()
		s, ok := m.sessions[sid]
		if !ok || s.mode != "push" {
			m.mu.Unlock()
			writeSyncJSON(w, http.StatusGone, CodeTicketAlreadyUsed, "接收会话不存在或已销毁")
			return
		}
		if s.status == StatusConsumed {
			m.mu.Unlock()
			writeSyncJSON(w, http.StatusGone, CodeTicketAlreadyUsed, "此配对码已完成同步并自动失效")
			return
		}
		if s.status == StatusRevoked {
			m.mu.Unlock()
			writeSyncJSON(w, http.StatusGone, CodeTicketAlreadyUsed, "此配对会话已被关闭或锁定，请在接收端刷新")
			return
		}
		if s.status == StatusExpired || now.Unix() > s.expiresAt+ClockSkewToleranceSec {
			s.status = StatusExpired
			s.wipeAndCloseLocked()
			m.mu.Unlock()
			writeSyncJSON(w, http.StatusGone, CodeTicketExpired, "此配对码已过期，请在接收端刷新重新生成")
			return
		}
		if s.status == StatusReceiving {
			m.mu.Unlock()
			writeSyncJSON(w, http.StatusConflict, CodeTicketAlreadyUsed, "正在处理同步数据，请勿重复推送")
			return
		}

		var kAuth, kEnc []byte
		if authMode == AuthModeQRPIN {
			kAuth = s.qrPinAuthKey
			kEnc = s.qrPinEncKey
		} else {
			kAuth = s.pinAuthKey
			kEnc = s.pinEncKey
		}

		recordFailAndRespond := func() {
			s.failCount++
			if s.failCount >= MaxAuthFailures {
				s.status = StatusRevoked
				s.wipeAndCloseLocked()
				m.mu.Unlock()
				writeSyncJSON(w, http.StatusTooManyRequests, CodeRateLimited, "配对口令错误次数过多，会话已自动锁定并销毁，请在接收端刷新")
				return
			}
			rem := MaxAuthFailures - s.failCount
			m.mu.Unlock()
			writeSyncJSON(w, http.StatusUnauthorized, CodeInvalidPIN, fmt.Sprintf("6 位配对口令错误（剩余 %d 次机会）", rem))
		}

		if reqSID != sid || nonce == "" {
			recordFailAndRespond()
			return
		}
		if vErr := VerifyLANRequest(kAuth, http.MethodPost, "/sync/v1/push", reqSID, nonce, tsStr, body, proof, now.Unix()); vErr != nil {
			var se *SyncError
			if errors.As(vErr, &se) && se.Code == CodeClockSkew {
				m.mu.Unlock()
				writeSyncJSONWithTime(w, http.StatusUnauthorized, CodeClockSkew, se.Message, now.Unix())
				return
			}
			recordFailAndRespond()
			return
		}

		bundle, oErr := OpenPushPayload(body, kEnc, sid, s.expiresAt, s.dfp, authMode)
		if oErr != nil {
			recordFailAndRespond()
			return
		}

		s.status = StatusReceiving
		s.sourceDevice = bundle.SourceDevice
		s.clientInfo = remoteIPOnly(r.RemoteAddr)
		s.driveCount = len(bundle.Drives)
		targetDevice := s.targetDevice
		cb := s.onReceive
		m.mu.Unlock()

		var applyRes ReceiveApplyResult
		if cb != nil {
			var cbErr error
			applyRes, cbErr = cb(r.Context(), bundle)
			if cbErr != nil {
				m.mu.Lock()
				if s.status == StatusReceiving {
					s.status = StatusPending
				}
				m.mu.Unlock()
				if strings.Contains(cbErr.Error(), "vault_locked") {
					writeSyncJSON(w, http.StatusLocked, CodeVaultLocked, "接收端保险箱已锁定，请先解锁后再推送")
					return
				}
				writeSyncJSON(w, http.StatusInternalServerError, CodeInvalidQRFormat, cbErr.Error())
				return
			}
		}

		m.mu.Lock()
		s.status = StatusConsumed
		s.syncedCount = applyRes.SyncedCount
		s.mountedCount = applyRes.MountedCount
		s.skippedCount = applyRes.SkippedCount
		s.failedMountCount = applyRes.FailedMountCount
		s.results = applyRes.Results
		s.wipeKeysOnlyLocked()
		srvs, lns := s.detachServersLocked()
		m.mu.Unlock()

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":                 true,
			"target_device":      targetDevice,
			"synced_count":       applyRes.SyncedCount,
			"mounted_count":      applyRes.MountedCount,
			"skipped_count":      applyRes.SkippedCount,
			"failed_mount_count": applyRes.FailedMountCount,
			"results":            applyRes.Results,
		})
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		go shutdownSessionServers(srvs, lns, 200*time.Millisecond)
		return

	default:
		writeSyncJSON(w, http.StatusNotFound, CodeInvalidQRFormat, "未知的接收端点")
		return
	}
}
