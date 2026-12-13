// Package vfs 中的 crypt.go 实现基于 Argon2id + BLAKE2b + AES-256-GCM 的客户端透明加密层（CryptDriver）：
// 1. 严守 AGENTS.md §1 密码学约束，不自造算法：主密钥由 Argon2id 派生，子密钥与合成文件名 IV 由 BLAKE2b-256 域分离派生，数据与文件名均采用标准库 AES-256-GCM 认证加密；
// 2. 文件内容按 64 KiB 明文分块独立 AEAD 封装（绑定块序号与尾块标志防重排与防截断），支持任意字节偏移 O(1) 计算密文区间并流式 Range 解密读取。
package vfs

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	stdpath "path"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vault"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/blake2b"
)

const (
	cryptMagic             = "RPCRYPT1"
	cryptHeaderSize        = 32 // 8B Magic + 16B FileNonce + 4B ChunkSize + 4B Flags
	cryptPlainChunkSize    = 64 * 1024
	cryptTagSize           = 16
	cryptFrameMaxSize      = cryptPlainChunkSize + cryptTagSize // 65552B
	cryptMinEncryptedSize  = cryptHeaderSize + cryptTagSize    // 48B（0 字节明文含 1 个空尾块认证标签）
	cryptSaltLen           = 16
	cryptFileNonceLen      = 16
	cryptGCMNonceLen       = 12
	cryptNamePrefix        = "rp1_"
	cryptContentOnlySuffix = ".rpcrypt"
)

// CryptKDFParams 定义加密挂载主密钥派生参数（生产默认对齐 Argon2id m=64MiB, t=3, p=4）。
type CryptKDFParams struct {
	Time      uint32
	MemoryKiB uint32
	Threads   uint8
}

// DefaultCryptKDFParams 返回生产环境固定的 Argon2id 参数。
func DefaultCryptKDFParams() CryptKDFParams {
	return CryptKDFParams{
		Time:      3,
		MemoryKiB: 64 * 1024,
		Threads:   4,
	}
}

// CryptOptions 定义构造 CryptDriver 所需的配置。
type CryptOptions struct {
	Passphrase   string
	Salt         []byte
	EncryptNames bool
	// ScopePrefix 可选限制仅对盘内指定子目录及其后代透明加解密（如 "/私密保险箱"）；空或 "/" 表示整盘加密。
	ScopePrefix string
	KDF         CryptKDFParams
}

// NormalizeCryptScopePrefix 校验并规范化局部加密子目录路径；空或 "/" 返回 ""（表示整盘加密）。
func NormalizeCryptScopePrefix(raw string) (string, error) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if strings.ContainsRune(s, 0) {
		return "", errors.New("crypt: 加密作用域路径包含非法空字符")
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return "", errors.New("crypt: 加密作用域路径不能包含越界段 (..)")
		}
	}
	if s == "" || s == "/" || s == "." {
		return "", nil
	}
	clean := stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
	if clean == "/" {
		return "", nil
	}
	return clean, nil
}

// GenerateCryptSalt 生成 16 字节高熵随机盐，供新建加密挂载初始化时持久化。
func GenerateCryptSalt() ([]byte, error) {
	b := make([]byte, cryptSaltLen)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("crypt: 生成随机盐失败: %w", err)
	}
	return b, nil
}

// EncryptedSizeFromPlain 根据明文长度精确计算加密封装后的总字节数。
func EncryptedSizeFromPlain(plainSize int64) int64 {
	if plainSize < 0 {
		return -1
	}
	if plainSize == 0 {
		return cryptMinEncryptedSize
	}
	chunks := (plainSize + cryptPlainChunkSize - 1) / cryptPlainChunkSize
	return cryptHeaderSize + plainSize + chunks*cryptTagSize
}

// PlainSizeFromEncrypted 根据远端密文长度反推明文真实字节数；长度不合法时返回 false。
func PlainSizeFromEncrypted(encSize int64) (int64, bool) {
	if encSize < cryptMinEncryptedSize {
		return 0, false
	}
	if encSize == cryptMinEncryptedSize {
		return 0, true
	}
	body := encSize - cryptHeaderSize
	fullFrames := body / cryptFrameMaxSize
	rem := body % cryptFrameMaxSize
	if rem == 0 {
		return fullFrames * cryptPlainChunkSize, true
	}
	if rem <= cryptTagSize {
		return 0, false
	}
	return fullFrames*cryptPlainChunkSize + (rem - cryptTagSize), true
}

// CryptDriver 包装任意底层 driver.FSDriver，对上层 VFS/WebDAV/WinFsp 提供完全透明的端到端加解密视图。
type CryptDriver struct {
	inner        driver.FSDriver
	encryptNames bool
	scopePrefix  string
	initTime     time.Time
	dataKey      []byte      // 32B 数据主密钥
	nameIVKey    []byte      // 32B 文件名合成 IV 密钥
	nameGCM      cipher.AEAD // 文件名 AES-256-GCM 实例

	scopeMu sync.Mutex

	hdrMu    sync.RWMutex
	hdrCache map[string][cryptHeaderSize]byte // key: encPath + "#" + encSize
}

