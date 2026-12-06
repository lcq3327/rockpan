// Package vault 实现主密码（Argon2id）、平台密钥（Windows DPAPI）与凭据块（AES-256-GCM + AAD）加解密。
package vault

import (
	"crypto/rand"
	"fmt"

	"golang.org/x/crypto/argon2"
)

const (
	dekByteLen   = 32
	saltByteLen  = 16
	nonceByteLen = 12

	// Argon2id 参数严格遵循 .agents/rules/security.md：m=64MB, t=3, p=4。
	argonTime    uint32 = 3
	argonMemory  uint32 = 64 * 1024 // 单位 KiB = 64 MiB
	argonThreads uint8  = 4
)

// KDFParams 允许单测在不削弱生产默认值的前提下验证参数行为，生产代码统一使用 DefaultKDFParams。
type KDFParams struct {
	Time    uint32
	Memory  uint32
	Threads uint8
}

// DefaultKDFParams 返回生产环境固定的 Argon2id 参数。
func DefaultKDFParams() KDFParams {
	return KDFParams{
		Time:    argonTime,
		Memory:  argonMemory,
		Threads: argonThreads,
	}
}

func derivePasswordKey(password []byte, salt []byte, p KDFParams) []byte {
	if p.Time == 0 {
		p = DefaultKDFParams()
	}
	return argon2.IDKey(password, salt, p.Time, p.Memory, p.Threads, dekByteLen)
}

func randBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("生成安全随机字节失败: %w", err)
	}
	return b, nil
}

// WipeBytes 原地清零可变字节切片。
// 注意：Go 的 string 不可变且运行时 GC 可能移动内存，因此清零仅对可变 []byte 提供尽力而为的驻留缩短，
// 调用方解密凭据后应优先以 []byte 传递并在用毕后立即调用本函数。
func WipeBytes(b []byte) {
	clear(b)
}
