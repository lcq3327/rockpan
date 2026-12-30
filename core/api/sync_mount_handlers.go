package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/share"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/syncmount"
	"github.com/lcq3327/rockpan/core/vault"
	qrcode "github.com/skip2/go-qrcode"
	"golang.org/x/crypto/argon2"
)

const (
	prefSyncMountConsumed   = "sync_mount.consumed.v1"
	syncMountStagingTTL     = 90 * time.Second
	syncMountMaxStaging     = 8
	syncMountMaxBodyBytes   = 512 * 1024
	syncMountPingTimeout    = 2 * time.Second
	syncMountOverallTimeout = 5 * time.Second
)

var syncMountTestKDF *syncmount.KDFParams

func syncMountArgonDerive(pwd, salt []byte, p syncmount.KDFParams) []byte {
	return argon2.IDKey(pwd, salt, p.Time, p.Memory, p.Threads, 32)
}

func activeSyncMountKDF() syncmount.KDFParams {
	if syncMountTestKDF != nil {
		return *syncMountTestKDF
	}
	return syncmount.DefaultOfflineKDF()
}

type syncMountStagingEntry struct {
	id          string
	ticketID    string // jti or sid
	mode        string // "offline" | "lan"
	expiresAt   int64
	bundle      syncmount.SyncMountBundle
	lanEndpoint string
	lanNonce    string
	lanKAuth    []byte
	createdAt   time.Time
}

func (e *syncMountStagingEntry) wipe() {
	if e == nil {
		return
	}
	for i := range e.bundle.Drives {
		e.bundle.Drives[i].CredentialPlainB64 = ""
		if e.bundle.Drives[i].Crypt != nil {
			e.bundle.Drives[i].Crypt.PassphrasePlainB64 = ""
		}
	}
	e.bundle.Drives = nil
	vault.WipeBytes(e.lanKAuth)
	e.lanKAuth = nil
}

type syncMountStagingStore struct {
	mu       sync.Mutex
	entries  map[string]*syncMountStagingEntry
	pinFails map[string]int
}

func newSyncMountStagingStore() *syncMountStagingStore {
	return &syncMountStagingStore{
		entries:  make(map[string]*syncMountStagingEntry),
		pinFails: make(map[string]int),
	}
}

func (st *syncMountStagingStore) put(e *syncMountStagingEntry) {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	for k, v := range st.entries {
		if now.Sub(v.createdAt) > syncMountStagingTTL {
			v.wipe()
			delete(st.entries, k)
		}
	}
	for len(st.entries) >= syncMountMaxStaging {
		var oldestK string
		var oldestT time.Time
		for k, v := range st.entries {
			if oldestK == "" || v.createdAt.Before(oldestT) {
				oldestK = k
				oldestT = v.createdAt
			}
		}
		if oldestK == "" {
			break
		}
		st.entries[oldestK].wipe()
		delete(st.entries, oldestK)
	}
	st.entries[e.id] = e
}

func (st *syncMountStagingStore) take(id string) (*syncMountStagingEntry, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	e, ok := st.entries[id]
	if !ok {
		return nil, false
	}
	delete(st.entries, id)
	if time.Since(e.createdAt) > syncMountStagingTTL {
		e.wipe()
		return nil, false
	}
	return e, true
}

func (st *syncMountStagingStore) recordPINFail(jti string) int {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.pinFails[jti]++
	return st.pinFails[jti]
}

func (st *syncMountStagingStore) getPINFails(jti string) int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.pinFails[jti]
}

func (st *syncMountStagingStore) clearPINFails(jti string) {
	st.mu.Lock()
	delete(st.pinFails, jti)
	st.mu.Unlock()
}

func (st *syncMountStagingStore) closeAll() {
	st.mu.Lock()
	defer st.mu.Unlock()
	for k, v := range st.entries {
		v.wipe()
		delete(st.entries, k)
	}
}

func (s *Server) ensureSyncMountInfra() {
	s.syncMountMu.Lock()
	defer s.syncMountMu.Unlock()
	if s.syncMountMgr == nil {
		s.syncMountMgr = syncmount.NewSessionManager(time.Now)
	}
	if s.syncMountStage == nil {
		s.syncMountStage = newSyncMountStagingStore()
	}
}

func (s *Server) closeSyncMountInfra() {
	s.syncMountMu.Lock()
	mgr := s.syncMountMgr
	stg := s.syncMountStage
	s.syncMountMu.Unlock()
	if mgr != nil {
		mgr.CloseAll()
	}
	if stg != nil {
		stg.closeAll()
	}
}

// SyncMountQRFrameDTO 描述单码或动态分片二维码帧。
type SyncMountQRFrameDTO struct {
	Index     int    `json:"index"`
	Total     int    `json:"total"`
	RawText   string `json:"raw_text"`
	QRDataURL string `json:"qr_data_url"`
}

// SyncMountSessionCreateDTO 为桌面端生成同步二维码后的响应模型。
type SyncMountSessionCreateDTO struct {
	SessionID  string                `json:"session_id"`
	Mode       string                `json:"mode"`
	Status     string                `json:"status"`
	PIN        string                `json:"pin,omitempty"`
	ExpiresAt  int64                 `json:"expires_at"`
	DriveCount int                   `json:"drive_count"`
	FrameCount int                   `json:"frame_count"`
	Frames     []SyncMountQRFrameDTO `json:"frames"`
	QRURI      string                `json:"qr_uri,omitempty"`
	QRDataURL  string                `json:"qr_data_url,omitempty"`
	Endpoints  []string              `json:"endpoints,omitempty"`
	SizeBytes  int                   `json:"size_bytes"`
}

// SyncMountDrivePreviewDTO 为移动端扫码预览页展示的脱敏网盘信息（零凭证）。
type SyncMountDrivePreviewDTO struct {
	AccountID     string `json:"account_id"`
	Driver        string `json:"driver"`
	Label         string `json:"label"`
	VolumeName    string `json:"volume_name"`
	VFSPath       string `json:"vfs_path"`
	Profile       string `json:"profile"`
	ReadOnly      bool   `json:"read_only"`
	AutoMount     bool   `json:"auto_mount"`
	HasCrypt      bool   `json:"has_crypt"`
	Conflict      string `json:"conflict"` // none | account_exists | path_exists
	ExistingLabel string `json:"existing_label,omitempty"`
}

// SyncMountPreviewResponseDTO 为移动端预览解析响应模型。
type SyncMountPreviewResponseDTO struct {
	NeedsPIN     bool                       `json:"needs_pin,omitempty"`
	StagingID    string                     `json:"staging_id,omitempty"`
	TicketID     string                     `json:"ticket_id"`
	Mode         string                     `json:"mode"`
	SourceDevice string                     `json:"source_device,omitempty"`
	ExpiresAt    int64                      `json:"expires_at"`
	DriveCount   int                        `json:"drive_count"`
	Drives       []SyncMountDrivePreviewDTO `json:"drives"`
}

// SyncMountApplyDriveResultDTO 描述单盘导入与自动挂载执行结果。
type SyncMountApplyDriveResultDTO struct {
	AccountID  string `json:"account_id"`
	Label      string `json:"label"`
	VFSPath    string `json:"vfs_path"`
	Status     string `json:"status"` // synced_mounted | synced_pending | skipped | failed
	MountError string `json:"mount_error,omitempty"`
	Message    string `json:"message,omitempty"`
}