// NewCryptDriver 使用口令与盐派生独立子密钥并返回透明加密驱动包装器。
func NewCryptDriver(inner driver.FSDriver, opts CryptOptions) (*CryptDriver, error) {
	if inner == nil {
		return nil, errors.New("crypt: 底层驱动不能为空")
	}
	if len(opts.Passphrase) == 0 {
		return nil, errors.New("crypt: 加密挂载口令不能为空")
	}
	if len(opts.Salt) < cryptSaltLen {
		return nil, errors.New("crypt: 加密盐长度必须至少为 16 字节")
	}
	scopePrefix, err := NormalizeCryptScopePrefix(opts.ScopePrefix)
	if err != nil {
		return nil, err
	}
	kdf := opts.KDF
	if kdf.Time == 0 || kdf.MemoryKiB == 0 || kdf.Threads == 0 {
		kdf = DefaultCryptKDFParams()
	}

	pwdBytes := []byte(opts.Passphrase)
	masterKey := argon2.IDKey(pwdBytes, opts.Salt[:cryptSaltLen], kdf.Time, kdf.MemoryKiB, kdf.Threads, 32)
	vault.WipeBytes(pwdBytes)
	defer vault.WipeBytes(masterKey)

	dataKey, err := deriveSubKey(masterKey, "rockpan:crypt:v1:data-master")
	if err != nil {
		return nil, err
	}
	nameEncKey, err := deriveSubKey(masterKey, "rockpan:crypt:v1:name-enc")
	if err != nil {
		vault.WipeBytes(dataKey)
		return nil, err
	}
	defer vault.WipeBytes(nameEncKey)

	nameIVKey, err := deriveSubKey(masterKey, "rockpan:crypt:v1:name-iv")
	if err != nil {
		vault.WipeBytes(dataKey)
		return nil, err
	}

	blk, err := aes.NewCipher(nameEncKey)
	if err != nil {
		vault.WipeBytes(dataKey)
		vault.WipeBytes(nameIVKey)
		return nil, err
	}
	nameGCM, err := cipher.NewGCM(blk)
	if err != nil {
		vault.WipeBytes(dataKey)
		vault.WipeBytes(nameIVKey)
		return nil, err
	}

	return &CryptDriver{
		inner:        inner,
		encryptNames: opts.EncryptNames,
		scopePrefix:  scopePrefix,
		initTime:     time.Now().UTC().Truncate(time.Second),
		dataKey:      dataKey,
		nameIVKey:    nameIVKey,
		nameGCM:      nameGCM,
		hdrCache:     make(map[string][cryptHeaderSize]byte),
	}, nil
}

func deriveSubKey(key []byte, contextLabel string) ([]byte, error) {
	mac, err := blake2b.New256(key)
	if err != nil {
		return nil, err
	}
	_, _ = mac.Write([]byte(contextLabel))
	return mac.Sum(nil), nil
}

func deriveFileAEAD(dataKey []byte, fileNonce []byte) (cipher.AEAD, error) {
	mac, err := blake2b.New256(dataKey)
	if err != nil {
		return nil, err
	}
	_, _ = mac.Write([]byte("rockpan:crypt:v1:file:"))
	_, _ = mac.Write(fileNonce)
	fileKey := mac.Sum(nil)
	defer vault.WipeBytes(fileKey)

	blk, err := aes.NewCipher(fileKey)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(blk)
}

func buildChunkNonceAndAAD(fileNonce []byte, chunkIdx uint64, isFinal bool) (nonce [cryptGCMNonceLen]byte, aad [17]byte) {
	copy(nonce[0:4], fileNonce[0:4])
	binary.BigEndian.PutUint64(nonce[4:12], chunkIdx)

	copy(aad[0:8], cryptMagic)
	binary.BigEndian.PutUint64(aad[8:16], chunkIdx)
	if isFinal {
		aad[16] = 1
	}
	return nonce, aad
}

// EncryptName 将明文单个路径段加密为全网盘安全 URL-Base64 字符串（合成确定性 IV 保证同挂载点内 Stat/Move 一致）。
func (c *CryptDriver) EncryptName(plainName string) (string, error) {
	if plainName == "" || plainName == "." || plainName == "/" {
		return plainName, nil
	}
	mac, err := blake2b.New256(c.nameIVKey)
	if err != nil {
		return "", err
	}
	_, _ = mac.Write([]byte(plainName))
	sum := mac.Sum(nil)
	nonce := sum[:cryptGCMNonceLen]

	sealed := c.nameGCM.Seal(nil, nonce, []byte(plainName), []byte("rockpan:crypt:v1:name"))
	combined := make([]byte, 0, cryptGCMNonceLen+len(sealed))
	combined = append(combined, nonce...)
	combined = append(combined, sealed...)
	return cryptNamePrefix + base64.RawURLEncoding.EncodeToString(combined), nil
}

