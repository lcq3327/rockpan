//go:build linux && !android

package vault

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/blake2b"
)

const (
	linuxSealVersion byte = 0x01
	linuxFlagFileKey byte = 0x00
	linuxFlagMachID  byte = 0x01

	linuxKeyFileEnv   = "ROCKPAN_VAULT_KEY_FILE"
	linuxBindMachEnv  = "ROCKPAN_BIND_MACHINE_ID"
	linuxMachIDPathEv = "ROCKPAN_MACHINE_ID_FILE"
)

var (
	linuxSealMagic = [4]byte{'R', 'P', 'L', 'K'}
	linuxSealAAD   = []byte("rockpan:linux:keyfile:v1:")
)

type linuxFileSealer struct {
	keyFilePath   string
	bindMachineID bool
	machineIDFile string
}

// NewPlatformSealer 返回面向 Linux 无头环境（NAS / Docker / systemd 服务器）的本机 0600 密钥文件封装器。
// 默认优先读取环境变量 ROCKPAN_VAULT_KEY_FILE；若显式开启 ROCKPAN_BIND_MACHINE_ID=1 则额外绑定宿主机 machine-id。
func NewPlatformSealer() PlatformSealer {
	bind := strings.TrimSpace(strings.ToLower(os.Getenv(linuxBindMachEnv)))
	return &linuxFileSealer{
		keyFilePath:   resolveDefaultLinuxKeyPath(),
		bindMachineID: bind == "1" || bind == "true" || bind == "yes",
		machineIDFile: strings.TrimSpace(os.Getenv(linuxMachIDPathEv)),
	}
}

func resolveDefaultLinuxKeyPath() string {
	if custom := strings.TrimSpace(os.Getenv(linuxKeyFileEnv)); custom != "" {
		return custom
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "rockpan", "vault.key")
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" && home != "/" {
		return filepath.Join(home, ".config", "rockpan", "vault.key")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("rockpan-uid-%d", os.Getuid()), "vault.key")
}