func (s *Server) buildSyncMountBundle(ctx context.Context, driveIDs []string, includeCrypt bool, sid string) (syncmount.SyncMountBundle, error) {
	if s.cfg.Store == nil || s.cfg.Vault == nil {
		return syncmount.SyncMountBundle{}, errors.New("存储或保险箱尚未初始化")
	}
	if s.isVaultLocked() {
		return syncmount.SyncMountBundle{}, errors.New("vault_locked")
	}

	mounts, err := s.cfg.Store.ListMounts(ctx)
	if err != nil {
		return syncmount.SyncMountBundle{}, err
	}
	mountByAcc := make(map[string]store.Mount, len(mounts))
	for _, m := range mounts {
		mountByAcc[m.AccountID] = m
	}

	seen := make(map[string]bool)
	items := make([]syncmount.DriveSyncItem, 0, len(driveIDs))
	for _, rawID := range driveIDs {
		accID := strings.TrimSpace(rawID)
		if accID == "" || seen[accID] {
			continue
		}
		seen[accID] = true

		acc, aErr := s.cfg.Store.GetAccount(ctx, accID)
		if aErr != nil {
			continue
		}
		cred, cErr := s.cfg.Store.GetCredential(ctx, accID)
		if cErr != nil {
			return syncmount.SyncMountBundle{}, fmt.Errorf("读取账号 %s 凭据失败: %w", acc.Label, cErr)
		}
		plainCred, oErr := s.cfg.Vault.OpenCredential(accID, cred.Cipher, cred.Nonce)
		if oErr != nil {
			return syncmount.SyncMountBundle{}, fmt.Errorf("解封账号 %s 凭据失败: %w", acc.Label, oErr)
		}
		credB64 := base64.StdEncoding.EncodeToString(plainCred)
		vault.WipeBytes(plainCred)

		mnt := mountByAcc[accID]
		if mnt.VFSPath == "" {
			mnt.VFSPath = "/" + accID
		}

		item := syncmount.DriveSyncItem{
			AccountID:          acc.ID,
			Driver:             acc.Driver,
			PrimaryDriver:      acc.PrimaryDriver,
			BackupDriver:       acc.BackupDriver,
			Label:              acc.Label,
			VolumeName:         mnt.VolumeName,
			VFSPath:            mnt.VFSPath,
			RootID:             mnt.RootID,
			Profile:            mnt.Profile,
			ReadOnly:           mnt.ReadOnly,
			AutoMount:          mnt.AutoMount,
			LinkMode:           mnt.LinkMode,
			Proxy:              acc.Proxy,
			UseOnlineAPI:       acc.UseOnlineAPI,
			ExtraJSON:          acc.ExtraJSON,
			CredentialPlainB64: credB64,
		}

		// Crypt 加密盘仅在用户显式允许时随端到端密文同步。
		if mnt.ID != "" {
			if env, ok := s.loadCryptMountEnvelope(ctx, mnt.ID); ok && env.Enabled {
				if !includeCrypt {
					return syncmount.SyncMountBundle{}, fmt.Errorf("网盘「%s」已开启透明加密，如需同步请显式确认勾选加密盘", acc.Label)
				}
				var passB64 string
				if env.CipherB64 != "" && env.NonceB64 != "" {
					cBlob, cbErr := decodeMigrationB64(env.CipherB64)
					nBlob, nbErr := decodeMigrationB64(env.NonceB64)
					if cbErr == nil && nbErr == nil {
						passPlain, pErr := s.cfg.Vault.OpenCredential("crypt:"+mnt.ID, cBlob, nBlob)
						if pErr != nil {
							return syncmount.SyncMountBundle{}, fmt.Errorf("解封加密盘「%s」口令失败: %w", acc.Label, pErr)
						}
						passB64 = base64.StdEncoding.EncodeToString(passPlain)
						vault.WipeBytes(passPlain)
					}
				}
				item.Crypt = &syncmount.DriveCryptSyncPayload{
					Enabled:            true,
					EncryptNames:       env.EncryptNames,
					ScopePrefix:        env.ScopePrefix,
					SaltB64:            env.SaltB64,
					PassphrasePlainB64: passB64,
				}
			}
		}

		items = append(items, item)
	}
	if len(items) == 0 {
		return syncmount.SyncMountBundle{}, errors.New("未找到可同步的有效网盘")
	}
	hostName, _ := os.Hostname()
	if hostName == "" {
		hostName = "RockPan"
	}
	sourceLabel := fmt.Sprintf("%s (%s)", hostName, runtime.GOOS)
	return syncmount.SyncMountBundle{
		SchemaVersion: syncmount.FormatVersion,
		SessionID:     sid,
		ExportedAt:    time.Now().Unix(),
		SourceDevice:  sourceLabel,
		Drives:        items,
	}, nil
}

