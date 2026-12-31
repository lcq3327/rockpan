package vfs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	stdpath "path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

// Config 定义 VFS 实例运行参数。
type Config struct {
	StagingDir string
	Now        func() time.Time
	ReadCache  *ChunkCacheConfig
}

// MountBinding 表示一个已激活的挂载点绑定项。
type MountBinding struct {
	Mount  store.Mount
	Driver driver.FSDriver
}

type zeroBytePlaceholder struct {
	modTime   time.Time
	expiresAt time.Time
}

// VFS 将多个网盘账号挂载表聚合为单一虚拟命名空间，并提供目录 TTL 缓存、非法文件名转义与本地 .part 写入暂存。
type VFS struct {
	stagingDir string
	nowFn      func() time.Time
	bootTime   time.Time
	cache      *dirCache
	readCache  *ChunkReadCache

	mu           sync.RWMutex
	mounts       map[string]MountBinding // key 为规范化挂载路径（如 "/baidu"）
	placeholders map[string]zeroBytePlaceholder
}

// New 创建 VFS 实例。
func New(cfg Config) *VFS {
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	stageDir := strings.TrimSpace(cfg.StagingDir)
	if stageDir == "" {
		stageDir = filepath.Join(os.TempDir(), "rockpan-vfs-staging")
	}
	var rcCfg ChunkCacheConfig
	if cfg.ReadCache != nil {
		rcCfg = *cfg.ReadCache
	}
	return &VFS{
		stagingDir:   stageDir,
		nowFn:        nowFn,
		bootTime:     nowFn(),
		cache:        newDirCache(nowFn),
		readCache:    NewChunkReadCache(rcCfg),
		mounts:       make(map[string]MountBinding),
		placeholders: make(map[string]zeroBytePlaceholder),
	}
}

// ReadCache 返回当前 VFS 共享的分块预读缓存实例。
func (v *VFS) ReadCache() *ChunkReadCache {
	if v == nil {
		return nil
	}
	return v.readCache
}

// InvalidateAllLinks 使全部已打开文件句柄的缓存直链在下一次读取时刷新（网络切换或一键自愈）。
func (v *VFS) InvalidateAllLinks() {
	if v == nil || v.readCache == nil {
		return
	}
	v.readCache.InvalidateAllLinks()
}

// Quota 查询指定挂载点或全局聚合根的真实存储空间配额（字节）。
func (v *VFS) Quota(ctx context.Context, vfsPath string) (driver.QuotaInfo, error) {
	if v == nil {
		return driver.QuotaInfo{}, errs.Wrap(errs.ErrNotSupported, "vfs", "quota", nil)
	}
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		var total, used int64
		for _, b := range v.ListMounts() {
			if q, err := b.Driver.Quota(ctx); err == nil && q.Total > 0 {
				total += q.Total
				if q.Used > 0 {
					used += q.Used
				}
			}
		}
		return driver.QuotaInfo{Total: total, Used: used}, nil
	}
	binding, _, err := v.Resolve(cleanP)
	if err != nil {
		return driver.QuotaInfo{}, err
	}
	return binding.Driver.Quota(ctx)
}

// Mount 注册或替换一个挂载路径（仅允许一级非空挂载路径如 "/baidu"，以保证虚拟根目录枚举清晰）。
func (v *VFS) Mount(m store.Mount, drv driver.FSDriver) error {
	mp := cleanVFSPath(m.VFSPath)
	if mp == "/" || strings.Count(mp, "/") != 1 {
		return errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "mount", "invalid_mount_path", "挂载路径必须为一级路径（如 /baidu）", nil)
	}
	if drv == nil {
		return errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "mount", "nil_driver", "挂载驱动实例不能为空", nil)
	}
	m.VFSPath = mp
	normProf, ok := NormalizeProfile(m.Profile)
	if !ok {
		// 兼容历史库表或旧配置中的非标档位名（如 "media"），自动归一到默认 stream 档而不阻断挂载。
		normProf = ProfileStream
	}
	m.Profile = normProf
	normLM, lmErr := NormalizeLinkModeForProfile(m.Profile, m.LinkMode)
	if lmErr != nil {
		return lmErr
	}
	m.LinkMode = normLM
	if m.CreatedAt == 0 {
		m.CreatedAt = v.nowFn().Unix()
	}

	v.mu.Lock()
	v.mounts[mp] = MountBinding{Mount: m, Driver: drv}
	v.mu.Unlock()
	v.cache.invalidateMount(mp)
	v.readCache.InvalidatePrefix(mp)
	return nil
}