// DecryptName 还原加密文件名；若非 Crypt 格式或密钥不匹配则返回错误。
func (c *CryptDriver) DecryptName(encName string) (string, error) {
	if !strings.HasPrefix(encName, cryptNamePrefix) {
		return "", errors.New("crypt: 非加密文件名格式")
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(encName, cryptNamePrefix))
	if err != nil || len(raw) < cryptGCMNonceLen+cryptTagSize {
		return "", errors.New("crypt: 文件名 Base64 载荷损坏")
	}
	nonce := raw[:cryptGCMNonceLen]
	cipherBytes := raw[cryptGCMNonceLen:]
	plain, err := c.nameGCM.Open(nil, nonce, cipherBytes, []byte("rockpan:crypt:v1:name"))
	if err != nil {
		return "", errors.New("crypt: 文件名认证解密失败")
	}
	return string(plain), nil
}

func (c *CryptDriver) AccountID() string   { return c.inner.AccountID() }
func (c *CryptDriver) DriverName() string  { return c.inner.DriverName() }
func (c *CryptDriver) ScopePrefix() string { return c.scopePrefix }

// InScope 判断盘内相对路径是否受加密作用域覆盖（整盘加密模式下始终为 true）。
func (c *CryptDriver) InScope(relPath string) bool {
	if c.scopePrefix == "" {
		return true
	}
	return c.isScopeOrInside(cleanVFSPath(relPath))
}

func (c *CryptDriver) isScopeRoot(clean string) bool {
	return c.scopePrefix != "" && clean == c.scopePrefix
}

func (c *CryptDriver) isInsideScope(clean string) bool {
	return c.scopePrefix != "" && strings.HasPrefix(clean, c.scopePrefix+"/")
}

func (c *CryptDriver) isScopeOrInside(clean string) bool {
	return c.isScopeRoot(clean) || c.isInsideScope(clean)
}

func (c *CryptDriver) isScopeAncestor(clean string) bool {
	if c.scopePrefix == "" {
		return false
	}
	if clean == "/" {
		return true
	}
	return strings.HasPrefix(c.scopePrefix, clean+"/")
}

func (c *CryptDriver) nextScopeSegment(ancestorClean string) (childName, childPath string, ok bool) {
	if !c.isScopeAncestor(ancestorClean) {
		return "", "", false
	}
	var rest string
	if ancestorClean == "/" {
		rest = strings.TrimPrefix(c.scopePrefix, "/")
	} else {
		rest = strings.TrimPrefix(c.scopePrefix, ancestorClean+"/")
	}
	if rest == "" {
		return "", "", false
	}
	if idx := strings.IndexByte(rest, '/'); idx >= 0 {
		rest = rest[:idx]
	}
	return rest, stdpath.Join(ancestorClean, rest), true
}

func (c *CryptDriver) ensureScopeDir(ctx context.Context) error {
	if c.scopePrefix == "" {
		return nil
	}
	c.scopeMu.Lock()
	defer c.scopeMu.Unlock()

	segs := strings.Split(strings.TrimPrefix(c.scopePrefix, "/"), "/")
	cur := "/"
	for _, seg := range segs {
		if seg == "" {
			continue
		}
		next := stdpath.Join(cur, seg)
		ent, err := c.inner.Stat(ctx, next)
		if err == nil {
			if !ent.IsDir {
				return errs.Wrap(errs.ErrNotDir, c.DriverName(), "ensure_scope", nil)
			}
			cur = next
			continue
		}
		if !errors.Is(err, errs.ErrNotFound) {
			return err
		}
		if mkErr := c.inner.MakeDir(ctx, cur, seg); mkErr != nil && !errors.Is(mkErr, errs.ErrAlreadyExists) {
			return mkErr
		}
		cur = next
	}
	return nil
}

func (c *CryptDriver) Quota(ctx context.Context) (driver.QuotaInfo, error) {
	return c.inner.Quota(ctx)
}

func (c *CryptDriver) Close(ctx context.Context) error {
	vault.WipeBytes(c.dataKey)
	vault.WipeBytes(c.nameIVKey)
	return c.inner.Close(ctx)
}

func (c *CryptDriver) encodeDirPath(plainDir string) (string, error) {
	clean := cleanVFSPath(plainDir)
	if c.scopePrefix != "" {
		if !c.isInsideScope(clean) {
			// 局部加密模式下，scopePrefix 本身及外部目录保持云端明文路径。
			return clean, nil
		}
		if !c.encryptNames {
			return clean, nil
		}
		rel := strings.TrimPrefix(clean, c.scopePrefix+"/")
		segs := strings.Split(rel, "/")
		for i, seg := range segs {
			enc, err := c.EncryptName(seg)
			if err != nil {
				return "", err
			}
			segs[i] = enc
		}
		return c.scopePrefix + "/" + strings.Join(segs, "/"), nil
	}
	if clean == "/" {
		return "/", nil
	}
	if !c.encryptNames {
		return clean, nil
	}
	segs := strings.Split(strings.TrimPrefix(clean, "/"), "/")
	for i, seg := range segs {
		enc, err := c.EncryptName(seg)
		if err != nil {
			return "", err
		}
		segs[i] = enc
	}
	return "/" + strings.Join(segs, "/"), nil
}