func (s *Server) handleCreateSyncMountSession(w http.ResponseWriter, r *http.Request) {
	s.ensureSyncMountInfra()
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	if s.isVaultLocked() {
		writeJSONErrorWithCode(w, http.StatusLocked, syncmount.CodeVaultLocked, "保险箱已锁定，请先解锁主密码后再生成同步二维码")
		return
	}

	var req struct {
		DriveIDs     []string `json:"drive_ids"`
		Mode         string   `json:"mode"` // offline (default) | lan
		TTLSeconds   int      `json:"ttl_seconds"`
		IncludeCrypt bool     `json:"include_crypt"`
		BindIPs      []string `json:"bind_ips"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "生成同步会话参数格式非法")
		return
	}
	if len(req.DriveIDs) == 0 {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "请至少选择一个需要同步到手机的网盘")
		return
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "offline"
	}
	if mode != "offline" && mode != "lan" {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "mode 仅支持 offline 或 lan")
		return
	}

	ttlSec := req.TTLSeconds
	if ttlSec <= 0 {
		ttlSec = syncmount.DefaultTTLSec
	}
	if ttlSec < syncmount.MinTTLSec {
		ttlSec = syncmount.MinTTLSec
	}
	if ttlSec > syncmount.MaxTTLSec {
		ttlSec = syncmount.MaxTTLSec
	}
	expUnix := time.Now().Unix() + int64(ttlSec)

	sid, err := syncmount.GenerateRandomID()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	bundle, err := s.buildSyncMountBundle(ctx, req.DriveIDs, req.IncludeCrypt, sid)
	if err != nil {
		if err.Error() == "vault_locked" {
			writeJSONErrorWithCode(w, http.StatusLocked, syncmount.CodeVaultLocked, "保险箱已锁定")
			return
		}
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, err.Error())
		return
	}
	defer func() {
		for i := range bundle.Drives {
			bundle.Drives[i].CredentialPlainB64 = ""
			if bundle.Drives[i].Crypt != nil {
				bundle.Drives[i].Crypt.PassphrasePlainB64 = ""
			}
		}
	}()

	if mode == "offline" {
		pin, pErr := syncmount.GeneratePIN6()
		if pErr != nil {
			writeJSONError(w, http.StatusInternalServerError, pErr.Error())
			return
		}
		rawEnv, hdr, sErr := syncmount.SealOfflineEnvelope(bundle, pin, expUnix, activeSyncMountKDF(), syncMountArgonDerive)
		if sErr != nil {
			writeJSONError(w, http.StatusInternalServerError, sErr.Error())
			return
		}
		rawFrames := syncmount.EncodeOfflineQRFrames(rawEnv, hdr.JTI)
		ecLevel := qrcode.Medium
		imgSize := 280
		if len(rawFrames) > 1 {
			ecLevel = qrcode.Low
			imgSize = 320
		}
		frames := make([]SyncMountQRFrameDTO, 0, len(rawFrames))
		for i, txt := range rawFrames {
			png, qErr := qrcode.Encode(txt, ecLevel, imgSize)
			if qErr != nil {
				writeJSONError(w, http.StatusInternalServerError, "生成同步二维码图像失败")
				return
			}
			frames = append(frames, SyncMountQRFrameDTO{
				Index:     i + 1,
				Total:     len(rawFrames),
				RawText:   txt,
				QRDataURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
			})
		}
		s.syncMountMgr.CreateOfflineSession(hdr.JTI, len(bundle.Drives), expUnix)
		s.RecordAuditEvent("", "sync_mount", "create_offline_session", "/", 0, nil, fmt.Sprintf("drives=%d frames=%d", len(bundle.Drives), len(frames)))
		resp := SyncMountSessionCreateDTO{
			SessionID:  hdr.JTI,
			Mode:       "offline",
			Status:     syncmount.StatusPending,
			PIN:        pin,
			ExpiresAt:  expUnix,
			DriveCount: len(bundle.Drives),
			FrameCount: len(frames),
			Frames:     frames,
			SizeBytes:  len(rawEnv),
		}
		if len(frames) == 1 {
			resp.QRURI = frames[0].RawText
			resp.QRDataURL = frames[0].QRDataURL
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}

	// LAN backup mode: ephemeral private-IP HTTP listener(s) with one-time E2EE pull.
	masterKey := make([]byte, 32)
	if _, err := rand.Read(masterKey); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer vault.WipeBytes(masterKey)

	dfp := syncmount.DeriveDeviceFingerprint(bundle.SourceDevice)
	lanEnv, err := syncmount.SealLANPayload(bundle, masterKey, sid, expUnix, dfp)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	ips := make([]string, 0, 3)
	for _, rawIP := range req.BindIPs {
		trimmed := strings.TrimSpace(rawIP)
		if trimmed != "" {
			ips = append(ips, trimmed)
		}
		if len(ips) >= 3 {
			break
		}
	}
	if len(ips) == 0 {
		for _, uStr := range discoverPrivateLANURLs("8730") {
			if u, uErr := url.Parse(uStr); uErr == nil {
				if host := u.Hostname(); host != "" {
					ips = append(ips, host)
				}
			}
			if len(ips) >= 3 {
				break
			}
		}
	}
	if len(ips) == 0 {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeLANUnreachable, "未检测到可用局域网私网网卡，请改用「离线二维码直传」模式")
		return
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/sync/v1/", func(rw http.ResponseWriter, rq *http.Request) {
		s.syncMountMgr.ServeLANHTTP(sid, rw, rq)
	})

	var endpoints []string
	var servers []*http.Server
	var listeners []net.Listener
	for _, ip := range ips {
		normAddr, _, vErr := gw.ValidateLANListenAddr(net.JoinHostPort(ip, "0"))
		if vErr != nil {
			continue
		}
		ln, lErr := net.Listen("tcp", normAddr)
		if lErr != nil {
			continue
		}
		hs := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		listeners = append(listeners, ln)
		servers = append(servers, hs)
		endpoints = append(endpoints, ln.Addr().String())
		go func(srv *http.Server, l net.Listener) {
			_ = srv.Serve(l)
		}(hs, ln)
	}
	if len(endpoints) == 0 {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeLANUnreachable, "无法在局域网私网网卡创建临时同步端口，请改用「离线二维码直传」模式")
		return
	}

	if _, err := s.syncMountMgr.CreateLANSession(sid, len(bundle.Drives), expUnix, masterKey, lanEnv, endpoints, servers, listeners); err != nil {
		for _, ln := range listeners {
			_ = ln.Close()
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	uri, err := syncmount.EncodeLANTicketURI(syncmount.LANTicket{
		V:         syncmount.FormatVersion,
		SID:       sid,
		Endpoints: endpoints,
		Key:       masterKey,
		Exp:       expUnix,
		Cnt:       len(bundle.Drives),
		DeviceFP:  dfp,
	})
	if err != nil {
		s.syncMountMgr.Revoke(sid)
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	png, err := qrcode.Encode(uri, qrcode.Medium, 280)
	if err != nil {
		s.syncMountMgr.Revoke(sid)
		writeJSONError(w, http.StatusInternalServerError, "生成局域网同步二维码失败")
		return
	}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	s.RecordAuditEvent("", "sync_mount", "create_lan_session", "/", 0, nil, fmt.Sprintf("drives=%d eps=%d", len(bundle.Drives), len(endpoints)))
	writeJSON(w, http.StatusOK, SyncMountSessionCreateDTO{
		SessionID:  sid,
		Mode:       "lan",
		Status:     syncmount.StatusPending,
		ExpiresAt:  expUnix,
		DriveCount: len(bundle.Drives),
		FrameCount: 1,
		Frames:     []SyncMountQRFrameDTO{{Index: 1, Total: 1, RawText: uri, QRDataURL: dataURL}},
		QRURI:      uri,
		QRDataURL:  dataURL,
		Endpoints:  endpoints,
		SizeBytes:  len(lanEnv),
	})
}

func (s *Server) handleGetSyncMountSession(w http.ResponseWriter, _ *http.Request, id string) {
	s.ensureSyncMountInfra()
	snap, ok := s.syncMountMgr.GetStatus(strings.TrimSpace(id))
	if !ok {
		writeJSONErrorWithCode(w, http.StatusNotFound, syncmount.CodeTicketExpired, "同步会话不存在或已清理")
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleRevokeSyncMountSession(w http.ResponseWriter, _ *http.Request, id string) {
	s.ensureSyncMountInfra()
	s.syncMountMgr.Revoke(strings.TrimSpace(id))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": syncmount.StatusRevoked})
}

func (s *Server) isSyncMountTicketConsumed(ctx context.Context, ticketID string) bool {
	if s.cfg.Store == nil || strings.TrimSpace(ticketID) == "" {
		return false
	}
	raw, err := s.cfg.Store.GetPref(ctx, prefSyncMountConsumed)
	if err != nil || strings.TrimSpace(raw) == "" {
		return false
	}
	var m map[string]int64
	if json.Unmarshal([]byte(raw), &m) != nil {
		return false
	}
	exp, ok := m[ticketID]
	return ok && exp+syncmount.ClockSkewToleranceSec >= time.Now().Unix()
}

func (s *Server) markSyncMountTicketConsumed(ctx context.Context, ticketID string, expUnix int64) {
	if s.cfg.Store == nil || strings.TrimSpace(ticketID) == "" {
		return
	}
	m := make(map[string]int64)
	if raw, err := s.cfg.Store.GetPref(ctx, prefSyncMountConsumed); err == nil && strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &m)
	}
	now := time.Now().Unix()
	for k, v := range m {
		if v+86400 < now {
			delete(m, k)
		}
	}
	m[ticketID] = expUnix
	if b, err := json.Marshal(m); err == nil {
		_ = s.cfg.Store.SetPref(ctx, prefSyncMountConsumed, string(b))
	}
}

func (s *Server) buildPreviewDrives(ctx context.Context, bundle syncmount.SyncMountBundle) []SyncMountDrivePreviewDTO {
	existingAccs, _ := s.cfg.Store.ListAccounts(ctx)
	accMap := make(map[string]store.Account, len(existingAccs))
	for _, a := range existingAccs {
		accMap[a.ID] = a
	}
	existingMounts, _ := s.cfg.Store.ListMounts(ctx)
	mountByPath := make(map[string]store.Mount, len(existingMounts))
	for _, m := range existingMounts {
		mountByPath[normalizeBrowserVFSPath(m.VFSPath)] = m
	}

	out := make([]SyncMountDrivePreviewDTO, 0, len(bundle.Drives))
	for _, d := range bundle.Drives {
		conflict := "none"
		existingLabel := ""
		if a, ok := accMap[d.AccountID]; ok {
			conflict = "account_exists"
			existingLabel = a.Label
		} else if m, ok := mountByPath[normalizeBrowserVFSPath(d.VFSPath)]; ok {
			conflict = "path_exists"
			if a, aOK := accMap[m.AccountID]; aOK {
				existingLabel = a.Label
			}
		}
		out = append(out, SyncMountDrivePreviewDTO{
			AccountID:     d.AccountID,
			Driver:        d.Driver,
			Label:         d.Label,
			VolumeName:    d.VolumeName,
			VFSPath:       normalizeBrowserVFSPath(d.VFSPath),
			Profile:       d.Profile,
			ReadOnly:      d.ReadOnly,
			AutoMount:     d.AutoMount,
			HasCrypt:      d.Crypt != nil && d.Crypt.Enabled,
			Conflict:      conflict,
			ExistingLabel: existingLabel,
		})
	}
	return out
}

func (s *Server) handlePreviewSyncMount(w http.ResponseWriter, r *http.Request) {
	s.ensureSyncMountInfra()
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	var req struct {
		QRURI  string   `json:"qr_uri"`
		Frames []string `json:"frames"`
		PIN    string   `json:"pin"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, syncMountMaxBodyBytes)).Decode(&req); err != nil {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "预览请求格式非法")
		return
	}

	rawURI := strings.TrimSpace(req.QRURI)
	frames := req.Frames
	if rawURI != "" && len(frames) == 0 {
		frames = []string{rawURI}
	}
	if len(frames) == 0 {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "请提供同步二维码内容")
		return
	}

	// Detect mode: LAN URI vs Offline single/multi-frame.
	firstLower := strings.ToLower(strings.TrimSpace(frames[0]))
	if len(frames) == 1 && strings.HasPrefix(firstLower, "rockpan://sync-mount") && strings.Contains(firstLower, "m=lan") {
		s.handlePreviewLANSyncMount(w, ctx, frames[0])
		return
	}

	rawEnv, err := syncmount.ReassembleFrames(frames)
	if err != nil {
		writeSyncMountErr(w, http.StatusBadRequest, err)
		return
	}
	hdr, err := syncmount.ParseOfflineEnvelopeHeader(rawEnv, time.Now())
	if err != nil {
		writeSyncMountErr(w, http.StatusBadRequest, err)
		return
	}
	if s.isSyncMountTicketConsumed(ctx, hdr.JTI) {
		writeJSONErrorWithCode(w, http.StatusGone, syncmount.CodeTicketAlreadyUsed, "此同步码在本机已完成导入并失效，如需重新同步请在桌面端刷新生成")
		return
	}
	if s.syncMountStage.getPINFails(hdr.JTI) >= syncmount.MaxAuthFailures {
		writeJSONErrorWithCode(w, http.StatusTooManyRequests, syncmount.CodeRateLimited, "PIN 错误次数已达上限（5 次），请重新在桌面端生成二维码")
		return
	}

	pin := strings.TrimSpace(req.PIN)
	if pin == "" {
		writeJSON(w, http.StatusOK, SyncMountPreviewResponseDTO{
			NeedsPIN:   true,
			TicketID:   hdr.JTI,
			Mode:       "offline",
			ExpiresAt:  hdr.Exp,
			DriveCount: hdr.Cnt,
			Drives:     []SyncMountDrivePreviewDTO{},
		})
		return
	}

	bundle, _, oErr := syncmount.OpenOfflineEnvelope(rawEnv, pin, time.Now(), syncMountArgonDerive)
	if oErr != nil {
		fails := s.syncMountStage.recordPINFail(hdr.JTI)
		rem := syncmount.MaxAuthFailures - fails
		if rem <= 0 {
			writeJSONErrorWithCode(w, http.StatusTooManyRequests, syncmount.CodeRateLimited, "PIN 错误次数过多，当前离线码已锁定，请在桌面端重新生成")
			return
		}
		writeJSONErrorWithCode(w, http.StatusUnauthorized, syncmount.CodeInvalidPIN, fmt.Sprintf("6 位同步口令错误（剩余 %d 次机会），请核对桌面端二维码下方数字", rem))
		return
	}
	s.syncMountStage.clearPINFails(hdr.JTI)

	stagingID, _ := syncmount.GenerateRandomID()
	s.syncMountStage.put(&syncMountStagingEntry{
		id:        stagingID,
		ticketID:  hdr.JTI,
		mode:      "offline",
		expiresAt: hdr.Exp,
		bundle:    bundle,
		createdAt: time.Now(),
	})

	writeJSON(w, http.StatusOK, SyncMountPreviewResponseDTO{
		StagingID:    stagingID,
		TicketID:     hdr.JTI,
		Mode:         "offline",
		SourceDevice: bundle.SourceDevice,
		ExpiresAt:    hdr.Exp,
		DriveCount:   len(bundle.Drives),
		Drives:       s.buildPreviewDrives(ctx, bundle),
	})
}