// UpdateMountProfile 在不卸载驱动、不断开本地盘符的前提下热更新挂载点的场景配置档与分流模式，并立即清空旧缓存。
func (v *VFS) UpdateMountProfile(vfsPath, profile, linkMode string) (store.Mount, error) {
	if strings.TrimSpace(profile) == "" {
		return store.Mount{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "update_profile", "empty_profile", "场景配置档不能为空", nil)
	}
	normProf, ok := NormalizeProfile(profile)
	if !ok {
		return store.Mount{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "update_profile", "invalid_profile", "不支持的场景配置档: "+profile, nil)
	}
	normLM, err := NormalizeLinkModeForProfile(normProf, linkMode)
	if err != nil {
		return store.Mount{}, err
	}

	mp := cleanVFSPath(vfsPath)
	v.mu.Lock()
	binding, exists := v.mounts[mp]
	if !exists {
		v.mu.Unlock()
		return store.Mount{}, errs.Wrap(errs.ErrNotFound, "vfs", "update_profile", nil)
	}
	binding.Mount.Profile = normProf
	binding.Mount.LinkMode = normLM
	v.mounts[mp] = binding
	v.mu.Unlock()

	v.cache.invalidateMount(mp)
	return binding.Mount, nil
}

// Unmount 卸载指定 VFS 挂载点并清空对应缓存。
func (v *VFS) Unmount(vfsPath string) {
	mp := cleanVFSPath(vfsPath)
	v.mu.Lock()
	delete(v.mounts, mp)
	for k := range v.placeholders {
		if strings.HasPrefix(k, mp+"::") {
			delete(v.placeholders, k)
		}
	}
	v.mu.Unlock()
	v.cache.invalidateMount(mp)
	v.readCache.InvalidatePrefix(mp)
}

// ListMounts 返回当前所有激活挂载点的快照（按挂载路径升序）。
func (v *VFS) ListMounts() []MountBinding {
	v.mu.RLock()
	out := make([]MountBinding, 0, len(v.mounts))
	for _, b := range v.mounts {
		out = append(out, b)
	}
	v.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Mount.VFSPath < out[j].Mount.VFSPath })
	return out
}

// Resolve 将虚拟路径解析为目标挂载点及已解码还原的云端相对路径。
func (v *VFS) Resolve(vfsPath string) (MountBinding, string, error) {
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		return MountBinding{}, "/", errs.Wrap(errs.ErrIsDir, "vfs", "resolve", nil)
	}
	trimmed := strings.TrimPrefix(cleanP, "/")
	slashIdx := strings.IndexByte(trimmed, '/')
	var mountSeg, rest string
	if slashIdx < 0 {
		mountSeg = trimmed
		rest = ""
	} else {
		mountSeg = trimmed[:slashIdx]
		rest = trimmed[slashIdx+1:]
	}
	mp := "/" + mountSeg

	v.mu.RLock()
	binding, ok := v.mounts[mp]
	v.mu.RUnlock()
	if !ok {
		return MountBinding{}, "", errs.Wrap(errs.ErrNotFound, "vfs", "resolve", nil)
	}

	cloudSub := "/"
	if rest != "" {
		segs := strings.Split(rest, "/")
		for i, seg := range segs {
			segs[i] = FromWindowsName(seg)
		}
		cloudSub = "/" + strings.Join(segs, "/")
	}

	// 若挂载点指定了子目录前缀（如 RootID="/我的文档"），拼接到云端路径前。
	rootPrefix := strings.TrimSpace(binding.Mount.RootID)
	if strings.HasPrefix(rootPrefix, "/") && rootPrefix != "/" {
		cloudSub = stdpath.Join(stdpath.Clean(rootPrefix), strings.TrimPrefix(cloudSub, "/"))
	}
	return binding, cloudSub, nil
}

// IsEncryptedPath 判断虚拟路径是否处于已开启「私密保险箱（Crypt）」的加密作用域内；
// 凡返回 true 的路径严格禁止明文写入 file_index_fts 全文索引表（D-020）。
func (v *VFS) IsEncryptedPath(vfsPath string) bool {
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		return false
	}
	binding, cloudPath, err := v.Resolve(cleanP)
	if err != nil {
		return false
	}
	cd, ok := binding.Driver.(*CryptDriver)
	if !ok || cd == nil {
		return false
	}
	return cd.InScope(cloudPath)
}