func (c *CryptDriver) encodeFileOrDirPath(ctx context.Context, plainPath string) (string, error) {
	clean := cleanVFSPath(plainPath)
	if clean == "/" {
		return "/", nil
	}
	if c.scopePrefix != "" && !c.isInsideScope(clean) {
		return clean, nil
	}
	if c.encryptNames {
		return c.encodeDirPath(clean)
	}
	// 仅内容加密模式：目录保持原名，文件带 .rpcrypt 后缀；优先探测文件后缀。
	fileCand := clean + cryptContentOnlySuffix
	if _, err := c.inner.Stat(ctx, fileCand); err == nil {
		return fileCand, nil
	}
	return clean, nil
}

func (c *CryptDriver) decodeEntry(parentPlainDir string, raw driver.Entry) (driver.Entry, bool) {
	if c.encryptNames {
		plainName, err := c.DecryptName(raw.Name)
		if err != nil || plainName == "" {
			return driver.Entry{}, false
		}
		sz := raw.Size
		if !raw.IsDir {
			pSz, ok := PlainSizeFromEncrypted(raw.Size)
			if !ok {
				return driver.Entry{}, false
			}
			sz = pSz
		}
		return driver.Entry{
			ID:      raw.ID,
			Path:    stdpath.Join(parentPlainDir, plainName),
			Name:    plainName,
			Size:    sz,
			ModTime: raw.ModTime,
			IsDir:   raw.IsDir,
			Hash:    raw.Hash,
		}, true
	}

	if raw.IsDir {
		return driver.Entry{
			ID:      raw.ID,
			Path:    stdpath.Join(parentPlainDir, raw.Name),
			Name:    raw.Name,
			Size:    0,
			ModTime: raw.ModTime,
			IsDir:   true,
			Hash:    raw.Hash,
		}, true
	}
	if !strings.HasSuffix(raw.Name, cryptContentOnlySuffix) {
		return driver.Entry{}, false
	}
	plainName := strings.TrimSuffix(raw.Name, cryptContentOnlySuffix)
	pSz, ok := PlainSizeFromEncrypted(raw.Size)
	if !ok || plainName == "" {
		return driver.Entry{}, false
	}
	return driver.Entry{
		ID:      raw.ID,
		Path:    stdpath.Join(parentPlainDir, plainName),
		Name:    plainName,
		Size:    pSz,
		ModTime: raw.ModTime,
		IsDir:   false,
		Hash:    raw.Hash,
	}, true
}

func (c *CryptDriver) List(ctx context.Context, dirPath string) ([]driver.Entry, error) {
	cleanPlain := cleanVFSPath(dirPath)
	if c.scopePrefix != "" && !c.isScopeOrInside(cleanPlain) {
		rawList, err := c.inner.List(ctx, cleanPlain)
		if err != nil {
			if c.isScopeAncestor(cleanPlain) && errors.Is(err, errs.ErrNotFound) {
				rawList = nil
			} else {
				return nil, err
			}
		}
		childName, childPath, needScopeEntry := c.nextScopeSegment(cleanPlain)
		seenScopeChild := false
		out := make([]driver.Entry, 0, len(rawList)+1)
		for _, r := range rawList {
			if needScopeEntry && r.Name == childName {
				seenScopeChild = true
			}
			r.Path = stdpath.Join(cleanPlain, r.Name)
			out = append(out, r)
		}
		if needScopeEntry && !seenScopeChild {
			out = append(out, driver.Entry{
				ID:      childPath,
				Path:    childPath,
				Name:    childName,
				ModTime: c.initTime,
				IsDir:   true,
			})
		}
		return out, nil
	}

	encDir, err := c.encodeDirPath(cleanPlain)
	if err != nil {
		return nil, err
	}
	rawList, err := c.inner.List(ctx, encDir)
	if err != nil {
		if c.isScopeRoot(cleanPlain) && errors.Is(err, errs.ErrNotFound) {
			return []driver.Entry{}, nil
		}
		return nil, err
	}
	out := make([]driver.Entry, 0, len(rawList))
	for _, r := range rawList {
		if dec, ok := c.decodeEntry(cleanPlain, r); ok {
			out = append(out, dec)
		}
	}
	return out, nil
}

