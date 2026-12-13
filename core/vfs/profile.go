package vfs

import (
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

const (
	// ProfileStream 影视音乐流播档：302 直链优先、4MB 预读分片、60s 目录缓存。
	ProfileStream = "stream"
	// ProfileBackup 资料备份档：8 路小文件并发、1MB 分片、5min 目录缓存、失败重试 3 次。
	ProfileBackup = "backup"
	// ProfileTransfer 分享资源搬运档：32 连接、16MB 分片、302 直链、0 目录缓存。
	ProfileTransfer = "transfer"
	// ProfileDocs 办公文档直开档：4 连接、64KB 缓冲、10min 目录缓存 + 写后强一致失效。
	ProfileDocs = "docs"
	// ProfileObsidian 笔记双向同步档：强制本机 proxy 保 ETag、15s 短目录缓存 + 写后即失效、If-Match 冲突保护。
	ProfileObsidian = "obsidian"
)

// ProfileSpec 定义设计方案 §23.2 单一场景配置档的完整引擎参数规格。
type ProfileSpec struct {
	Name            string        `json:"name"`
	Title           string        `json:"title"`
	Description     string        `json:"description"`
	DirCacheTTL     time.Duration `json:"-"`
	DirCacheTTLSec  int           `json:"dir_cache_ttl_sec"`
	DefaultLinkMode string        `json:"default_link_mode"`
	ForceProxy      bool          `json:"force_proxy"`
	MaxConnections  int           `json:"max_connections"`
	ChunkBytes      int64         `json:"chunk_bytes"`
	SkipPostVerify  bool          `json:"skip_post_verify"`
	VerifyEachFile  bool          `json:"verify_each_file"`
	MaxRetries      int           `json:"max_retries"`
}

var profileOrderedCatalog = []ProfileSpec{
	{
		Name:            ProfileStream,
		Title:           "影视音乐流播",
		Description:     "优先签发 302 直链与大块流式缓冲，看片拖动零等待（60s 目录缓存）",
		DirCacheTTL:     60 * time.Second,
		DirCacheTTLSec:  60,
		DefaultLinkMode: "redirect",
		ForceProxy:      false,
		MaxConnections:  16,
		ChunkBytes:      4 * 1024 * 1024,
		SkipPostVerify:  true,
		VerifyEachFile:  false,
		MaxRetries:      1,
	},
	{
		Name:            ProfileDocs,
		Title:           "办公文档直开",
		Description:     "10 分钟长效目录缓存配合写后立即失效，WPS / Office / IDE 打开更快",
		DirCacheTTL:     10 * time.Minute,
		DirCacheTTLSec:  600,
		DefaultLinkMode: "redirect",
		ForceProxy:      false,
		MaxConnections:  4,
		ChunkBytes:      64 * 1024,
		SkipPostVerify:  false,
		VerifyEachFile:  false,
		MaxRetries:      1,
	},
	{
		Name:            ProfileObsidian,
		Title:           "Obsidian 笔记同步",
		Description:     "强制本机中继确保稳定返回 ETag（15s 短目录缓存 + 写后即失效）与 If-Match 防覆盖，专供 Remotely Save",
		DirCacheTTL:     15 * time.Second,
		DirCacheTTLSec:  15,
		DefaultLinkMode: "proxy",
		ForceProxy:      true,
		MaxConnections:  4,
		ChunkBytes:      64 * 1024,
		SkipPostVerify:  false,
		VerifyEachFile:  false,
		MaxRetries:      1,
	},
	{
		Name:            ProfileBackup,
		Title:           "照片与资料备份",
		Description:     "8 路小文件并发队列与自动失败重试，适合手机相册和工程目录单向增量备份",
		DirCacheTTL:     5 * time.Minute,
		DirCacheTTLSec:  300,
		DefaultLinkMode: "auto",
		ForceProxy:      false,
		MaxConnections:  8,
		ChunkBytes:      1 * 1024 * 1024,
		SkipPostVerify:  false,
		VerifyEachFile:  true,
		MaxRetries:      3,
	},
	{
		Name:            ProfileTransfer,
		Title:           "搬运分享资源",
		Description:     "关闭目录缓存、16MB 大分片直连吞吐，适合免转存下载与大体积归档搬运",
		DirCacheTTL:     0,
		DirCacheTTLSec:  0,
		DefaultLinkMode: "redirect",
		ForceProxy:      false,
		MaxConnections:  32,
		ChunkBytes:      16 * 1024 * 1024,
		SkipPostVerify:  false,
		VerifyEachFile:  false,
		MaxRetries:      1,
	},
}

var profileIndex = func() map[string]ProfileSpec {
	m := make(map[string]ProfileSpec, len(profileOrderedCatalog))
	for _, spec := range profileOrderedCatalog {
		m[spec.Name] = spec
	}
	return m
}()

// AllProfiles 按界面推荐展示顺序返回全部五档场景配置副本。
func AllProfiles() []ProfileSpec {
	out := make([]ProfileSpec, len(profileOrderedCatalog))
	copy(out, profileOrderedCatalog)
	return out
}

// NormalizeProfile 校验并归一场景档名称；空字符串归一为默认档 stream，未知档位返回 ok=false。
func NormalizeProfile(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ProfileStream, true
	}
	if _, ok := profileIndex[s]; ok {
		return s, true
	}
	return ProfileStream, false
}

// LookupProfile 查询指定场景档参数；未知或空档位回退到默认 stream 档。
func LookupProfile(profile string) ProfileSpec {
	norm, _ := NormalizeProfile(profile)
	return profileIndex[norm]
}

// NormalizeLinkModeForProfile 校验并计算持久化到挂载记录的 link_mode：
// obsidian 档强制锁定为 proxy；其余档位缺省时存为 auto，由运行期按场景档规则推导。
func NormalizeLinkModeForProfile(profile, requestedLinkMode string) (string, error) {
	spec := LookupProfile(profile)
	lm := strings.ToLower(strings.TrimSpace(requestedLinkMode))
	if lm != "" && lm != "auto" && lm != "redirect" && lm != "proxy" {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "link_mode", "invalid_link_mode", "不支持的直链模式: "+requestedLinkMode, nil)
	}
	if spec.ForceProxy {
		return "proxy", nil
	}
	if lm == "" {
		return "auto", nil
	}
	return lm, nil
}

// EffectiveLinkMode 计算网关实际执行的分流模式：
// 1. 若场景档要求 ForceProxy（如 obsidian），无条件返回 "proxy" 以保证 ETag 头与条件并发校验；
// 2. 若挂载项显式指定了 "proxy" 或 "redirect"，遵从显式配置；
// 3. 当挂载项为 "auto"（或空）时，采用当前场景档的默认模式（stream/docs/transfer 为 redirect，backup 为 auto）。
func EffectiveLinkMode(profile, configuredLinkMode string) string {
	spec := LookupProfile(profile)
	if spec.ForceProxy {
		return "proxy"
	}
	lm := strings.ToLower(strings.TrimSpace(configuredLinkMode))
	if lm == "proxy" || lm == "redirect" {
		return lm
	}
	return spec.DefaultLinkMode
}