// Stat 查询虚拟路径元数据（优先命中父目录列表缓存，避免重复请求网盘）。
func (v *VFS) Stat(ctx context.Context, vfsPath string) (driver.Entry, error) {
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		return driver.Entry{
			ID:      "/",
			Path:    "/",
			Name:    "/",
			ModTime: v.bootTime,
			IsDir:   true,
		}, nil
	}

	binding, cloudPath, err := v.Resolve(cleanP)
	if err != nil {
		return driver.Entry{}, err
	}
	mp := binding.Mount.VFSPath
	if cleanP == mp {
		mt := v.bootTime
		if binding.Mount.CreatedAt > 0 {
			mt = time.Unix(binding.Mount.CreatedAt, 0)
		}
		return driver.Entry{
			ID:      mp,
			Path:    mp,
			Name:    strings.TrimPrefix(mp, "/"),
			ModTime: mt,
			IsDir:   true,
		}, nil
	}

	if ph, ok := v.getPlaceholder(mp, cloudPath); ok {
		winBase := stdpath.Base(cleanP)
		return driver.Entry{
			ID:      cleanP,
			Path:    cleanP,
			Name:    winBase,
			Size:    0,
			ModTime: ph.modTime,
			IsDir:   false,
		}, nil
	}

	parentCloudDir := stdpath.Dir(cloudPath)
	cloudBase := stdpath.Base(cloudPath)
	if ProfileTTL(binding.Mount.Profile) > 0 {
		if cached, ok := v.cache.lookupChild(mp, parentCloudDir, cloudBase); ok {
			return toVFSEntry(cleanP, cached), nil
		}
	}

	ent, err := binding.Driver.Stat(ctx, cloudPath)
	if err != nil {
		return driver.Entry{}, err
	}
	return toVFSEntry(cleanP, ent), nil
}

// List 列出虚拟目录内容（根 "/" 返回所有已挂载盘，子路径按挂载预设启用 TTL 缓存）。
func (v *VFS) List(ctx context.Context, vfsPath string) ([]driver.Entry, error) {
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		mounts := v.ListMounts()
		out := make([]driver.Entry, 0, len(mounts))
		for _, b := range mounts {
			mt := v.bootTime
			if b.Mount.CreatedAt > 0 {
				mt = time.Unix(b.Mount.CreatedAt, 0)
			}
			name := strings.TrimPrefix(b.Mount.VFSPath, "/")
			out = append(out, driver.Entry{
				ID:      b.Mount.VFSPath,
				Path:    b.Mount.VFSPath,
				Name:    name,
				ModTime: mt,
				IsDir:   true,
			})
		}
		return out, nil
	}

	binding, cloudDir, err := v.Resolve(cleanP)
	if err != nil {
		return nil, err
	}
	mp := binding.Mount.VFSPath
	ttl := ProfileTTL(binding.Mount.Profile)

	var rawEntries []driver.Entry
	var hit bool
	if ttl > 0 {
		rawEntries, hit = v.cache.get(mp, cloudDir)
	}
	if !hit {
		rawEntries, err = binding.Driver.List(ctx, cloudDir)
		if err != nil {
			return nil, err
		}
		v.cache.set(mp, cloudDir, rawEntries, ttl)
	}

	seen := make(map[string]bool, len(rawEntries))
	out := make([]driver.Entry, 0, len(rawEntries))
	for _, e := range rawEntries {
		seen[e.Name] = true
		winName := ToWindowsName(e.Name)
		out = append(out, toVFSEntry(stdpath.Join(cleanP, winName), e))
	}

	// 合并当前目录下尚未被正式内容覆盖的 0 字节暂存占位项。
	for name, ph := range v.listDirPlaceholders(mp, cloudDir) {
		if seen[name] {
			continue
		}
		winName := ToWindowsName(name)
		p := stdpath.Join(cleanP, winName)
		out = append(out, driver.Entry{
			ID:      p,
			Path:    p,
			Name:    winName,
			Size:    0,
			ModTime: ph.modTime,
			IsDir:   false,
		})
	}
	return out, nil
}