func (c *CryptDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	cleanPlain := cleanVFSPath(relPath)
	if cleanPlain == "/" {
		return c.inner.Stat(ctx, "/")
	}
	if c.scopePrefix != "" && !c.isInsideScope(cleanPlain) {
		ent, err := c.inner.Stat(ctx, cleanPlain)
		if err != nil {
			if (c.isScopeRoot(cleanPlain) || c.isScopeAncestor(cleanPlain)) && errors.Is(err, errs.ErrNotFound) {
				return driver.Entry{
					ID:      cleanPlain,
					Path:    cleanPlain,
					Name:    stdpath.Base(cleanPlain),
					ModTime: c.initTime,
					IsDir:   true,
				}, nil
			}
			return driver.Entry{}, err
		}
		ent.Path = cleanPlain
		return ent, nil
	}
	encPath, err := c.encodeFileOrDirPath(ctx, cleanPlain)
	if err != nil {
		return driver.Entry{}, err
	}
	raw, err := c.inner.Stat(ctx, encPath)
	if err != nil {
		return driver.Entry{}, err
	}
	dec, ok := c.decodeEntry(stdpath.Dir(cleanPlain), raw)
	if !ok {
		return driver.Entry{}, errs.Wrap(errs.ErrNotFound, c.DriverName(), "stat", nil)
	}
	return dec, nil
}

func (c *CryptDriver) MakeDir(ctx context.Context, parentPath, name string) error {
	cleanParent := cleanVFSPath(parentPath)
	target := stdpath.Join(cleanParent, name)
	if c.scopePrefix != "" && !c.isInsideScope(target) {
		return c.inner.MakeDir(ctx, cleanParent, name)
	}
	if err := c.ensureScopeDir(ctx); err != nil {
		return err
	}
	encParent, err := c.encodeDirPath(cleanParent)
	if err != nil {
		return err
	}
	encName := name
	if c.encryptNames {
		encName, err = c.EncryptName(name)
		if err != nil {
			return err
		}
	}
	return c.inner.MakeDir(ctx, encParent, encName)
}

func (c *CryptDriver) Rename(ctx context.Context, relPath, newName string) error {
	cleanPlain := cleanVFSPath(relPath)
	target := stdpath.Join(stdpath.Dir(cleanPlain), newName)
	if c.scopePrefix != "" {
		if cleanPlain == "/" || c.isScopeRoot(cleanPlain) || c.isScopeAncestor(cleanPlain) {
			return errs.WrapWithDetail(errs.ErrPermission, c.DriverName(), "rename", "crypt_scope_protected", "不能重命名私密保险箱根目录", nil)
		}
		if c.isScopeRoot(target) || c.isScopeAncestor(target) {
			return errs.WrapWithDetail(errs.ErrPermission, c.DriverName(), "rename", "crypt_scope_collision", "目标名称与私密保险箱路径冲突", nil)
		}
		if !c.isInsideScope(cleanPlain) {
			return c.inner.Rename(ctx, cleanPlain, newName)
		}
	}
	encPath, err := c.encodeFileOrDirPath(ctx, cleanPlain)
	if err != nil {
		return err
	}
	encNew := newName
	if c.encryptNames {
		encNew, err = c.EncryptName(newName)
		if err != nil {
			return err
		}
	} else if strings.HasSuffix(encPath, cryptContentOnlySuffix) {
		encNew = newName + cryptContentOnlySuffix
	}
	return c.inner.Rename(ctx, encPath, encNew)
}

func (c *CryptDriver) Move(ctx context.Context, srcPath, dstDirPath string) error {
	cleanSrc := cleanVFSPath(srcPath)
	cleanDstDir := cleanVFSPath(dstDirPath)
	if c.scopePrefix != "" {
		if cleanSrc == "/" || c.isScopeRoot(cleanSrc) || c.isScopeAncestor(cleanSrc) {
			return errs.WrapWithDetail(errs.ErrPermission, c.DriverName(), "move", "crypt_scope_protected", "不能移动私密保险箱根目录", nil)
		}
		srcIn := c.isInsideScope(cleanSrc)
		dstIn := c.isScopeOrInside(cleanDstDir)
		if srcIn != dstIn {
			return errs.WrapWithDetail(errs.ErrNotSupported, c.DriverName(), "move", "cross_crypt_scope_move", "暂不支持在明文区与私密保险箱之间直接移动文件，请使用复制", nil)
		}
		dstTarget := stdpath.Join(cleanDstDir, stdpath.Base(cleanSrc))
		if c.isScopeRoot(dstTarget) || c.isScopeAncestor(dstTarget) {
			return errs.WrapWithDetail(errs.ErrPermission, c.DriverName(), "move", "crypt_scope_collision", "目标位置与私密保险箱路径冲突", nil)
		}
		if !srcIn {
			return c.inner.Move(ctx, cleanSrc, cleanDstDir)
		}
	}
	encSrc, err := c.encodeFileOrDirPath(ctx, cleanSrc)
	if err != nil {
		return err
	}
	encDstDir, err := c.encodeDirPath(cleanDstDir)
	if err != nil {
		return err
	}
	return c.inner.Move(ctx, encSrc, encDstDir)
}

