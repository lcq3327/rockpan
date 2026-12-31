package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
	"sync"

	"github.com/lcq3327/rockpan/core/logx"
)

const (
	dekAAD        = "rockpan:dek:v1"
	credAADPrefix = "rockpan:cred:v1:"
)

var (
	// ErrVaultLocked 表示保险箱尚未解锁或已被主动锁定。
	ErrVaultLocked = errors.New("vault is locked")
	// ErrWrongMasterPassword 表示主密码错误或平台密钥解封失败。
	ErrWrongMasterPassword = errors.New("invalid master password or corrupted vault envelope")
	// ErrCredentialDecrypt 表示凭据密文损坏或跨 account_id AAD 校验失败。
	ErrCredentialDecrypt = errors.New("credential decryption or AAD verification failed")
	// ErrEmptyAccountID 表示调用加解密时未提供合法的 account_id。
	ErrEmptyAccountID = errors.New("account_id is required for credential AAD")
)

// PlatformSealer 抽象操作系统级密钥保护原语（Windows 为当前登录用户的 DPAPI）。
type PlatformSealer interface {
	Seal(plaintext []byte) ([]byte, error)
	Unseal(ciphertext []byte) ([]byte, error)
}

// Envelope 对应持久化在 SQLite vault_meta 表中的 DEK 密文信封。
type Envelope struct {
	HasMasterPwd bool
	WrappedDEK   []byte
	Nonce        []byte
	Salt         []byte
}

// Vault 持有解锁后的内存 DEK，负责凭据块的 AES-256-GCM(AAD) 加解密。
type Vault struct {
	mu     sync.RWMutex
	sealer PlatformSealer
	kdf    KDFParams
	dek    []byte
}

// New 创建尚未解锁的 Vault 实例；sealer 为 nil 时自动采用当前平台原生实现。
func New(sealer PlatformSealer) *Vault {
	if sealer == nil {
		sealer = NewPlatformSealer()
	}
	return &Vault{
		sealer: sealer,
		kdf:    DefaultKDFParams(),
	}
}

// InitNew 首次初始化保险箱：生成随机 32B DEK 并封装为可落盘的 Envelope，同时使当前 Vault 进入已解锁态。
func (v *Vault) InitNew(masterPassword string) (Envelope, error) {
	dek, err := randBytes(dekByteLen)
	if err != nil {
		return Envelope{}, err
	}
	env, err := v.wrapDEK(dek, masterPassword)
	if err != nil {
		WipeBytes(dek)
		return Envelope{}, err
	}

	v.mu.Lock()
	if v.dek != nil {
		WipeBytes(v.dek)
	}
	v.dek = dek
	v.mu.Unlock()
	return env, nil
}

// Unlock 使用持久化信封与主密码（无主密码模式传空串）解封 DEK。
func (v *Vault) Unlock(env Envelope, masterPassword string) error {
	dek, err := v.unwrapDEK(env, masterPassword)
	if err != nil {
		return err
	}
	v.mu.Lock()
	if v.dek != nil {
		WipeBytes(v.dek)
	}
	v.dek = dek
	v.mu.Unlock()
	return nil
}

// Lock 清零内存中的 DEK 并切回锁定态。
func (v *Vault) Lock() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.dek != nil {
		WipeBytes(v.dek)
		v.dek = nil
	}
}

// IsUnlocked 返回当前保险箱是否持有可用 DEK。
func (v *Vault) IsUnlocked() bool {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return len(v.dek) == dekByteLen
}

// ChangeMasterPassword 验证旧密码后仅重新封装同一个 DEK（O(1)，无需重加密全部账号凭据）。
func (v *Vault) ChangeMasterPassword(env Envelope, oldPassword, newPassword string) (Envelope, error) {
	dek, err := v.unwrapDEK(env, oldPassword)
	if err != nil {
		return Envelope{}, err
	}
	defer WipeBytes(dek)

	return v.wrapDEK(dek, newPassword)
}

// VerifyMasterPassword 验证主密码能否解封当前信封，校验完成后立刻擦除临时 DEK 副本。
func (v *Vault) VerifyMasterPassword(env Envelope, masterPassword string) error {
	dek, err := v.unwrapDEK(env, masterPassword)
	if err != nil {
		return err
	}
	WipeBytes(dek)
	return nil
}

// SealCredential 使用 AES-256-GCM 加密单条账号凭据，AAD 强制绑定 account_id。
func (v *Vault) SealCredential(accountID string, plaintext []byte) (cipherBlob, nonce []byte, err error) {
	if accountID == "" {
		return nil, nil, ErrEmptyAccountID
	}
	v.mu.RLock()
	if len(v.dek) != dekByteLen {
		v.mu.RUnlock()
		return nil, nil, ErrVaultLocked
	}
	dekCopy := make([]byte, dekByteLen)
	copy(dekCopy, v.dek)
	v.mu.RUnlock()
	defer WipeBytes(dekCopy)

	gcm, err := newGCM(dekCopy)
	if err != nil {
		return nil, nil, err
	}
	nonce, err = randBytes(nonceByteLen)
	if err != nil {
		return nil, nil, err
	}
	aad := []byte(credAADPrefix + accountID)
	cipherBlob = gcm.Seal(nil, nonce, plaintext, aad)
	return cipherBlob, nonce, nil
}