// ResolveLink 解析虚拟文件的下载源信息及所属挂载绑定。
func (v *VFS) ResolveLink(ctx context.Context, vfsPath string, clientHeader http.Header) (*driver.ResolvedLink, MountBinding, error) {
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		return nil, MountBinding{}, errs.Wrap(errs.ErrIsDir, "vfs", "link", nil)
	}
	binding, cloudPath, err := v.Resolve(cleanP)
	if err != nil {
		return nil, MountBinding{}, err
	}
	mp := binding.Mount.VFSPath
	if cleanP == mp {
		return nil, MountBinding{}, errs.Wrap(errs.ErrIsDir, "vfs", "link", nil)
	}

	if _, ok := v.getPlaceholder(mp, cloudPath); ok {
		return &driver.ResolvedLink{
			Policy:        driver.LinkMustProxy,
			ContentLength: 0,
			Header:        make(http.Header),
			OpenRange: func(_ context.Context, _, _ int64) (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(nil)), nil
			},
		}, binding, nil
	}

	lk, err := binding.Driver.ResolveLink(ctx, cloudPath, clientHeader)
	if err != nil {
		return nil, MountBinding{}, err
	}
	return lk, binding, nil
}

// SupportsCloudVideoStreams 零网络开销判断指定 VFS 文件所属驱动是否可能提供云端 HLS/转码视频流（加密文件恒返回 false）。
func (v *VFS) SupportsCloudVideoStreams(vfsPath string) bool {
	if v == nil {
		return false
	}
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		return false
	}
	binding, cloudPath, err := v.Resolve(cleanP)
	if err != nil || cleanP == binding.Mount.VFSPath {
		return false
	}
	if cd, ok := binding.Driver.(*CryptDriver); ok && cd != nil && cd.InScope(cloudPath) {
		return false
	}
	inner := UnwrapDriver(binding.Driver)
	if _, ok := inner.(driver.VideoStreamProvider); !ok {
		return false
	}
	if rep, ok := inner.(driver.VideoStreamSupportReporter); ok {
		return rep.SupportsVideoStreams()
	}
	return true
}

// ResolveVideoStreams 解析指定虚拟视频文件的云端 HLS/多清晰度变体列表；客户端加密路径始终返回 nil。
func (v *VFS) ResolveVideoStreams(ctx context.Context, vfsPath string) ([]driver.VideoStreamVariant, MountBinding, error) {
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		return nil, MountBinding{}, errs.Wrap(errs.ErrIsDir, "vfs", "video_streams", nil)
	}
	binding, cloudPath, err := v.Resolve(cleanP)
	if err != nil {
		return nil, MountBinding{}, err
	}
	if cleanP == binding.Mount.VFSPath {
		return nil, MountBinding{}, errs.Wrap(errs.ErrIsDir, "vfs", "video_streams", nil)
	}
	if cd, ok := binding.Driver.(*CryptDriver); ok && cd != nil && cd.InScope(cloudPath) {
		return nil, binding, nil
	}
	inner := UnwrapDriver(binding.Driver)
	vsp, ok := inner.(driver.VideoStreamProvider)
	if !ok {
		return nil, binding, nil
	}
	variants, err := vsp.ListVideoStreams(ctx, cloudPath)
	if err != nil {
		return nil, binding, err
	}
	return variants, binding, nil
}

// OpenWrite 创建本地 .part 写入暂存句柄，在 Close() 时提交至远端驱动并立即失效父目录缓存。
func (v *VFS) OpenWrite(ctx context.Context, vfsPath string) (*WriteHandle, error) {
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		return nil, errs.Wrap(errs.ErrPermission, "vfs", "open_write", nil)
	}
	binding, cloudPath, err := v.Resolve(cleanP)
	if err != nil {
		return nil, err
	}
	mp := binding.Mount.VFSPath
	if cleanP == mp {
		return nil, errs.Wrap(errs.ErrIsDir, "vfs", "open_write", nil)
	}
	if binding.Mount.ReadOnly {
		return nil, errs.Wrap(errs.ErrPermission, binding.Driver.DriverName(), "open_write", nil)
	}

	parentCloudDir := stdpath.Dir(cloudPath)
	cloudName := stdpath.Base(cloudPath)
	winName := stdpath.Base(cleanP)

	return newWriteHandle(v.stagingDir, winName, func(r io.Reader, size int64, _ FileHashes, modTime time.Time) error {
		putErr := binding.Driver.Put(ctx, parentCloudDir, cloudName, r, size, modTime)
		if putErr != nil {
			// 兼容百度网盘等禁止直接上传 0 字节文件的网盘：允许 Windows/Office 两段式保存先落本地 0B 占位，待后续非空 PUT 正式上传。
			if size == 0 && errors.Is(putErr, errs.ErrNotSupported) {
				v.setPlaceholder(mp, cloudPath, modTime)
				v.cache.invalidateSubtree(mp, parentCloudDir)
				v.readCache.InvalidatePath(cleanP)
				return nil
			}
			return putErr
		}
		v.deletePlaceholder(mp, cloudPath)
		v.cache.invalidateSubtree(mp, parentCloudDir)
		v.readCache.InvalidatePath(cleanP)
		return nil
	})
}

