package syncmount

import (
	"bytes"
	"compress/flate"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// Magic 标识 RPSM1 历史二进制加密信封固定 5 字节魔数（保持向后兼容）。
	Magic = "RPSM1"
	// MagicV2 标识 RPSM2 紧凑二进制信封固定 5 字节魔数（67 字节定长二进制头，消除 JSON 头膨胀）。
	MagicV2 = "RPSM2"
	// FormatVersion 为当前同步协议版本号。
	FormatVersion = 1
	// URISchemeHost 为单码/局域网深链前缀。
	URISchemeHost = "rockpan://sync-mount"

	// DefaultTTLSec 为默认票据有效期（3 分钟）。
	DefaultTTLSec = 180
	// MinTTLSec 为允许配置的最小有效期（1 分钟）。
	MinTTLSec = 60
	// MaxTTLSec 为允许配置的最大有效期（5 分钟）。
	MaxTTLSec = 300
	// ClockSkewToleranceSec 为设备间时钟偏移容差（±60 秒）。
	ClockSkewToleranceSec = 60

	// SingleQRRawLimit 为单张静态二维码承载的原始密文上限字节数（兼顾 Medium 15% 容错与易扫密度）。
	SingleQRRawLimit = 700
	// MultiChunkRawSize 为动态分片/喷泉码模式下单片原始字节上限。
	MultiChunkRawSize = FountainBlockSize
	// MaxBundleBytes 为解压后同步载荷大小安全上限（4 MiB，防压缩炸弹）。
	MaxBundleBytes = 4 * 1024 * 1024
	// MaxAuthFailures 为单会话连续签名/PIN 校验失败吊销阈值。
	MaxAuthFailures = 5
	// ClaimGraceWindow 为同一客户端在票据有效期内重拉/预览超时重扫宽限窗。
	ClaimGraceWindow = MaxTTLSec * time.Second

	gcmNonceBytes        = 12
	gcmTagBytes          = 16
	saltBytes            = 16
	jtiRawBytes          = 16
	keyBytes             = 32
	offlineV2FlagsArgon2 = 0x01
	offlineV2HeaderBytes = 5 + 1 + jtiRawBytes + 8 + 2 + 4 + 1 + 2 + saltBytes + gcmNonceBytes

	hkdfInfoQRSig     = "rockpan-sm-qr-sig"
	hkdfInfoHTTP      = "rockpan-sm-http-auth"
	hkdfInfoAEAD      = "rockpan-sm-aead-enc"
	hkdfInfoPushQRSig = "rockpan-sm-push-qr-sig"
	hkdfInfoPushAuth  = "rockpan-sm-push-auth"
	hkdfInfoPushEnc   = "rockpan-sm-push-aead"
	defaultKDFTime    = uint32(2)
	defaultKDFMem     = uint32(32 * 1024)
	defaultKDFThr     = uint8(2)

	// AuthModeQRPIN 表示扫码获取临时主密钥 + 6 位 PIN 双因子模式。
	AuthModeQRPIN = "qr_pin"
	// AuthModePIN 表示手动输入局域网地址 + 6 位 PIN 模式。
	AuthModePIN = "pin"
)

// KDFParams 定义离线 PIN 派生的 Argon2id 参数。
type KDFParams struct {
	Time    uint32 `json:"t"`
	Memory  uint32 `json:"m"`
	Threads uint8  `json:"p"`
}

// DefaultOfflineKDF 返回兼顾手机端解锁速度与抗爆破强度的 Argon2id 参数。
func DefaultOfflineKDF() KDFParams {
	return KDFParams{
		Time:    defaultKDFTime,
		Memory:  defaultKDFMem,
		Threads: defaultKDFThr,
	}
}

func isValidKDF(p KDFParams) bool {
	return p.Time >= 1 && p.Time <= 12 &&
		p.Memory >= 1024 && p.Memory <= 256*1024 &&
		p.Threads >= 1 && p.Threads <= 16
}

// SyncErrorCode 为前后端统一识别的错误码常量。
const (
	CodeInvalidQRFormat   = "invalid_qr_format"
	CodeSignatureMismatch = "signature_mismatch"
	CodeTicketExpired     = "ticket_expired"
	CodeTicketAlreadyUsed = "ticket_already_used"
	CodeInvalidPIN        = "invalid_pin"
	CodeClockSkew         = "clock_skew"
	CodeVaultLocked       = "vault_locked"
	CodeLANUnreachable    = "lan_unreachable"
	CodePayloadTooLarge   = "payload_too_large"
	CodeRateLimited       = "rate_limited"
)

// SyncError 携带结构化错误码与中文用户提示。
type SyncError struct {
	Code    string
	Message string
	Err     error
}

