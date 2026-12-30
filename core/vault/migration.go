package vault

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lcq3327/rockpan/core/version"
)

const (
	// MigrationMagic 标识 RockPan 加密配置迁移包固定 8 字节文件头魔数（V2.1/V2.2 统一信封）。
	MigrationMagic = "RPBAK001"
	// MigrationFormatVersion 为当前 .rpbak 二进制信封版本号。
	MigrationFormatVersion = 1
	// MinMigrationPassphraseLen 为导出与导入 .rpbak 时强制校验的最小口令字符数（D-020）。
	MinMigrationPassphraseLen = 12
	// MigrationCipherAlg 锁定 .rpbak 载荷认证加密算法。
	MigrationCipherAlg = "aes-256-gcm"
	// MigrationKDFAlg 锁定 .rpbak 一次性迁移口令密钥派生算法。
	MigrationKDFAlg = "argon2id"

	maxMigrationHeaderBytes = 1024 * 1024      // 1 MiB 文件头上限，防畸形长度导致 OOM
	maxMigrationBundleBytes = 32 * 1024 * 1024 // 32 MiB 迁移包体上限
	gcmMinTagBytes          = 16

	// 以下 9 类常量枚举导出与新设备导入重封时覆盖的全部 Vault 凭据域（兼容 V2.1 五域 + V2.2 代理/OAuth 域 + V2.5 加密回收站域 + MCP 密钥域）：
	MigrationDomainAccount     = "account"
	MigrationDomainCrypt       = "crypt"
	MigrationDomainExternalRPC = "external_rpc"
	MigrationDomainLANGateway  = "lan_gateway"
	MigrationDomainPairedPeer  = "paired_peer"
	MigrationDomainProxy       = "proxy"
	MigrationDomainOAuthApp    = "oauth_app"
	MigrationDomainTrash       = "trash"
	MigrationDomainMCP         = "mcp"
)

var (
	// ErrWeakMigrationPassphrase 表示迁移口令为空或不足 12 个有效字符。
	ErrWeakMigrationPassphrase = errors.New("vault: 迁移口令长度不足 12 位")
	// ErrInvalidMigrationFormat 表示输入数据不是合法的 RPBAK001 迁移包。
	ErrInvalidMigrationFormat = errors.New("vault: 非法 .rpbak 迁移文件格式")
	// ErrMigrationDecryptFailed 表示迁移口令错误或包头 AAD / 密文完整性校验失败。
	ErrMigrationDecryptFailed = errors.New("vault: .rpbak 口令错误或密文校验失败")
)

// MigrationHeader 描述 .rpbak 明文信封头（整体 JSON 序列化后作为 AES-256-GCM AAD 防篡改绑定）。
type MigrationHeader struct {
	Magic        string    `json:"magic"`
	Version      int       `json:"version"`
	KDF          string    `json:"kdf"`
	KDFParams    KDFParams `json:"kdf_params"`
	Cipher       string    `json:"cipher"`
	SaltB64      string    `json:"salt_b64"`
	NonceB64     string    `json:"nonce_b64"`
	ExportedAt   int64     `json:"exported_at"`
	AppVersion   string    `json:"app_version,omitempty"`
	AccountCnt   int       `json:"account_count"`
	VaultDomains []string  `json:"vault_domains"`
}

// MigrationAccount 描述迁出的网盘账号配置骨架（不含已封存密文）。
type MigrationAccount struct {
	ID            string `json:"id"`
	Driver        string `json:"driver"`
	Label         string `json:"label"`
	Proxy         string `json:"proxy"`
	UseOnlineAPI  bool   `json:"use_online_api"`
	ExtraJSON     string `json:"extra_json"`
	PrimaryDriver string `json:"primary_driver"`
	BackupDriver  string `json:"backup_driver"`
}

// MigrationVaultEntry 描述单条需在目标设备用新 Vault KEK 重新封装的明文凭据载荷。
type MigrationVaultEntry struct {
	Domain   string `json:"domain"`
	KeyID    string `json:"key_id"`
	ValueB64 string `json:"value_b64"`
}