// MakeDir 在目标挂载点创建目录并失效父目录缓存。
func (v *VFS) MakeDir(ctx context.Context, vfsPath string) error {
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		return errs.Wrap(errs.ErrPermission, "vfs", "mkdir", nil)
	}
	binding, cloudPath, err := v.Resolve(cleanP)
	if err != nil {
		return err
	}
	mp := binding.Mount.VFSPath
	if cleanP == mp {
		return errs.Wrap(errs.ErrAlreadyExists, "vfs", "mkdir", nil)
	}
	if binding.Mount.ReadOnly {
		return errs.Wrap(errs.ErrPermission, binding.Driver.DriverName(), "mkdir", nil)
	}
	parentCloudDir := stdpath.Dir(cloudPath)
	cloudName := stdpath.Base(cloudPath)
	if err := binding.Driver.MakeDir(ctx, parentCloudDir, cloudName); err != nil {
		return err
	}
	v.cache.invalidateSubtree(mp, parentCloudDir)
	return nil
}

// Remove 删除虚拟路径下的文件或目录并失效缓存。
func (v *VFS) Remove(ctx context.Context, vfsPath string) error {
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		return errs.Wrap(errs.ErrPermission, "vfs", "remove", nil)
	}
	binding, cloudPath, err := v.Resolve(cleanP)
	if err != nil {
		return err
	}
	mp := binding.Mount.VFSPath
	if cleanP == mp {
		return errs.Wrap(errs.ErrPermission, "vfs", "remove", nil)
	}
	if binding.Mount.ReadOnly {
		return errs.Wrap(errs.ErrPermission, binding.Driver.DriverName(), "remove", nil)
	}
	if _, had := v.getPlaceholder(mp, cloudPath); had {
		v.deletePlaceholder(mp, cloudPath)
		v.cache.invalidateSubtree(mp, stdpath.Dir(cloudPath))
		v.readCache.InvalidatePath(cleanP)
		return nil
	}
	if err := binding.Driver.Remove(ctx, cloudPath); err != nil {
		return err
	}
	v.deletePlaceholder(mp, cloudPath)
	v.cache.invalidateSubtree(mp, stdpath.Dir(cloudPath))
	v.readCache.InvalidatePath(cleanP)
	return nil
}

// MoveOrRename 在同一挂载点内执行同目录重命名或跨目录移动，并失效源与目标目录缓存。
func (v *VFS) MoveOrRename(ctx context.Context, oldVFSPath, newVFSPath string) error {
	cleanOld := cleanVFSPath(oldVFSPath)
	cleanNew := cleanVFSPath(newVFSPath)
	if cleanOld == "/" || cleanNew == "/" {
		return errs.Wrap(errs.ErrPermission, "vfs", "move", nil)
	}
	srcBind, srcCloud, err := v.Resolve(cleanOld)
	if err != nil {
		return err
	}
	dstBind, dstCloud, err := v.Resolve(cleanNew)
	if err != nil {
		return err
	}
	if srcBind.Mount.VFSPath != dstBind.Mount.VFSPath {
		return errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "move", "cross_mount_move", "暂不支持直接跨不同网盘挂载点原子移动文件", nil)
	}
	mp := srcBind.Mount.VFSPath
	if cleanOld == mp || cleanNew == mp {
		return errs.Wrap(errs.ErrPermission, "vfs", "move", nil)
	}
	if srcBind.Mount.ReadOnly {
		return errs.Wrap(errs.ErrPermission, srcBind.Driver.DriverName(), "move", nil)
	}
	if srcCloud == dstCloud {
		return nil
	}

	srcDir := stdpath.Dir(srcCloud)
	dstDir := stdpath.Dir(dstCloud)
	srcBase := stdpath.Base(srcCloud)
	dstBase := stdpath.Base(dstCloud)

	// 若目标已存在（如 Office 保存时临时文件覆盖原文件），先尝试清理被覆盖目标。
	if _, statErr := srcBind.Driver.Stat(ctx, dstCloud); statErr == nil {
		_ = srcBind.Driver.Remove(ctx, dstCloud)
	}

	if srcDir == dstDir {
		if err := srcBind.Driver.Rename(ctx, srcCloud, dstBase); err != nil {
			return err
		}
	} else {
		if err := srcBind.Driver.Move(ctx, srcCloud, dstDir); err != nil {
			return err
		}
		if srcBase != dstBase {
			movedPath := stdpath.Join(dstDir, srcBase)
			if err := srcBind.Driver.Rename(ctx, movedPath, dstBase); err != nil {
				return err
			}
		}
	}
	v.deletePlaceholder(mp, srcCloud)
	v.cache.invalidateSubtree(mp, srcDir)
	v.readCache.InvalidatePath(cleanOld)
	v.readCache.InvalidatePath(cleanNew)
	if dstDir != srcDir {
		v.cache.invalidateSubtree(mp, dstDir)
	}
	return nil
}

