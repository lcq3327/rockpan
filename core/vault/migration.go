package vault

import (
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	// MigrationMagic 标识 RockPan V2.1 加密配置迁移包固定 8 字节文件头魔数。
	MigrationMagic = "RPBAK001"
	// MigrationFormatVersion 为当前 .rpbak 二进制信封版本号。
	MigrationFormatVersion = 1
	// MinMigrationPassphraseLen 为导出与导入 .rpbak 时强制校验的最小口令字符数（D-020）。
	MinMigrationPassphraseLen = 12
	// MigrationCipherAlg 锁定 .rpbak 载荷认证加密算法。
	MigrationCipherAlg = "aes-256-gcm"
	// MigrationKDFAlg 锁定 .rpbak 一次性迁移口令密钥派生算法。
	MigrationKDFAlg = "argon2id"

	// 以下 5 类常量枚举导出与新设备导入重封时覆盖的全部 Vault 凭据域（D-020）：
	MigrationDomainAccount     = "account"
	MigrationDomainCrypt       = "crypt"
	MigrationDomainExternalRPC = "external_rpc"
	MigrationDomainLANGateway  = "lan_gateway"
	MigrationDomainPairedPeer  = "paired_peer"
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
	Magic       string    `json:"magic"`
	Version     int       `json:"version"`
	KDF         string    `json:"kdf"`
	KDFParams   KDFParams `json:"kdf_params"`
	Cipher      string    `json:"cipher"`
	SaltB64     string    `json:"salt_b64"`
	NonceB64    string    `json:"nonce_b64"`
	ExportedAt  int64     `json:"exported_at"`
	AppVersion  string    `json:"app_version,omitempty"`
	AccountCnt  int       `json:"account_count"`
	VaultDomains []string `json:"vault_domains"`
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
	FormatVersion int                   `json:"format_version"`
	Accounts      []MigrationAccount    `json:"accounts,omitempty"`
	MountsJSON    string                `json:"mounts_json,omitempty"`
	BackupsJSON   string                `json:"backups_json,omitempty"`
	Prefs         map[string]string     `json:"prefs,omitempty"`
	VaultEntries  []MigrationVaultEntry `json:"vault_entries,omitempty"`
}

// ValidateMigrationPassphrase 校验一次性迁移口令长度必须达到 MinMigrationPassphraseLen（12 字符）。
func ValidateMigrationPassphrase(passphrase string) error {
	if utf8.RuneCountInString(strings.TrimSpace(passphrase)) < MinMigrationPassphraseLen {
		return ErrWeakMigrationPassphrase
	}
	return nil
}

// SealMigrationBundle 将配置与五域 Vault 明文载荷用 Argon2id + AES-256-GCM 封装为 .rpbak 字节流（S7-05 完整实现）。
func SealMigrationBundle(_ MigrationPayload, passphrase string, _ KDFParams) ([]byte, error) {
	if err := ValidateMigrationPassphrase(passphrase); err != nil {
		return nil, err
	}
	return nil, errors.New("vault: .rpbak 加密迁移封装将在 S7-05 实现")
}

// OpenMigrationBundle 校验文件头与认证标签并解密 .rpbak 迁移字节流（S7-05 完整实现）。
func OpenMigrationBundle(_ []byte, passphrase string) (MigrationPayload, MigrationHeader, error) {
	if err := ValidateMigrationPassphrase(passphrase); err != nil {
		return MigrationPayload{}, MigrationHeader{}, err
	}
	return MigrationPayload{}, MigrationHeader{}, errors.New("vault: .rpbak 加密迁移解封将在 S7-05 实现")
}