func (c *CryptDriver) Remove(ctx context.Context, relPath string) error {
	cleanPlain := cleanVFSPath(relPath)
	if c.scopePrefix != "" {
		if cleanPlain == "/" || c.isScopeRoot(cleanPlain) || c.isScopeAncestor(cleanPlain) {
			return errs.WrapWithDetail(errs.ErrPermission, c.DriverName(), "remove", "crypt_scope_protected", "不能直接删除私密保险箱根目录，请先在网盘设置关闭保险箱", nil)
		}
		if !c.isInsideScope(cleanPlain) {
			return c.inner.Remove(ctx, cleanPlain)
		}
	}
	encPath, err := c.encodeFileOrDirPath(ctx, cleanPlain)
	if err != nil {
		return err
	}
	return c.inner.Remove(ctx, encPath)
}

func (c *CryptDriver) Put(ctx context.Context, dstDirPath, name string, r io.Reader, size int64, modTime time.Time) error {
	cleanDir := cleanVFSPath(dstDirPath)
	target := stdpath.Join(cleanDir, name)
	if c.scopePrefix != "" {
		if c.isScopeRoot(target) || c.isScopeAncestor(target) {
			return errs.Wrap(errs.ErrIsDir, c.DriverName(), "put", nil)
		}
		if !c.isInsideScope(target) {
			return c.inner.Put(ctx, cleanDir, name, r, size, modTime)
		}
		if err := c.ensureScopeDir(ctx); err != nil {
			return err
		}
	}
	encDir, err := c.encodeDirPath(cleanDir)
	if err != nil {
		return err
	}
	encName := name + cryptContentOnlySuffix
	if c.encryptNames {
		encName, err = c.EncryptName(name)
		if err != nil {
			return err
		}
	}
	encReader, err := newCryptStreamEncryptor(r, c.dataKey)
	if err != nil {
		return err
	}
	encSize := EncryptedSizeFromPlain(size)
	return c.inner.Put(ctx, encDir, encName, encReader, encSize, modTime)
}

func (c *CryptDriver) ResolveLink(ctx context.Context, relPath string, clientHeader http.Header) (*driver.ResolvedLink, error) {
	cleanPlain := cleanVFSPath(relPath)
	if c.scopePrefix != "" {
		if c.isScopeRoot(cleanPlain) || c.isScopeAncestor(cleanPlain) {
			return nil, errs.Wrap(errs.ErrIsDir, c.DriverName(), "link", nil)
		}
		if !c.isInsideScope(cleanPlain) {
			return c.inner.ResolveLink(ctx, cleanPlain, clientHeader)
		}
	}
	encPath, err := c.encodeFileOrDirPath(ctx, cleanPlain)
	if err != nil {
		return nil, err
	}
	rawEnt, err := c.inner.Stat(ctx, encPath)
	if err != nil {
		return nil, err
	}
	if rawEnt.IsDir {
		return nil, errs.Wrap(errs.ErrIsDir, c.DriverName(), "link", nil)
	}
	encSize := rawEnt.Size
	plainSize, ok := PlainSizeFromEncrypted(encSize)
	if !ok {
		return nil, errs.WrapWithDetail(errs.ErrNotSupported, c.DriverName(), "link", "invalid_crypt_size", "远端密文长度不符合 RockPan Crypt 帧规范", nil)
	}

	return &driver.ResolvedLink{
		Policy:        driver.LinkMustProxy,
		ContentLength: plainSize,
		Header:        make(http.Header),
		OpenRange: func(streamCtx context.Context, start, length int64) (io.ReadCloser, error) {
			return c.openDecryptedRange(streamCtx, encPath, encSize, plainSize, start, length)
		},
	}, nil
}