// StagingDir 返回 VFS 本地临时暂存根目录。
func (v *VFS) StagingDir() string {
	if v == nil {
		return ""
	}
	return v.stagingDir
}

// InvalidatePath 失效指定虚拟路径及其子树目录缓存（含底层驱动对象节点缓存），确保后续操作获取远端最新元数据。
func (v *VFS) InvalidatePath(vfsPath string) {
	if v == nil {
		return
	}
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		return
	}
	if binding, cloudPath, err := v.Resolve(cleanP); err == nil {
		if v.cache != nil {
			v.cache.invalidateSubtree(binding.Mount.VFSPath, cloudPath)
		}
		v.readCache.InvalidatePath(cleanP)
		if inv, ok := UnwrapDriver(binding.Driver).(driver.PathCacheInvalidator); ok && inv != nil {
			inv.InvalidatePathCache(cloudPath)
		}
	}
}

// InvalidatePathWithParent 同时失效目标路径及其父目录的 VFS 与底层驱动缓存，防止 Stat/List 命中过期父目录快照。
func (v *VFS) InvalidatePathWithParent(vfsPath string) {
	if v == nil {
		return
	}
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		return
	}
	if binding, cloudPath, err := v.Resolve(cleanP); err == nil {
		parentCloud := stdpath.Dir(cloudPath)
		if v.cache != nil {
			v.cache.invalidateSubtree(binding.Mount.VFSPath, cloudPath)
			if parentCloud != cloudPath {
				v.cache.invalidateSubtree(binding.Mount.VFSPath, parentCloud)
			}
		}
		v.readCache.InvalidatePath(cleanP)
		if inv, ok := UnwrapDriver(binding.Driver).(driver.PathCacheInvalidator); ok && inv != nil {
			inv.InvalidatePathCache(cloudPath)
			if parentCloud != cloudPath {
				inv.InvalidatePathCache(parentCloud)
			}
		}
	}
}

// IsZeroBytePlaceholder 判断指定虚拟路径当前是否为受控的 0 字节本地占位文件。
func (v *VFS) IsZeroBytePlaceholder(vfsPath string) (time.Time, bool) {
	if v == nil {
		return time.Time{}, false
	}
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		return time.Time{}, false
	}
	binding, cloudPath, err := v.Resolve(cleanP)
	if err != nil {
		return time.Time{}, false
	}
	ph, ok := v.getPlaceholder(binding.Mount.VFSPath, cloudPath)
	if !ok {
		return time.Time{}, false
	}
	return ph.modTime, true
}