// MigrationPayload 描述加密封存在 .rpbak 密文主体内的全量可恢复环境配置。
type MigrationPayload struct {
	FormatVersion         int                   `json:"format_version"`
	Accounts              []MigrationAccount    `json:"accounts,omitempty"`
	MountsJSON            string                `json:"mounts_json,omitempty"`
	BackupsJSON           string                `json:"backups_json,omitempty"`
	UnionPoolsJSON        string                `json:"union_pools_json,omitempty"`
	AutoRulesJSON         string                `json:"auto_rules_json,omitempty"`
	TrashItemsJSON        string                `json:"trash_items_json,omitempty"`
	SyncPairsJSON         string                `json:"sync_pairs_json,omitempty"`
	MobilePhotoBackupJSON string                `json:"mobile_photo_backup_json,omitempty"`
	ConsoleSharesJSON     string                `json:"console_shares_json,omitempty"`
	Prefs                 map[string]string     `json:"prefs,omitempty"`
	VaultEntries          []MigrationVaultEntry `json:"vault_entries,omitempty"`
}

// ValidateMigrationPassphrase 校验一次性迁移口令长度必须达到 MinMigrationPassphraseLen（12 字符）。
func ValidateMigrationPassphrase(passphrase string) error {
	if utf8.RuneCountInString(strings.TrimSpace(passphrase)) < MinMigrationPassphraseLen {
		return ErrWeakMigrationPassphrase
	}
	return nil
}

// SealMigrationBundle 将配置与多域 Vault 明文载荷用 Argon2id + AES-256-GCM 封装为 RPBAK001 二进制流。
func SealMigrationBundle(payload MigrationPayload, passphrase string, kdf KDFParams) ([]byte, error) {
	if err := ValidateMigrationPassphrase(passphrase); err != nil {
		return nil, err
	}
	if kdf.Time == 0 || kdf.Memory == 0 || kdf.Threads == 0 {
		kdf = DefaultKDFParams()
	}
	if !isValidMigrationKDF(kdf) {
		return nil, fmt.Errorf("%w: 非法 Argon2id 参数", ErrInvalidMigrationFormat)
	}

	salt, err := randBytes(saltByteLen)
	if err != nil {
		return nil, err
	}
	nonce, err := randBytes(nonceByteLen)
	if err != nil {
		return nil, err
	}

	domainSet := make(map[string]struct{}, 7)
	for _, entry := range payload.VaultEntries {
		d := strings.TrimSpace(entry.Domain)
		if d != "" {
			domainSet[d] = struct{}{}
		}
	}
	domains := make([]string, 0, len(domainSet))
	for d := range domainSet {
		domains = append(domains, d)
	}
	sort.Strings(domains)

	payload.FormatVersion = MigrationFormatVersion
	hdr := MigrationHeader{
		Magic:        MigrationMagic,
		Version:      MigrationFormatVersion,
		KDF:          MigrationKDFAlg,
		KDFParams:    kdf,
		Cipher:       MigrationCipherAlg,
		SaltB64:      base64.StdEncoding.EncodeToString(salt),
		NonceB64:     base64.StdEncoding.EncodeToString(nonce),
		ExportedAt:   time.Now().Unix(),
		AppVersion:   version.Current().Version,
		AccountCnt:   len(payload.Accounts),
		VaultDomains: domains,
	}

	headerBytes, err := json.Marshal(hdr)
	if err != nil {
		return nil, err
	}
	if len(headerBytes) > maxMigrationHeaderBytes {
		return nil, fmt.Errorf("%w: 迁移包头超出长度限制", ErrInvalidMigrationFormat)
	}

	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	defer WipeBytes(payloadBytes)

	pwdBytes := []byte(strings.TrimSpace(passphrase))
	defer WipeBytes(pwdBytes)
	key := derivePasswordKey(pwdBytes, salt, kdf)
	defer WipeBytes(key)

	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	ciphertext := gcm.Seal(nil, nonce, payloadBytes, headerBytes)

	headerLen := uint32(len(headerBytes))
	totalLen := len(MigrationMagic) + 4 + len(headerBytes) + len(ciphertext)
	if totalLen > maxMigrationBundleBytes {
		return nil, fmt.Errorf("%w: 迁移包体积超过 32 MiB 上限", ErrInvalidMigrationFormat)
	}

	out := make([]byte, 0, totalLen)
	out = append(out, MigrationMagic...)
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], headerLen)
	out = append(out, lenBuf[:]...)
	out = append(out, headerBytes...)
	out = append(out, ciphertext...)
	return out, nil
}