func (c *CryptDriver) openDecryptedRange(
	ctx context.Context,
	encPath string,
	encSize int64,
	plainSize int64,
	start int64,
	length int64,
) (io.ReadCloser, error) {
	if start < 0 || (plainSize > 0 && start >= plainSize) || (plainSize == 0 && start > 0) {
		return nil, errs.WrapWithDetail(errs.ErrNotSupported, c.DriverName(), "range_read", "range_out_of_bounds", "请求偏移超出解密文件范围", nil)
	}

	wantLen := plainSize - start
	if length >= 0 && length < wantLen {
		wantLen = length
	}

	innerLk, err := c.inner.ResolveLink(ctx, encPath, make(http.Header))
	if err != nil {
		return nil, err
	}

	// 0 字节明文文件仍必须完整读取并验证 48B 头部+空尾块 GCM 标签，防止密文被替换为空或损坏。
	if plainSize == 0 {
		rc, err := innerLk.OpenRange(ctx, 0, cryptMinEncryptedSize)
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		var buf [cryptMinEncryptedSize]byte
		if _, err := io.ReadFull(rc, buf[:]); err != nil {
			return nil, errs.Wrap(errs.ErrNetwork, c.DriverName(), "crypt_read_zero", err)
		}
		aead, fileNonce, err := c.parseAndDeriveHeader(buf[:cryptHeaderSize])
		if err != nil {
			return nil, err
		}
		nonce, aad := buildChunkNonceAndAAD(fileNonce, 0, true)
		if _, err := aead.Open(nil, nonce[:], buf[cryptHeaderSize:], aad[:]); err != nil {
			return nil, errs.WrapWithDetail(errs.ErrPermission, c.DriverName(), "crypt_verify", "tag_mismatch", "加密文件认证标签校验失败（密文被篡改或口令不匹配）", err)
		}
		return io.NopCloser(bytes.NewReader(nil)), nil
	}

	if wantLen == 0 {
		return io.NopCloser(bytes.NewReader(nil)), nil
	}

	totalChunks := uint64((plainSize + cryptPlainChunkSize - 1) / cryptPlainChunkSize)
	firstChunk := uint64(start / cryptPlainChunkSize)
	firstInnerOff := int(start % cryptPlainChunkSize)
	lastChunk := uint64((start + wantLen - 1) / cryptPlainChunkSize)

	cipherFramesStart := int64(cryptHeaderSize) + int64(firstChunk)*cryptFrameMaxSize
	cipherEndExcl := int64(cryptHeaderSize) + int64(lastChunk+1)*cryptFrameMaxSize
	if cipherEndExcl > encSize {
		cipherEndExcl = encSize
	}

	var hdr [cryptHeaderSize]byte
	var bodyRC io.ReadCloser

	if firstChunk == 0 {
		// 从块 0 起读时，一次连续 Range 请求同时拉取 32B 头与密文帧流。
		rc, err := innerLk.OpenRange(ctx, 0, cipherEndExcl)
		if err != nil {
			return nil, err
		}
		if _, err := io.ReadFull(rc, hdr[:]); err != nil {
			_ = rc.Close()
			return nil, errs.Wrap(errs.ErrNetwork, c.DriverName(), "crypt_read_hdr", err)
		}
		c.putCachedHeader(encPath, encSize, hdr)
		bodyRC = rc
	} else {
		var ok bool
		hdr, ok = c.getCachedHeader(encPath, encSize)
		if !ok {
			hdrRC, err := innerLk.OpenRange(ctx, 0, cryptHeaderSize)
			if err != nil {
				return nil, err
			}
			_, rErr := io.ReadFull(hdrRC, hdr[:])
			_ = hdrRC.Close()
			if rErr != nil {
				return nil, errs.Wrap(errs.ErrNetwork, c.DriverName(), "crypt_read_hdr", rErr)
			}
			c.putCachedHeader(encPath, encSize, hdr)
		}
		rc, err := innerLk.OpenRange(ctx, cipherFramesStart, cipherEndExcl-cipherFramesStart)
		if err != nil {
			return nil, err
		}
		bodyRC = rc
	}

	aead, fileNonce, err := c.parseAndDeriveHeader(hdr[:])
	if err != nil {
		_ = bodyRC.Close()
		return nil, err
	}

	return &cryptRangeReadCloser{
		drvName:     c.DriverName(),
		rc:          bodyRC,
		aead:        aead,
		fileNonce:   fileNonce,
		curChunk:    firstChunk,
		lastChunk:   lastChunk,
		totalChunks: totalChunks,
		plainSize:   plainSize,
		skipFirst:   firstInnerOff,
		remainPlain: wantLen,
	}, nil
}

func (c *CryptDriver) getCachedHeader(encPath string, encSize int64) ([cryptHeaderSize]byte, bool) {
	key := fmt.Sprintf("%s#%d", encPath, encSize)
	c.hdrMu.RLock()
	h, ok := c.hdrCache[key]
	c.hdrMu.RUnlock()
	return h, ok
}

func (c *CryptDriver) putCachedHeader(encPath string, encSize int64, hdr [cryptHeaderSize]byte) {
	key := fmt.Sprintf("%s#%d", encPath, encSize)
	c.hdrMu.Lock()
	if len(c.hdrCache) > 256 {
		clear(c.hdrCache)
	}
	c.hdrCache[key] = hdr
	c.hdrMu.Unlock()
}

func (c *CryptDriver) parseAndDeriveHeader(hdr []byte) (cipher.AEAD, []byte, error) {
	if len(hdr) != cryptHeaderSize || string(hdr[:8]) != cryptMagic {
		return nil, nil, errs.WrapWithDetail(errs.ErrNotSupported, c.DriverName(), "crypt_hdr", "bad_magic", "文件头缺少 RPCRYPT1 魔数", nil)
	}
	chunkSz := binary.BigEndian.Uint32(hdr[24:28])
	if chunkSz != cryptPlainChunkSize {
		return nil, nil, errs.WrapWithDetail(errs.ErrNotSupported, c.DriverName(), "crypt_hdr", "unsupported_chunk_size", "不支持的加密分块尺寸", nil)
	}
	fileNonce := make([]byte, cryptFileNonceLen)
	copy(fileNonce, hdr[8:24])
	aead, err := deriveFileAEAD(c.dataKey, fileNonce)
	if err != nil {
		return nil, nil, err
	}
	return aead, fileNonce, nil
}

type cryptStreamEncryptor struct {
	src      io.Reader
	aead     cipher.AEAD
	nonce    []byte
	chunkIdx uint64
	carry    byte
	hasCarry bool
	done     bool
	outBuf   bytes.Buffer
	plainBuf []byte
}