// OpenCredential 解密并校验绑定到指定 account_id 的凭据密文。
func (v *Vault) OpenCredential(accountID string, cipherBlob, nonce []byte) ([]byte, error) {
	if accountID == "" {
		return nil, ErrEmptyAccountID
	}
	if len(nonce) != nonceByteLen {
		return nil, ErrCredentialDecrypt
	}
	v.mu.RLock()
	if len(v.dek) != dekByteLen {
		v.mu.RUnlock()
		return nil, ErrVaultLocked
	}
	dekCopy := make([]byte, dekByteLen)
	copy(dekCopy, v.dek)
	v.mu.RUnlock()
	defer WipeBytes(dekCopy)

	gcm, err := newGCM(dekCopy)
	if err != nil {
		return nil, err
	}
	aad := []byte(credAADPrefix + accountID)
	plain, err := gcm.Open(nil, nonce, cipherBlob, aad)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCredentialDecrypt, err)
	}
	return plain, nil
}

// Redact 对日志字符串执行统一敏感信息脱敏（满足 AGENTS.md §7 vault.Redact 入口约定）。
func Redact(s string) string {
	return logx.RedactString(s)
}

func (v *Vault) wrapDEK(dek []byte, masterPassword string) (Envelope, error) {
	if masterPassword == "" {
		wrapped, err := v.sealer.Seal(dek)
		if err != nil {
			return Envelope{}, fmt.Errorf("平台密钥封装 DEK 失败: %w", err)
		}
		return Envelope{
			HasMasterPwd: false,
			WrappedDEK:   wrapped,
		}, nil
	}

	salt, err := randBytes(saltByteLen)
	if err != nil {
		return Envelope{}, err
	}
	nonce, err := randBytes(nonceByteLen)
	if err != nil {
		return Envelope{}, err
	}
	pwdBytes := []byte(masterPassword)
	pwdKey := derivePasswordKey(pwdBytes, salt, v.kdf)
	WipeBytes(pwdBytes)
	defer WipeBytes(pwdKey)

	gcm, err := newGCM(pwdKey)
	if err != nil {
		return Envelope{}, err
	}
	innerCipher := gcm.Seal(nil, nonce, dek, []byte(dekAAD))
	defer WipeBytes(innerCipher)

	// 双因子：密码加密后再叠一层平台密钥封装，离线拖库无法直接暴力跑字典。
	wrapped, err := v.sealer.Seal(innerCipher)
	if err != nil {
		return Envelope{}, fmt.Errorf("平台密钥二次封装失败: %w", err)
	}
	return Envelope{
		HasMasterPwd: true,
		WrappedDEK:   wrapped,
		Nonce:        nonce,
		Salt:         salt,
	}, nil
}

func (v *Vault) unwrapDEK(env Envelope, masterPassword string) ([]byte, error) {
	if len(env.WrappedDEK) == 0 {
		return nil, ErrWrongMasterPassword
	}
	unsealed, err := v.sealer.Unseal(env.WrappedDEK)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrWrongMasterPassword, err)
	}

	if !env.HasMasterPwd {
		if masterPassword != "" {
			WipeBytes(unsealed)
			return nil, ErrWrongMasterPassword
		}
		if len(unsealed) != dekByteLen {
			WipeBytes(unsealed)
			return nil, ErrWrongMasterPassword
		}
		return unsealed, nil
	}

	defer WipeBytes(unsealed)
	if masterPassword == "" || len(env.Salt) != saltByteLen || len(env.Nonce) != nonceByteLen {
		return nil, ErrWrongMasterPassword
	}

	pwdBytes := []byte(masterPassword)
	pwdKey := derivePasswordKey(pwdBytes, env.Salt, v.kdf)
	WipeBytes(pwdBytes)
	defer WipeBytes(pwdKey)

	gcm, err := newGCM(pwdKey)
	if err != nil {
		return nil, err
	}
	dek, err := gcm.Open(nil, env.Nonce, unsealed, []byte(dekAAD))
	if err != nil || len(dek) != dekByteLen {
		return nil, ErrWrongMasterPassword
	}
	return dek, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// MemorySealer 提供用于跨平台单元测试的内存模拟平台封装器。
type MemorySealer struct {
	key []byte
}

// NewMemorySealer 创建持随机进程内密钥的测试用 PlatformSealer。
func NewMemorySealer() (*MemorySealer, error) {
	k, err := randBytes(dekByteLen)
	if err != nil {
		return nil, err
	}
	return &MemorySealer{key: k}, nil
}

func (m *MemorySealer) Seal(plaintext []byte) ([]byte, error) {
	gcm, err := newGCM(m.key)
	if err != nil {
		return nil, err
	}
	nonce, err := randBytes(nonceByteLen)
	if err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plaintext, []byte("rockpan:memsealer")), nil
}

func (m *MemorySealer) Unseal(ciphertext []byte) ([]byte, error) {
	if len(ciphertext) < nonceByteLen {
		return nil, ErrWrongMasterPassword
	}
	gcm, err := newGCM(m.key)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, ciphertext[:nonceByteLen], ciphertext[nonceByteLen:], []byte("rockpan:memsealer"))
}