func (s *Server) handlePreviewLANSyncMount(w http.ResponseWriter, ctx context.Context, rawURI string) {
	ticket, err := syncmount.ParseAndVerifyLANTicketURI(rawURI, time.Now())
	if err != nil {
		writeSyncMountErr(w, http.StatusBadRequest, err)
		return
	}
	defer vault.WipeBytes(ticket.Key)

	if s.isSyncMountTicketConsumed(ctx, ticket.SID) {
		writeJSONErrorWithCode(w, http.StatusGone, syncmount.CodeTicketAlreadyUsed, "此同步码在本机已完成同步并失效")
		return
	}

	keys, err := syncmount.DeriveLANSubkeys(ticket.Key)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer keys.Wipe()

	clientNonce, _ := syncmount.GenerateRandomID()
	httpCli := &http.Client{Timeout: syncMountPingTimeout}

	// Happy-eyeballs concurrent ping across candidate endpoints.
	probeCtx, probeCancel := context.WithTimeout(ctx, syncMountOverallTimeout)
	defer probeCancel()

	type probeRes struct {
		ep     string
		status int
		body   []byte
		err    error
	}
	ch := make(chan probeRes, len(ticket.Endpoints))
	for _, ep := range ticket.Endpoints {
		validEP, vErr := validatePrivateLANEndpoint(ep)
		if vErr != nil {
			continue
		}
		go func(endpoint string) {
			tsStr := strconv.FormatInt(time.Now().Unix(), 10)
			u := "http://" + endpoint + "/sync/v1/ping"
			req, rErr := http.NewRequestWithContext(probeCtx, http.MethodGet, u, nil)
			if rErr != nil {
				ch <- probeRes{ep: endpoint, err: rErr}
				return
			}
			req.Header.Set(syncmount.HeaderSID, ticket.SID)
			req.Header.Set(syncmount.HeaderNonce, clientNonce)
			req.Header.Set(syncmount.HeaderTS, tsStr)
			req.Header.Set(syncmount.HeaderProof, syncmount.SignLANRequest(keys.Auth, http.MethodGet, "/sync/v1/ping", ticket.SID, clientNonce, tsStr, nil))
			resp, dErr := httpCli.Do(req)
			if dErr != nil {
				ch <- probeRes{ep: endpoint, err: dErr}
				return
			}
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			ch <- probeRes{ep: endpoint, status: resp.StatusCode, body: b}
		}(validEP)
	}

	var chosenEP string
	var lastErrStatus int
	var lastErrBody []byte
	validCount := 0
	for _, ep := range ticket.Endpoints {
		if _, vErr := validatePrivateLANEndpoint(ep); vErr == nil {
			validCount++
		}
	}
	if validCount == 0 {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeLANUnreachable, "同步二维码不包含合法的局域网私网地址")
		return
	}
	for i := 0; i < validCount; i++ {
		res := <-ch
		if res.err != nil {
			continue
		}
		if res.status == http.StatusOK {
			chosenEP = res.ep
			probeCancel()
			break
		}
		lastErrStatus = res.status
		lastErrBody = res.body
	}
	if chosenEP == "" {
		if lastErrStatus > 0 {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(lastErrStatus)
			_, _ = w.Write(lastErrBody)
			return
		}
		writeJSONErrorWithCode(w, http.StatusBadGateway, syncmount.CodeLANUnreachable, "无法连接桌面端局域网同步地址，请确认同一 Wi-Fi、防火墙放行或改用离线二维码直传")
		return
	}

	// Pull encrypted bundle from fastest reachable endpoint.
	tsStr := strconv.FormatInt(time.Now().Unix(), 10)
	pullCli := &http.Client{Timeout: 15 * time.Second}
	pullReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+chosenEP+"/sync/v1/pull", nil)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	pullReq.Header.Set(syncmount.HeaderSID, ticket.SID)
	pullReq.Header.Set(syncmount.HeaderNonce, clientNonce)
	pullReq.Header.Set(syncmount.HeaderTS, tsStr)
	pullReq.Header.Set(syncmount.HeaderProof, syncmount.SignLANRequest(keys.Auth, http.MethodPost, "/sync/v1/pull", ticket.SID, clientNonce, tsStr, nil))
	pullResp, err := pullCli.Do(pullReq)
	if err != nil {
		writeJSONErrorWithCode(w, http.StatusBadGateway, syncmount.CodeLANUnreachable, "拉取同步数据包失败，请重试")
		return
	}
	rawEnv, _ := io.ReadAll(io.LimitReader(pullResp.Body, syncmount.MaxBundleBytes+1))
	_ = pullResp.Body.Close()
	if pullResp.StatusCode != http.StatusOK {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(pullResp.StatusCode)
		_, _ = w.Write(rawEnv)
		return
	}

	bundle, err := syncmount.OpenLANPayload(rawEnv, ticket.Key, ticket.SID, ticket.Exp, ticket.DeviceFP)
	if err != nil {
		writeSyncMountErr(w, http.StatusBadRequest, err)
		return
	}

	stagingID, _ := syncmount.GenerateRandomID()
	kAuthCopy := append([]byte(nil), keys.Auth...)
	s.syncMountStage.put(&syncMountStagingEntry{
		id:          stagingID,
		ticketID:    ticket.SID,
		mode:        "lan",
		expiresAt:   ticket.Exp,
		bundle:      bundle,
		lanEndpoint: chosenEP,
		lanNonce:    clientNonce,
		lanKAuth:    kAuthCopy,
		createdAt:   time.Now(),
	})

	writeJSON(w, http.StatusOK, SyncMountPreviewResponseDTO{
		StagingID:    stagingID,
		TicketID:     ticket.SID,
		Mode:         "lan",
		SourceDevice: bundle.SourceDevice,
		ExpiresAt:    ticket.Exp,
		DriveCount:   len(bundle.Drives),
		Drives:       s.buildPreviewDrives(ctx, bundle),
	})
}