func newCryptStreamEncryptor(src io.Reader, dataKey []byte) (*cryptStreamEncryptor, error) {
	fileNonce := make([]byte, cryptFileNonceLen)
	if _, err := rand.Read(fileNonce); err != nil {
		return nil, err
	}
	aead, err := deriveFileAEAD(dataKey, fileNonce)
	if err != nil {
		return nil, err
	}

	var hdr [cryptHeaderSize]byte
	copy(hdr[0:8], cryptMagic)
	copy(hdr[8:24], fileNonce)
	binary.BigEndian.PutUint32(hdr[24:28], cryptPlainChunkSize)

	enc := &cryptStreamEncryptor{
		src:      src,
		aead:     aead,
		nonce:    fileNonce,
		plainBuf: make([]byte, cryptPlainChunkSize+1),
	}
	_, _ = enc.outBuf.Write(hdr[:])
	return enc, nil
}

func (e *cryptStreamEncryptor) Read(p []byte) (int, error) {
	for e.outBuf.Len() == 0 {
		if e.done {
			return 0, io.EOF
		}
		if err := e.sealNextFrame(); err != nil {
			return 0, err
		}
	}
	return e.outBuf.Read(p)
}

func (e *cryptStreamEncryptor) sealNextFrame() error {
	n := 0
	if e.hasCarry {
		e.plainBuf[0] = e.carry
		e.hasCarry = false
		n = 1
	}

	var eof bool
	for n < cryptPlainChunkSize+1 {
		rn, err := e.src.Read(e.plainBuf[n:])
		n += rn
		if err != nil {
			if errors.Is(err, io.EOF) {
				eof = true
				break
			}
			return err
		}
	}

	var chunkPlain []byte
	var isFinal bool
	if n == cryptPlainChunkSize+1 {
		e.carry = e.plainBuf[cryptPlainChunkSize]
		e.hasCarry = true
		chunkPlain = e.plainBuf[:cryptPlainChunkSize]
		isFinal = false
	} else {
		// 已读到 EOF 且剩余字节 <= 64KiB（含 0 字节文件在 chunkIdx==0 时的空尾块）。
		chunkPlain = e.plainBuf[:n]
		isFinal = true
		e.done = true
		_ = eof
	}

	nonce, aad := buildChunkNonceAndAAD(e.nonce, e.chunkIdx, isFinal)
	sealed := e.aead.Seal(nil, nonce[:], chunkPlain, aad[:])
	_, _ = e.outBuf.Write(sealed)
	e.chunkIdx++
	return nil
}

type cryptRangeReadCloser struct {
	drvName     string
	rc          io.ReadCloser
	aead        cipher.AEAD
	fileNonce   []byte
	curChunk    uint64
	lastChunk   uint64
	totalChunks uint64
	plainSize   int64
	skipFirst   int
	remainPlain int64
	outBuf      bytes.Buffer
	cipherBuf   []byte
}

func (r *cryptRangeReadCloser) Read(p []byte) (int, error) {
	for r.outBuf.Len() == 0 {
		if r.remainPlain <= 0 || r.curChunk > r.lastChunk {
			return 0, io.EOF
		}
		if err := r.openNextFrame(); err != nil {
			return 0, err
		}
	}
	return r.outBuf.Read(p)
}

func (r *cryptRangeReadCloser) openNextFrame() error {
	expectedPlain := cryptPlainChunkSize
	isFinal := r.curChunk == r.totalChunks-1
	if isFinal {
		rem := int(r.plainSize - int64(r.curChunk)*cryptPlainChunkSize)
		if rem > 0 {
			expectedPlain = rem
		}
	}
	frameLen := expectedPlain + cryptTagSize
	if cap(r.cipherBuf) < frameLen {
		r.cipherBuf = make([]byte, frameLen)
	}
	frame := r.cipherBuf[:frameLen]

	if _, err := io.ReadFull(r.rc, frame); err != nil {
		return errs.Wrap(errs.ErrNetwork, r.drvName, "crypt_read_frame", err)
	}

	nonce, aad := buildChunkNonceAndAAD(r.fileNonce, r.curChunk, isFinal)
	plain, err := r.aead.Open(nil, nonce[:], frame, aad[:])
	if err != nil {
		return errs.WrapWithDetail(errs.ErrPermission, r.drvName, "crypt_open_frame", "tag_mismatch", "加密分块认证解密失败（数据损坏或密钥错误）", err)
	}

	if r.skipFirst > 0 {
		if r.skipFirst >= len(plain) {
			plain = nil
		} else {
			plain = plain[r.skipFirst:]
		}
		r.skipFirst = 0
	}
	if int64(len(plain)) > r.remainPlain {
		plain = plain[:r.remainPlain]
	}
	r.remainPlain -= int64(len(plain))
	_, _ = r.outBuf.Write(plain)
	r.curChunk++
	return nil
}

func (r *cryptRangeReadCloser) Close() error {
	return r.rc.Close()
}