func (s *linuxFileSealer) Seal(plaintext []byte) ([]byte, error) {
	if len(plaintext) == 0 {
		return nil, errors.New("linux sealer: 待封装明文不能为空")
	}
	flag := linuxFlagFileKey
	if s.bindMachineID {
		flag = linuxFlagMachID
	}

	kek, err := s.loadOrCreateKEK(true, flag)
	if err != nil {
		return nil, err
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

	aad := append(append([]byte(nil), linuxSealAAD...), flag)
	header := make([]byte, 0, 6+nonceByteLen+len(plaintext)+gcm.Overhead())
	header = append(header, linuxSealMagic[:]...)
	header = append(header, linuxSealVersion, flag)
	header = append(header, nonce...)
	return gcm.Seal(header, nonce, plaintext, aad), nil
}

func (s *linuxFileSealer) Unseal(ciphertext []byte) ([]byte, error) {
	// 头部 6B (magic 4B + version 1B + flag 1B) + nonce 12B + GCM tag 16B = 最少 34B
	if len(ciphertext) < 6+nonceByteLen+16 {
		return nil, errors.New("linux sealer: 密文长度非法")
	}
	if !bytes.Equal(ciphertext[:4], linuxSealMagic[:]) {
		return nil, errors.New("linux sealer: 密文魔数不匹配")
	}
	if ciphertext[4] != linuxSealVersion {
		return nil, fmt.Errorf("linux sealer: 不支持的封装版本 %d", ciphertext[4])
	}
	flag := ciphertext[5]
	if flag != linuxFlagFileKey && flag != linuxFlagMachID {
		return nil, fmt.Errorf("linux sealer: 非法封装标志 0x%x", flag)
	}

	kek, err := s.loadOrCreateKEK(false, flag)
	if err != nil {
		return nil, err
	}
	defer WipeBytes(kek)

	gcm, err := newGCM(kek)
	if err != nil {
		return nil, err
	}
	nonce := ciphertext[6 : 6+nonceByteLen]
	payload := ciphertext[6+nonceByteLen:]
	aad := append(append([]byte(nil), linuxSealAAD...), flag)

	plain, err := gcm.Open(nil, nonce, payload, aad)
	if err != nil {
		return nil, fmt.Errorf("linux sealer: 解封校验失败: %w", err)
	}
	return plain, nil
}

func (s *linuxFileSealer) loadOrCreateKEK(allowCreate bool, flag byte) ([]byte, error) {
	seed, err := s.readOrInitKeySeed(allowCreate)
	if err != nil {
		return nil, err
	}
	defer WipeBytes(seed)

	h, err := blake2b.New256(nil)
	if err != nil {
		return nil, err
	}
	if flag == linuxFlagMachID {
		machID, mErr := s.readMachineID()
		if mErr != nil {
			return nil, mErr
		}
		_, _ = h.Write([]byte("rockpan:linux:kek:v1:machine-bound:"))
		_, _ = h.Write(seed)
		_, _ = h.Write([]byte(":"))
		_, _ = h.Write([]byte(machID))
	} else {
		_, _ = h.Write([]byte("rockpan:linux:kek:v1:file-only:"))
		_, _ = h.Write(seed)
	}
	sum := h.Sum(nil)
	return sum, nil
}

func (s *linuxFileSealer) readOrInitKeySeed(allowCreate bool) ([]byte, error) {
	keyPath := strings.TrimSpace(s.keyFilePath)
	if keyPath == "" {
		keyPath = resolveDefaultLinuxKeyPath()
	}

	info, err := os.Lstat(keyPath)
	if err == nil {
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("linux sealer: 密钥路径 %s 不是普通文件", keyPath)
		}
		// 若已有密钥文件权限包含 group/other 访问位，主动收紧为 0600 并二次校验。
		if info.Mode().Perm()&0o077 != 0 {
			if chmodErr := os.Chmod(keyPath, 0o600); chmodErr != nil {
				return nil, fmt.Errorf("linux sealer: 收紧密钥文件 %s 权限为 0600 失败: %w", keyPath, chmodErr)
			}
			recheck, statErr := os.Lstat(keyPath)
			if statErr != nil || recheck.Mode().Perm()&0o077 != 0 {
				return nil, fmt.Errorf("linux sealer: 密钥文件 %s 权限仍不安全，拒绝加载", keyPath)
			}
		}
		raw, readErr := os.ReadFile(keyPath)
		if readErr != nil {
			return nil, fmt.Errorf("linux sealer: 读取密钥文件失败: %w", readErr)
		}
		if len(raw) != dekByteLen {
			WipeBytes(raw)
			return nil, fmt.Errorf("linux sealer: 密钥文件长度异常 (%d != %d)", len(raw), dekByteLen)
		}
		return raw, nil
	}

	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("linux sealer: 检查密钥文件失败: %w", err)
	}
	if !allowCreate {
		return nil, fmt.Errorf("linux sealer: 本机密钥文件不存在 (%s)", keyPath)
	}

	dir := filepath.Dir(keyPath)
	if mkErr := os.MkdirAll(dir, 0o700); mkErr != nil {
		return nil, fmt.Errorf("linux sealer: 创建密钥目录失败: %w", mkErr)
	}

	seed := make([]byte, dekByteLen)
	if _, rErr := rand.Read(seed); rErr != nil {
		return nil, fmt.Errorf("linux sealer: 生成随机平台密钥失败: %w", rErr)
	}

	tmpFile, tErr := os.OpenFile(keyPath+".tmp."+fmt.Sprintf("%d", os.Getpid()), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if tErr != nil {
		WipeBytes(seed)
		return nil, fmt.Errorf("linux sealer: 创建临时密钥文件失败: %w", tErr)
	}
	tmpName := tmpFile.Name()
	if _, wErr := tmpFile.Write(seed); wErr != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
		WipeBytes(seed)
		return nil, fmt.Errorf("linux sealer: 写入平台密钥失败: %w", wErr)
	}
	if sErr := tmpFile.Sync(); sErr != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
		WipeBytes(seed)
		return nil, fmt.Errorf("linux sealer: 刷盘平台密钥失败: %w", sErr)
	}
	if cErr := tmpFile.Close(); cErr != nil {
		_ = os.Remove(tmpName)
		WipeBytes(seed)
		return nil, cErr
	}

	// 使用硬链接实现不覆盖已有文件的原子发布；若并发进程已先行创建则读取对方发布的密钥。
	if linkErr := os.Link(tmpName, keyPath); linkErr != nil {
		if errors.Is(linkErr, os.ErrExist) {
			_ = os.Remove(tmpName)
			WipeBytes(seed)
			return s.readOrInitKeySeed(false)
		}
		// 部分容器/虚拟文件系统不支持硬链接时回退到同目录原子 Rename（已确认此前 Lstat 为 NotExist）。
		if renErr := os.Rename(tmpName, keyPath); renErr != nil {
			_ = os.Remove(tmpName)
			WipeBytes(seed)
			return nil, fmt.Errorf("linux sealer: 原子落盘平台密钥失败: %w", renErr)
		}
		return seed, nil
	}
	_ = os.Remove(tmpName)
	return seed, nil
}

func (s *linuxFileSealer) readMachineID() (string, error) {
	candidates := []string{"/etc/machine-id", "/var/lib/dbus/machine-id"}
	if s.machineIDFile != "" {
		candidates = []string{s.machineIDFile}
	}
	for _, p := range candidates {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		id := strings.TrimSpace(string(b))
		if len(id) >= 16 {
			return id, nil
		}
	}
	return "", errors.New("linux sealer: 未找到有效的 machine-id（可关闭 ROCKPAN_BIND_MACHINE_ID 以兼容无状态容器）")
}