type syncMountApplySummary struct {
	SyncedCount      int
	MountedCount     int
	SkippedCount     int
	FailedMountCount int
	Results          []SyncMountApplyDriveResultDTO
}

func (s *Server) applySyncMountBundle(
	ctx context.Context,
	bundle syncmount.SyncMountBundle,
	selectedSet map[string]bool,
	policy string,
	autoMount bool,
	allowCrypt bool,
) syncMountApplySummary {
	results := make([]SyncMountApplyDriveResultDTO, 0, len(bundle.Drives))
	syncedCount := 0
	mountedCount := 0
	skippedCount := 0
	failedMountCount := 0

	for _, d := range bundle.Drives {
		if len(selectedSet) > 0 && !selectedSet[d.AccountID] {
			continue
		}

		accID := d.AccountID
		vfsPath := normalizeBrowserVFSPath(d.VFSPath)
		mntID := "mnt-sync-" + accID
		if len(mntID) > 64 {
			mntID = mntID[:64]
		}

		if !allowCrypt && d.Crypt != nil && d.Crypt.Enabled {
			skippedCount++
			results = append(results, SyncMountApplyDriveResultDTO{
				AccountID: accID,
				Label:     d.Label,
				VFSPath:   vfsPath,
				Status:    "skipped",
				Message:   "接收端（电视）禁止同步加密网盘，已自动跳过",
			})
			continue
		}

		_, accErr := s.cfg.Store.GetAccount(ctx, accID)
		accExists := accErr == nil
		existingByPath, pathErr := s.cfg.Store.GetMountByPath(ctx, vfsPath)
		pathExists := pathErr == nil && existingByPath.AccountID != accID

		if accExists || pathExists {
			if policy == "skip" {
				skippedCount++
				results = append(results, SyncMountApplyDriveResultDTO{
					AccountID: accID,
					Label:     d.Label,
					VFSPath:   vfsPath,
					Status:    "skipped",
					Message:   "本机已存在同名或同路径网盘，已按策略跳过",
				})
				continue
			}
			if policy == "keep_new" {
				suffix, _ := randomHex(3)
				accID = d.AccountID + "-" + suffix
				vfsPath = vfsPath + "-" + suffix
				mntID = "mnt-sync-" + accID
			} else if policy == "overwrite" && pathExists {
				_ = s.cfg.Store.DeleteMount(ctx, existingByPath.ID)
			}
		}

		plainCred, decErr := base64.StdEncoding.DecodeString(d.CredentialPlainB64)
		if decErr != nil {
			failedMountCount++
			results = append(results, SyncMountApplyDriveResultDTO{
				AccountID:  accID,
				Label:      d.Label,
				VFSPath:    vfsPath,
				Status:     "failed",
				MountError: "解码网盘凭证失败",
			})
			continue
		}
		cipherBlob, nonce, sErr := s.cfg.Vault.SealCredential(accID, plainCred)
		vault.WipeBytes(plainCred)
		if sErr != nil {
			failedMountCount++
			results = append(results, SyncMountApplyDriveResultDTO{
				AccountID:  accID,
				Label:      d.Label,
				VFSPath:    vfsPath,
				Status:     "failed",
				MountError: "本机保险箱重封凭证失败: " + sErr.Error(),
			})
			continue
		}

		acc := store.Account{
			ID:            accID,
			Driver:        d.Driver,
			Label:         d.Label,
			Proxy:         d.Proxy,
			UseOnlineAPI:  d.UseOnlineAPI,
			ExtraJSON:     d.ExtraJSON,
			PrimaryDriver: d.PrimaryDriver,
			BackupDriver:  d.BackupDriver,
			Status:        "ok",
		}
		if err := s.cfg.Store.SaveAccountWithCredential(ctx, acc, store.Credential{
			AccountID: accID,
			Cipher:    cipherBlob,
			Nonce:     nonce,
		}); err != nil {
			failedMountCount++
			results = append(results, SyncMountApplyDriveResultDTO{
				AccountID:  accID,
				Label:      d.Label,
				VFSPath:    vfsPath,
				Status:     "failed",
				MountError: err.Error(),
			})
			continue
		}

		// 清空桌面端 Windows 盘符，由本机平台层按需分配挂载槽位。
		existingMnt, emErr := s.cfg.Store.GetMountByPath(ctx, vfsPath)
		if emErr == nil && existingMnt.ID != "" {
			mntID = existingMnt.ID
		}
		mnt := store.Mount{
			ID:         mntID,
			AccountID:  accID,
			VFSPath:    vfsPath,
			RootID:     d.RootID,
			Letter:     "",
			Profile:    d.Profile,
			ReadOnly:   d.ReadOnly,
			AutoMount:  d.AutoMount,
			LinkMode:   d.LinkMode,
			VolumeName: d.VolumeName,
		}
		if err := s.cfg.Store.SaveMount(ctx, mnt); err != nil {
			failedMountCount++
			results = append(results, SyncMountApplyDriveResultDTO{
				AccountID:  accID,
				Label:      d.Label,
				VFSPath:    vfsPath,
				Status:     "failed",
				MountError: err.Error(),
			})
			continue
		}

		if allowCrypt && d.Crypt != nil && d.Crypt.Enabled {
			env := cryptMountEnvelope{
				Enabled:      true,
				EncryptNames: d.Crypt.EncryptNames,
				ScopePrefix:  d.Crypt.ScopePrefix,
				SaltB64:      d.Crypt.SaltB64,
				UpdatedAt:    time.Now().Unix(),
			}
			if d.Crypt.PassphrasePlainB64 != "" {
				if pPlain, pErr := base64.StdEncoding.DecodeString(d.Crypt.PassphrasePlainB64); pErr == nil {
					if cBlob, nBlob, csErr := s.cfg.Vault.SealCredential("crypt:"+mnt.ID, pPlain); csErr == nil {
						env.CipherB64 = base64.RawStdEncoding.EncodeToString(cBlob)
						env.NonceB64 = base64.RawStdEncoding.EncodeToString(nBlob)
					}
					vault.WipeBytes(pPlain)
				}
			}
			if rawEnv, mErr := json.Marshal(env); mErr == nil {
				_ = s.cfg.Store.SetPref(ctx, prefCryptMountPrefix+mnt.ID, string(rawEnv))
			}
		}

		syncedCount++
		if !autoMount || s.cfg.DriverMgr == nil {
			msg := "已同步配置与凭证，可稍后手动挂载"
			if autoMount && s.cfg.DriverMgr == nil {
				msg = "已同步配置与凭证（当前实例未初始化挂载驱动）"
			}
			results = append(results, SyncMountApplyDriveResultDTO{
				AccountID: accID,
				Label:     d.Label,
				VFSPath:   vfsPath,
				Status:    "synced_pending",
				Message:   msg,
			})
			continue
		}

		mCtx, mCancel := context.WithTimeout(ctx, 15*time.Second)
		actErr := s.ActivateMount(mCtx, mnt)
		mCancel()
		if actErr != nil {
			failedMountCount++
			results = append(results, SyncMountApplyDriveResultDTO{
				AccountID:  accID,
				Label:      d.Label,
				VFSPath:    vfsPath,
				Status:     "synced_pending",
				MountError: actErr.Error(),
				Message:    "凭证已安全同步，但自动挂载暂未完成，请检查网络或代理后重试挂载",
			})
			continue
		}
		mountedCount++
		results = append(results, SyncMountApplyDriveResultDTO{
			AccountID: accID,
			Label:     d.Label,
			VFSPath:   vfsPath,
			Status:    "synced_mounted",
			Message:   "已同步并自动挂载就绪",
		})
	}

	return syncMountApplySummary{
		SyncedCount:      syncedCount,
		MountedCount:     mountedCount,
		SkippedCount:     skippedCount,
		FailedMountCount: failedMountCount,
		Results:          results,
	}
}