func (e *SyncError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

func (e *SyncError) Unwrap() error { return e.Err }

func newSyncErr(code, msg string, err error) *SyncError {
	return &SyncError{Code: code, Message: msg, Err: err}
}

// DriveCryptSyncPayload 描述单盘透明加密配置（仅在 AEAD 密文内部传递）。
type DriveCryptSyncPayload struct {
	Enabled            bool   `json:"enabled"`
	EncryptNames       bool   `json:"encrypt_names"`
	ScopePrefix        string `json:"scope_prefix,omitempty"`
	SaltB64            string `json:"salt_b64,omitempty"`
	PassphrasePlain    string `json:"p,omitempty"`
	PassphrasePlainB64 string `json:"passphrase_plain_b64,omitempty"`
}

// OpenPassphraseBytes 读取加密盘口令明文字节（优先新版原始 UTF-8，兼容旧版 Base64）。
func (c *DriveCryptSyncPayload) OpenPassphraseBytes() ([]byte, error) {
	if c == nil {
		return nil, nil
	}
	if c.PassphrasePlain != "" {
		return []byte(c.PassphrasePlain), nil
	}
	if c.PassphrasePlainB64 != "" {
		return base64.StdEncoding.DecodeString(c.PassphrasePlainB64)
	}
	return nil, nil
}

// DriveSyncItem 描述单个同步网盘的完整元数据与加密内凭证载荷。
type DriveSyncItem struct {
	AccountID          string                 `json:"account_id"`
	Driver             string                 `json:"driver"`
	PrimaryDriver      string                 `json:"primary_driver,omitempty"`
	BackupDriver       string                 `json:"backup_driver,omitempty"`
	Label              string                 `json:"label"`
	VolumeName         string                 `json:"volume_name,omitempty"`
	VFSPath            string                 `json:"vfs_path"`
	RootID             string                 `json:"root_id,omitempty"`
	Profile            string                 `json:"profile,omitempty"`
	ReadOnly           bool                   `json:"read_only,omitempty"`
	AutoMount          bool                   `json:"auto_mount,omitempty"`
	LinkMode           string                 `json:"link_mode,omitempty"`
	Proxy              string                 `json:"proxy,omitempty"`
	UseOnlineAPI       bool                   `json:"use_online_api,omitempty"`
	ExtraJSON          string                 `json:"extra_json,omitempty"`
	CredentialPlain    string                 `json:"c,omitempty"`
	CredentialPlainB64 string                 `json:"credential_plain_b64,omitempty"`
	Crypt              *DriveCryptSyncPayload `json:"crypt,omitempty"`
}

// OpenCredentialBytes 读取网盘凭证明文字节（优先新版原始 UTF-8 避免 Base64 膨胀，向后兼容旧版 Base64）。
func (d DriveSyncItem) OpenCredentialBytes() ([]byte, error) {
	if d.CredentialPlain != "" {
		return []byte(d.CredentialPlain), nil
	}
	if d.CredentialPlainB64 != "" {
		return base64.StdEncoding.DecodeString(d.CredentialPlainB64)
	}
	return nil, errors.New("syncmount: 同步条目缺少网盘凭据载荷")
}

// SyncProxyConfig 描述端到端密文内同步的全局代理设置（认证口令落地即重封入 Vault proxy:global）。
type SyncProxyConfig struct {
	Enabled         bool              `json:"enabled"`
	Type            string            `json:"type"`
	Host            string            `json:"host"`
	Port            int               `json:"port"`
	Username        string            `json:"username,omitempty"`
	AuthPassPlain   string            `json:"auth_pass_plain,omitempty"`
	ProxiedDriveIDs []string          `json:"proxied_drive_ids,omitempty"`
	DriveModes      map[string]string `json:"drive_modes,omitempty"`
}

// SyncOAuthAppItem 描述端到端密文内同步的自建开放平台 OAuth 凭据（落地即重封入 Vault oauth_app:<driver>）。
type SyncOAuthAppItem struct {
	Driver       string `json:"driver"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// SyncExtrasBundle 描述随网盘一并同步的可选配置扩展（向后兼容，缺省为空）。
type SyncExtrasBundle struct {
	GlobalProxy *SyncProxyConfig   `json:"global_proxy,omitempty"`
	OAuthApps   []SyncOAuthAppItem `json:"oauth_apps,omitempty"`
	UnionPools  json.RawMessage    `json:"union_pools,omitempty"`
	Favorites   json.RawMessage    `json:"favorites,omitempty"`
	MediaPrefs  json.RawMessage    `json:"media_prefs,omitempty"`
}

// SyncMountBundle 为端到端密文内部携带的网盘与可选配置同步包。
type SyncMountBundle struct {
	SchemaVersion int               `json:"schema_version"`
	SessionID     string            `json:"session_id"`
	ExportedAt    int64             `json:"exported_at"`
	SourceDevice  string            `json:"source_device,omitempty"`
	Drives        []DriveSyncItem   `json:"drives"`
	Extras        *SyncExtrasBundle `json:"extras,omitempty"`
}

// Wipe 清除同步包内所有明文敏感引用（网盘凭据、Crypt 口令、代理密码、OAuth Secret）。
func (b *SyncMountBundle) Wipe() {
	if b == nil {
		return
	}
	for i := range b.Drives {
		b.Drives[i].CredentialPlain = ""
		b.Drives[i].CredentialPlainB64 = ""
		if b.Drives[i].Crypt != nil {
			b.Drives[i].Crypt.PassphrasePlain = ""
			b.Drives[i].Crypt.PassphrasePlainB64 = ""
		}
	}
	b.Drives = nil
	if b.Extras != nil {
		if b.Extras.GlobalProxy != nil {
			b.Extras.GlobalProxy.AuthPassPlain = ""
		}
		for i := range b.Extras.OAuthApps {
			b.Extras.OAuthApps[i].ClientID = ""
			b.Extras.OAuthApps[i].ClientSecret = ""
		}
		b.Extras.OAuthApps = nil
		b.Extras.GlobalProxy = nil
		b.Extras = nil
	}
}

// OfflineEnvelopeHeader 为 RPSM1 离线信封明文头（整体作为 AES-256-GCM AAD 防篡改绑定）。
type OfflineEnvelopeHeader struct {
	V         int       `json:"v"`
	Mode      string    `json:"m"` // "off"
	JTI       string    `json:"jti"`
	Exp       int64     `json:"exp"`
	KDF       string    `json:"kdf"`
	KDFParams KDFParams `json:"kp"`
	SaltB64   string    `json:"salt"`
	NonceB64  string    `json:"nonce"`
	Cnt       int       `json:"cnt"`
}

// LANTicket 描述局域网备选模式二维码承载的轻量签名票据。
type LANTicket struct {
	V         int      `json:"v"`
	SID       string   `json:"sid"`
	Endpoints []string `json:"ep"`
	Key       []byte   `json:"-"`
	Exp       int64    `json:"exp"`
	Cnt       int      `json:"cnt"`
	DeviceFP  string   `json:"dfp"`
	Sig       []byte   `json:"-"`
}

// PushTicket 描述电视端或接收端展示的推送配对二维码票据。
type PushTicket struct {
	V          int      `json:"v"`
	SID        string   `json:"sid"`
	Endpoints  []string `json:"ep"`
	Key        []byte   `json:"-"`
	Exp        int64    `json:"exp"`
	DeviceFP   string   `json:"dfp"`
	AllowCrypt bool     `json:"allow_crypt"`
	Sig        []byte   `json:"-"`
}

// PushKeySet 保存推送配对会话派生的鉴权与 AEAD 加密子密钥。
type PushKeySet struct {
	Auth []byte
	Enc  []byte
}

// Wipe 清零推送会话子密钥内存。
func (s *PushKeySet) Wipe() {
	if s == nil {
		return
	}
	wipe(s.Auth)
	wipe(s.Enc)
}

// ChunkFrame 表示动态分片二维码的单帧解析结果。
type ChunkFrame struct {
	Index    int
	Total    int
	JTIShort string
	Data     []byte
}

// LANSubkeys 保存由临时主密钥通过 HKDF-SHA256 派生的三把正交子密钥。
type LANSubkeys struct {
	Sig  []byte
	Auth []byte
	Enc  []byte
}

// Wipe 清零三把子密钥内存。
func (s *LANSubkeys) Wipe() {
	if s == nil {
		return
	}
	wipe(s.Sig)
	wipe(s.Auth)
	wipe(s.Enc)
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func randBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

// GeneratePIN6 使用密码学安全随机数生成固定 6 位数字临时同步口令。
func GeneratePIN6() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// ValidatePIN6 校验用户输入的离线同步口令是否为 6 位数字。
func ValidatePIN6(pin string) error {
	trimmed := strings.TrimSpace(pin)
	if len(trimmed) != 6 {
		return newSyncErr(CodeInvalidPIN, "请输入桌面端显示的 6 位数字同步口令", nil)
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < '0' || trimmed[i] > '9' {
			return newSyncErr(CodeInvalidPIN, "同步口令必须为 6 位纯数字", nil)
		}
	}
	return nil
}

// GenerateRandomID 生成 Base64URL 编码的 16 字节随机唯一标识。
func GenerateRandomID() (string, error) {
	b, err := randBytes(16)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// DeriveDeviceFingerprint 计算设备标签的稳定 16 字符十六进制摘要（绑定 AAD）。
func DeriveDeviceFingerprint(label string) string {
	sum := sha256.Sum256([]byte("rockpan-sync-mount-fp:" + strings.TrimSpace(label)))
	return hex.EncodeToString(sum[:8])
}

// DeriveLANSubkeys 使用 HKDF-SHA256 从 256-bit 主密钥派生三把正交子密钥。
func DeriveLANSubkeys(masterKey []byte) (LANSubkeys, error) {
	if len(masterKey) != keyBytes {
		return LANSubkeys{}, errors.New("syncmount: 主密钥长度必须为 32 字节")
	}
	kSig, err := hkdf.Key(sha256.New, masterKey, nil, hkdfInfoQRSig, keyBytes)
	if err != nil {
		return LANSubkeys{}, err
	}
	kAuth, err := hkdf.Key(sha256.New, masterKey, nil, hkdfInfoHTTP, keyBytes)
	if err != nil {
		wipe(kSig)
		return LANSubkeys{}, err
	}
	kEnc, err := hkdf.Key(sha256.New, masterKey, nil, hkdfInfoAEAD, keyBytes)
	if err != nil {
		wipe(kSig)
		wipe(kAuth)
		return LANSubkeys{}, err
	}
	return LANSubkeys{Sig: kSig, Auth: kAuth, Enc: kEnc}, nil
}

func compressFlate(plain []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(plain); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func decompressFlate(compressed []byte, maxBytes int64) ([]byte, error) {
	zr := flate.NewReader(bytes.NewReader(compressed))
	defer func() { _ = zr.Close() }()
	out, err := io.ReadAll(io.LimitReader(zr, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(out)) > maxBytes {
		wipe(out)
		return nil, newSyncErr(CodePayloadTooLarge, "同步数据包解压后超出安全上限", nil)
	}
	return out, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(blk)
}

func packEnvelope(hdrBytes, ciphertext []byte) ([]byte, error) {
	if len(hdrBytes) < 2 || len(hdrBytes) > 65535 {
		return nil, newSyncErr(CodeInvalidQRFormat, "同步信封头长度非法", nil)
	}
	out := make([]byte, 0, len(Magic)+2+len(hdrBytes)+len(ciphertext))
	out = append(out, Magic...)
	var lb [2]byte
	binary.BigEndian.PutUint16(lb[:], uint16(len(hdrBytes)))
	out = append(out, lb[:]...)
	out = append(out, hdrBytes...)
	out = append(out, ciphertext...)
	return out, nil
}

func unpackEnvelope(raw []byte) (hdrBytes, ciphertext []byte, err error) {
	minLen := len(Magic) + 2 + 2 + gcmTagBytes
	if len(raw) < minLen || len(raw) > MaxBundleBytes {
		return nil, nil, newSyncErr(CodeInvalidQRFormat, "未识别为有效的 RockPan 同步数据包", nil)
	}
	if !bytes.Equal(raw[:len(Magic)], []byte(Magic)) {
		return nil, nil, newSyncErr(CodeInvalidQRFormat, "同步数据包协议头不匹配", nil)
	}
	hdrLen := int(binary.BigEndian.Uint16(raw[len(Magic) : len(Magic)+2]))
	start := len(Magic) + 2 + hdrLen
	if hdrLen < 2 || start+gcmTagBytes > len(raw) {
		return nil, nil, newSyncErr(CodeInvalidQRFormat, "同步数据包头长度损坏", nil)
	}
	return raw[len(Magic)+2 : start], raw[start:], nil
}

func checkExpiry(expUnix, nowUnix int64) error {
	if expUnix <= 0 {
		return newSyncErr(CodeInvalidQRFormat, "同步票据缺少有效期字段", nil)
	}
	if nowUnix > expUnix+ClockSkewToleranceSec {
		return newSyncErr(CodeTicketExpired, "该同步二维码已过期，请在桌面端重新生成后重试", nil)
	}
	if expUnix > nowUnix+MaxTTLSec+ClockSkewToleranceSec {
		return newSyncErr(CodeInvalidQRFormat, "同步票据有效期超出允许上限，请重新生成二维码", nil)
	}
	return nil
}

func normalizeOfflineV2JTI(sessionID string) (jtiStr string, jtiRaw []byte, err error) {
	trimmed := strings.TrimSpace(sessionID)
	if trimmed != "" {
		if raw, dErr := base64.RawURLEncoding.DecodeString(trimmed); dErr == nil && len(raw) == jtiRawBytes {
			return trimmed, raw, nil
		}
		sum := sha256.Sum256([]byte(trimmed))
		raw := append([]byte(nil), sum[:jtiRawBytes]...)
		return base64.RawURLEncoding.EncodeToString(raw), raw, nil
	}
	raw, err := randBytes(jtiRawBytes)
	if err != nil {
		return "", nil, err
	}
	return base64.RawURLEncoding.EncodeToString(raw), raw, nil
}

func packOfflineV2Envelope(jtiRaw []byte, expUnix int64, kdf KDFParams, driveCount int, salt, nonce, ct []byte) ([]byte, []byte, error) {
	if len(jtiRaw) != jtiRawBytes || len(salt) != saltBytes || len(nonce) != gcmNonceBytes {
		return nil, nil, errors.New("syncmount: RPSM2 信封头字段长度非法")
	}
	hdrBytes := make([]byte, offlineV2HeaderBytes)
	copy(hdrBytes[0:5], MagicV2)
	hdrBytes[5] = offlineV2FlagsArgon2
	copy(hdrBytes[6:22], jtiRaw)
	binary.BigEndian.PutUint64(hdrBytes[22:30], uint64(expUnix))
	binary.BigEndian.PutUint16(hdrBytes[30:32], uint16(kdf.Time))
	binary.BigEndian.PutUint32(hdrBytes[32:36], kdf.Memory)
	hdrBytes[36] = kdf.Threads
	binary.BigEndian.PutUint16(hdrBytes[37:39], uint16(driveCount))
	copy(hdrBytes[39:55], salt)
	copy(hdrBytes[55:67], nonce)

	if ct == nil {
		return nil, hdrBytes, nil
	}
	raw := make([]byte, 0, len(hdrBytes)+len(ct))
	raw = append(raw, hdrBytes...)
	raw = append(raw, ct...)
	return raw, hdrBytes, nil
}

func unpackOfflineV2Envelope(raw []byte) (hdr OfflineEnvelopeHeader, hdrBytes, ct, salt, nonce []byte, err error) {
	if len(raw) < offlineV2HeaderBytes+gcmTagBytes || len(raw) > MaxBundleBytes {
		return OfflineEnvelopeHeader{}, nil, nil, nil, nil, newSyncErr(CodeInvalidQRFormat, "未识别为有效的 RockPan 同步数据包", nil)
	}
	if !bytes.Equal(raw[:5], []byte(MagicV2)) {
		return OfflineEnvelopeHeader{}, nil, nil, nil, nil, newSyncErr(CodeInvalidQRFormat, "同步数据包协议头不匹配", nil)
	}
	if raw[5] != offlineV2FlagsArgon2 {
		return OfflineEnvelopeHeader{}, nil, nil, nil, nil, newSyncErr(CodeInvalidQRFormat, "不支持的离线同步信封参数标志", nil)
	}
	hdrBytes = raw[:offlineV2HeaderBytes]
	ct = raw[offlineV2HeaderBytes:]
	jtiRaw := hdrBytes[6:22]
	expUnix := int64(binary.BigEndian.Uint64(hdrBytes[22:30]))
	kdf := KDFParams{
		Time:    uint32(binary.BigEndian.Uint16(hdrBytes[30:32])),
		Memory:  binary.BigEndian.Uint32(hdrBytes[32:36]),
		Threads: hdrBytes[36],
	}
	cnt := int(binary.BigEndian.Uint16(hdrBytes[37:39]))
	salt = append([]byte(nil), hdrBytes[39:55]...)
	nonce = append([]byte(nil), hdrBytes[55:67]...)
	if !isValidKDF(kdf) || cnt <= 0 {
		return OfflineEnvelopeHeader{}, nil, nil, nil, nil, newSyncErr(CodeInvalidQRFormat, "离线同步信封 KDF 或网盘数量非法", nil)
	}
	hdr = OfflineEnvelopeHeader{
		V:         FormatVersion,
		Mode:      "off",
		JTI:       base64.RawURLEncoding.EncodeToString(jtiRaw),
		Exp:       expUnix,
		KDF:       "argon2id",
		KDFParams: kdf,
		SaltB64:   base64.RawURLEncoding.EncodeToString(salt),
		NonceB64:  base64.RawURLEncoding.EncodeToString(nonce),
		Cnt:       cnt,
	}
	return hdr, hdrBytes, ct, salt, nonce, nil
}

// SealOfflineEnvelope 将网盘同步包以 flate 压缩 + Argon2id(6位PIN) + AES-256-GCM 封装为紧凑 RPSM2 二进制流。
func SealOfflineEnvelope(bundle SyncMountBundle, pin string, expUnix int64, kdf KDFParams, argonDeriveFn func(pwd, salt []byte, p KDFParams) []byte) ([]byte, OfflineEnvelopeHeader, error) {
	if err := ValidatePIN6(pin); err != nil {
		return nil, OfflineEnvelopeHeader{}, err
	}
	if len(bundle.Drives) == 0 {
		return nil, OfflineEnvelopeHeader{}, errors.New("syncmount: 至少选择一个待同步网盘")
	}
	if kdf.Time == 0 || kdf.Memory == 0 || kdf.Threads == 0 {
		kdf = DefaultOfflineKDF()
	}
	if !isValidKDF(kdf) {
		return nil, OfflineEnvelopeHeader{}, errors.New("syncmount: 非法 Argon2id 参数")
	}
	jti, jtiRaw, err := normalizeOfflineV2JTI(bundle.SessionID)
	if err != nil {
		return nil, OfflineEnvelopeHeader{}, err
	}
	bundle.SessionID = jti
	bundle.SchemaVersion = FormatVersion
	plainJSON, err := json.Marshal(bundle)
	if err != nil {
		return nil, OfflineEnvelopeHeader{}, err
	}
	defer wipe(plainJSON)

	if int64(len(plainJSON)) > MaxBundleBytes {
		return nil, OfflineEnvelopeHeader{}, newSyncErr(CodePayloadTooLarge, "同步数据包超过 4 MiB 上限", nil)
	}
	compressed, err := compressFlate(plainJSON)
	if err != nil {
		return nil, OfflineEnvelopeHeader{}, err
	}
	defer wipe(compressed)

	salt, err := randBytes(saltBytes)
	if err != nil {
		return nil, OfflineEnvelopeHeader{}, err
	}
	nonce, err := randBytes(gcmNonceBytes)
	if err != nil {
		return nil, OfflineEnvelopeHeader{}, err
	}
	_, hdrBytes, err := packOfflineV2Envelope(jtiRaw, expUnix, kdf, len(bundle.Drives), salt, nonce, nil)
	if err != nil {
		return nil, OfflineEnvelopeHeader{}, err
	}

	pinBytes := []byte(strings.TrimSpace(pin))
	defer wipe(pinBytes)

	key := argonDeriveFn(pinBytes, salt, kdf)
	defer wipe(key)
	gcm, err := newGCM(key)
	if err != nil {
		return nil, OfflineEnvelopeHeader{}, err
	}
	ct := gcm.Seal(nil, nonce, compressed, hdrBytes)
	raw, _, err := packOfflineV2Envelope(jtiRaw, expUnix, kdf, len(bundle.Drives), salt, nonce, ct)
	if err != nil {
		return nil, OfflineEnvelopeHeader{}, err
	}
	hdr := OfflineEnvelopeHeader{
		V:         FormatVersion,
		Mode:      "off",
		JTI:       jti,
		Exp:       expUnix,
		KDF:       "argon2id",
		KDFParams: kdf,
		SaltB64:   base64.RawURLEncoding.EncodeToString(salt),
		NonceB64:  base64.RawURLEncoding.EncodeToString(nonce),
		Cnt:       len(bundle.Drives),
	}
	return raw, hdr, nil
}

// ParseOfflineEnvelopeHeader 在要求用户输入 PIN 前预解析并校验信封格式与有效期（同时兼容 RPSM2 与历史 RPSM1）。
func ParseOfflineEnvelopeHeader(raw []byte, now time.Time) (OfflineEnvelopeHeader, error) {
	if len(raw) >= len(MagicV2) && bytes.Equal(raw[:len(MagicV2)], []byte(MagicV2)) {
		hdr, _, _, _, _, err := unpackOfflineV2Envelope(raw)
		if err != nil {
			return OfflineEnvelopeHeader{}, err
		}
		if err := checkExpiry(hdr.Exp, now.Unix()); err != nil {
			return hdr, err
		}
		return hdr, nil
	}

	hdrBytes, _, err := unpackEnvelope(raw)
	if err != nil {
		return OfflineEnvelopeHeader{}, err
	}
	var hdr OfflineEnvelopeHeader
	if json.Unmarshal(hdrBytes, &hdr) != nil {
		return OfflineEnvelopeHeader{}, newSyncErr(CodeInvalidQRFormat, "同步信封头 JSON 解析失败", nil)
	}
	if hdr.V != FormatVersion || hdr.Mode != "off" || hdr.KDF != "argon2id" || !isValidKDF(hdr.KDFParams) || strings.TrimSpace(hdr.JTI) == "" {
		return OfflineEnvelopeHeader{}, newSyncErr(CodeInvalidQRFormat, "不支持的离线同步信封版本或参数", nil)
	}
	if err := checkExpiry(hdr.Exp, now.Unix()); err != nil {
		return hdr, err
	}
	return hdr, nil
}

// OpenOfflineEnvelope 校验有效期并用 6 位数字 PIN 解密离线信封（同时兼容 RPSM2 与历史 RPSM1）。
func OpenOfflineEnvelope(raw []byte, pin string, now time.Time, argonDeriveFn func(pwd, salt []byte, p KDFParams) []byte) (SyncMountBundle, OfflineEnvelopeHeader, error) {
	if err := ValidatePIN6(pin); err != nil {
		return SyncMountBundle{}, OfflineEnvelopeHeader{}, err
	}

	var (
		hdr      OfflineEnvelopeHeader
		hdrBytes []byte
		ct       []byte
		salt     []byte
		nonce    []byte
		err      error
	)
	if len(raw) >= len(MagicV2) && bytes.Equal(raw[:len(MagicV2)], []byte(MagicV2)) {
		hdr, hdrBytes, ct, salt, nonce, err = unpackOfflineV2Envelope(raw)
		if err != nil {
			return SyncMountBundle{}, OfflineEnvelopeHeader{}, err
		}
		if err := checkExpiry(hdr.Exp, now.Unix()); err != nil {
			return SyncMountBundle{}, hdr, err
		}
	} else {
		hdrBytes, ct, err = unpackEnvelope(raw)
		if err != nil {
			return SyncMountBundle{}, OfflineEnvelopeHeader{}, err
		}
		if json.Unmarshal(hdrBytes, &hdr) != nil {
			return SyncMountBundle{}, OfflineEnvelopeHeader{}, newSyncErr(CodeInvalidQRFormat, "同步信封头 JSON 解析失败", nil)
		}
		if hdr.V != FormatVersion || hdr.Mode != "off" || hdr.KDF != "argon2id" || !isValidKDF(hdr.KDFParams) || strings.TrimSpace(hdr.JTI) == "" {
			return SyncMountBundle{}, OfflineEnvelopeHeader{}, newSyncErr(CodeInvalidQRFormat, "不支持的离线同步信封版本或参数", nil)
		}
		if err := checkExpiry(hdr.Exp, now.Unix()); err != nil {
			return SyncMountBundle{}, hdr, err
		}
		salt, err = base64.RawURLEncoding.DecodeString(hdr.SaltB64)
		if err != nil || len(salt) != saltBytes {
			return SyncMountBundle{}, hdr, newSyncErr(CodeInvalidQRFormat, "离线同步信封盐值损坏", err)
		}
		nonce, err = base64.RawURLEncoding.DecodeString(hdr.NonceB64)
		if err != nil || len(nonce) != gcmNonceBytes {
			return SyncMountBundle{}, hdr, newSyncErr(CodeInvalidQRFormat, "离线同步信封 nonce 损坏", err)
		}
	}

	pinBytes := []byte(strings.TrimSpace(pin))
	defer wipe(pinBytes)

	key := argonDeriveFn(pinBytes, salt, hdr.KDFParams)
	defer wipe(key)
	gcm, err := newGCM(key)
	if err != nil {
		return SyncMountBundle{}, hdr, err
	}
	compressed, err := gcm.Open(nil, nonce, ct, hdrBytes)
	if err != nil {
		return SyncMountBundle{}, hdr, newSyncErr(CodeInvalidPIN, "6 位同步口令错误或二维码内容已被篡改", err)
	}
	defer wipe(compressed)

	plainJSON, err := decompressFlate(compressed, MaxBundleBytes)
	if err != nil {
		return SyncMountBundle{}, hdr, err
	}
	defer wipe(plainJSON)

	var bundle SyncMountBundle
	if err := json.Unmarshal(plainJSON, &bundle); err != nil {
		return SyncMountBundle{}, hdr, newSyncErr(CodeInvalidQRFormat, "同步载荷 JSON 损坏", err)
	}
	if bundle.SchemaVersion != FormatVersion || len(bundle.Drives) == 0 {
		return SyncMountBundle{}, hdr, newSyncErr(CodeInvalidQRFormat, "同步载荷结构不完整", nil)
	}
	return bundle, hdr, nil
}

// ShortJTI 返回用于分片头匹配的 8 字符大写 JTI 短标识。
func ShortJTI(jti string) string {
	sum := sha256.Sum256([]byte(jti))
	return strings.ToUpper(hex.EncodeToString(sum[:4]))
}

// EncodeOfflineQRFramesChecked 根据密文字节长度自动选择单码 URI 或 RPSF2 系统性优先 LT 喷泉码帧列表，并强制校验最大分片数上限。
func EncodeOfflineQRFramesChecked(rawEnvelope []byte, jti string) (frames []string, sourceBlocks int, err error) {
	if len(rawEnvelope) == 0 {
		return nil, 0, newSyncErr(CodeInvalidQRFormat, "离线同步密文为空", nil)
	}
	if len(rawEnvelope) <= SingleQRRawLimit {
		q := url.Values{}
		q.Set("v", strconv.Itoa(FormatVersion))
		q.Set("m", "off")
		q.Set("d", base64.RawURLEncoding.EncodeToString(rawEnvelope))
		return []string{URISchemeHost + "?" + q.Encode()}, 1, nil
	}
	return EncodeFountainFrames(rawEnvelope, jti)
}

// EncodeOfflineQRFrames 根据密文字节长度自动选择单码 URI 或 RPSF2 喷泉码帧列表。
func EncodeOfflineQRFrames(rawEnvelope []byte, jti string) []string {
	frames, _, err := EncodeOfflineQRFramesChecked(rawEnvelope, jti)
	if err != nil {
		return nil
	}
	return frames
}

// ParseOfflineSingleURI 解析单码离线 URI（rockpan://sync-mount?v=1&m=off&d=...）。
func ParseOfflineSingleURI(rawURI string) ([]byte, error) {
	u, err := url.Parse(strings.TrimSpace(rawURI))
	if err != nil || !strings.EqualFold(u.Scheme, "rockpan") || !strings.EqualFold(u.Host, "sync-mount") {
		return nil, newSyncErr(CodeInvalidQRFormat, "未识别为 RockPan 同步二维码", err)
	}
	q := u.Query()
	if q.Get("v") != strconv.Itoa(FormatVersion) || q.Get("m") != "off" {
		return nil, newSyncErr(CodeInvalidQRFormat, "同步二维码模式或版本不支持", nil)
	}
	d := strings.TrimSpace(q.Get("d"))
	if d == "" {
		return nil, newSyncErr(CodeInvalidQRFormat, "离线同步二维码缺少密文载荷", nil)
	}
	raw, err := base64.RawURLEncoding.DecodeString(d)
	if err != nil {
		return nil, newSyncErr(CodeInvalidQRFormat, "离线同步二维码密文编码损坏", err)
	}
	return raw, nil
}

// ParseChunkFrame 解析单帧动态分片（RPSM1:<idx>/<total>:<JTI8>:<base45>）。
func ParseChunkFrame(text string) (ChunkFrame, error) {
	// 注意：Base45 字符表包含空格 ' '，仅裁剪首尾换行符。
	trimmed := strings.Trim(text, "\r\n")
	parts := strings.SplitN(trimmed, ":", 4)
	if len(parts) != 4 || strings.TrimSpace(parts[0]) != Magic {
		return ChunkFrame{}, newSyncErr(CodeInvalidQRFormat, "未识别为 RockPan 分片二维码", nil)
	}
	ratio := strings.SplitN(parts[1], "/", 2)
	if len(ratio) != 2 {
		return ChunkFrame{}, newSyncErr(CodeInvalidQRFormat, "分片序号格式非法", nil)
	}
	idx, err1 := strconv.Atoi(ratio[0])
	total, err2 := strconv.Atoi(ratio[1])
	if err1 != nil || err2 != nil || total < 1 || total > 64 || idx < 1 || idx > total {
		return ChunkFrame{}, newSyncErr(CodeInvalidQRFormat, "分片序号越界", nil)
	}
	jtiShort := strings.ToUpper(strings.TrimSpace(parts[2]))
	if len(jtiShort) != 8 {
		return ChunkFrame{}, newSyncErr(CodeInvalidQRFormat, "分片会话摘要长度非法", nil)
	}
	data, err := DecodeBase45(parts[3])
	if err != nil || len(data) == 0 {
		return ChunkFrame{}, newSyncErr(CodeInvalidQRFormat, "分片 Base45 数据损坏", err)
	}
	return ChunkFrame{Index: idx, Total: total, JTIShort: jtiShort, Data: data}, nil
}

// ReassembleFrames 将乱序收集的单码 URI、RPSF2 喷泉码或历史 RPSM1 线性分片重组为完整的二进制信封。
func ReassembleFrames(rawFrames []string) ([]byte, error) {
	if len(rawFrames) == 0 {
		return nil, newSyncErr(CodeInvalidQRFormat, "缺少同步二维码分片", nil)
	}
	first := strings.TrimSpace(rawFrames[0])
	if len(rawFrames) == 1 && strings.HasPrefix(strings.ToLower(first), "rockpan://") {
		return ParseOfflineSingleURI(first)
	}
	if strings.HasPrefix(first, FountainMagic+":") {
		return ReassembleFountainFrames(rawFrames)
	}
	var expectedTotal int
	var expectedJTI string
	chunks := make(map[int][]byte, len(rawFrames))
	for _, rf := range rawFrames {
		f, err := ParseChunkFrame(rf)
		if err != nil {
			return nil, err
		}
		if expectedTotal == 0 {
			expectedTotal = f.Total
			expectedJTI = f.JTIShort
		} else if f.Total != expectedTotal || f.JTIShort != expectedJTI {
			return nil, newSyncErr(CodeInvalidQRFormat, "检测到混合或不一致的同步分片，请重新扫码", nil)
		}
		chunks[f.Index] = f.Data
	}
	if len(chunks) != expectedTotal {
		return nil, newSyncErr(CodeInvalidQRFormat, fmt.Sprintf("分片未收齐（当前 %d/%d），请继续扫描", len(chunks), expectedTotal), nil)
	}
	var out bytes.Buffer
	for i := 1; i <= expectedTotal; i++ {
		out.Write(chunks[i])
	}
	return out.Bytes(), nil
}

func lanCanonicalQuery(v int, sid, epJoined, keyB64 string, exp int64, cnt int, dfp string) string {
	return fmt.Sprintf("v=%d&m=lan&sid=%s&ep=%s&k=%s&exp=%d&cnt=%d&dfp=%s", v, sid, epJoined, keyB64, exp, cnt, dfp)
}

// EncodeLANTicketURI 构造并签署局域网备选模式二维码 URI。
func EncodeLANTicketURI(t LANTicket) (string, error) {
	if len(t.Key) != keyBytes || len(t.Endpoints) == 0 || strings.TrimSpace(t.SID) == "" {
		return "", errors.New("syncmount: 局域网票据参数不完整")
	}
	keys, err := DeriveLANSubkeys(t.Key)
	if err != nil {
		return "", err
	}
	defer keys.Wipe()

	epJoined := strings.Join(t.Endpoints, ",")
	keyB64 := base64.RawURLEncoding.EncodeToString(t.Key)
	canonical := lanCanonicalQuery(FormatVersion, t.SID, epJoined, keyB64, t.Exp, t.Cnt, t.DeviceFP)
	mac := hmac.New(sha256.New, keys.Sig)
	mac.Write([]byte(canonical))
	sig := mac.Sum(nil)[:16]

	q := url.Values{}
	q.Set("v", strconv.Itoa(FormatVersion))
	q.Set("m", "lan")
	q.Set("sid", t.SID)
	q.Set("ep", epJoined)
	q.Set("k", keyB64)
	q.Set("exp", strconv.FormatInt(t.Exp, 10))
	q.Set("cnt", strconv.Itoa(t.Cnt))
	q.Set("dfp", t.DeviceFP)
	q.Set("sig", base64.RawURLEncoding.EncodeToString(sig))
	return URISchemeHost + "?" + q.Encode(), nil
}

// ParseAndVerifyLANTicketURI 离线解析并校验局域网票据 HMAC 签名与有效期（不发任何网络请求）。
func ParseAndVerifyLANTicketURI(rawURI string, now time.Time) (LANTicket, error) {
	u, err := url.Parse(strings.TrimSpace(rawURI))
	if err != nil || !strings.EqualFold(u.Scheme, "rockpan") || !strings.EqualFold(u.Host, "sync-mount") {
		return LANTicket{}, newSyncErr(CodeInvalidQRFormat, "未识别为 RockPan 同步二维码", err)
	}
	q := u.Query()
	if q.Get("v") != strconv.Itoa(FormatVersion) || q.Get("m") != "lan" {
		return LANTicket{}, newSyncErr(CodeInvalidQRFormat, "同步二维码模式或版本不支持", nil)
	}
	sid := strings.TrimSpace(q.Get("sid"))
	epRaw := strings.TrimSpace(q.Get("ep"))
	keyB64 := strings.TrimSpace(q.Get("k"))
	expStr := strings.TrimSpace(q.Get("exp"))
	cntStr := strings.TrimSpace(q.Get("cnt"))
	dfp := strings.TrimSpace(q.Get("dfp"))
	sigB64 := strings.TrimSpace(q.Get("sig"))
	if sid == "" || epRaw == "" || keyB64 == "" || expStr == "" || cntStr == "" || dfp == "" || sigB64 == "" {
		return LANTicket{}, newSyncErr(CodeInvalidQRFormat, "局域网同步二维码缺少必要字段", nil)
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil {
		return LANTicket{}, newSyncErr(CodeInvalidQRFormat, "同步二维码过期时间格式非法", err)
	}
	cnt, err := strconv.Atoi(cntStr)
	if err != nil || cnt < 1 || cnt > 64 {
		return LANTicket{}, newSyncErr(CodeInvalidQRFormat, "同步二维码网盘数量非法", err)
	}
	key, err := base64.RawURLEncoding.DecodeString(keyB64)
	if err != nil || len(key) != keyBytes {
		return LANTicket{}, newSyncErr(CodeInvalidQRFormat, "同步二维码密钥长度非法", err)
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != 16 {
		wipe(key)
		return LANTicket{}, newSyncErr(CodeSignatureMismatch, "二维码签名字段损坏，请重新生成", err)
	}

	keys, err := DeriveLANSubkeys(key)
	if err != nil {
		wipe(key)
		return LANTicket{}, err
	}
	defer keys.Wipe()

	canonical := lanCanonicalQuery(FormatVersion, sid, epRaw, keyB64, exp, cnt, dfp)
	mac := hmac.New(sha256.New, keys.Sig)
	mac.Write([]byte(canonical))
	expected := mac.Sum(nil)[:16]
	if subtle.ConstantTimeCompare(sig, expected) != 1 {
		wipe(key)
		return LANTicket{}, newSyncErr(CodeSignatureMismatch, "二维码完整性校验失败，内容可能被篡改或截断，请勿继续导入", nil)
	}
	if err := checkExpiry(exp, now.Unix()); err != nil {
		wipe(key)
		return LANTicket{}, err
	}
	eps := make([]string, 0, 3)
	for _, p := range strings.Split(epRaw, ",") {
		s := strings.TrimSpace(p)
		if s != "" {
			eps = append(eps, s)
		}
	}
	if len(eps) == 0 {
		wipe(key)
		return LANTicket{}, newSyncErr(CodeInvalidQRFormat, "局域网同步二维码缺少桌面端地址", nil)
	}
	return LANTicket{
		V:         FormatVersion,
		SID:       sid,
		Endpoints: eps,
		Key:       key,
		Exp:       exp,
		Cnt:       cnt,
		DeviceFP:  dfp,
		Sig:       sig,
	}, nil
}

func lanPayloadAAD(sid string, exp int64, dfp string) []byte {
	return []byte(fmt.Sprintf("lan|%d|%s|%d|%s", FormatVersion, sid, exp, dfp))
}

// SealLANPayload 用 HKDF 派生的 Enc 子密钥封装局域网传输 RPSM1 密文。
func SealLANPayload(bundle SyncMountBundle, masterKey []byte, sid string, exp int64, dfp string) ([]byte, error) {
	keys, err := DeriveLANSubkeys(masterKey)
	if err != nil {
		return nil, err
	}
	defer keys.Wipe()

	bundle.SchemaVersion = FormatVersion
	bundle.SessionID = sid
	plainJSON, err := json.Marshal(bundle)
	if err != nil {
		return nil, err
	}
	defer wipe(plainJSON)
	compressed, err := compressFlate(plainJSON)
	if err != nil {
		return nil, err
	}
	defer wipe(compressed)

	nonce, err := randBytes(gcmNonceBytes)
	if err != nil {
		return nil, err
	}
	hdr := map[string]any{
		"v":     FormatVersion,
		"m":     "lan",
		"sid":   sid,
		"exp":   exp,
		"dfp":   dfp,
		"nonce": base64.RawURLEncoding.EncodeToString(nonce),
		"cnt":   len(bundle.Drives),
	}
	hdrBytes, err := json.Marshal(hdr)
	if err != nil {
		return nil, err
	}
	gcm, err := newGCM(keys.Enc)
	if err != nil {
		return nil, err
	}
	aad := append(append([]byte(nil), lanPayloadAAD(sid, exp, dfp)...), hdrBytes...)
	ct := gcm.Seal(nil, nonce, compressed, aad)
	return packEnvelope(hdrBytes, ct)
}

// OpenLANPayload 验证 AAD 并解密局域网拉取到的 RPSM1 载荷。
func OpenLANPayload(raw, masterKey []byte, sid string, exp int64, dfp string) (SyncMountBundle, error) {
	hdrBytes, ct, err := unpackEnvelope(raw)
	if err != nil {
		return SyncMountBundle{}, err
	}
	var hdr struct {
		V     int    `json:"v"`
		M     string `json:"m"`
		SID   string `json:"sid"`
		Exp   int64  `json:"exp"`
		DFP   string `json:"dfp"`
		Nonce string `json:"nonce"`
	}
	if json.Unmarshal(hdrBytes, &hdr) != nil || hdr.V != FormatVersion || hdr.M != "lan" || hdr.SID != sid || hdr.Exp != exp || hdr.DFP != dfp {
		return SyncMountBundle{}, newSyncErr(CodeSignatureMismatch, "局域网同步载荷绑定校验失败", nil)
	}
	nonce, err := base64.RawURLEncoding.DecodeString(hdr.Nonce)
	if err != nil || len(nonce) != gcmNonceBytes {
		return SyncMountBundle{}, newSyncErr(CodeInvalidQRFormat, "局域网同步载荷 nonce 损坏", err)
	}
	keys, err := DeriveLANSubkeys(masterKey)
	if err != nil {
		return SyncMountBundle{}, err
	}
	defer keys.Wipe()
	gcm, err := newGCM(keys.Enc)
	if err != nil {
		return SyncMountBundle{}, err
	}
	aad := append(append([]byte(nil), lanPayloadAAD(sid, exp, dfp)...), hdrBytes...)
	compressed, err := gcm.Open(nil, nonce, ct, aad)
	if err != nil {
		return SyncMountBundle{}, newSyncErr(CodeSignatureMismatch, "局域网同步载荷解密或防篡改校验失败", err)
	}
	defer wipe(compressed)
	plainJSON, err := decompressFlate(compressed, MaxBundleBytes)
	if err != nil {
		return SyncMountBundle{}, err
	}
	defer wipe(plainJSON)
	var bundle SyncMountBundle
	if err := json.Unmarshal(plainJSON, &bundle); err != nil {
		return SyncMountBundle{}, newSyncErr(CodeInvalidQRFormat, "同步载荷 JSON 损坏", err)
	}
	if !utf8.Valid(plainJSON) || bundle.SchemaVersion != FormatVersion || len(bundle.Drives) == 0 {
		return SyncMountBundle{}, newSyncErr(CodeInvalidQRFormat, "同步载荷结构非法", nil)
	}
	return bundle, nil
}

// SignLANRequest 计算局域网同步 HTTP 请求的 HMAC-SHA256 证明。
func SignLANRequest(kAuth []byte, method, path, sid, nonce, tsStr string, body []byte) string {
	bodySum := sha256.Sum256(body)
	msg := strings.Join([]string{
		strings.ToUpper(strings.TrimSpace(method)),
		strings.TrimSpace(path),
		strings.TrimSpace(sid),
		strings.TrimSpace(nonce),
		strings.TrimSpace(tsStr),
		hex.EncodeToString(bodySum[:]),
	}, "|")
	mac := hmac.New(sha256.New, kAuth)
	mac.Write([]byte(msg))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// VerifyLANRequest 常量时间校验局域网同步 HTTP 请求 HMAC 证明与时间戳。
func VerifyLANRequest(kAuth []byte, method, path, sid, nonce, tsStr string, body []byte, proofB64 string, nowUnix int64) error {
	ts, err := strconv.ParseInt(strings.TrimSpace(tsStr), 10, 64)
	if err != nil {
		return newSyncErr(CodeSignatureMismatch, "请求时间戳格式非法", err)
	}
	diff := nowUnix - ts
	if diff < 0 {
		diff = -diff
	}
	if diff > ClockSkewToleranceSec {
		return newSyncErr(CodeClockSkew, "手机与电脑系统时间偏差超过 60 秒，请开启自动校准时间后重试", nil)
	}
	expected := SignLANRequest(kAuth, method, path, sid, nonce, tsStr, body)
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(proofB64)), []byte(expected)) != 1 {
		return newSyncErr(CodeSignatureMismatch, "局域网同步请求签名无效", nil)
	}
	return nil
}

// DerivePushQRSigKey 从接收端临时主密钥派生二维码防篡改签名子密钥。
func DerivePushQRSigKey(masterKey []byte) ([]byte, error) {
	if len(masterKey) != keyBytes {
		return nil, errors.New("syncmount: 接收端主密钥长度必须为 32 字节")
	}
	return hkdf.Key(sha256.New, masterKey, nil, hkdfInfoPushQRSig, keyBytes)
}

// DerivePushSessionKeys 根据 authMode（qr_pin / pin）派生推送会话的 Auth 与 Enc 正交子密钥。
func DerivePushSessionKeys(pinKey, salt, masterKey []byte, authMode string) (PushKeySet, error) {
	if len(pinKey) != keyBytes {
		return PushKeySet{}, errors.New("syncmount: PIN 派生密钥长度必须为 32 字节")
	}
	if len(salt) != saltBytes {
		return PushKeySet{}, errors.New("syncmount: 盐值长度必须为 16 字节")
	}
	var ikm []byte
	switch authMode {
	case AuthModeQRPIN:
		if len(masterKey) != keyBytes {
			return PushKeySet{}, errors.New("syncmount: qr_pin 模式主密钥长度必须为 32 字节")
		}
		ikm = make([]byte, 0, keyBytes*2)
		ikm = append(ikm, pinKey...)
		ikm = append(ikm, masterKey...)
	case AuthModePIN:
		ikm = append([]byte(nil), pinKey...)
	default:
		return PushKeySet{}, newSyncErr(CodeInvalidQRFormat, "不支持的推送认证模式", nil)
	}
	defer wipe(ikm)

	kAuth, err := hkdf.Key(sha256.New, ikm, salt, hkdfInfoPushAuth, keyBytes)
	if err != nil {
		return PushKeySet{}, err
	}
	kEnc, err := hkdf.Key(sha256.New, ikm, salt, hkdfInfoPushEnc, keyBytes)
	if err != nil {
		wipe(kAuth)
		return PushKeySet{}, err
	}
	return PushKeySet{Auth: kAuth, Enc: kEnc}, nil
}

func pushCanonicalQuery(v int, sid, epJoined, keyB64 string, exp int64, dfp string, allowCrypt int) string {
	return fmt.Sprintf("v=%d&m=push&sid=%s&ep=%s&k=%s&exp=%d&dfp=%s&crypt=%d", v, sid, epJoined, keyB64, exp, dfp, allowCrypt)
}

// EncodePushTicketURI 构造并签署电视端/接收端推送配对二维码 URI。
func EncodePushTicketURI(t PushTicket) (string, error) {
	if len(t.Key) != keyBytes || len(t.Endpoints) == 0 || strings.TrimSpace(t.SID) == "" {
		return "", errors.New("syncmount: 推送配对票据参数不完整")
	}
	sigKey, err := DerivePushQRSigKey(t.Key)
	if err != nil {
		return "", err
	}
	defer wipe(sigKey)

	cryptInt := 0
	if t.AllowCrypt {
		cryptInt = 1
	}
	epJoined := strings.Join(t.Endpoints, ",")
	keyB64 := base64.RawURLEncoding.EncodeToString(t.Key)
	canonical := pushCanonicalQuery(FormatVersion, t.SID, epJoined, keyB64, t.Exp, t.DeviceFP, cryptInt)
	mac := hmac.New(sha256.New, sigKey)
	mac.Write([]byte(canonical))
	sig := mac.Sum(nil)[:16]

	q := url.Values{}
	q.Set("v", strconv.Itoa(FormatVersion))
	q.Set("m", "push")
	q.Set("sid", t.SID)
	q.Set("ep", epJoined)
	q.Set("k", keyB64)
	q.Set("exp", strconv.FormatInt(t.Exp, 10))
	q.Set("dfp", t.DeviceFP)
	q.Set("crypt", strconv.Itoa(cryptInt))
	q.Set("sig", base64.RawURLEncoding.EncodeToString(sig))
	return URISchemeHost + "?" + q.Encode(), nil
}

// ParseAndVerifyPushTicketURI 离线解析并校验推送配对二维码 HMAC 签名与有效期。
func ParseAndVerifyPushTicketURI(rawURI string, now time.Time) (PushTicket, error) {
	u, err := url.Parse(strings.TrimSpace(rawURI))
	if err != nil || !strings.EqualFold(u.Scheme, "rockpan") || !strings.EqualFold(u.Host, "sync-mount") {
		return PushTicket{}, newSyncErr(CodeInvalidQRFormat, "未识别为 RockPan 同步二维码", err)
	}
	q := u.Query()
	if q.Get("v") != strconv.Itoa(FormatVersion) || q.Get("m") != "push" {
		return PushTicket{}, newSyncErr(CodeInvalidQRFormat, "同步二维码模式或版本不支持", nil)
	}
	sid := strings.TrimSpace(q.Get("sid"))
	epRaw := strings.TrimSpace(q.Get("ep"))
	keyB64 := strings.TrimSpace(q.Get("k"))
	expStr := strings.TrimSpace(q.Get("exp"))
	dfp := strings.TrimSpace(q.Get("dfp"))
	cryptStr := strings.TrimSpace(q.Get("crypt"))
	sigB64 := strings.TrimSpace(q.Get("sig"))
	if sid == "" || epRaw == "" || keyB64 == "" || expStr == "" || dfp == "" || cryptStr == "" || sigB64 == "" {
		return PushTicket{}, newSyncErr(CodeInvalidQRFormat, "推送配对二维码缺少必要字段", nil)
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil {
		return PushTicket{}, newSyncErr(CodeInvalidQRFormat, "推送配对二维码过期时间格式非法", err)
	}
	var cryptInt int
	switch cryptStr {
	case "0":
		cryptInt = 0
	case "1":
		cryptInt = 1
	default:
		return PushTicket{}, newSyncErr(CodeInvalidQRFormat, "推送配对二维码加密标志非法", nil)
	}
	key, err := base64.RawURLEncoding.DecodeString(keyB64)
	if err != nil || len(key) != keyBytes {
		return PushTicket{}, newSyncErr(CodeInvalidQRFormat, "推送配对二维码密钥长度非法", err)
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != 16 {
		wipe(key)
		return PushTicket{}, newSyncErr(CodeSignatureMismatch, "二维码签名字段损坏，请重新生成", err)
	}

	sigKey, err := DerivePushQRSigKey(key)
	if err != nil {
		wipe(key)
		return PushTicket{}, err
	}
	defer wipe(sigKey)

	canonical := pushCanonicalQuery(FormatVersion, sid, epRaw, keyB64, exp, dfp, cryptInt)
	mac := hmac.New(sha256.New, sigKey)
	mac.Write([]byte(canonical))
	expected := mac.Sum(nil)[:16]
	if subtle.ConstantTimeCompare(sig, expected) != 1 {
		wipe(key)
		return PushTicket{}, newSyncErr(CodeSignatureMismatch, "二维码完整性校验失败，内容可能被篡改或截断，请勿继续推送", nil)
	}
	if err := checkExpiry(exp, now.Unix()); err != nil {
		wipe(key)
		return PushTicket{}, err
	}
	eps := make([]string, 0, 3)
	for _, p := range strings.Split(epRaw, ",") {
		s := strings.TrimSpace(p)
		if s != "" {
			eps = append(eps, s)
		}
	}
	if len(eps) == 0 {
		wipe(key)
		return PushTicket{}, newSyncErr(CodeInvalidQRFormat, "推送配对二维码缺少接收端地址", nil)
	}
	return PushTicket{
		V:          FormatVersion,
		SID:        sid,
		Endpoints:  eps,
		Key:        key,
		Exp:        exp,
		DeviceFP:   dfp,
		AllowCrypt: cryptInt == 1,
		Sig:        sig,
	}, nil
}

func pushPayloadAAD(sid string, exp int64, dfp, authMode string) []byte {
	return []byte(fmt.Sprintf("push|%d|%s|%d|%s|%s", FormatVersion, sid, exp, dfp, authMode))
}

// SealPushPayload 使用会话 Enc 子密钥封装推送端到端 AES-256-GCM 密文载荷。
func SealPushPayload(bundle SyncMountBundle, encKey []byte, sid string, exp int64, dfp, authMode string) ([]byte, error) {
	if len(encKey) != keyBytes {
		return nil, errors.New("syncmount: 推送加密密钥长度必须为 32 字节")
	}
	if authMode != AuthModeQRPIN && authMode != AuthModePIN {
		return nil, newSyncErr(CodeInvalidQRFormat, "不支持的推送认证模式", nil)
	}
	if len(bundle.Drives) == 0 {
		return nil, errors.New("syncmount: 至少选择一个待推送网盘")
	}
	bundle.SchemaVersion = FormatVersion
	bundle.SessionID = sid
	plainJSON, err := json.Marshal(bundle)
	if err != nil {
		return nil, err
	}
	defer wipe(plainJSON)
	if int64(len(plainJSON)) > MaxBundleBytes {
		return nil, newSyncErr(CodePayloadTooLarge, "推送数据包超过 4 MiB 上限", nil)
	}
	compressed, err := compressFlate(plainJSON)
	if err != nil {
		return nil, err
	}
	defer wipe(compressed)

	nonce, err := randBytes(gcmNonceBytes)
	if err != nil {
		return nil, err
	}
	hdr := map[string]any{
		"v":     FormatVersion,
		"m":     "push",
		"mode":  authMode,
		"sid":   sid,
		"exp":   exp,
		"dfp":   dfp,
		"nonce": base64.RawURLEncoding.EncodeToString(nonce),
		"cnt":   len(bundle.Drives),
	}
	hdrBytes, err := json.Marshal(hdr)
	if err != nil {
		return nil, err
	}
	gcm, err := newGCM(encKey)
	if err != nil {
		return nil, err
	}
	aad := append(append([]byte(nil), pushPayloadAAD(sid, exp, dfp, authMode)...), hdrBytes...)
	ct := gcm.Seal(nil, nonce, compressed, aad)
	return packEnvelope(hdrBytes, ct)
}

// OpenPushPayload 验证 AAD 并解密接收端收到的 RPSM1 推送载荷。
func OpenPushPayload(raw, encKey []byte, sid string, exp int64, dfp, authMode string) (SyncMountBundle, error) {
	if len(encKey) != keyBytes {
		return SyncMountBundle{}, newSyncErr(CodeSignatureMismatch, "推送解密密钥长度非法", nil)
	}
	hdrBytes, ct, err := unpackEnvelope(raw)
	if err != nil {
		return SyncMountBundle{}, err
	}
	var hdr struct {
		V     int    `json:"v"`
		M     string `json:"m"`
		Mode  string `json:"mode"`
		SID   string `json:"sid"`
		Exp   int64  `json:"exp"`
		DFP   string `json:"dfp"`
		Nonce string `json:"nonce"`
	}
	if json.Unmarshal(hdrBytes, &hdr) != nil ||
		hdr.V != FormatVersion || hdr.M != "push" || hdr.Mode != authMode ||
		hdr.SID != sid || hdr.Exp != exp || hdr.DFP != dfp {
		return SyncMountBundle{}, newSyncErr(CodeSignatureMismatch, "推送同步载荷绑定校验失败", nil)
	}
	nonce, err := base64.RawURLEncoding.DecodeString(hdr.Nonce)
	if err != nil || len(nonce) != gcmNonceBytes {
		return SyncMountBundle{}, newSyncErr(CodeInvalidQRFormat, "推送同步载荷 nonce 损坏", err)
	}
	gcm, err := newGCM(encKey)
	if err != nil {
		return SyncMountBundle{}, err
	}
	aad := append(append([]byte(nil), pushPayloadAAD(sid, exp, dfp, authMode)...), hdrBytes...)
	compressed, err := gcm.Open(nil, nonce, ct, aad)
	if err != nil {
		return SyncMountBundle{}, newSyncErr(CodeInvalidPIN, "配对口令错误或同步数据校验失败", err)
	}
	defer wipe(compressed)
	plainJSON, err := decompressFlate(compressed, MaxBundleBytes)
	if err != nil {
		return SyncMountBundle{}, err
	}
	defer wipe(plainJSON)
	var bundle SyncMountBundle
	if err := json.Unmarshal(plainJSON, &bundle); err != nil {
		return SyncMountBundle{}, newSyncErr(CodeInvalidQRFormat, "推送同步载荷 JSON 损坏", err)
	}
	if !utf8.Valid(plainJSON) || bundle.SchemaVersion != FormatVersion || len(bundle.Drives) == 0 {
		return SyncMountBundle{}, newSyncErr(CodeInvalidQRFormat, "推送同步载荷结构非法", nil)
	}
	return bundle, nil
}
