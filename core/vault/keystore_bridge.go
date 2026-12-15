package vault

import (
	"bytes"
	"errors"
	"fmt"
	"sync"

	"golang.org/x/crypto/blake2b"
)

const androidSealVersion byte = 0x01

var (
	androidSealMagic = [4]byte{'R', 'P', 'A', 'K'}
	androidSealAAD   = []byte("rockpan:android:keystore:v1")

	// ErrAndroidKeystoreNotReady 表示 Android 壳层尚未注入由硬件 Keystore 解封的根密钥或桥接器。
	ErrAndroidKeystoreNotReady = errors.New("android keystore root key is not initialized")
)

var (
	androidBridgeMu       sync.RWMutex
	androidCustomProvider PlatformSealer
	androidHardwareSeed   []byte
)

// RegisterAndroidKeystoreProvider 允许 Android JNI 宿主注册自定义硬件加解密桥接实现（传入 nil 可清除）。
func RegisterAndroidKeystoreProvider(provider PlatformSealer) {
	androidBridgeMu.Lock()
	androidCustomProvider = provider
	androidBridgeMu.Unlock()
}

// SetAndroidHardwareKEK 接收由 AndroidKeyStore（TEE/StrongBox）解封后的 32 字节根材料并复制驻留内存。
// 调用方传入的切片不会在外部被引用，建议调用方随后立即 WipeBytes。
func SetAndroidHardwareKEK(rawSeed []byte) error {
	if len(rawSeed) < dekByteLen {
		return fmt.Errorf("android keystore: 根密钥长度不足 (%d < %d)", len(rawSeed), dekByteLen)
	}
	h, err := blake2b.New256(nil)
	if err != nil {
		return err
	}
	_, _ = h.Write([]byte("rockpan:android:keystore:kek:v1:"))
	_, _ = h.Write(rawSeed)
	derived := h.Sum(nil)

	androidBridgeMu.Lock()
	if androidHardwareSeed != nil {
		WipeBytes(androidHardwareSeed)
	}
	androidHardwareSeed = derived
	androidBridgeMu.Unlock()
	return nil
}

// ClearAndroidHardwareKEK 立即擦除内存中驻留的 Android Keystore 派生密钥。
func ClearAndroidHardwareKEK() {
	androidBridgeMu.Lock()
	if androidHardwareSeed != nil {
		WipeBytes(androidHardwareSeed)
		androidHardwareSeed = nil
	}
	androidCustomProvider = nil
	androidBridgeMu.Unlock()
}

// IsAndroidKeystoreReady 返回当前进程是否已完成 Android Keystore 根密钥注入或回调桥接。
func IsAndroidKeystoreReady() bool {
	androidBridgeMu.RLock()
	ready := androidCustomProvider != nil || len(androidHardwareSeed) == dekByteLen
	androidBridgeMu.RUnlock()
	return ready
}

// AndroidKeystoreSealer 使用 AndroidKeyStore 硬件保护的根材料对 Vault DEK 执行 AES-256-GCM(AAD) 封装。
type AndroidKeystoreSealer struct{}

// NewAndroidKeystoreSealer 创建面向 Android Keystore 桥接层的 PlatformSealer。
func NewAndroidKeystoreSealer() PlatformSealer {
	return AndroidKeystoreSealer{}
}

func (AndroidKeystoreSealer) Seal(plaintext []byte) ([]byte, error) {
	if len(plaintext) == 0 {
		return nil, errors.New("android keystore: 待封装明文不能为空")
	}

	androidBridgeMu.RLock()
	custom := androidCustomProvider
	var kek []byte
	if custom == nil && len(androidHardwareSeed) == dekByteLen {
		kek = make([]byte, dekByteLen)
		copy(kek, androidHardwareSeed)
	}
	androidBridgeMu.RUnlock()

	if custom != nil {
		return custom.Seal(plaintext)
	}
	if len(kek) != dekByteLen {
		return nil, ErrAndroidKeystoreNotReady
	}
	defer WipeBytes(kek)

	gcm, err := newGCM(kek)
	if err != nil {
		return nil, err
	}
	nonce, err := randBytes(nonceByteLen)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, 5+nonceByteLen+len(plaintext)+gcm.Overhead())
	out = append(out, androidSealMagic[:]...)
	out = append(out, androidSealVersion)
	out = append(out, nonce...)
	return gcm.Seal(out, nonce, plaintext, androidSealAAD), nil
}

func (AndroidKeystoreSealer) Unseal(ciphertext []byte) ([]byte, error) {
	androidBridgeMu.RLock()
	custom := androidCustomProvider
	var kek []byte
	if custom == nil && len(androidHardwareSeed) == dekByteLen {
		kek = make([]byte, dekByteLen)
		copy(kek, androidHardwareSeed)
	}
	androidBridgeMu.RUnlock()

	if custom != nil {
		return custom.Unseal(ciphertext)
	}
	if len(kek) != dekByteLen {
		return nil, ErrAndroidKeystoreNotReady
	}
	defer WipeBytes(kek)

	// 头部 5B (magic 4B + version 1B) + nonce 12B + GCM tag 16B = 最少 33B
	if len(ciphertext) < 5+nonceByteLen+16 {
		return nil, errors.New("android keystore: 密文长度非法")
	}
	if !bytes.Equal(ciphertext[:4], androidSealMagic[:]) {
		return nil, errors.New("android keystore: 密文魔数不匹配")
	}
	if ciphertext[4] != androidSealVersion {
		return nil, fmt.Errorf("android keystore: 不支持的封装版本 %d", ciphertext[4])
	}

	gcm, err := newGCM(kek)
	if err != nil {
		return nil, err
	}
	nonce := ciphertext[5 : 5+nonceByteLen]
	payload := ciphertext[5+nonceByteLen:]
	plain, err := gcm.Open(nil, nonce, payload, androidSealAAD)
	if err != nil {
		return nil, fmt.Errorf("android keystore: 解封校验失败: %w", err)
	}
	return plain, nil
}