// OpenMigrationBundle 校验文件头、AAD 完整性与认证标签并解密 .rpbak 迁移字节流。
func OpenMigrationBundle(raw []byte, passphrase string) (MigrationPayload, MigrationHeader, error) {
	if err := ValidateMigrationPassphrase(passphrase); err != nil {
		return MigrationPayload{}, MigrationHeader{}, err
	}
	minTotal := len(MigrationMagic) + 4 + 2 + gcmMinTagBytes
	if len(raw) < minTotal || len(raw) > maxMigrationBundleBytes {
		return MigrationPayload{}, MigrationHeader{}, ErrInvalidMigrationFormat
	}
	if !bytes.Equal(raw[:len(MigrationMagic)], []byte(MigrationMagic)) {
		return MigrationPayload{}, MigrationHeader{}, ErrInvalidMigrationFormat
	}

	headerLen := binary.BigEndian.Uint32(raw[len(MigrationMagic) : len(MigrationMagic)+4])
	if headerLen < 2 || headerLen > maxMigrationHeaderBytes {
		return MigrationPayload{}, MigrationHeader{}, ErrInvalidMigrationFormat
	}
	payloadStart := len(MigrationMagic) + 4 + int(headerLen)
	if payloadStart+gcmMinTagBytes > len(raw) {
		return MigrationPayload{}, MigrationHeader{}, ErrInvalidMigrationFormat
	}

	headerBytes := raw[len(MigrationMagic)+4 : payloadStart]
	ciphertext := raw[payloadStart:]

	var hdr MigrationHeader
	if err := json.Unmarshal(headerBytes, &hdr); err != nil {
		return MigrationPayload{}, MigrationHeader{}, ErrInvalidMigrationFormat
	}
	if hdr.Magic != MigrationMagic ||
		hdr.Version != MigrationFormatVersion ||
		hdr.KDF != MigrationKDFAlg ||
		hdr.Cipher != MigrationCipherAlg ||
		!isValidMigrationKDF(hdr.KDFParams) {
		return MigrationPayload{}, MigrationHeader{}, ErrInvalidMigrationFormat
	}

	salt, err := base64.StdEncoding.DecodeString(hdr.SaltB64)
	if err != nil || len(salt) != saltByteLen {
		return MigrationPayload{}, MigrationHeader{}, ErrInvalidMigrationFormat
	}
	nonce, err := base64.StdEncoding.DecodeString(hdr.NonceB64)
	if err != nil || len(nonce) != nonceByteLen {
		return MigrationPayload{}, MigrationHeader{}, ErrInvalidMigrationFormat
	}

	pwdBytes := []byte(strings.TrimSpace(passphrase))
	defer WipeBytes(pwdBytes)
	key := derivePasswordKey(pwdBytes, salt, hdr.KDFParams)
	defer WipeBytes(key)

	gcm, err := newGCM(key)
	if err != nil {
		return MigrationPayload{}, MigrationHeader{}, err
	}
	plainBytes, err := gcm.Open(nil, nonce, ciphertext, headerBytes)
	if err != nil {
		return MigrationPayload{}, MigrationHeader{}, fmt.Errorf("%w: %v", ErrMigrationDecryptFailed, err)
	}
	defer WipeBytes(plainBytes)

	var payload MigrationPayload
	if err := json.Unmarshal(plainBytes, &payload); err != nil {
		return MigrationPayload{}, MigrationHeader{}, ErrInvalidMigrationFormat
	}
	if payload.FormatVersion != MigrationFormatVersion {
		return MigrationPayload{}, MigrationHeader{}, ErrInvalidMigrationFormat
	}
	return payload, hdr, nil
}

func isValidMigrationKDF(p KDFParams) bool {
	return p.Time >= 1 && p.Time <= 16 &&
		p.Memory >= 1024 && p.Memory <= 512*1024 &&
		p.Threads >= 1 && p.Threads <= 16
}
