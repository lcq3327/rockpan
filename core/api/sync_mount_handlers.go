package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lcq3327/rockpan/core/driver"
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
	prefSyncMountConsumed        = "sync_mount.consumed.v1"
	syncMountStagingTTL          = 180 * time.Second
	syncMountMaxStaging          = 8
	syncMountMaxClientNonces     = 64
	syncMountMaxConsumedTickets  = 256
	syncMountMaxBodyBytes        = 512 * 1024
	syncMountPingTimeout         = 2 * time.Second
	syncMountOverallTimeout      = 5 * time.Second
	syncMountApplyMaxConcurrency = 4
	syncMountApplyDriveTimeout   = 15 * time.Second
	syncMountApplyOverallTimeout = 65 * time.Second
	syncMountQRModuleScale       = -6
	syncMountFirewallHint        = "若手机无法连接局域网，请确认手机与电脑处于同一 Wi-Fi，并在 Windows 防火墙放行 RockPan 专用网络入站访问，或点击一键切换「离线二维码」。"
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
	e.bundle.Wipe()
	vault.WipeBytes(e.lanKAuth)
	e.lanKAuth = nil
}

type lanClientNonceEntry struct {
	nonce     string
	expiresAt int64
	createdAt time.Time
}

type syncMountStagingDriveMeta struct {
	AccountID  string
	DriverType string
	Label      string
	VolumeName string
	VFSPath    string
	Profile    string
	ReadOnly   bool
	AutoMount  bool
	HasCrypt   bool
}

type syncMountStagingPreviewSnapshot struct {
	StagingID     string
	TicketID      string
	Mode          string
	ExpiresAt     int64
	SourceDevice  string
	Drives        []syncMountStagingDriveMeta
	ExtrasPreview *SyncMountExtrasPreviewDTO
}

func newSyncMountLANHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

type stagingTicketRef struct {
	ticketID  string
	expiresAt int64
}

type syncMountStagingStore struct {
	mu              sync.Mutex
	entries         map[string]*syncMountStagingEntry
	pinFails        map[string]int
	clientNonces    map[string]lanClientNonceEntry
	inflightTickets map[string]struct{}
	consumedTickets map[string]int64
	stagingToTicket map[string]stagingTicketRef
}

func newSyncMountStagingStore() *syncMountStagingStore {
	return &syncMountStagingStore{
		entries:         make(map[string]*syncMountStagingEntry),
		pinFails:        make(map[string]int),
		clientNonces:    make(map[string]lanClientNonceEntry),
		inflightTickets: make(map[string]struct{}),
		consumedTickets: make(map[string]int64),
		stagingToTicket: make(map[string]stagingTicketRef),
	}
}

func (st *syncMountStagingStore) pruneConsumedLocked(nowUnix int64) {
	for k, exp := range st.consumedTickets {
		if exp+syncmount.ClockSkewToleranceSec < nowUnix {
			delete(st.consumedTickets, k)
		}
	}
	for sid, ref := range st.stagingToTicket {
		if ref.expiresAt+syncmount.ClockSkewToleranceSec < nowUnix {
			delete(st.stagingToTicket, sid)
		}
	}
}

func (st *syncMountStagingStore) isTicketBlockedLocked(ticketID string, nowUnix int64) bool {
	if ticketID == "" {
		return false
	}
	if _, inflight := st.inflightTickets[ticketID]; inflight {
		return true
	}
	if exp, consumed := st.consumedTickets[ticketID]; consumed && exp+syncmount.ClockSkewToleranceSec >= nowUnix {
		return true
	}
	return false
}