func (s *Server) handleApplySyncMount(w http.ResponseWriter, r *http.Request) {
	s.ensureSyncMountInfra()
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	if s.isVaultLocked() {
		writeJSONErrorWithCode(w, http.StatusLocked, syncmount.CodeVaultLocked, "保险箱已锁定，请先解锁主密码后再执行同步挂载")
		return
	}

	var req struct {
		StagingID          string   `json:"staging_id"`
		SelectedAccountIDs []string `json:"selected_account_ids"`
		ConflictPolicy     string   `json:"conflict_policy"` // skip | overwrite | keep_new
		AutoMount          *bool    `json:"auto_mount"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "应用同步请求参数非法")
		return
	}

	entry, ok := s.syncMountStage.take(strings.TrimSpace(req.StagingID))
	if !ok {
		writeJSONErrorWithCode(w, http.StatusGone, syncmount.CodeTicketExpired, "预览会话已过期，请重新扫码")
		return
	}
	defer entry.wipe()

	policy := strings.ToLower(strings.TrimSpace(req.ConflictPolicy))
	if policy == "" {
		policy = "skip"
	}
	if policy != "skip" && policy != "overwrite" && policy != "keep_new" {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "conflict_policy 仅支持 skip / overwrite / keep_new")
		return
	}
	autoMount := true
	if req.AutoMount != nil {
		autoMount = *req.AutoMount
	}

	selectedSet := make(map[string]bool)
	for _, id := range req.SelectedAccountIDs {
		selectedSet[strings.TrimSpace(id)] = true
	}

	summary := s.applySyncMountBundle(ctx, entry.bundle, selectedSet, policy, autoMount, true)

	s.markSyncMountTicketConsumed(ctx, entry.ticketID, entry.expiresAt)

	if entry.mode == "lan" && entry.lanEndpoint != "" && len(entry.lanKAuth) > 0 {
		go func(ep, sid, nonce string, kAuth []byte, cnt int) {
			ackBody, _ := json.Marshal(map[string]any{"synced_count": cnt})
			tsStr := strconv.FormatInt(time.Now().Unix(), 10)
			ackCtx, cancelAck := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancelAck()
			req, rErr := http.NewRequestWithContext(ackCtx, http.MethodPost, "http://"+ep+"/sync/v1/ack", bytes.NewReader(ackBody))
			if rErr != nil {
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set(syncmount.HeaderSID, sid)
			req.Header.Set(syncmount.HeaderNonce, nonce)
			req.Header.Set(syncmount.HeaderTS, tsStr)
			req.Header.Set(syncmount.HeaderProof, syncmount.SignLANRequest(kAuth, http.MethodPost, "/sync/v1/ack", sid, nonce, tsStr, ackBody))
			resp, dErr := (&http.Client{Timeout: 4 * time.Second}).Do(req)
			if dErr == nil && resp != nil && resp.Body != nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
		}(entry.lanEndpoint, entry.ticketID, entry.lanNonce, append([]byte(nil), entry.lanKAuth...), summary.SyncedCount)
	}

	s.RecordAuditEvent("", "sync_mount", "apply", "/", 0, nil, fmt.Sprintf("mode=%s synced=%d mounted=%d skipped=%d", entry.mode, summary.SyncedCount, summary.MountedCount, summary.SkippedCount))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                 true,
		"synced_count":       summary.SyncedCount,
		"mounted_count":      summary.MountedCount,
		"skipped_count":      summary.SkippedCount,
		"failed_mount_count": summary.FailedMountCount,
		"results":            summary.Results,
	})
}

func (s *Server) handleDecodeSyncMountImage(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, share.MaxQRImageBytes+256*1024)
	var imgReader io.Reader
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		mr, err := r.MultipartReader()
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "解析二维码图片表单失败")
			return
		}
		var data []byte
		for i := 0; i < 8; i++ {
			part, pErr := mr.NextPart()
			if errors.Is(pErr, io.EOF) {
				break
			}
			if pErr != nil {
				writeJSONError(w, http.StatusBadRequest, "读取图片分段失败")
				return
			}
			if data == nil && (part.FormName() == "file" || part.FormName() == "image" || part.FileName() != "") {
				d, rdErr := io.ReadAll(io.LimitReader(part, share.MaxQRImageBytes+1))
				_ = part.Close()
				if rdErr != nil {
					writeJSONError(w, http.StatusBadRequest, "读取二维码图片内容失败")
					return
				}
				data = d
				continue
			}
			_ = part.Close()
		}
		if len(data) == 0 {
			writeJSONError(w, http.StatusBadRequest, "未找到二维码图片文件")
			return
		}
		imgReader = bytes.NewReader(data)
	} else {
		imgReader = r.Body
	}
	text, _, _, _, err := share.DecodeQRText(imgReader)
	if err != nil {
		writeJSONErrorWithCode(w, http.StatusUnprocessableEntity, syncmount.CodeInvalidQRFormat, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"raw_text": text})
}

func writeSyncMountErr(w http.ResponseWriter, defaultStatus int, err error) {
	var se *syncmount.SyncError
	if errors.As(err, &se) && se != nil {
		st := defaultStatus
		switch se.Code {
		case syncmount.CodeTicketExpired, syncmount.CodeTicketAlreadyUsed:
			st = http.StatusGone
		case syncmount.CodeInvalidPIN:
			st = http.StatusUnauthorized
		case syncmount.CodeRateLimited:
			st = http.StatusTooManyRequests
		case syncmount.CodeVaultLocked:
			st = http.StatusLocked
		case syncmount.CodeLANUnreachable:
			st = http.StatusBadGateway
		}
		writeJSONErrorWithCode(w, st, se.Code, se.Message)
		return
	}
	writeJSONError(w, errs.HTTPStatus(err), err.Error())
}

// validatePrivateLANEndpoint 校验目标地址为合法的私网、CGNAT(Tailscale) 或回环 IP:端口（防范 SSRF）。
func validatePrivateLANEndpoint(ep string) (string, error) {
	trimmed := strings.TrimSpace(ep)
	trimmed = strings.TrimPrefix(trimmed, "http://")
	trimmed = strings.TrimPrefix(trimmed, "https://")
	trimmed = strings.TrimSuffix(trimmed, "/")
	host, portStr, err := net.SplitHostPort(trimmed)
	if err != nil {
		return "", fmt.Errorf("目标地址格式非法（应为 局域网IP:端口）")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", fmt.Errorf("目标端口非法（1-65535）")
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil {
		return "", fmt.Errorf("仅允许使用局域网 IP 地址，不支持域名或公网地址")
	}
	if addr.Is4In6() {
		addr = addr.Unmap()
	}
	if !addr.IsPrivate() && !apiCGNATPrefix.Contains(addr) && !addr.IsLoopback() {
		return "", fmt.Errorf("出于安全限制，仅允许连接同一局域网私网或 Tailscale 地址")
	}
	return net.JoinHostPort(addr.String(), strconv.Itoa(port)), nil
}

type syncMountReceiveInfoDTO struct {
	OK           bool                `json:"ok"`
	SID          string              `json:"sid"`
	TargetDevice string              `json:"target_device"`
	DFP          string              `json:"dfp"`
	AllowCrypt   bool                `json:"allow_crypt"`
	ExpiresAt    int64               `json:"expires_at"`
	ServerTime   int64               `json:"server_time"`
	KDF          syncmount.KDFParams `json:"kdf"`
	Salt         string              `json:"salt"`
}

type syncMountProbeResult struct {
	Endpoint  string
	AuthMode  string
	Info      syncMountReceiveInfoDTO
	MasterKey []byte
}

func (s *Server) handleCreateSyncMountReceiveSession(w http.ResponseWriter, r *http.Request) {
	s.ensureSyncMountInfra()
	if s.isVaultLocked() {
		writeJSONErrorWithCode(w, http.StatusLocked, syncmount.CodeVaultLocked, "保险箱已锁定，请先解锁主密码后再开启接收配对")
		return
	}

	var req struct {
		TTLSeconds     int      `json:"ttl_seconds"`
		AllowCrypt     bool     `json:"allow_crypt"`
		ConflictPolicy string   `json:"conflict_policy"`
		BindIPs        []string `json:"bind_ips"`
		TargetDevice   string   `json:"target_device"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "创建接收配对参数非法")
			return
		}
	}

	policy := strings.ToLower(strings.TrimSpace(req.ConflictPolicy))
	if policy == "" {
		policy = "skip"
	}
	if policy != "skip" && policy != "overwrite" && policy != "keep_new" {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "conflict_policy 仅支持 skip / overwrite / keep_new")
		return
	}

	ttlSec := req.TTLSeconds
	if ttlSec <= 0 {
		ttlSec = syncmount.DefaultTTLSec
	}
	if ttlSec < syncmount.MinTTLSec {
		ttlSec = syncmount.MinTTLSec
	}
	if ttlSec > syncmount.MaxTTLSec {
		ttlSec = syncmount.MaxTTLSec
	}
	expUnix := time.Now().Unix() + int64(ttlSec)

	ips := make([]string, 0, 3)
	for _, rawIP := range req.BindIPs {
		trimmed := strings.TrimSpace(rawIP)
		if trimmed != "" {
			ips = append(ips, trimmed)
		}
		if len(ips) >= 3 {
			break
		}
	}
	if len(ips) == 0 {
		for _, uStr := range discoverPrivateLANURLs("8730") {
			if u, uErr := url.Parse(uStr); uErr == nil {
				if host := u.Hostname(); host != "" {
					ips = append(ips, host)
				}
			}
			if len(ips) >= 3 {
				break
			}
		}
	}
	if len(ips) == 0 {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeLANUnreachable, "未检测到可用局域网私网网卡，请确认设备已连接同一 Wi-Fi 或网线")
		return
	}

	sid, err := syncmount.GenerateRandomID()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	pin, err := syncmount.GeneratePIN6()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	masterKey := make([]byte, 32)
	if _, err := rand.Read(masterKey); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer vault.WipeBytes(masterKey)

	kdf := activeSyncMountKDF()
	pinBytes := []byte(pin)
	pinKey := syncMountArgonDerive(pinBytes, salt, kdf)
	vault.WipeBytes(pinBytes)
	defer vault.WipeBytes(pinKey)

	targetDevice := strings.TrimSpace(req.TargetDevice)
	if targetDevice == "" {
		hostName, _ := os.Hostname()
		if hostName == "" {
			hostName = "RockPan"
		}
		targetDevice = fmt.Sprintf("%s (%s)", hostName, runtime.GOOS)
	}
	dfp := syncmount.DeriveDeviceFingerprint(targetDevice)
	allowCrypt := req.AllowCrypt

	mux := http.NewServeMux()
	mux.HandleFunc("/sync/v1/", func(rw http.ResponseWriter, rq *http.Request) {
		s.syncMountMgr.ServeReceiveHTTP(sid, rw, rq)
	})

	var endpoints []string
	var servers []*http.Server
	var listeners []net.Listener
	for _, ip := range ips {
		normAddr, _, vErr := gw.ValidateLANListenAddr(net.JoinHostPort(ip, "0"))
		if vErr != nil {
			continue
		}
		ln, lErr := net.Listen("tcp", normAddr)
		if lErr != nil {
			continue
		}
		hs := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		listeners = append(listeners, ln)
		servers = append(servers, hs)
		endpoints = append(endpoints, ln.Addr().String())
		go func(srv *http.Server, l net.Listener) {
			_ = srv.Serve(l)
		}(hs, ln)
	}
	if len(endpoints) == 0 {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeLANUnreachable, "无法在局域网网卡创建临时接收端口")
		return
	}

	onReceive := func(cbCtx context.Context, bundle syncmount.SyncMountBundle) (syncmount.ReceiveApplyResult, error) {
		if s.isVaultLocked() {
			return syncmount.ReceiveApplyResult{}, errors.New("vault_locked")
		}
		applyCtx, cancel := context.WithTimeout(cbCtx, 60*time.Second)
		defer cancel()
		sum := s.applySyncMountBundle(applyCtx, bundle, nil, policy, true, allowCrypt)
		s.RecordAuditEvent("", "sync_mount", "receive_push", "/", 0, nil,
			fmt.Sprintf("from=%s synced=%d mounted=%d skipped=%d", bundle.SourceDevice, sum.SyncedCount, sum.MountedCount, sum.SkippedCount))
		return syncmount.ReceiveApplyResult{
			SyncedCount:      sum.SyncedCount,
			MountedCount:     sum.MountedCount,
			SkippedCount:     sum.SkippedCount,
			FailedMountCount: sum.FailedMountCount,
			Results:          sum.Results,
		}, nil
	}

	if _, err := s.syncMountMgr.CreateReceiveSession(sid, expUnix, allowCrypt, targetDevice, dfp, kdf, salt, masterKey, pinKey, endpoints, servers, listeners, onReceive); err != nil {
		for _, ln := range listeners {
			_ = ln.Close()
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	uri, err := syncmount.EncodePushTicketURI(syncmount.PushTicket{
		V:          syncmount.FormatVersion,
		SID:        sid,
		Endpoints:  endpoints,
		Key:        masterKey,
		Exp:        expUnix,
		DeviceFP:   dfp,
		AllowCrypt: allowCrypt,
	})
	if err != nil {
		s.syncMountMgr.Revoke(sid)
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	png, err := qrcode.Encode(uri, qrcode.Medium, 280)
	if err != nil {
		s.syncMountMgr.Revoke(sid)
		writeJSONError(w, http.StatusInternalServerError, "生成接收配对二维码失败")
		return
	}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	s.RecordAuditEvent("", "sync_mount", "create_receive_session", "/", 0, nil, fmt.Sprintf("allow_crypt=%v eps=%d", allowCrypt, len(endpoints)))
	writeJSON(w, http.StatusOK, map[string]any{
		"session_id":    sid,
		"mode":          "push",
		"status":        syncmount.StatusPending,
		"pin":           pin,
		"expires_at":    expUnix,
		"allow_crypt":   allowCrypt,
		"target_device": targetDevice,
		"endpoints":     endpoints,
		"qr_uri":        uri,
		"qr_data_url":   dataURL,
	})
}

func (s *Server) handleGetSyncMountReceiveSession(w http.ResponseWriter, _ *http.Request, id string) {
	s.ensureSyncMountInfra()
	snap, ok := s.syncMountMgr.GetStatus(strings.TrimSpace(id))
	if !ok || snap.Mode != "push" {
		writeJSONErrorWithCode(w, http.StatusNotFound, syncmount.CodeTicketExpired, "接收配对会话不存在或已清理")
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleRevokeSyncMountReceiveSession(w http.ResponseWriter, _ *http.Request, id string) {
	s.ensureSyncMountInfra()
	s.syncMountMgr.Revoke(strings.TrimSpace(id))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": syncmount.StatusRevoked})
}

func (s *Server) probePushReceiver(ctx context.Context, rawQRURI, rawEndpoint string) (syncMountProbeResult, int, string, []byte) {
	trimmedQR := strings.TrimSpace(rawQRURI)
	trimmedEP := strings.TrimSpace(rawEndpoint)

	var candidates []string
	var authMode string
	var ticket *syncmount.PushTicket

	if trimmedQR != "" {
		t, err := syncmount.ParseAndVerifyPushTicketURI(trimmedQR, time.Now())
		if err != nil {
			var se *syncmount.SyncError
			code := syncmount.CodeInvalidQRFormat
			if errors.As(err, &se) {
				code = se.Code
			}
			return syncMountProbeResult{}, http.StatusBadRequest, code, mustMarshalSyncErr(code, err.Error())
		}
		ticket = &t
		authMode = syncmount.AuthModeQRPIN
		for _, ep := range t.Endpoints {
			if validEP, vErr := validatePrivateLANEndpoint(ep); vErr == nil {
				candidates = append(candidates, validEP)
			}
		}
		if len(candidates) == 0 {
			vault.WipeBytes(t.Key)
			return syncMountProbeResult{}, http.StatusBadRequest, syncmount.CodeLANUnreachable, mustMarshalSyncErr(syncmount.CodeLANUnreachable, "配对二维码不包含合法的局域网私网地址")
		}
	} else {
		validEP, vErr := validatePrivateLANEndpoint(trimmedEP)
		if vErr != nil {
			return syncMountProbeResult{}, http.StatusBadRequest, syncmount.CodeLANUnreachable, mustMarshalSyncErr(syncmount.CodeLANUnreachable, vErr.Error())
		}
		authMode = syncmount.AuthModePIN
		candidates = []string{validEP}
	}

	probeCtx, probeCancel := context.WithTimeout(ctx, syncMountOverallTimeout)
	defer probeCancel()
	httpCli := &http.Client{Timeout: syncMountPingTimeout}

	type probeResp struct {
		ep     string
		status int
		body   []byte
		err    error
	}
	ch := make(chan probeResp, len(candidates))
	for _, ep := range candidates {
		go func(endpoint string) {
			req, rErr := http.NewRequestWithContext(probeCtx, http.MethodGet, "http://"+endpoint+"/sync/v1/receive-info", nil)
			if rErr != nil {
				ch <- probeResp{ep: endpoint, err: rErr}
				return
			}
			resp, dErr := httpCli.Do(req)
			if dErr != nil {
				ch <- probeResp{ep: endpoint, err: dErr}
				return
			}
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
			_ = resp.Body.Close()
			ch <- probeResp{ep: endpoint, status: resp.StatusCode, body: b}
		}(ep)
	}

	var chosenEP string
	var chosenBody []byte
	var lastStatus int
	var lastBody []byte
	for i := 0; i < len(candidates); i++ {
		res := <-ch
		if res.err != nil {
			continue
		}
		if res.status == http.StatusOK {
			chosenEP = res.ep
			chosenBody = res.body
			probeCancel()
			break
		}
		lastStatus = res.status
		lastBody = res.body
	}

	if chosenEP == "" {
		if ticket != nil {
			vault.WipeBytes(ticket.Key)
		}
		if lastStatus > 0 {
			return syncMountProbeResult{}, lastStatus, "", lastBody
		}
		return syncMountProbeResult{}, http.StatusBadGateway, syncmount.CodeLANUnreachable, mustMarshalSyncErr(syncmount.CodeLANUnreachable, "无法连接目标设备，请确认双方在同一 Wi-Fi 并停留在电视「手机 / 电脑一键同步」页面")
	}

	var info syncMountReceiveInfoDTO
	if err := json.Unmarshal(chosenBody, &info); err != nil || !info.OK || strings.TrimSpace(info.SID) == "" {
		if ticket != nil {
			vault.WipeBytes(ticket.Key)
		}
		return syncMountProbeResult{}, http.StatusBadGateway, syncmount.CodeInvalidQRFormat, mustMarshalSyncErr(syncmount.CodeInvalidQRFormat, "目标设备返回了非法的同步配对信息")
	}
	if ticket != nil {
		if info.SID != ticket.SID || info.AllowCrypt != ticket.AllowCrypt {
			vault.WipeBytes(ticket.Key)
			return syncMountProbeResult{}, http.StatusBadRequest, syncmount.CodeSignatureMismatch, mustMarshalSyncErr(syncmount.CodeSignatureMismatch, "接收端会话与二维码签名不匹配，已拦截推送")
		}
	}

	var masterKey []byte
	if ticket != nil {
		masterKey = ticket.Key
	}
	return syncMountProbeResult{
		Endpoint:  chosenEP,
		AuthMode:  authMode,
		Info:      info,
		MasterKey: masterKey,
	}, http.StatusOK, "", nil
}

func mustMarshalSyncErr(code, msg string) []byte {
	b, _ := json.Marshal(map[string]any{"code": code, "error": msg})
	return b
}

func (s *Server) handleProbeSyncMountPush(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var req struct {
		QRURI    string `json:"qr_uri"`
		Endpoint string `json:"endpoint"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "探测请求参数非法")
		return
	}
	if strings.TrimSpace(req.QRURI) == "" && strings.TrimSpace(req.Endpoint) == "" {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "请提供电视配对二维码内容或局域网 IP:端口")
		return
	}

	probe, status, _, errBody := s.probePushReceiver(ctx, req.QRURI, req.Endpoint)
	defer vault.WipeBytes(probe.MasterKey)
	if status != http.StatusOK {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_, _ = w.Write(errBody)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"mode":          probe.AuthMode,
		"sid":           probe.Info.SID,
		"endpoint":      probe.Endpoint,
		"target_device": probe.Info.TargetDevice,
		"allow_crypt":   probe.Info.AllowCrypt,
		"expires_at":    probe.Info.ExpiresAt,
	})
}

func (s *Server) handlePushSyncMountToPeer(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	if s.isVaultLocked() {
		writeJSONErrorWithCode(w, http.StatusLocked, syncmount.CodeVaultLocked, "保险箱已锁定，请先解锁主密码后再推送网盘")
		return
	}

	var req struct {
		QRURI        string   `json:"qr_uri"`
		Endpoint     string   `json:"endpoint"`
		PIN          string   `json:"pin"`
		DriveIDs     []string `json:"drive_ids"`
		IncludeCrypt bool     `json:"include_crypt"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "推送请求参数格式非法")
		return
	}
	if len(req.DriveIDs) == 0 {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "请至少选择一个要推送的网盘")
		return
	}
	if err := syncmount.ValidatePIN6(req.PIN); err != nil {
		writeSyncMountErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(req.QRURI) == "" && strings.TrimSpace(req.Endpoint) == "" {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "请提供目标设备配对二维码或局域网 IP:端口")
		return
	}

	probe, status, _, errBody := s.probePushReceiver(ctx, req.QRURI, req.Endpoint)
	defer vault.WipeBytes(probe.MasterKey)
	if status != http.StatusOK {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_, _ = w.Write(errBody)
		return
	}

	if !probe.Info.AllowCrypt && req.IncludeCrypt {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "目标设备（电视端）禁止同步加密网盘，请取消勾选加密盘")
		return
	}

	bundle, err := s.buildSyncMountBundle(ctx, req.DriveIDs, req.IncludeCrypt && probe.Info.AllowCrypt, probe.Info.SID)
	if err != nil {
		if err.Error() == "vault_locked" {
			writeJSONErrorWithCode(w, http.StatusLocked, syncmount.CodeVaultLocked, "保险箱已锁定")
			return
		}
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, err.Error())
		return
	}
	defer func() {
		for i := range bundle.Drives {
			bundle.Drives[i].CredentialPlainB64 = ""
			if bundle.Drives[i].Crypt != nil {
				bundle.Drives[i].Crypt.PassphrasePlainB64 = ""
			}
		}
	}()

	salt, err := base64.RawURLEncoding.DecodeString(probe.Info.Salt)
	if err != nil || len(salt) != 16 {
		writeJSONErrorWithCode(w, http.StatusBadGateway, syncmount.CodeInvalidQRFormat, "接收端盐值损坏，请刷新电视配对码")
		return
	}
	pinBytes := []byte(strings.TrimSpace(req.PIN))
	pinKey := syncMountArgonDerive(pinBytes, salt, probe.Info.KDF)
	vault.WipeBytes(pinBytes)
	defer vault.WipeBytes(pinKey)

	keys, err := syncmount.DerivePushSessionKeys(pinKey, salt, probe.MasterKey, probe.AuthMode)
	if err != nil {
		writeSyncMountErr(w, http.StatusBadRequest, err)
		return
	}
	defer keys.Wipe()

	sealed, err := syncmount.SealPushPayload(bundle, keys.Enc, probe.Info.SID, probe.Info.ExpiresAt, probe.Info.DFP, probe.AuthMode)
	if err != nil {
		writeSyncMountErr(w, http.StatusInternalServerError, err)
		return
	}

	clientNonce, _ := syncmount.GenerateRandomID()
	tsStr := strconv.FormatInt(time.Now().Unix(), 10)
	pushReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+probe.Endpoint+"/sync/v1/push", bytes.NewReader(sealed))
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	pushReq.Header.Set("Content-Type", "application/octet-stream")
	pushReq.Header.Set(syncmount.HeaderSID, probe.Info.SID)
	pushReq.Header.Set(syncmount.HeaderNonce, clientNonce)
	pushReq.Header.Set(syncmount.HeaderTS, tsStr)
	pushReq.Header.Set(syncmount.HeaderAuthMode, probe.AuthMode)
	pushReq.Header.Set(syncmount.HeaderProof, syncmount.SignLANRequest(keys.Auth, http.MethodPost, "/sync/v1/push", probe.Info.SID, clientNonce, tsStr, sealed))

	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(pushReq)
	if err != nil {
		writeJSONErrorWithCode(w, http.StatusBadGateway, syncmount.CodeLANUnreachable, "向目标设备发送同步数据时连接中断，请检查网络后重试")
		return
	}
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(respBody)
		return
	}

	s.RecordAuditEvent("", "sync_mount", "push_to_peer", "/", 0, nil,
		fmt.Sprintf("mode=%s target=%s drives=%d", probe.AuthMode, probe.Info.TargetDevice, len(bundle.Drives)))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(respBody)
}