// PutStream 将读取流直接写入目标虚拟路径（不强制落本地 .part 临时文件），统一处理只读拦截、覆盖预删、0B 占位回退及父目录缓存失效。
func (v *VFS) PutStream(
	ctx context.Context,
	vfsPath string,
	r io.Reader,
	size int64,
	modTime time.Time,
	preDeleteOnOverwrite bool,
) error {
	if v == nil {
		return errs.Wrap(errs.ErrNotSupported, "vfs", "put_stream", nil)
	}
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		return errs.Wrap(errs.ErrPermission, "vfs", "put_stream", nil)
	}
	binding, cloudPath, err := v.Resolve(cleanP)
	if err != nil {
		return err
	}
	mp := binding.Mount.VFSPath
	if cleanP == mp {
		return errs.Wrap(errs.ErrIsDir, "vfs", "put_stream", nil)
	}
	if binding.Mount.ReadOnly {
		return errs.WrapWithDetail(errs.ErrPermission, binding.Driver.DriverName(), "put_stream", "read_only_mount", "目标网盘挂载点为只读模式，禁止写入", nil)
	}

	existedRemote := false
	if preDeleteOnOverwrite {
		if existEnt, stErr := v.Stat(ctx, cleanP); stErr == nil {
			if existEnt.IsDir {
				return errs.WrapWithDetail(errs.ErrIsDir, "vfs", "put_stream", "target_is_dir", "目标位置已是文件夹，无法覆盖为文件", nil)
			}
			_, wasPH := v.getPlaceholder(mp, cloudPath)
			existedRemote = !wasPH
			if RequiresPreDeleteOnOverwrite(binding.Driver) {
				if rmErr := v.Remove(ctx, cleanP); rmErr != nil {
					return rmErr
				}
				existedRemote = false
			}
		} else if !errors.Is(stErr, errs.ErrNotFound) {
			return stErr
		}
	}

	if modTime.IsZero() {
		modTime = v.nowFn()
	}
	parentCloud := stdpath.Dir(cloudPath)
	cloudName := stdpath.Base(cloudPath)

	putErr := binding.Driver.Put(ctx, parentCloud, cloudName, r, size, modTime)
	if putErr == nil {
		v.deletePlaceholder(mp, cloudPath)
		v.cache.invalidateSubtree(mp, parentCloud)
		v.readCache.InvalidatePath(cleanP)
		return nil
	}
	if size == 0 && errors.Is(putErr, errs.ErrNotSupported) {
		if existedRemote {
			_ = v.Remove(ctx, cleanP)
		}
		v.setPlaceholder(mp, cloudPath, modTime)
		v.cache.invalidateSubtree(mp, parentCloud)
		v.readCache.InvalidatePath(cleanP)
		return nil
	}
	return putErr
}

func (v *VFS) setPlaceholder(mp, cloudPath string, modTime time.Time) {
	now := v.nowFn()
	if modTime.IsZero() {
		modTime = now
	}
	v.mu.Lock()
	v.placeholders[mp+"::"+cloudPath] = zeroBytePlaceholder{
		modTime:   modTime,
		expiresAt: now.Add(10 * time.Minute),
	}
	v.mu.Unlock()
}

func (v *VFS) getPlaceholder(mp, cloudPath string) (zeroBytePlaceholder, bool) {
	k := mp + "::" + cloudPath
	now := v.nowFn()
	v.mu.RLock()
	ph, ok := v.placeholders[k]
	v.mu.RUnlock()
	if !ok {
		return zeroBytePlaceholder{}, false
	}
	if !now.Before(ph.expiresAt) {
		v.mu.Lock()
		delete(v.placeholders, k)
		v.mu.Unlock()
		return zeroBytePlaceholder{}, false
	}
	return ph, true
}

func (v *VFS) deletePlaceholder(mp, cloudPath string) {
	v.mu.Lock()
	delete(v.placeholders, mp+"::"+cloudPath)
	v.mu.Unlock()
}

func (v *VFS) listDirPlaceholders(mp, cloudDir string) map[string]zeroBytePlaceholder {
	prefix := mp + "::"
	now := v.nowFn()
	out := make(map[string]zeroBytePlaceholder)

	v.mu.RLock()
	for k, ph := range v.placeholders {
		if !strings.HasPrefix(k, prefix) || !now.Before(ph.expiresAt) {
			continue
		}
		rel := strings.TrimPrefix(k, prefix)
		if stdpath.Dir(rel) == cloudDir {
			out[stdpath.Base(rel)] = ph
		}
	}
	v.mu.RUnlock()
	return out
}

func toVFSEntry(cleanVFSPath string, raw driver.Entry) driver.Entry {
	winName := ToWindowsName(raw.Name)
	return driver.Entry{
		ID:       raw.ID,
		Path:     cleanVFSPath,
		Name:     winName,
		Size:     raw.Size,
		ModTime:  raw.ModTime,
		IsDir:    raw.IsDir,
		Hash:     raw.Hash,
		ThumbURL: raw.ThumbURL,
	}
}

func cleanVFSPath(p string) string {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if s == "" || s == "/" {
		return "/"
	}
	return stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
}