func (st *syncMountStagingStore) isTicketBlocked(ticketID string) bool {
	if ticketID == "" {
		return false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	nowUnix := time.Now().Unix()
	st.pruneConsumedLocked(nowUnix)
	return st.isTicketBlockedLocked(ticketID, nowUnix)
}

func (st *syncMountStagingStore) recordConsumedLocked(ticketID string, expUnix, nowUnix int64) {
	if ticketID == "" {
		return
	}
	clamped := expUnix
	if clamped < nowUnix {
		clamped = nowUnix
	}
	if clamped > nowUnix+86400 {
		clamped = nowUnix + 86400
	}
	if _, exists := st.consumedTickets[ticketID]; !exists {
		for len(st.consumedTickets) >= syncMountMaxConsumedTickets {
			var victimK string
			var victimExp int64
			for k, v := range st.consumedTickets {
				if victimK == "" || v < victimExp || (v == victimExp && k < victimK) {
					victimK = k
					victimExp = v
				}
			}
			if victimK == "" {
				break
			}
			delete(st.consumedTickets, victimK)
		}
	}
	st.consumedTickets[ticketID] = clamped
}

func (st *syncMountStagingStore) recordStagingTicketLocked(stagingID, ticketID string, expUnix, nowUnix int64) {
	if stagingID == "" || ticketID == "" {
		return
	}
	clamped := expUnix
	if clamped < nowUnix {
		clamped = nowUnix
	}
	if clamped > nowUnix+86400 {
		clamped = nowUnix + 86400
	}
	if _, exists := st.stagingToTicket[stagingID]; !exists {
		for len(st.stagingToTicket) >= syncMountMaxConsumedTickets {
			var victimK string
			var victimExp int64
			for k, v := range st.stagingToTicket {
				if victimK == "" || v.expiresAt < victimExp || (v.expiresAt == victimExp && k < victimK) {
					victimK = k
					victimExp = v.expiresAt
				}
			}
			if victimK == "" {
				break
			}
			delete(st.stagingToTicket, victimK)
		}
	}
	st.stagingToTicket[stagingID] = stagingTicketRef{ticketID: ticketID, expiresAt: clamped}
}

func (st *syncMountStagingStore) getOrCreateClientNonce(ticketID string, expUnix int64) string {
	st.mu.Lock()
	defer st.mu.Unlock()
	nowTime := time.Now()
	now := nowTime.Unix()
	for k, v := range st.clientNonces {
		if v.expiresAt+syncmount.ClockSkewToleranceSec < now {
			delete(st.clientNonces, k)
		}
	}
	if existing, ok := st.clientNonces[ticketID]; ok && existing.nonce != "" {
		return existing.nonce
	}
	clampedExp := expUnix
	maxExp := now + syncmount.MaxTTLSec + syncmount.ClockSkewToleranceSec
	if clampedExp > maxExp {
		clampedExp = maxExp
	}
	for len(st.clientNonces) >= syncMountMaxClientNonces {
		var victimK string
		var victimE lanClientNonceEntry
		for k, v := range st.clientNonces {
			if victimK == "" ||
				v.expiresAt < victimE.expiresAt ||
				(v.expiresAt == victimE.expiresAt && v.createdAt.Before(victimE.createdAt)) ||
				(v.expiresAt == victimE.expiresAt && v.createdAt.Equal(victimE.createdAt) && k < victimK) {
				victimK = k
				victimE = v
			}
		}
		if victimK == "" {
			break
		}
		delete(st.clientNonces, victimK)
	}
	nonce, _ := syncmount.GenerateRandomID()
	st.clientNonces[ticketID] = lanClientNonceEntry{
		nonce:     nonce,
		expiresAt: clampedExp,
		createdAt: nowTime,
	}
	return nonce
}

func (st *syncMountStagingStore) clearClientNonce(ticketID string) {
	st.mu.Lock()
	delete(st.clientNonces, ticketID)
	st.mu.Unlock()
}

// findActiveLANPreviewSnapshot 在锁内提取同一 LAN 票据未过期暂存预览的非敏感值拷贝并续期，
// 杜绝 *syncMountStagingEntry 与凭证引用逃逸锁外导致数据竞争。
func (st *syncMountStagingStore) findActiveLANPreviewSnapshot(ticketID string) (syncMountStagingPreviewSnapshot, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	nowUnix := now.Unix()
	st.pruneConsumedLocked(nowUnix)
	if st.isTicketBlockedLocked(ticketID, nowUnix) {
		return syncMountStagingPreviewSnapshot{}, false
	}
	for k, v := range st.entries {
		if now.Sub(v.createdAt) > syncMountStagingTTL || nowUnix > v.expiresAt+syncmount.ClockSkewToleranceSec {
			v.wipe()
			delete(st.entries, k)
			continue
		}
		if v.ticketID == ticketID && v.mode == "lan" {
			v.createdAt = now
			drives := make([]syncMountStagingDriveMeta, len(v.bundle.Drives))
			for i, d := range v.bundle.Drives {
				drives[i] = syncMountStagingDriveMeta{
					AccountID:  d.AccountID,
					DriverType: d.Driver,
					Label:      d.Label,
					VolumeName: d.VolumeName,
					VFSPath:    d.VFSPath,
					Profile:    d.Profile,
					ReadOnly:   d.ReadOnly,
					AutoMount:  d.AutoMount,
					HasCrypt:   d.Crypt != nil && d.Crypt.Enabled,
				}
			}
			return syncMountStagingPreviewSnapshot{
				StagingID:     v.id,
				TicketID:      v.ticketID,
				Mode:          v.mode,
				ExpiresAt:     v.expiresAt,
				SourceDevice:  v.bundle.SourceDevice,
				Drives:        drives,
				ExtrasPreview: buildSyncMountExtrasPreview(v.bundle.Extras),
			}, true
		}
	}
	return syncMountStagingPreviewSnapshot{}, false
}

func (st *syncMountStagingStore) deleteByTicketID(ticketID string) {
	if ticketID == "" {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for k, v := range st.entries {
		if v.ticketID == ticketID {
			v.wipe()
			delete(st.entries, k)
		}
	}
}

// tryPut 在锁外先行校验 DB 消费态，再在锁内原子拒绝已进入 apply 或已消费票据的重复暂存（防慢预览回放）。
func (st *syncMountStagingStore) tryPut(e *syncMountStagingEntry, dbConsumed func() bool) bool {
	if e == nil {
		return false
	}
	if dbConsumed != nil && dbConsumed() {
		e.wipe()
		return false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	nowUnix := now.Unix()
	st.pruneConsumedLocked(nowUnix)
	if st.isTicketBlockedLocked(e.ticketID, nowUnix) {
		e.wipe()
		return false
	}
	for k, v := range st.entries {
		if now.Sub(v.createdAt) > syncMountStagingTTL || nowUnix > v.expiresAt+syncmount.ClockSkewToleranceSec {
			v.wipe()
			delete(st.entries, k)
		}
	}
	// 同一票据重复暂存时先擦除并移除旧条目，避免同一 ticketID 滞留多份凭证快照。
	if e.ticketID != "" {
		for k, v := range st.entries {
			if v.ticketID == e.ticketID {
				v.wipe()
				delete(st.entries, k)
			}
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
	return true
}

func (st *syncMountStagingStore) put(e *syncMountStagingEntry) {
	st.tryPut(e, nil)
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

// takeAndReserveForApply 原子取出暂存条目并登记 inflightTickets，确保同票据至多一个 apply 执行。
func (st *syncMountStagingStore) takeAndReserveForApply(stagingID string) (*syncMountStagingEntry, string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	nowUnix := now.Unix()
	st.pruneConsumedLocked(nowUnix)
	e, ok := st.entries[stagingID]
	if !ok {
		if ref, known := st.stagingToTicket[stagingID]; known && st.isTicketBlockedLocked(ref.ticketID, nowUnix) {
			return nil, syncmount.CodeTicketAlreadyUsed
		}
		return nil, syncmount.CodeTicketExpired
	}
	if st.isTicketBlockedLocked(e.ticketID, nowUnix) {
		st.recordStagingTicketLocked(stagingID, e.ticketID, e.expiresAt, nowUnix)
		e.wipe()
		delete(st.entries, stagingID)
		return nil, syncmount.CodeTicketAlreadyUsed
	}
	if now.Sub(e.createdAt) > syncMountStagingTTL || nowUnix > e.expiresAt+syncmount.ClockSkewToleranceSec {
		e.wipe()
		delete(st.entries, stagingID)
		return nil, syncmount.CodeTicketExpired
	}
	if e.ticketID != "" {
		st.inflightTickets[e.ticketID] = struct{}{}
	}
	st.recordStagingTicketLocked(stagingID, e.ticketID, e.expiresAt, nowUnix)
	delete(st.entries, stagingID)
	if e.ticketID != "" {
		for k, v := range st.entries {
			if v.ticketID == e.ticketID {
				st.recordStagingTicketLocked(k, v.ticketID, v.expiresAt, nowUnix)
				v.wipe()
				delete(st.entries, k)
			}
		}
	}
	return e, ""
}

func (st *syncMountStagingStore) releaseInflight(ticketID string) {
	if ticketID == "" {
		return
	}
	st.mu.Lock()
	delete(st.inflightTickets, ticketID)
	st.mu.Unlock()
}

func (st *syncMountStagingStore) markApplied(ticketID string, expUnix int64) {
	if ticketID == "" {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	nowUnix := time.Now().Unix()
	st.pruneConsumedLocked(nowUnix)
	st.recordConsumedLocked(ticketID, expUnix, nowUnix)
	delete(st.inflightTickets, ticketID)
	for k, v := range st.entries {
		if v.ticketID == ticketID {
			st.recordStagingTicketLocked(k, v.ticketID, v.expiresAt, nowUnix)
			v.wipe()
			delete(st.entries, k)
		}
	}
	delete(st.clientNonces, ticketID)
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
	for k := range st.clientNonces {
		delete(st.clientNonces, k)
	}
	for k := range st.inflightTickets {
		delete(st.inflightTickets, k)
	}
	for k := range st.consumedTickets {
		delete(st.consumedTickets, k)
	}
	for k := range st.stagingToTicket {
		delete(st.stagingToTicket, k)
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

// SyncMountExtrasSelection 描述发送端勾选或接收端确认导入的可选配置扩展项。
type SyncMountExtrasSelection struct {
	GlobalProxy bool `json:"global_proxy"`
	OAuthApps   bool `json:"oauth_apps"`
	UnionPools  bool `json:"union_pools"`
	Favorites   bool `json:"favorites"`
	MediaPrefs  bool `json:"media_prefs"`
}

func (s *SyncMountExtrasSelection) anySelected() bool {
	if s == nil {
		return false
	}
	return s.GlobalProxy || s.OAuthApps || s.UnionPools || s.Favorites || s.MediaPrefs
}

// SyncMountExtrasAvailabilityDTO 描述发送端当前可用于勾选同步的配置扩展摘要（零敏感明文）。
type SyncMountExtrasAvailabilityDTO struct {
	HasGlobalProxy    bool     `json:"has_global_proxy"`
	GlobalProxyActive bool     `json:"global_proxy_active"`
	GlobalProxyLabel  string   `json:"global_proxy_label,omitempty"`
	OAuthAppDrivers   []string `json:"oauth_app_drivers"`
	UnionPoolCount    int      `json:"union_pool_count"`
	FavoriteCount     int      `json:"favorite_count"`
	HasMediaPrefs     bool     `json:"has_media_prefs"`
}

// SyncMountExtrasPreviewDTO 描述接收端预览页展示的脱敏扩展配置清单（零敏感明文）。
type SyncMountExtrasPreviewDTO struct {
	HasGlobalProxy   bool     `json:"has_global_proxy,omitempty"`
	GlobalProxyLabel string   `json:"global_proxy_label,omitempty"`
	OAuthAppDrivers  []string `json:"oauth_app_drivers,omitempty"`
	UnionPoolCount   int      `json:"union_pool_count,omitempty"`
	FavoriteCount    int      `json:"favorite_count,omitempty"`
	HasMediaPrefs    bool     `json:"has_media_prefs,omitempty"`
}

// SyncMountLANIPsResponseDTO 为 GET /api/sync-mount/lan-ips 响应结构，返回排序网卡与可用配置扩展摘要。
type SyncMountLANIPsResponseDTO struct {
	Interfaces     []LANInterfaceInfoDTO          `json:"interfaces"`
	RecommendedIPs []string                       `json:"recommended_ips"`
	HasPhysicalLAN bool                           `json:"has_physical_lan"`
	FirewallHint   string                         `json:"firewall_hint"`
	ExtrasSummary  SyncMountExtrasAvailabilityDTO `json:"extras_summary"`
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
	SessionID       string                `json:"session_id"`
	Mode            string                `json:"mode"`
	Status          string                `json:"status"`
	PIN             string                `json:"pin,omitempty"`
	ExpiresAt       int64                 `json:"expires_at"`
	DriveCount      int                   `json:"drive_count"`
	FrameCount      int                   `json:"frame_count"`
	SourceBlocks    int                   `json:"source_blocks,omitempty"`
	RedundantFrames int                   `json:"redundant_frames,omitempty"`
	Frames          []SyncMountQRFrameDTO `json:"frames"`
	QRURI           string                `json:"qr_uri,omitempty"`
	QRDataURL       string                `json:"qr_data_url,omitempty"`
	Endpoints       []string              `json:"endpoints,omitempty"`
	SizeBytes       int                   `json:"size_bytes"`
	FallbackFrom    string                `json:"fallback_from,omitempty"`
	FallbackReason  string                `json:"fallback_reason,omitempty"`
	ExtrasIncluded  []string              `json:"extras_included,omitempty"`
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
	Extras       *SyncMountExtrasPreviewDTO `json:"extras,omitempty"`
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

func (s *Server) buildSyncMountExtrasAvailability(ctx context.Context) SyncMountExtrasAvailabilityDTO {
	out := SyncMountExtrasAvailabilityDTO{
		OAuthAppDrivers: []string{},
	}
	if s.cfg.Store == nil {
		return out
	}

	if env, err := s.loadProxyEnvelope(ctx); err == nil {
		if strings.TrimSpace(env.Host) != "" && env.Port > 0 {
			out.HasGlobalProxy = true
			out.GlobalProxyActive = env.Enabled
			hasPass := env.AuthPassCipherB64 != "" && env.AuthPassNonceB64 != ""
			out.GlobalProxyLabel = driver.BuildRedactedProxyURL(env.Type, env.Host, env.Port, env.Username, hasPass)
		}
	}

	for _, drv := range supportedOAuthAppDrivers {
		if _, ok := s.loadOAuthAppEnvelope(ctx, drv); ok {
			out.OAuthAppDrivers = append(out.OAuthAppDrivers, drv)
		}
	}

	if pools, err := s.cfg.Store.ListUnionPools(ctx); err == nil {
		out.UnionPoolCount = len(pools)
	}
	if favs, err := s.loadQuickAccessList(ctx, PrefQuickAccessFavorites); err == nil {
		out.FavoriteCount = len(favs)
	}
	if rawMP, err := s.cfg.Store.GetPref(ctx, store.PrefMediaPrefs); err == nil && strings.TrimSpace(rawMP) != "" {
		out.HasMediaPrefs = true
	}
	return out
}

func buildSyncMountExtrasPreview(ext *syncmount.SyncExtrasBundle) *SyncMountExtrasPreviewDTO {
	if ext == nil {
		return nil
	}
	dto := &SyncMountExtrasPreviewDTO{}
	hasAny := false
	if ext.GlobalProxy != nil && strings.TrimSpace(ext.GlobalProxy.Host) != "" && ext.GlobalProxy.Port >= 1 && ext.GlobalProxy.Port <= 65535 {
		dto.HasGlobalProxy = true
		dto.GlobalProxyLabel = driver.BuildRedactedProxyURL(
			ext.GlobalProxy.Type,
			ext.GlobalProxy.Host,
			ext.GlobalProxy.Port,
			ext.GlobalProxy.Username,
			ext.GlobalProxy.AuthPassPlain != "",
		)
		hasAny = true
	}
	if len(ext.OAuthApps) > 0 {
		drivers := make([]string, 0, len(ext.OAuthApps))
		seen := make(map[string]bool, len(ext.OAuthApps))
		for _, item := range ext.OAuthApps {
			drv := strings.TrimSpace(item.Driver)
			if drv != "" && !seen[drv] {
				seen[drv] = true
				drivers = append(drivers, drv)
			}
		}
		if len(drivers) > 0 {
			dto.OAuthAppDrivers = drivers
			hasAny = true
		}
	}
	if len(ext.UnionPools) > 0 {
		var pools []store.UnionPool
		if json.Unmarshal(ext.UnionPools, &pools) == nil && len(pools) > 0 {
			dto.UnionPoolCount = len(pools)
			hasAny = true
		}
	}
	if len(ext.Favorites) > 0 {
		var favs []QuickAccessItem
		if json.Unmarshal(ext.Favorites, &favs) == nil && len(favs) > 0 {
			dto.FavoriteCount = len(favs)
			hasAny = true
		}
	}
	if len(ext.MediaPrefs) > 0 && strings.TrimSpace(string(ext.MediaPrefs)) != "" && strings.TrimSpace(string(ext.MediaPrefs)) != "null" {
		dto.HasMediaPrefs = true
		hasAny = true
	}
	if !hasAny {
		return nil
	}
	return dto
}

func listIncludedExtraKeys(ext *syncmount.SyncExtrasBundle) []string {
	prev := buildSyncMountExtrasPreview(ext)
	if prev == nil {
		return nil
	}
	out := make([]string, 0, 5)
	if prev.HasGlobalProxy {
		out = append(out, "global_proxy")
	}
	if len(prev.OAuthAppDrivers) > 0 {
		out = append(out, "oauth_apps")
	}
	if prev.UnionPoolCount > 0 {
		out = append(out, "union_pools")
	}
	if prev.FavoriteCount > 0 {
		out = append(out, "favorites")
	}
	if prev.HasMediaPrefs {
		out = append(out, "media_prefs")
	}
	return out
}

func (s *Server) handleListSyncMountLANIPs(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	ifaces := discoverPrivateLANInterfaces()
	if ifaces == nil {
		ifaces = []LANInterfaceInfoDTO{}
	}
	rec := make([]string, 0, 3)
	hasPhysical := false
	for _, ifc := range ifaces {
		if ifc.Kind == "lan" {
			hasPhysical = true
		}
		if (ifc.Kind == "lan" || ifc.Kind == "cgnat") && len(rec) < 3 {
			rec = append(rec, ifc.IP)
		}
	}
	writeJSON(w, http.StatusOK, SyncMountLANIPsResponseDTO{
		Interfaces:     ifaces,
		RecommendedIPs: rec,
		HasPhysicalLAN: hasPhysical,
		FirewallHint:   syncMountFirewallHint,
		ExtrasSummary:  s.buildSyncMountExtrasAvailability(ctx),
	})
}

func (s *Server) buildSyncMountBundle(ctx context.Context, driveIDs []string, includeCrypt bool, sid string, extrasSel *SyncMountExtrasSelection) (bundle syncmount.SyncMountBundle, err error) {
	// 任意错误返回路径均立即擦除此前已解封的账号凭证、Crypt 口令、全局代理口令与 OAuth Secret，避免明文残留内存。
	defer func() {
		if err != nil {
			bundle.Wipe()
			bundle = syncmount.SyncMountBundle{}
		}
	}()

	if s.cfg.Store == nil || s.cfg.Vault == nil {
		return bundle, errors.New("存储或保险箱尚未初始化")
	}
	if s.isVaultLocked() {
		return bundle, errors.New("vault_locked")
	}

	mounts, listErr := s.cfg.Store.ListMounts(ctx)
	if listErr != nil {
		return bundle, listErr
	}
	mountByAcc := make(map[string]store.Mount, len(mounts))
	for _, m := range mounts {
		mountByAcc[m.AccountID] = m
	}

	seen := make(map[string]bool)
	bundle.Drives = make([]syncmount.DriveSyncItem, 0, len(driveIDs))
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
			return bundle, fmt.Errorf("读取账号 %s 凭据失败: %w", acc.Label, cErr)
		}
		plainCred, oErr := s.cfg.Vault.OpenCredential(accID, cred.Cipher, cred.Nonce)
		if oErr != nil {
			vault.WipeBytes(plainCred)
			return bundle, fmt.Errorf("解封账号 %s 凭据失败: %w", acc.Label, oErr)
		}
		// 新版优先保留原始 UTF-8 JSON 字符串直接压缩，消除压缩前 Base64 33% 膨胀。
		var credPlain, credB64 string
		if utf8.Valid(plainCred) {
			credPlain = string(plainCred)
		} else {
			credB64 = base64.StdEncoding.EncodeToString(plainCred)
		}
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
			CredentialPlain:    credPlain,
			CredentialPlainB64: credB64,
		}

		// Crypt 加密盘仅在用户显式允许时随端到端密文同步。
		if mnt.ID != "" {
			if env, ok := s.loadCryptMountEnvelope(ctx, mnt.ID); ok && env.Enabled {
				if !includeCrypt {
					item.CredentialPlain = ""
					item.CredentialPlainB64 = ""
					return bundle, fmt.Errorf("网盘「%s」已开启透明加密，如需同步请显式确认勾选加密盘", acc.Label)
				}
				var passPlainStr, passB64 string
				if env.CipherB64 != "" && env.NonceB64 != "" {
					cBlob, cbErr := decodeMigrationB64(env.CipherB64)
					nBlob, nbErr := decodeMigrationB64(env.NonceB64)
					if cbErr == nil && nbErr == nil {
						passPlain, pErr := s.cfg.Vault.OpenCredential("crypt:"+mnt.ID, cBlob, nBlob)
						if pErr != nil {
							vault.WipeBytes(passPlain)
							item.CredentialPlain = ""
							item.CredentialPlainB64 = ""
							return bundle, fmt.Errorf("解封加密盘「%s」口令失败: %w", acc.Label, pErr)
						}
						if utf8.Valid(passPlain) {
							passPlainStr = string(passPlain)
						} else {
							passB64 = base64.StdEncoding.EncodeToString(passPlain)
						}
						vault.WipeBytes(passPlain)
					}
				}
				item.Crypt = &syncmount.DriveCryptSyncPayload{
					Enabled:            true,
					EncryptNames:       env.EncryptNames,
					ScopePrefix:        env.ScopePrefix,
					SaltB64:            env.SaltB64,
					PassphrasePlain:    passPlainStr,
					PassphrasePlainB64: passB64,
				}
			}
		}

		bundle.Drives = append(bundle.Drives, item)
	}
	if len(bundle.Drives) == 0 {
		return bundle, errors.New("未找到可同步的有效网盘")
	}

	if extrasSel.anySelected() {
		ext := &syncmount.SyncExtrasBundle{}
		bundle.Extras = ext
		hasExtra := false

		if extrasSel.GlobalProxy {
			if proxyEnv, pErr := s.loadProxyEnvelope(ctx); pErr == nil && strings.TrimSpace(proxyEnv.Host) != "" && proxyEnv.Port > 0 {
				var passPlain string
				if proxyEnv.AuthPassCipherB64 != "" && proxyEnv.AuthPassNonceB64 != "" {
					cBlob, cErr := decodeMigrationB64(proxyEnv.AuthPassCipherB64)
					nBlob, nErr := decodeMigrationB64(proxyEnv.AuthPassNonceB64)
					if cErr == nil && nErr == nil {
						plain, oErr := s.cfg.Vault.OpenCredential(VaultProxyGlobalAAD, cBlob, nBlob)
						if oErr != nil {
							vault.WipeBytes(plain)
							return bundle, fmt.Errorf("解封全局代理认证口令失败: %w", oErr)
						}
						passPlain = string(plain)
						vault.WipeBytes(plain)
					}
				}
				modesCopy := make(map[string]string, len(proxyEnv.DriveModes))
				for k, v := range proxyEnv.DriveModes {
					modesCopy[k] = v
				}
				ext.GlobalProxy = &syncmount.SyncProxyConfig{
					Enabled:         proxyEnv.Enabled,
					Type:            proxyEnv.Type,
					Host:            proxyEnv.Host,
					Port:            proxyEnv.Port,
					Username:        proxyEnv.Username,
					AuthPassPlain:   passPlain,
					ProxiedDriveIDs: append([]string(nil), proxyEnv.ProxiedDriveIDs...),
					DriveModes:      modesCopy,
				}
				hasExtra = true
			}
		}

		if extrasSel.OAuthApps {
			for _, drvName := range supportedOAuthAppDrivers {
				appEnv, ok := s.loadOAuthAppEnvelope(ctx, drvName)
				if !ok || appEnv.CipherB64 == "" || appEnv.NonceB64 == "" {
					continue
				}
				cBlob, cErr := decodeMigrationB64(appEnv.CipherB64)
				nBlob, nErr := decodeMigrationB64(appEnv.NonceB64)
				if cErr != nil || nErr != nil {
					continue
				}
				aad := VaultOAuthAppAADPrefix + drvName
				plain, oErr := s.cfg.Vault.OpenCredential(aad, cBlob, nBlob)
				if oErr != nil {
					vault.WipeBytes(plain)
					return bundle, fmt.Errorf("解封自建 OAuth 凭据 (%s) 失败: %w", drvName, oErr)
				}
				var sealed oauthAppSealedPayload
				uErr := json.Unmarshal(plain, &sealed)
				vault.WipeBytes(plain)
				if uErr != nil || strings.TrimSpace(sealed.ClientID) == "" || strings.TrimSpace(sealed.ClientSecret) == "" {
					sealed = oauthAppSealedPayload{}
					continue
				}
				ext.OAuthApps = append(ext.OAuthApps, syncmount.SyncOAuthAppItem{
					Driver:       drvName,
					ClientID:     sealed.ClientID,
					ClientSecret: sealed.ClientSecret,
				})
				sealed = oauthAppSealedPayload{}
				hasExtra = true
			}
		}

		if extrasSel.UnionPools {
			if pools, uErr := s.cfg.Store.ListUnionPools(ctx); uErr == nil && len(pools) > 0 {
				if raw, mErr := json.Marshal(pools); mErr == nil {
					ext.UnionPools = json.RawMessage(raw)
					hasExtra = true
				}
			}
		}

		if extrasSel.Favorites {
			if favs, fErr := s.loadQuickAccessList(ctx, PrefQuickAccessFavorites); fErr == nil && len(favs) > 0 {
				if raw, mErr := json.Marshal(favs); mErr == nil {
					ext.Favorites = json.RawMessage(raw)
					hasExtra = true
				}
			}
		}

		if extrasSel.MediaPrefs {
			if rawMP, mErr := s.cfg.Store.GetPref(ctx, store.PrefMediaPrefs); mErr == nil && strings.TrimSpace(rawMP) != "" {
				if json.Valid([]byte(rawMP)) {
					ext.MediaPrefs = json.RawMessage(strings.TrimSpace(rawMP))
					hasExtra = true
				}
			}
		}

		if !hasExtra {
			bundle.Extras = nil
		}
	}

	hostName, _ := os.Hostname()
	if hostName == "" {
		hostName = "RockPan"
	}
	bundle.SchemaVersion = syncmount.FormatVersion
	bundle.SessionID = sid
	bundle.ExportedAt = time.Now().Unix()
	bundle.SourceDevice = fmt.Sprintf("%s (%s)", hostName, runtime.GOOS)
	return bundle, nil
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
		DriveIDs     []string                  `json:"drive_ids"`
		Mode         string                    `json:"mode"` // lan (default) | offline
		TTLSeconds   int                       `json:"ttl_seconds"`
		IncludeCrypt bool                      `json:"include_crypt"`
		BindIPs      []string                  `json:"bind_ips"`
		Extras       *SyncMountExtrasSelection `json:"extras,omitempty"`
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
		mode = "lan"
	}
	if mode != "offline" && mode != "lan" {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "mode 仅支持 lan 或 offline")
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

	bundle, err := s.buildSyncMountBundle(ctx, req.DriveIDs, req.IncludeCrypt, sid, req.Extras)
	if err != nil {
		if err.Error() == "vault_locked" {
			writeJSONErrorWithCode(w, http.StatusLocked, syncmount.CodeVaultLocked, "保险箱已锁定")
			return
		}
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, err.Error())
		return
	}
	defer bundle.Wipe()

	extrasIncluded := listIncludedExtraKeys(bundle.Extras)

	var fallbackFrom, fallbackReason string

	if mode == "lan" {
		explicitBindIPs := make([]string, 0, 3)
		for _, rawIP := range req.BindIPs {
			trimmed := strings.TrimSpace(rawIP)
			if trimmed != "" {
				explicitBindIPs = append(explicitBindIPs, trimmed)
			}
			if len(explicitBindIPs) >= 3 {
				break
			}
		}

		ips := explicitBindIPs
		if len(ips) == 0 {
			for _, ip := range discoverPreferredPrivateLANIPs() {
				ips = append(ips, ip)
				if len(ips) >= 3 {
					break
				}
			}
		}

		if len(ips) == 0 {
			// 自动发现无可用私网网卡时自动回退离线二维码模式，保证用户始终可扫码同步。
			mode = "offline"
			fallbackFrom = "lan"
			fallbackReason = "未检测到可用的局域网私网网卡，已自动切换为「离线二维码直传」模式"
		} else {
			masterKey := make([]byte, 32)
			if _, rErr := rand.Read(masterKey); rErr != nil {
				writeJSONError(w, http.StatusInternalServerError, rErr.Error())
				return
			}
			defer vault.WipeBytes(masterKey)

			dfp := syncmount.DeriveDeviceFingerprint(bundle.SourceDevice)
			lanEnv, sErr := syncmount.SealLANPayload(bundle, masterKey, sid, expUnix, dfp)
			if sErr != nil {
				writeJSONError(w, http.StatusInternalServerError, sErr.Error())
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
				if len(explicitBindIPs) > 0 {
					writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeLANUnreachable, "无法在所选局域网网卡创建临时同步端口，请更换网卡或切换「离线二维码直传」模式")
					return
				}
				mode = "offline"
				fallbackFrom = "lan"
				fallbackReason = "局域网临时端口监听受限，已自动切换为「离线二维码直传」模式"
			} else {
				if _, cErr := s.syncMountMgr.CreateLANSession(sid, len(bundle.Drives), expUnix, masterKey, lanEnv, endpoints, servers, listeners); cErr != nil {
					for _, ln := range listeners {
						_ = ln.Close()
					}
					writeJSONError(w, http.StatusInternalServerError, cErr.Error())
					return
				}
				uri, uErr := syncmount.EncodeLANTicketURI(syncmount.LANTicket{
					V:         syncmount.FormatVersion,
					SID:       sid,
					Endpoints: endpoints,
					Key:       masterKey,
					Exp:       expUnix,
					Cnt:       len(bundle.Drives),
					DeviceFP:  dfp,
				})
				if uErr != nil {
					s.syncMountMgr.Revoke(sid)
					writeJSONError(w, http.StatusInternalServerError, uErr.Error())
					return
				}
				// 负整数缩放确保每个 QR 模块严格为 6×6 整数像素，消除非整数像素锯齿畸变。
				png, qErr := qrcode.Encode(uri, qrcode.Medium, syncMountQRModuleScale)
				if qErr != nil {
					s.syncMountMgr.Revoke(sid)
					writeJSONError(w, http.StatusInternalServerError, "生成局域网同步二维码失败")
					return
				}
				dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
				s.RecordAuditEvent("", "sync_mount", "create_lan_session", "/", 0, nil, fmt.Sprintf("drives=%d eps=%d extras=%d", len(bundle.Drives), len(endpoints), len(extrasIncluded)))
				writeJSON(w, http.StatusOK, SyncMountSessionCreateDTO{
					SessionID:      sid,
					Mode:           "lan",
					Status:         syncmount.StatusPending,
					ExpiresAt:      expUnix,
					DriveCount:     len(bundle.Drives),
					FrameCount:     1,
					SourceBlocks:   1,
					Frames:         []SyncMountQRFrameDTO{{Index: 1, Total: 1, RawText: uri, QRDataURL: dataURL}},
					QRURI:          uri,
					QRDataURL:      dataURL,
					Endpoints:      endpoints,
					SizeBytes:      len(lanEnv),
					ExtrasIncluded: extrasIncluded,
				})
				return
			}
		}
	}

	// Offline mode: compact RPSM2 envelope + RPSF2 systematic-first LT fountain codes (or single URI).
	pin, pErr := syncmount.GeneratePIN6()
	if pErr != nil {
		writeJSONError(w, http.StatusInternalServerError, pErr.Error())
		return
	}
	rawEnv, hdr, sErr := syncmount.SealOfflineEnvelope(bundle, pin, expUnix, activeSyncMountKDF(), syncMountArgonDerive)
	if sErr != nil {
		writeSyncMountErr(w, http.StatusInternalServerError, sErr)
		return
	}
	rawFrames, sourceBlocks, fErr := syncmount.EncodeOfflineQRFramesChecked(rawEnv, hdr.JTI)
	if fErr != nil {
		writeSyncMountErr(w, http.StatusBadRequest, fErr)
		return
	}

	frames := make([]SyncMountQRFrameDTO, 0, len(rawFrames))
	for i, txt := range rawFrames {
		// 统一升级至 qrcode.Medium (15% ECC) + 负整数像素缩放 (-6) 产出锐利整数模块 PNG。
		png, qErr := qrcode.Encode(txt, qrcode.Medium, syncMountQRModuleScale)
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
	redundantFrames := len(frames) - sourceBlocks
	if redundantFrames < 0 {
		redundantFrames = 0
	}
	s.syncMountMgr.CreateOfflineSession(hdr.JTI, len(bundle.Drives), expUnix)
	s.RecordAuditEvent("", "sync_mount", "create_offline_session", "/", 0, nil, fmt.Sprintf("drives=%d blocks=%d frames=%d extras=%d", len(bundle.Drives), sourceBlocks, len(frames), len(extrasIncluded)))
	resp := SyncMountSessionCreateDTO{
		SessionID:       hdr.JTI,
		Mode:            "offline",
		Status:          syncmount.StatusPending,
		PIN:             pin,
		ExpiresAt:       expUnix,
		DriveCount:      len(bundle.Drives),
		FrameCount:      len(frames),
		SourceBlocks:    sourceBlocks,
		RedundantFrames: redundantFrames,
		Frames:          frames,
		SizeBytes:       len(rawEnv),
		FallbackFrom:    fallbackFrom,
		FallbackReason:  fallbackReason,
		ExtrasIncluded:  extrasIncluded,
	}
	if len(frames) == 1 {
		resp.QRURI = frames[0].RawText
		resp.QRDataURL = frames[0].QRDataURL
	}
	writeJSON(w, http.StatusOK, resp)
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
	s.syncMountConsumedMu.Lock()
	defer s.syncMountConsumedMu.Unlock()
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
	s.syncMountConsumedMu.Lock()
	defer s.syncMountConsumedMu.Unlock()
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

func (s *Server) buildPreviewDrivesFromMeta(ctx context.Context, metas []syncMountStagingDriveMeta) []SyncMountDrivePreviewDTO {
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

	out := make([]SyncMountDrivePreviewDTO, 0, len(metas))
	for _, d := range metas {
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
			Driver:        d.DriverType,
			Label:         d.Label,
			VolumeName:    d.VolumeName,
			VFSPath:       normalizeBrowserVFSPath(d.VFSPath),
			Profile:       d.Profile,
			ReadOnly:      d.ReadOnly,
			AutoMount:     d.AutoMount,
			HasCrypt:      d.HasCrypt,
			Conflict:      conflict,
			ExistingLabel: existingLabel,
		})
	}
	return out
}

func (s *Server) buildPreviewDrives(ctx context.Context, bundle syncmount.SyncMountBundle) []SyncMountDrivePreviewDTO {
	metas := make([]syncMountStagingDriveMeta, len(bundle.Drives))
	for i, d := range bundle.Drives {
		metas[i] = syncMountStagingDriveMeta{
			AccountID:  d.AccountID,
			DriverType: d.Driver,
			Label:      d.Label,
			VolumeName: d.VolumeName,
			VFSPath:    d.VFSPath,
			Profile:    d.Profile,
			ReadOnly:   d.ReadOnly,
			AutoMount:  d.AutoMount,
			HasCrypt:   d.Crypt != nil && d.Crypt.Enabled,
		}
	}
	return s.buildPreviewDrivesFromMeta(ctx, metas)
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

	// 仅对 rockpan:// URI 执行 TrimSpace，原始 Base45 帧仅裁剪换行以保留合法空格字符。
	rawURI := req.QRURI
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(rawURI)), "rockpan://") {
		rawURI = strings.TrimSpace(rawURI)
	} else {
		rawURI = strings.Trim(rawURI, "\r\n")
	}
	frames := req.Frames
	if strings.TrimSpace(rawURI) != "" && len(frames) == 0 {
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
	if s.syncMountStage.isTicketBlocked(hdr.JTI) || s.isSyncMountTicketConsumed(ctx, hdr.JTI) {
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
	sourceDevice := bundle.SourceDevice
	driveCount := len(bundle.Drives)
	previewDrives := s.buildPreviewDrives(ctx, bundle)
	extrasPreview := buildSyncMountExtrasPreview(bundle.Extras)
	if !s.syncMountStage.tryPut(&syncMountStagingEntry{
		id:        stagingID,
		ticketID:  hdr.JTI,
		mode:      "offline",
		expiresAt: hdr.Exp,
		bundle:    bundle,
		createdAt: time.Now(),
	}, func() bool { return s.isSyncMountTicketConsumed(ctx, hdr.JTI) }) {
		writeJSONErrorWithCode(w, http.StatusGone, syncmount.CodeTicketAlreadyUsed, "此同步码在本机已完成导入并失效，如需重新同步请在桌面端刷新生成")
		return
	}

	writeJSON(w, http.StatusOK, SyncMountPreviewResponseDTO{
		StagingID:    stagingID,
		TicketID:     hdr.JTI,
		Mode:         "offline",
		SourceDevice: sourceDevice,
		ExpiresAt:    hdr.Exp,
		DriveCount:   driveCount,
		Drives:       previewDrives,
		Extras:       extrasPreview,
	})
}

func (s *Server) handlePreviewLANSyncMount(w http.ResponseWriter, ctx context.Context, rawURI string) {
	ticket, err := syncmount.ParseAndVerifyLANTicketURI(rawURI, time.Now())
	if err != nil {
		writeSyncMountErr(w, http.StatusBadRequest, err)
		return
	}
	defer vault.WipeBytes(ticket.Key)

	if s.syncMountStage.isTicketBlocked(ticket.SID) || s.isSyncMountTicketConsumed(ctx, ticket.SID) {
		writeJSONErrorWithCode(w, http.StatusGone, syncmount.CodeTicketAlreadyUsed, "此同步码在本机已完成同步并失效")
		return
	}

	// 若同一 LAN 票据尚有未过期的本地暂存预览，锁内拷贝非敏感快照并续期，避免返回重扫触发误报 410 或并发竞争。
	if snap, ok := s.syncMountStage.findActiveLANPreviewSnapshot(ticket.SID); ok {
		writeJSON(w, http.StatusOK, SyncMountPreviewResponseDTO{
			StagingID:    snap.StagingID,
			TicketID:     snap.TicketID,
			Mode:         "lan",
			SourceDevice: snap.SourceDevice,
			ExpiresAt:    snap.ExpiresAt,
			DriveCount:   len(snap.Drives),
			Drives:       s.buildPreviewDrivesFromMeta(ctx, snap.Drives),
			Extras:       snap.ExtrasPreview,
		})
		return
	}

	keys, err := syncmount.DeriveLANSubkeys(ticket.Key)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer keys.Wipe()

	// 按 sid 复用稳定 clientNonce，确保预览超时后安全重拉仍能命中服务端 ClaimGraceWindow。
	clientNonce := s.syncMountStage.getOrCreateClientNonce(ticket.SID, ticket.Exp)
	httpCli := newSyncMountLANHTTPClient(syncMountPingTimeout)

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
	pullCli := newSyncMountLANHTTPClient(15 * time.Second)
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
	sourceDevice := bundle.SourceDevice
	driveCount := len(bundle.Drives)
	previewDrives := s.buildPreviewDrives(ctx, bundle)
	extrasPreview := buildSyncMountExtrasPreview(bundle.Extras)
	if !s.syncMountStage.tryPut(&syncMountStagingEntry{
		id:          stagingID,
		ticketID:    ticket.SID,
		mode:        "lan",
		expiresAt:   ticket.Exp,
		bundle:      bundle,
		lanEndpoint: chosenEP,
		lanNonce:    clientNonce,
		lanKAuth:    kAuthCopy,
		createdAt:   time.Now(),
	}, func() bool { return s.isSyncMountTicketConsumed(ctx, ticket.SID) }) {
		writeJSONErrorWithCode(w, http.StatusGone, syncmount.CodeTicketAlreadyUsed, "此同步码在本机已完成同步并失效")
		return
	}

	writeJSON(w, http.StatusOK, SyncMountPreviewResponseDTO{
		StagingID:    stagingID,
		TicketID:     ticket.SID,
		Mode:         "lan",
		SourceDevice: sourceDevice,
		ExpiresAt:    ticket.Exp,
		DriveCount:   driveCount,
		Drives:       previewDrives,
		Extras:       extrasPreview,
	})
}

type syncMountApplySummary struct {
	SyncedCount      int
	MountedCount     int
	SkippedCount     int
	FailedMountCount int
	Results          []SyncMountApplyDriveResultDTO
	ExtrasApplied    []string
}

type syncMountExtrasPhase uint8

const (
	syncMountExtrasAll syncMountExtrasPhase = iota
	syncMountExtrasPrereq
	syncMountExtrasPost
)

func (s *Server) remapSavedProxyDriveIDs(ctx context.Context, idRemap map[string]string) {
	if s.cfg.Store == nil || len(idRemap) == 0 {
		return
	}
	env, err := s.loadProxyEnvelope(ctx)
	if err != nil {
		return
	}
	changed := false
	if len(env.ProxiedDriveIDs) > 0 {
		remappedIDs := make([]string, 0, len(env.ProxiedDriveIDs))
		seen := make(map[string]bool, len(env.ProxiedDriveIDs))
		for _, id := range env.ProxiedDriveIDs {
			nextID := id
			if mapped, ok := idRemap[id]; ok {
				nextID = mapped
				changed = true
			}
			if !seen[nextID] {
				seen[nextID] = true
				remappedIDs = append(remappedIDs, nextID)
			}
		}
		env.ProxiedDriveIDs = remappedIDs
	}
	if len(env.DriveModes) > 0 {
		remappedModes := make(map[string]string, len(env.DriveModes))
		for k, v := range env.DriveModes {
			nextK := k
			if mapped, ok := idRemap[k]; ok {
				nextK = mapped
				changed = true
			}
			remappedModes[nextK] = v
		}
		env.DriveModes = remappedModes
	}
	if !changed {
		return
	}
	env.UpdatedAt = time.Now().Unix()
	if s.saveProxyEnvelope(ctx, env) == nil && s.cfg.DriverMgr != nil {
		_ = s.cfg.DriverMgr.RefreshProxyRouting(ctx)
	}
}

func (s *Server) applySyncMountExtras(
	ctx context.Context,
	ext *syncmount.SyncExtrasBundle,
	sel *SyncMountExtrasSelection,
	policy string,
	allowCrypt bool,
	phase syncMountExtrasPhase,
	idRemap map[string]string,
) ([]string, bool) {
	if ext == nil || s.cfg.Store == nil {
		return nil, false
	}
	doPrereq := phase == syncMountExtrasAll || phase == syncMountExtrasPrereq
	doPost := phase == syncMountExtrasAll || phase == syncMountExtrasPost
	preserveExisting := policy == "skip" || policy == "keep_new"

	// 当 sel == nil 时默认全选包内携带的扩展项（向后兼容旧客户端与推送流程）。
	wantProxy := doPrereq && (sel == nil || sel.GlobalProxy)
	wantOAuth := doPrereq && (sel == nil || sel.OAuthApps)
	wantPools := doPost && (sel == nil || sel.UnionPools)
	wantFavs := doPost && (sel == nil || sel.Favorites)
	wantMedia := doPost && (sel == nil || sel.MediaPrefs)

	// TV 接收模式（allowCrypt=false）禁止导入敏感代理口令与自建 OAuth 密钥，防止误放行敏感配置。
	if !allowCrypt {
		wantProxy = false
		wantOAuth = false
	}

	applied := make([]string, 0, 5)
	proxyChanged := false

	// 1. 全局代理配置（认证口令立即重封入 Vault proxy:global 并擦除明文）
	if wantProxy && ext.GlobalProxy != nil && strings.TrimSpace(ext.GlobalProxy.Host) != "" && ext.GlobalProxy.Port >= 1 && ext.GlobalProxy.Port <= 65535 {
		skipProxy := false
		if preserveExisting {
			if existing, err := s.loadProxyEnvelope(ctx); err == nil && strings.TrimSpace(existing.Host) != "" && existing.Port > 0 {
				skipProxy = true
			}
		}
		if !skipProxy {
			normType, ok := driver.NormalizeProxyType(ext.GlobalProxy.Type)
			if !ok {
				normType = "http"
			}
			env := driver.NetworkProxyEnvelope{
				Enabled:         ext.GlobalProxy.Enabled,
				Type:            normType,
				Host:            strings.TrimSpace(ext.GlobalProxy.Host),
				Port:            ext.GlobalProxy.Port,
				Username:        strings.TrimSpace(ext.GlobalProxy.Username),
				ProxiedDriveIDs: append([]string(nil), ext.GlobalProxy.ProxiedDriveIDs...),
				DriveModes:      make(map[string]string, len(ext.GlobalProxy.DriveModes)),
				UpdatedAt:       time.Now().Unix(),
			}
			for k, v := range ext.GlobalProxy.DriveModes {
				env.DriveModes[k] = v
			}
			sealFailed := false
			if ext.GlobalProxy.AuthPassPlain != "" {
				if s.cfg.Vault == nil || !s.cfg.Vault.IsUnlocked() {
					sealFailed = true
				} else {
					passBytes := []byte(ext.GlobalProxy.AuthPassPlain)
					cBlob, nBlob, sErr := s.cfg.Vault.SealCredential(VaultProxyGlobalAAD, passBytes)
					vault.WipeBytes(passBytes)
					if sErr != nil {
						sealFailed = true
					} else {
						env.AuthPassCipherB64 = base64.RawStdEncoding.EncodeToString(cBlob)
						env.AuthPassNonceB64 = base64.RawStdEncoding.EncodeToString(nBlob)
					}
				}
			}
			if !sealFailed {
				if err := s.saveProxyEnvelope(ctx, env); err == nil {
					applied = append(applied, "global_proxy")
					proxyChanged = true
				}
			}
		}
	}

	// 2. 自建开放平台 OAuth 凭据（重封入 Vault oauth_app:<driver> 并立即擦除明文）
	if wantOAuth && len(ext.OAuthApps) > 0 && s.cfg.Vault != nil && s.cfg.Vault.IsUnlocked() {
		oauthRestored := 0
		for _, item := range ext.OAuthApps {
			drv, ok := normalizeOAuthAppDriver(item.Driver)
			if !ok {
				continue
			}
			cid := strings.TrimSpace(item.ClientID)
			csec := strings.TrimSpace(item.ClientSecret)
			if cid == "" || csec == "" {
				continue
			}
			if preserveExisting {
				if _, exists := s.loadOAuthAppEnvelope(ctx, drv); exists {
					continue
				}
			}
			rawPayload, mErr := json.Marshal(oauthAppSealedPayload{
				ClientID:     cid,
				ClientSecret: csec,
			})
			if mErr != nil {
				continue
			}
			aad := VaultOAuthAppAADPrefix + drv
			cBlob, nBlob, sErr := s.cfg.Vault.SealCredential(aad, rawPayload)
			vault.WipeBytes(rawPayload)
			if sErr != nil {
				continue
			}
			prefBytes, pErr := json.Marshal(oauthAppPrefEnvelope{
				Driver:       drv,
				ClientIDMask: maskOAuthClientID(cid),
				CipherB64:    base64.RawStdEncoding.EncodeToString(cBlob),
				NonceB64:     base64.RawStdEncoding.EncodeToString(nBlob),
				UpdatedAt:    time.Now().Unix(),
			})
			if pErr == nil && s.cfg.Store.SetPref(ctx, PrefOAuthAppPrefix+drv, string(prefBytes)) == nil {
				oauthRestored++
			}
		}
		if oauthRestored > 0 {
			applied = append(applied, "oauth_apps")
		}
	}

	// 3. 多盘合并池配置
	if wantPools && len(ext.UnionPools) > 0 {
		var pools []store.UnionPool
		if json.Unmarshal(ext.UnionPools, &pools) == nil && len(pools) > 0 {
			restored := 0
			for _, pool := range pools {
				_, pErr := s.cfg.Store.GetUnionPool(ctx, pool.ID)
				exists := pErr == nil
				if exists && preserveExisting {
					continue
				}
				if len(idRemap) > 0 && strings.TrimSpace(pool.MembersJSON) != "" {
					members, mErr := store.ParseUnionMembers(pool.MembersJSON)
					if mErr != nil {
						continue
					}
					memberChanged := false
					for i := range members {
						if mapped, ok := idRemap[members[i].AccountID]; ok {
							members[i].AccountID = mapped
							memberChanged = true
						}
					}
					if memberChanged {
						remappedJSON, rmErr := store.MarshalUnionMembers(members)
						if rmErr != nil {
							continue
						}
						pool.MembersJSON = remappedJSON
					}
				}
				if exists {
					if _, uErr := s.cfg.Store.UpdateUnionPool(ctx, pool); uErr == nil {
						restored++
					}
				} else {
					if _, cErr := s.cfg.Store.CreateUnionPool(ctx, pool); cErr == nil {
						restored++
					}
				}
			}
			if restored > 0 {
				applied = append(applied, "union_pools")
			}
		}
	}

	// 4. 收藏 / 常看目录
	if wantFavs && len(ext.Favorites) > 0 {
		var incoming []QuickAccessItem
		if json.Unmarshal(ext.Favorites, &incoming) == nil && len(incoming) > 0 {
			merged := make([]QuickAccessItem, 0, maxQuickAccessFavorites)
			seenFav := make(map[string]bool, maxQuickAccessFavorites)
			appendFav := func(item QuickAccessItem) {
				if len(merged) >= maxQuickAccessFavorites {
					return
				}
				cleanDrive := strings.TrimSpace(item.DriveID)
				cleanPath := normalizeBrowserVFSPath(item.Path)
				if cleanDrive == "" {
					return
				}
				key := cleanDrive + "\n" + cleanPath
				if seenFav[key] {
					return
				}
				seenFav[key] = true
				item.DriveID = cleanDrive
				item.Path = cleanPath
				merged = append(merged, item)
			}
			if preserveExisting {
				if existing, lErr := s.loadQuickAccessList(ctx, PrefQuickAccessFavorites); lErr == nil {
					for _, ex := range existing {
						appendFav(ex)
					}
				}
			}
			for _, inc := range incoming {
				if mapped, ok := idRemap[strings.TrimSpace(inc.DriveID)]; ok {
					inc.DriveID = mapped
				}
				appendFav(inc)
			}
			if len(merged) > 0 && s.saveQuickAccessList(ctx, PrefQuickAccessFavorites, merged) == nil {
				applied = append(applied, "favorites")
			}
		}
	}

	// 5. 媒体播放偏好
	if wantMedia && len(ext.MediaPrefs) > 0 && json.Valid(ext.MediaPrefs) {
		rawMP := strings.TrimSpace(string(ext.MediaPrefs))
		if rawMP != "" && rawMP != "null" {
			skipMedia := false
			if preserveExisting {
				if existing, gErr := s.cfg.Store.GetPref(ctx, store.PrefMediaPrefs); gErr == nil && strings.TrimSpace(existing) != "" {
					skipMedia = true
				}
			}
			if !skipMedia && s.cfg.Store.SetPref(ctx, store.PrefMediaPrefs, rawMP) == nil {
				applied = append(applied, "media_prefs")
			}
		}
	}

	if proxyChanged && s.cfg.DriverMgr != nil {
		_ = s.cfg.DriverMgr.RefreshProxyRouting(ctx)
	}
	sort.Strings(applied)
	return applied, proxyChanged
}

// buildSyncMountID 构造不超过 64 字节的确定性同步挂载 ID；超长账号 ID 追加完整 accID 的 SHA-256 摘要，避免截断碰撞。
func buildSyncMountID(accID string) string {
	const (
		prefix  = "mnt-sync-"
		maxLen  = 64
		hashLen = 12
	)
	candidate := prefix + accID
	if len(candidate) <= maxLen {
		return candidate
	}
	sum := sha256.Sum256([]byte(accID))
	digest := hex.EncodeToString(sum[:])[:hashLen]
	keepAccLen := maxLen - len(prefix) - 1 - hashLen
	keep := accID[:keepAccLen]
	for len(keep) > 0 && !utf8.ValidString(keep) {
		keep = keep[:len(keep)-1]
	}
	return prefix + keep + "-" + digest
}

func (s *Server) resolveCollisionFreeSyncMountID(ctx context.Context, candidateID, accID, vfsPath string) (string, error) {
	normVFS := normalizeBrowserVFSPath(vfsPath)
	isSafe := func(id string) (bool, error) {
		existing, err := s.cfg.Store.GetMount(ctx, id)
		if errors.Is(err, errs.ErrNotFound) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		return existing.AccountID == accID && normalizeBrowserVFSPath(existing.VFSPath) == normVFS, nil
	}
	ok, err := isSafe(candidateID)
	if err != nil {
		return "", err
	}
	if ok {
		return candidateID, nil
	}
	for attempt := 0; attempt < 5; attempt++ {
		rnd, rErr := randomHex(8)
		if rErr != nil {
			return "", fmt.Errorf("生成无冲突挂载 ID 失败: %w", rErr)
		}
		nextID := "mnt-sync-" + rnd
		ok, err = isSafe(nextID)
		if err != nil {
			return "", err
		}
		if ok {
			return nextID, nil
		}
	}
	return "", errors.New("生成无冲突挂载 ID 失败（重试 5 次仍发生冲突）")
}

func (s *Server) mergeKeepNewProxyRoutes(ctx context.Context, inc *syncmount.SyncProxyConfig, importedDrives map[string]string, preExistingAccIDs map[string]bool) bool {
	if s.cfg.Store == nil || inc == nil || len(importedDrives) == 0 {
		return false
	}
	existing, err := s.loadProxyEnvelope(ctx)
	if err != nil || !existing.Enabled || strings.TrimSpace(existing.Host) == "" {
		return false
	}
	if existing.DriveModes == nil {
		existing.DriveModes = make(map[string]string)
	}
	proxiedSet := make(map[string]bool, len(existing.ProxiedDriveIDs))
	for _, id := range existing.ProxiedDriveIDs {
		proxiedSet[id] = true
	}

	merged := false
	modeKeys := make([]string, 0, len(inc.DriveModes))
	for k := range inc.DriveModes {
		modeKeys = append(modeKeys, k)
	}
	sort.Strings(modeKeys)
	for _, origID := range modeKeys {
		targetID, imported := importedDrives[origID]
		if !imported || targetID == "" || preExistingAccIDs[targetID] {
			continue
		}
		if _, exists := existing.DriveModes[targetID]; exists {
			continue
		}
		var normMode string
		switch strings.ToLower(strings.TrimSpace(inc.DriveModes[origID])) {
		case ProxyModeDirect:
			normMode = ProxyModeDirect
		case ProxyModeGlobal:
			normMode = ProxyModeGlobal
		case ProxyModeCustom:
			normMode = ProxyModeCustom
		default:
			continue
		}
		existing.DriveModes[targetID] = normMode
		merged = true
		if normMode == ProxyModeGlobal && !proxiedSet[targetID] {
			existing.ProxiedDriveIDs = append(existing.ProxiedDriveIDs, targetID)
			proxiedSet[targetID] = true
		}
	}

	for _, origID := range inc.ProxiedDriveIDs {
		targetID, imported := importedDrives[origID]
		if !imported || targetID == "" || preExistingAccIDs[targetID] {
			continue
		}
		if _, exists := existing.DriveModes[targetID]; exists {
			continue
		}
		if !proxiedSet[targetID] {
			existing.ProxiedDriveIDs = append(existing.ProxiedDriveIDs, targetID)
			proxiedSet[targetID] = true
			existing.DriveModes[targetID] = ProxyModeGlobal
			merged = true
		}
	}

	if !merged {
		return false
	}
	existing.UpdatedAt = time.Now().Unix()
	if s.saveProxyEnvelope(ctx, existing) != nil {
		return false
	}
	if s.cfg.DriverMgr != nil {
		_ = s.cfg.DriverMgr.RefreshProxyRouting(ctx)
	}
	return true
}

func (s *Server) applySyncMountBundle(
	ctx context.Context,
	bundle syncmount.SyncMountBundle,
	selectedSet map[string]bool,
	policy string,
	autoMount bool,
	allowCrypt bool,
	selectedExtras *SyncMountExtrasSelection,
) syncMountApplySummary {
	// 阶段 0：先应用全局代理、自建 OAuth 等前置配置，确保后续自动挂载依赖代理/OAuth 的网盘可直接就绪。
	prereqApplied, proxyChanged := s.applySyncMountExtras(ctx, bundle.Extras, selectedExtras, policy, allowCrypt, syncMountExtrasPrereq, nil)
	idRemap := make(map[string]string)
	importedDrives := make(map[string]string)
	preExistingAccIDs := make(map[string]bool)
	if s.cfg.Store != nil {
		if existingAccs, lErr := s.cfg.Store.ListAccounts(ctx); lErr == nil {
			for _, a := range existingAccs {
				preExistingAccIDs[a.ID] = true
			}
		}
	}

	type pendingMountTask struct {
		resultIdx   int
		accountID   string
		label       string
		vfsPath     string
		mnt         store.Mount
		releaseSlot func()
	}

	results := make([]SyncMountApplyDriveResultDTO, 0, len(bundle.Drives))
	pendingMounts := make([]pendingMountTask, 0, len(bundle.Drives))
	syncedCount := 0
	mountedCount := 0
	skippedCount := 0
	failedMountCount := 0

	// 阶段 1：顺序写入本地 SQLite 与 Vault 重封，避免 SQLite 锁竞争并立即擦除所有明文缓冲。
	for _, d := range bundle.Drives {
		if len(selectedSet) > 0 && !selectedSet[d.AccountID] {
			continue
		}

		accID := d.AccountID
		vfsPath := normalizeBrowserVFSPath(d.VFSPath)
		mntID := buildSyncMountID(accID)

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
				mntID = buildSyncMountID(accID)
			} else if policy == "overwrite" && pathExists {
				_ = s.cfg.Store.DeleteMount(ctx, existingByPath.ID)
			}
		}

		plainCred, decErr := d.OpenCredentialBytes()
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

		// 账号与凭据落库后立即登记导入与重命名映射，确保即便后续 SaveMount 失败也不丢失映射关系。
		importedDrives[d.AccountID] = accID
		if accID != d.AccountID {
			idRemap[d.AccountID] = accID
		}

		// 清空桌面端 Windows 盘符，由本机平台层按需分配挂载槽位；遇无关挂载冲突时生成全新无冲突 ID。
		existingMnt, emErr := s.cfg.Store.GetMountByPath(ctx, vfsPath)
		if emErr == nil && existingMnt.ID != "" && (existingMnt.AccountID == accID || policy == "overwrite") {
			mntID = existingMnt.ID
		} else {
			resolvedID, colErr := s.resolveCollisionFreeSyncMountID(ctx, mntID, accID, vfsPath)
			if colErr != nil {
				failedMountCount++
				results = append(results, SyncMountApplyDriveResultDTO{
					AccountID:  accID,
					Label:      d.Label,
					VFSPath:    vfsPath,
					Status:     "failed",
					MountError: colErr.Error(),
				})
				continue
			}
			mntID = resolvedID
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
			if pPlain, pErr := d.Crypt.OpenPassphraseBytes(); pErr == nil && len(pPlain) > 0 {
				if cBlob, nBlob, csErr := s.cfg.Vault.SealCredential("crypt:"+mnt.ID, pPlain); csErr == nil {
					env.CipherB64 = base64.RawStdEncoding.EncodeToString(cBlob)
					env.NonceB64 = base64.RawStdEncoding.EncodeToString(nBlob)
				}
				vault.WipeBytes(pPlain)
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

		// 预占位并登记至阶段 2 有界并发挂载队列，保持返回结果顺序稳定。
		resIdx := len(results)
		results = append(results, SyncMountApplyDriveResultDTO{
			AccountID: accID,
			Label:     d.Label,
			VFSPath:   vfsPath,
			Status:    "synced_pending",
		})
		pendingMounts = append(pendingMounts, pendingMountTask{
			resultIdx: resIdx,
			accountID: accID,
			label:     d.Label,
			vfsPath:   vfsPath,
			mnt:       mnt,
		})
	}

	// 阶段 1.5：网盘重命名映射就绪后，更新已保存代理配置中的账号 ID（keep_new 保留本地代理端点时仅增量并入新导入盘路由），
	// 再应用合并池、收藏夹与媒体偏好。
	wantProxy := allowCrypt && (selectedExtras == nil || selectedExtras.GlobalProxy) && bundle.Extras != nil && bundle.Extras.GlobalProxy != nil
	if proxyChanged && len(idRemap) > 0 {
		s.remapSavedProxyDriveIDs(ctx, idRemap)
	} else if !proxyChanged && policy == "keep_new" && wantProxy {
		if s.mergeKeepNewProxyRoutes(ctx, bundle.Extras.GlobalProxy, importedDrives, preExistingAccIDs) {
			prereqApplied = append(prereqApplied, "global_proxy")
		}
	}
	postApplied, _ := s.applySyncMountExtras(ctx, bundle.Extras, selectedExtras, policy, allowCrypt, syncMountExtrasPost, idRemap)
	extrasApplied := make([]string, 0, len(prereqApplied)+len(postApplied))
	extrasApplied = append(extrasApplied, prereqApplied...)
	extrasApplied = append(extrasApplied, postApplied...)
	sort.Strings(extrasApplied)

	// 阶段 2：先串行预分配并占用唯一盘符/挂载点，再有界并发挂载（上限 4，单盘超时 15s），
	// 避免并发 ActivateMount 拿到同一空闲盘符/Linux 挂载目录并互相断开覆盖。
	if len(pendingMounts) > 0 {
		needPlatformSlot := s.cfg.Platform != nil && s.cfg.Gateway != nil && !(s.webConsole != nil && s.webConsole.headless)
		usedSlots := make(map[string]bool, len(pendingMounts))
		readyTasks := make([]pendingMountTask, 0, len(pendingMounts))

		for _, task := range pendingMounts {
			if needPlatformSlot {
				if strings.TrimSpace(task.mnt.Letter) == "" {
					chosen, releaseSlot, lErr := s.reserveMountSlot(task.mnt.ID, "", "", usedSlots)
					if lErr != nil {
						failedMountCount++
						results[task.resultIdx] = SyncMountApplyDriveResultDTO{
							AccountID:  task.accountID,
							Label:      task.label,
							VFSPath:    task.vfsPath,
							Status:     "synced_pending",
							MountError: lErr.Error(),
							Message:    "凭证已安全同步，但未能分配空闲盘符或挂载目录，请释放后重试挂载",
						}
						continue
					}
					if chosen != "" {
						usedSlots[canonicalMountSlot(chosen)] = true
						task.mnt.Letter = chosen
						task.releaseSlot = releaseSlot
						if saveErr := s.cfg.Store.SaveMount(ctx, task.mnt); saveErr != nil {
							releaseSlot()
							failedMountCount++
							results[task.resultIdx] = SyncMountApplyDriveResultDTO{
								AccountID:  task.accountID,
								Label:      task.label,
								VFSPath:    task.vfsPath,
								Status:     "synced_pending",
								MountError: saveErr.Error(),
								Message:    "凭证已安全同步，但保存预分配盘符失败，请稍后重试挂载",
							}
							continue
						}
					} else {
						releaseSlot()
					}
				} else {
					usedSlots[canonicalMountSlot(task.mnt.Letter)] = true
					task.releaseSlot = s.reserveSpecificMountSlot(task.mnt.ID, task.mnt.Letter)
				}
			}
			readyTasks = append(readyTasks, task)
		}

		sem := make(chan struct{}, syncMountApplyMaxConcurrency)
		var wg sync.WaitGroup
		var mu sync.Mutex
		for _, task := range readyTasks {
			wg.Add(1)
			go func(t pendingMountTask) {
				defer wg.Done()
				if t.releaseSlot != nil {
					defer t.releaseSlot()
				}
				recordTimeout := func(cErr error) {
					mu.Lock()
					failedMountCount++
					results[t.resultIdx] = SyncMountApplyDriveResultDTO{
						AccountID:  t.accountID,
						Label:      t.label,
						VFSPath:    t.vfsPath,
						Status:     "synced_pending",
						MountError: cErr.Error(),
						Message:    "同步挂载整体超时，请稍后手动重试挂载",
					}
					mu.Unlock()
				}
				if cErr := ctx.Err(); cErr != nil {
					recordTimeout(cErr)
					return
				}
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					recordTimeout(ctx.Err())
					return
				}

				mCtx, mCancel := context.WithTimeout(ctx, syncMountApplyDriveTimeout)
				actErr := s.ActivateMount(mCtx, t.mnt)
				mCancel()

				mu.Lock()
				if actErr != nil {
					failedMountCount++
					results[t.resultIdx] = SyncMountApplyDriveResultDTO{
						AccountID:  t.accountID,
						Label:      t.label,
						VFSPath:    t.vfsPath,
						Status:     "synced_pending",
						MountError: actErr.Error(),
						Message:    "凭证已安全同步，但自动挂载暂未完成，请检查网络或代理后重试挂载",
					}
				} else {
					mountedCount++
					results[t.resultIdx] = SyncMountApplyDriveResultDTO{
						AccountID: t.accountID,
						Label:     t.label,
						VFSPath:   t.vfsPath,
						Status:    "synced_mounted",
						Message:   "已同步并自动挂载就绪",
					}
				}
				mu.Unlock()
			}(task)
		}
		wg.Wait()
	}

	return syncMountApplySummary{
		SyncedCount:      syncedCount,
		MountedCount:     mountedCount,
		SkippedCount:     skippedCount,
		FailedMountCount: failedMountCount,
		Results:          results,
		ExtrasApplied:    extrasApplied,
	}
}

func (s *Server) handleApplySyncMount(w http.ResponseWriter, r *http.Request) {
	s.ensureSyncMountInfra()
	ctx, cancel := context.WithTimeout(r.Context(), syncMountApplyOverallTimeout)
	defer cancel()

	if s.isVaultLocked() {
		writeJSONErrorWithCode(w, http.StatusLocked, syncmount.CodeVaultLocked, "保险箱已锁定，请先解锁主密码后再执行同步挂载")
		return
	}

	var req struct {
		StagingID          string                    `json:"staging_id"`
		SelectedAccountIDs []string                  `json:"selected_account_ids"`
		ConflictPolicy     string                    `json:"conflict_policy"` // skip | overwrite | keep_new
		AutoMount          *bool                     `json:"auto_mount"`
		SelectedExtras     *SyncMountExtrasSelection `json:"selected_extras,omitempty"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, "应用同步请求参数非法")
		return
	}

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

	entry, errCode := s.syncMountStage.takeAndReserveForApply(strings.TrimSpace(req.StagingID))
	if errCode != "" {
		msg := "预览会话已过期，请重新扫码"
		if errCode == syncmount.CodeTicketAlreadyUsed {
			msg = "此同步码在本机已完成导入或正在导入中，请勿重复提交"
		}
		writeJSONErrorWithCode(w, http.StatusGone, errCode, msg)
		return
	}
	defer entry.wipe()
	finalized := false
	defer func() {
		if !finalized {
			s.syncMountStage.releaseInflight(entry.ticketID)
		}
	}()

	if s.isSyncMountTicketConsumed(ctx, entry.ticketID) {
		s.syncMountStage.markApplied(entry.ticketID, entry.expiresAt)
		finalized = true
		writeJSONErrorWithCode(w, http.StatusGone, syncmount.CodeTicketAlreadyUsed, "此同步码在本机已完成导入并失效，如需重新同步请在桌面端刷新生成")
		return
	}

	selectedSet := make(map[string]bool)
	for _, id := range req.SelectedAccountIDs {
		selectedSet[strings.TrimSpace(id)] = true
	}

	summary := s.applySyncMountBundle(ctx, entry.bundle, selectedSet, policy, autoMount, true, req.SelectedExtras)

	s.markSyncMountTicketConsumed(ctx, entry.ticketID, entry.expiresAt)
	s.syncMountStage.markApplied(entry.ticketID, entry.expiresAt)
	finalized = true

	if entry.mode == "lan" && entry.lanEndpoint != "" && len(entry.lanKAuth) > 0 {
		go func(ep, sid, nonce string, kAuth []byte, cnt int) {
			defer vault.WipeBytes(kAuth)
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
			resp, dErr := newSyncMountLANHTTPClient(4 * time.Second).Do(req)
			if dErr == nil && resp != nil && resp.Body != nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
		}(entry.lanEndpoint, entry.ticketID, entry.lanNonce, append([]byte(nil), entry.lanKAuth...), summary.SyncedCount)
	}

	s.RecordAuditEvent("", "sync_mount", "apply", "/", 0, nil, fmt.Sprintf("mode=%s synced=%d mounted=%d skipped=%d extras=%d", entry.mode, summary.SyncedCount, summary.MountedCount, summary.SkippedCount, len(summary.ExtrasApplied)))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                 true,
		"synced_count":       summary.SyncedCount,
		"mounted_count":      summary.MountedCount,
		"skipped_count":      summary.SkippedCount,
		"failed_mount_count": summary.FailedMountCount,
		"results":            summary.Results,
		"extras_applied":     summary.ExtrasApplied,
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
		for _, ip := range discoverPreferredPrivateLANIPs() {
			ips = append(ips, ip)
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
		defer bundle.Wipe()
		if s.isVaultLocked() {
			return syncmount.ReceiveApplyResult{}, errors.New("vault_locked")
		}
		applyCtx, cancel := context.WithTimeout(cbCtx, syncMountApplyOverallTimeout)
		defer cancel()
		sum := s.applySyncMountBundle(applyCtx, bundle, nil, policy, true, allowCrypt, nil)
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
	png, err := qrcode.Encode(uri, qrcode.Medium, syncMountQRModuleScale)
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
	httpCli := newSyncMountLANHTTPClient(syncMountPingTimeout)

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
		QRURI        string                    `json:"qr_uri"`
		Endpoint     string                    `json:"endpoint"`
		PIN          string                    `json:"pin"`
		DriveIDs     []string                  `json:"drive_ids"`
		IncludeCrypt bool                      `json:"include_crypt"`
		Extras       *SyncMountExtrasSelection `json:"extras,omitempty"`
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

	pushExtras := req.Extras
	if !probe.Info.AllowCrypt && pushExtras != nil {
		safeCopy := *pushExtras
		safeCopy.GlobalProxy = false
		safeCopy.OAuthApps = false
		pushExtras = &safeCopy
	}

	bundle, err := s.buildSyncMountBundle(ctx, req.DriveIDs, req.IncludeCrypt && probe.Info.AllowCrypt, probe.Info.SID, pushExtras)
	if err != nil {
		if err.Error() == "vault_locked" {
			writeJSONErrorWithCode(w, http.StatusLocked, syncmount.CodeVaultLocked, "保险箱已锁定")
			return
		}
		writeJSONErrorWithCode(w, http.StatusBadRequest, syncmount.CodeInvalidQRFormat, err.Error())
		return
	}
	defer bundle.Wipe()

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

	resp, err := newSyncMountLANHTTPClient(30 * time.Second).Do(pushReq)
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
