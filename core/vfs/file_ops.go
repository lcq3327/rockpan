package vfs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	stdpath "path"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
)

// ConflictPolicy 定义文件/目录写操作遇到同名冲突时的统一解决策略。
type ConflictPolicy string

const (
	ConflictAsk       ConflictPolicy = "ask"
	ConflictOverwrite ConflictPolicy = "overwrite"
	ConflictSkip      ConflictPolicy = "skip"
	ConflictRename    ConflictPolicy = "rename"
)

const (
	defaultFileOpMetaTimeout = 30 * time.Second
	defaultFileOpListTimeout = 60 * time.Second
	defaultFileOpIdleTimeout = 30 * time.Second
	maxRecursiveCopyDepth    = 64
	maxStatDeepDepth         = 32
	maxStatDeepEntries       = 20000
)

// FileOpOptions 控制复制与移动操作的目标命名、冲突策略及流空闲超时。
type FileOpOptions struct {
	OnConflict  ConflictPolicy
	NewName     string
	IdleTimeout time.Duration
}

// CopyResult 汇总单文件或目录递归复制的执行统计。
type CopyResult struct {
	SrcPath        string `json:"src_path"`
	DstPath        string `json:"dst_path"`
	IsDir          bool   `json:"is_dir"`
	UsedNativeCopy bool   `json:"used_native_copy"`
	Skipped        bool   `json:"skipped"`
	BytesCopied    int64  `json:"bytes_copied"`
	FilesCopied    int    `json:"files_copied"`
	DirsCreated    int    `json:"dirs_created"`
}

// MoveResult 汇总同盘或跨盘移动的执行统计。
type MoveResult struct {
	SrcPath     string `json:"src_path"`
	DstPath     string `json:"dst_path"`
	IsDir       bool   `json:"is_dir"`
	CrossMount  bool   `json:"cross_mount"`
	Skipped     bool   `json:"skipped"`
	BytesMoved  int64  `json:"bytes_moved"`
	FilesMoved  int    `json:"files_moved"`
	DirsCreated int    `json:"dirs_created"`
}

// DirStatSummary 描述文件或目录的条目与总大小统计结果。
type DirStatSummary struct {
	ItemCount    int   `json:"item_count"`
	FolderCount  int   `json:"folder_count"`
	FileCount    int   `json:"file_count"`
	TotalSize    int64 `json:"total_size"`
	DeepComputed bool  `json:"deep_computed"`
}

// UnwrapDriver 剥离 CryptDriver 包装返回底层真实网盘驱动，供权限与能力探测使用。
func UnwrapDriver(drv driver.FSDriver) driver.FSDriver {
	cur := drv
	for {
		cd, ok := cur.(*CryptDriver)
		if !ok || cd == nil || cd.inner == nil {
			return cur
		}
		cur = cd.inner
	}
}

// RequiresPreDeleteOnOverwrite 判断目标驱动在 overwrite 模式下是否必须先删旧文件再写入（如 AliyundriveOpen、WoPan）。
func RequiresPreDeleteOnOverwrite(drv driver.FSDriver) bool {
	inner := UnwrapDriver(drv)
	if inner == nil {
		return false
	}
	return driver.InspectCapabilities(inner, inner.DriverName()).NoOverwriteUpload
}

// NormalizeConflictPolicy 校验并规范化同名冲突策略。
func NormalizeConflictPolicy(raw string, defaultPolicy ConflictPolicy) (ConflictPolicy, error) {
	s := ConflictPolicy(strings.ToLower(strings.TrimSpace(raw)))
	if s == "" {
		if defaultPolicy == "" {
			return ConflictAsk, nil
		}
		return defaultPolicy, nil
	}
	switch s {
	case ConflictAsk, ConflictOverwrite, ConflictSkip, ConflictRename:
		return s, nil
	default:
		return "", errors.New("不支持的同名冲突策略，仅允许 overwrite / skip / rename / ask")
	}
}

func isValidVFSLeafName(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == "." || trimmed == ".." {
		return false
	}
	if strings.ContainsAny(trimmed, `/\`) || strings.ContainsRune(trimmed, 0) {
		return false
	}
	return true
}

func appendVFSCopySuffix(name string) string {
	ext := stdpath.Ext(name)
	if ext == "" || ext == name {
		return name + " (副本)"
	}
	stem := strings.TrimSuffix(name, ext)
	return stem + " (副本)" + ext
}

// NextUniqueName 在指定虚拟目录下探测可用的 `name (N).ext` 不重名候选。
func (v *VFS) NextUniqueName(ctx context.Context, dirVFSPath, leafName string) (string, error) {
	if v == nil {
		return "", errs.Wrap(errs.ErrNotSupported, "vfs", "unique_name", nil)
	}
	cleanDir := cleanVFSPath(dirVFSPath)
	ext := stdpath.Ext(leafName)
	stem := leafName
	if ext == leafName {
		ext = ""
	} else if ext != "" {
		stem = strings.TrimSuffix(leafName, ext)
	}
	for i := 1; i <= 999; i++ {
		cand := fmt.Sprintf("%s (%d)%s", stem, i, ext)
		_, err := v.Stat(ctx, stdpath.Join(cleanDir, cand))
		if errors.Is(err, errs.ErrNotFound) {
			return cand, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", errs.WrapWithDetail(errs.ErrAlreadyExists, "vfs", "unique_name", "name_exhausted", "同名自动重命名候选序号已耗尽", nil)
}

// ResolveConflict 检测目标目录同名碰撞并按策略计算最终落盘名与路径。
func (v *VFS) ResolveConflict(ctx context.Context, dstDirVFS, leafName string, policy ConflictPolicy) (finalName, finalPath string, skip bool, suggested string, err error) {
	cleanDir := cleanVFSPath(dstDirVFS)
	target := stdpath.Join(cleanDir, leafName)
	_, statErr := v.Stat(ctx, target)
	if errors.Is(statErr, errs.ErrNotFound) {
		return leafName, target, false, "", nil
	}
	if statErr != nil {
		return "", "", false, "", statErr
	}

	switch policy {
	case ConflictOverwrite:
		return leafName, target, false, "", nil
	case ConflictSkip:
		return leafName, target, true, "", nil
	case ConflictRename:
		nextName, nErr := v.NextUniqueName(ctx, cleanDir, leafName)
		if nErr != nil {
			return "", "", false, "", nErr
		}
		return nextName, stdpath.Join(cleanDir, nextName), false, "", nil
	default:
		sugg, _ := v.NextUniqueName(ctx, cleanDir, leafName)
		return leafName, target, false, sugg, errs.WrapWithDetail(errs.ErrConflict, "vfs", "conflict", "already_exists", "目标位置已存在同名文件或文件夹", nil)
	}
}

// PrepareOverwriteTarget 在覆写目标文件前校验非目录冲突，并对 NoOverwriteUpload 驱动先删旧文件。
func (v *VFS) PrepareOverwriteTarget(ctx context.Context, vfsPath string) error {
	if v == nil {
		return errs.Wrap(errs.ErrNotSupported, "vfs", "overwrite", nil)
	}
	cleanP := cleanVFSPath(vfsPath)
	binding, _, err := v.Resolve(cleanP)
	if err != nil {
		return err
	}
	if binding.Mount.ReadOnly {
		return errs.WrapWithDetail(errs.ErrPermission, binding.Driver.DriverName(), "overwrite", "read_only_mount", "目标挂载点为只读模式，禁止覆写", nil)
	}
	ent, statErr := v.Stat(ctx, cleanP)
	if errors.Is(statErr, errs.ErrNotFound) {
		return nil
	}
	if statErr != nil {
		return statErr
	}
	if ent.IsDir {
		return errs.WrapWithDetail(errs.ErrIsDir, "vfs", "overwrite", "target_is_dir", "目标位置已是文件夹，无法覆盖为文件", nil)
	}
	if RequiresPreDeleteOnOverwrite(binding.Driver) {
		return v.Remove(ctx, cleanP)
	}
	return nil
}

// CreateEmptyFile 在指定虚拟路径创建 0 字节空白文件：
// 1. 统一处理同名冲突与 NoOverwriteUpload（如 AliyundriveOpen/WoPan）先删后写；
// 2. 对 BaiduNetdisk 等拒绝 0 字节直传的驱动，落入受控 0B 本地占位并保证后续列表/重命名/移动/删除一致。
func (v *VFS) CreateEmptyFile(ctx context.Context, vfsPath string, policy ConflictPolicy) (finalPath string, skipped bool, err error) {
	if v == nil {
		return "", false, errs.Wrap(errs.ErrNotSupported, "vfs", "create_file", nil)
	}
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		return "", false, errs.WrapWithDetail(errs.ErrPermission, "vfs", "create_file", "root_forbidden", "不能直接在虚拟根目录创建文件", nil)
	}
	binding, _, err := v.Resolve(cleanP)
	if err != nil {
		return "", false, err
	}
	mp := binding.Mount.VFSPath
	if cleanP == mp {
		return "", false, errs.WrapWithDetail(errs.ErrPermission, "vfs", "create_file", "mount_root_forbidden", "不能将顶层挂载点作为文件创建", nil)
	}
	if binding.Mount.ReadOnly {
		return "", false, errs.WrapWithDetail(errs.ErrPermission, binding.Driver.DriverName(), "create_file", "read_only_mount", "该网盘挂载点为只读模式，禁止新建文件", nil)
	}
	caps := driver.InspectCapabilities(UnwrapDriver(binding.Driver), binding.Driver.DriverName())
	if !caps.CanCreateFile {
		reason := strings.TrimSpace(caps.ReadOnlyReason)
		if reason == "" {
			reason = "当前网盘驱动不支持新建文件"
		}
		return "", false, errs.WrapWithDetail(errs.ErrNotSupported, binding.Driver.DriverName(), "create_file", "driver_unsupported", reason, nil)
	}

	parentVFS := stdpath.Dir(cleanP)
	leaf := stdpath.Base(cleanP)
	if !isValidVFSLeafName(leaf) {
		return "", false, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "create_file", "invalid_name", "文件名不能为空或包含路径分隔符", nil)
	}
	if parentVFS != mp {
		pEnt, pErr := v.Stat(ctx, parentVFS)
		if pErr != nil {
			return "", false, pErr
		}
		if !pEnt.IsDir {
			return "", false, errs.Wrap(errs.ErrNotDir, "vfs", "create_file", nil)
		}
	}

	normPolicy, polErr := NormalizeConflictPolicy(string(policy), ConflictAsk)
	if polErr != nil {
		return "", false, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "create_file", "invalid_policy", polErr.Error(), polErr)
	}
	_, targetVFS, skip, _, cErr := v.ResolveConflict(ctx, parentVFS, leaf, normPolicy)
	if cErr != nil {
		return targetVFS, false, cErr
	}
	if skip {
		return targetVFS, true, nil
	}

	existedRemote := false
	if normPolicy == ConflictOverwrite {
		if existEnt, stErr := v.Stat(ctx, targetVFS); stErr == nil {
			if existEnt.IsDir {
				return "", false, errs.WrapWithDetail(errs.ErrIsDir, "vfs", "create_file", "target_is_dir", "目标位置已是文件夹，无法覆盖为文件", nil)
			}
			_, targetCloudCheck, _ := v.Resolve(targetVFS)
			_, wasPH := v.getPlaceholder(mp, targetCloudCheck)
			existedRemote = !wasPH
			if RequiresPreDeleteOnOverwrite(binding.Driver) {
				if rmErr := v.Remove(ctx, targetVFS); rmErr != nil {
					return "", false, rmErr
				}
				existedRemote = false
			}
		} else if !errors.Is(stErr, errs.ErrNotFound) {
			return "", false, stErr
		}
	}

	targetBind, targetCloud, err := v.Resolve(targetVFS)
	if err != nil {
		return "", false, err
	}
	now := v.nowFn()
	if err := v.writeZeroByteFile(ctx, targetBind, targetVFS, targetCloud, now, existedRemote); err != nil {
		return "", false, err
	}
	return targetVFS, false, nil
}

func (v *VFS) writeZeroByteFile(ctx context.Context, binding MountBinding, targetVFS, targetCloud string, modTime time.Time, removeExistingRemoteOnFallback bool) error {
	mp := binding.Mount.VFSPath
	parentCloud := stdpath.Dir(targetCloud)
	cloudName := stdpath.Base(targetCloud)
	if modTime.IsZero() {
		modTime = v.nowFn()
	}

	putErr := binding.Driver.Put(ctx, parentCloud, cloudName, bytes.NewReader(nil), 0, modTime)
	if putErr == nil {
		v.deletePlaceholder(mp, targetCloud)
		v.cache.invalidateSubtree(mp, parentCloud)
		return nil
	}
	if errors.Is(putErr, errs.ErrNotSupported) {
		// 若覆盖已有远端非空文件且目标盘拒绝 0B 直传（如百度），先删除远端旧文件避免 0B 占位被旧目录缓存掩盖。
		if removeExistingRemoteOnFallback {
			_ = v.Remove(ctx, targetVFS)
		}
		v.setPlaceholder(mp, targetCloud, modTime)
		v.cache.invalidateSubtree(mp, parentCloud)
		return nil
	}
	return putErr
}

// CopyEntry 统一执行单文件或目录递归复制：
// - 同盘且未改名/无边界冲突时优先调用 driver.Copier 服务端秒复制，不支持时平滑回退流式/递归复制；
// - 跨盘及回退路径使用 30s 空闲超时流管道，并统一适配 NoOverwriteUpload 先删后传与百度 0B 占位。
func (v *VFS) CopyEntry(parentCtx, metaCtx context.Context, srcVFSPath, dstDirVFSPath string, opts FileOpOptions) (CopyResult, error) {
	if v == nil {
		return CopyResult{}, errs.Wrap(errs.ErrNotSupported, "vfs", "copy", nil)
	}
	if parentCtx == nil {
		parentCtx = metaCtx
	}
	if metaCtx == nil {
		metaCtx = parentCtx
	}

	cleanSrc := cleanVFSPath(srcVFSPath)
	cleanDstDir := cleanVFSPath(dstDirVFSPath)
	if cleanSrc == "/" || cleanDstDir == "/" {
		return CopyResult{}, errs.WrapWithDetail(errs.ErrPermission, "vfs", "copy", "root_forbidden", "请选择具体网盘内的源条目和目标文件夹", nil)
	}

	srcBind, srcCloud, err := v.Resolve(cleanSrc)
	if err != nil {
		return CopyResult{}, err
	}
	if cleanSrc == srcBind.Mount.VFSPath {
		return CopyResult{}, errs.WrapWithDetail(errs.ErrPermission, "vfs", "copy", "mount_root_forbidden", "不能直接复制顶层网盘挂载点", nil)
	}
	dstBind, dstDirCloud, err := v.Resolve(cleanDstDir)
	if err != nil {
		return CopyResult{}, err
	}
	if dstBind.Mount.ReadOnly {
		return CopyResult{}, errs.WrapWithDetail(errs.ErrPermission, dstBind.Driver.DriverName(), "copy", "read_only_mount", "目标网盘挂载点为只读模式，禁止写入", nil)
	}
	dstCaps := driver.InspectCapabilities(UnwrapDriver(dstBind.Driver), dstBind.Driver.DriverName())
	if !dstCaps.CanUpload && !dstCaps.CanMkdir {
		reason := strings.TrimSpace(dstCaps.ReadOnlyReason)
		if reason == "" {
			reason = "目标网盘驱动不支持写入操作"
		}
		return CopyResult{}, errs.WrapWithDetail(errs.ErrNotSupported, dstBind.Driver.DriverName(), "copy", "driver_unsupported", reason, nil)
	}

	srcEnt, err := v.Stat(metaCtx, cleanSrc)
	if err != nil {
		return CopyResult{}, err
	}
	dstDirEnt, err := v.Stat(metaCtx, cleanDstDir)
	if err != nil {
		return CopyResult{}, err
	}
	if !dstDirEnt.IsDir {
		return CopyResult{}, errs.WrapWithDetail(errs.ErrNotDir, "vfs", "copy", "dst_not_dir", "目标路径不是文件夹", nil)
	}
	if srcEnt.IsDir && (cleanDstDir == cleanSrc || strings.HasPrefix(cleanDstDir, cleanSrc+"/")) {
		return CopyResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "copy", "copy_into_self", "不能将文件夹复制到其自身或子目录内", nil)
	}

	leafName := strings.TrimSpace(opts.NewName)
	if leafName != "" {
		if !isValidVFSLeafName(leafName) {
			return CopyResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "copy", "invalid_name", "目标名称不能为空且不能包含路径分隔符", nil)
		}
	} else {
		leafName = stdpath.Base(cleanSrc)
		if stdpath.Join(cleanDstDir, leafName) == cleanSrc {
			leafName = appendVFSCopySuffix(leafName)
		}
	}

	policy, polErr := NormalizeConflictPolicy(string(opts.OnConflict), ConflictAsk)
	if polErr != nil {
		return CopyResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "copy", "invalid_policy", polErr.Error(), polErr)
	}

	finalLeaf, finalDstVFS, skip, _, cErr := v.ResolveConflict(metaCtx, cleanDstDir, leafName, policy)
	if cErr != nil {
		return CopyResult{SrcPath: cleanSrc, DstPath: finalDstVFS, IsDir: srcEnt.IsDir}, cErr
	}
	if skip {
		return CopyResult{SrcPath: cleanSrc, DstPath: finalDstVFS, IsDir: srcEnt.IsDir, Skipped: true}, nil
	}

	dstExistEnt, dstExistErr := v.Stat(metaCtx, finalDstVFS)
	dstExists := dstExistErr == nil
	if dstExistErr != nil && !errors.Is(dstExistErr, errs.ErrNotFound) {
		return CopyResult{}, dstExistErr
	}
	if dstExists {
		if srcEnt.IsDir && !dstExistEnt.IsDir {
			return CopyResult{}, errs.WrapWithDetail(errs.ErrNotDir, "vfs", "copy", "overwrite_type_mismatch", "目标位置已是文件，无法被文件夹覆盖", nil)
		}
		if !srcEnt.IsDir && dstExistEnt.IsDir {
			return CopyResult{}, errs.WrapWithDetail(errs.ErrIsDir, "vfs", "copy", "overwrite_type_mismatch", "目标位置已是文件夹，无法被文件覆盖", nil)
		}
	}

	idleTimeout := opts.IdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = defaultFileOpIdleTimeout
	}

	// 同盘、同名且未命中已有目标文件夹合并时，优先尝试服务端原生 driver.Copier。
	if srcBind.Mount.VFSPath == dstBind.Mount.VFSPath &&
		finalLeaf == stdpath.Base(cleanSrc) &&
		stdpath.Dir(cleanSrc) != cleanDstDir &&
		!(srcEnt.IsDir && dstExists) {
		if used, res, nativeErr := v.trySameMountNativeCopy(metaCtx, srcBind, srcCloud, dstDirCloud, cleanSrc, finalDstVFS, srcEnt, dstExists, policy); used {
			return res, nativeErr
		}
	}

	if !srcEnt.IsDir {
		n, copyErr := v.copySingleFileStream(parentCtx, metaCtx, cleanSrc, finalDstVFS, srcEnt, policy, idleTimeout)
		if copyErr != nil {
			return CopyResult{SrcPath: cleanSrc, DstPath: finalDstVFS, IsDir: false}, copyErr
		}
		return CopyResult{
			SrcPath:     cleanSrc,
			DstPath:     finalDstVFS,
			IsDir:       false,
			BytesCopied: n,
			FilesCopied: 1,
		}, nil
	}

	bytesCopied, filesCopied, dirsCreated, recErr := v.copyDirectoryRecursive(parentCtx, cleanSrc, finalDstVFS, policy, idleTimeout)
	return CopyResult{
		SrcPath:     cleanSrc,
		DstPath:     finalDstVFS,
		IsDir:       true,
		BytesCopied: bytesCopied,
		FilesCopied: filesCopied,
		DirsCreated: dirsCreated,
	}, recErr
}

func (v *VFS) trySameMountNativeCopy(
	ctx context.Context,
	bind MountBinding,
	srcCloud, dstDirCloud, cleanSrc, finalDstVFS string,
	srcEnt driver.Entry,
	dstExists bool,
	policy ConflictPolicy,
) (bool, CopyResult, error) {
	if _, isPH := v.getPlaceholder(bind.Mount.VFSPath, srcCloud); isPH {
		return false, CopyResult{}, nil
	}

	nativeDrv := bind.Driver
	nativeSrc := srcCloud
	nativeDstDir := dstDirCloud

	if cd, isCrypt := bind.Driver.(*CryptDriver); isCrypt && cd != nil {
		scope := cd.ScopePrefix()
		if scope == "" {
			encSrc, err1 := cd.encodeFileOrDirPath(ctx, srcCloud)
			encDstDir, err2 := cd.encodeDirPath(dstDirCloud)
			if err1 != nil || err2 != nil {
				return false, CopyResult{}, nil
			}
			nativeDrv = cd.inner
			nativeSrc = encSrc
			nativeDstDir = encDstDir
		} else {
			srcOutside := !cd.isScopeOrInside(srcCloud) && !cd.isScopeAncestor(srcCloud)
			dstOutside := !cd.isScopeOrInside(dstDirCloud)
			srcInside := cd.isInsideScope(srcCloud)
			dstInside := cd.isScopeOrInside(dstDirCloud)
			switch {
			case srcOutside && dstOutside:
				nativeDrv = cd.inner
			case srcInside && dstInside:
				encSrc, err1 := cd.encodeFileOrDirPath(ctx, srcCloud)
				encDstDir, err2 := cd.encodeDirPath(dstDirCloud)
				if err1 != nil || err2 != nil {
					return false, CopyResult{}, nil
				}
				nativeDrv = cd.inner
				nativeSrc = encSrc
				nativeDstDir = encDstDir
			default:
				// 跨越明文区与私密保险箱边界必须走流式加解密复制。
				return false, CopyResult{}, nil
			}
		}
	}

	if _, ok := nativeDrv.(driver.Copier); !ok {
		return false, CopyResult{}, nil
	}
	if !driver.InspectCapabilities(nativeDrv, bind.Driver.DriverName()).CanNativeCopy {
		return false, CopyResult{}, nil
	}

	// 同名文件覆写前先删除旧目标，统一处理原生 Copy 不自动覆盖的驱动（阿里云盘/联通云盘等）。
	if dstExists && !srcEnt.IsDir && policy == ConflictOverwrite {
		if rmErr := v.Remove(ctx, finalDstVFS); rmErr != nil {
			return true, CopyResult{SrcPath: cleanSrc, DstPath: finalDstVFS, IsDir: srcEnt.IsDir}, rmErr
		}
	}

	used, copyErr := driver.TryNativeCopy(ctx, nativeDrv, nativeSrc, nativeDstDir)
	if !used {
		return false, CopyResult{}, nil
	}
	if copyErr != nil {
		return true, CopyResult{SrcPath: cleanSrc, DstPath: finalDstVFS, IsDir: srcEnt.IsDir}, copyErr
	}

	v.cache.invalidateSubtree(bind.Mount.VFSPath, dstDirCloud)
	res := CopyResult{
		SrcPath:        cleanSrc,
		DstPath:        finalDstVFS,
		IsDir:          srcEnt.IsDir,
		UsedNativeCopy: true,
		BytesCopied:    srcEnt.Size,
	}
	if srcEnt.IsDir {
		res.DirsCreated = 1
	} else {
		res.FilesCopied = 1
	}
	return true, res, nil
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func (v *VFS) copySingleFileStream(
	parentCtx context.Context,
	metaCtx context.Context,
	srcVFS string,
	dstVFS string,
	srcEnt driver.Entry,
	policy ConflictPolicy,
	idleTimeout time.Duration,
) (int64, error) {
	srcBind, srcCloud, err := v.Resolve(srcVFS)
	if err != nil {
		return 0, err
	}
	dstBind, dstCloud, err := v.Resolve(dstVFS)
	if err != nil {
		return 0, err
	}

	existedRemote := false
	if policy == ConflictOverwrite {
		if existEnt, stErr := v.Stat(metaCtx, dstVFS); stErr == nil {
			if existEnt.IsDir {
				return 0, errs.WrapWithDetail(errs.ErrIsDir, "vfs", "copy", "target_is_dir", "目标位置已是文件夹，无法被文件覆盖", nil)
			}
			_, wasPH := v.getPlaceholder(dstBind.Mount.VFSPath, dstCloud)
			existedRemote = !wasPH
			if RequiresPreDeleteOnOverwrite(dstBind.Driver) {
				if rmErr := v.Remove(metaCtx, dstVFS); rmErr != nil {
					return 0, rmErr
				}
				existedRemote = false
			}
		} else if !errors.Is(stErr, errs.ErrNotFound) {
			return 0, stErr
		}
	}

	if _, isPH := v.getPlaceholder(srcBind.Mount.VFSPath, srcCloud); isPH {
		if wErr := v.writeZeroByteFile(metaCtx, dstBind, dstVFS, dstCloud, srcEnt.ModTime, existedRemote); wErr != nil {
			return 0, wErr
		}
		return 0, nil
	}

	lk, _, err := v.ResolveLink(metaCtx, srcVFS, make(http.Header))
	if err != nil {
		return 0, err
	}
	if lk.OpenRange == nil {
		return 0, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "copy", "open_range_unsupported", "源文件链接不支持流式读取", nil)
	}

	size := srcEnt.Size
	if lk.ContentLength > 0 {
		size = lk.ContentLength
	}

	streamCtx, streamCancel := context.WithCancel(parentCtx)
	defer streamCancel()

	rc, err := lk.OpenRange(streamCtx, 0, -1)
	if err != nil {
		return 0, err
	}
	idleRC := guard.NewIdleTimeoutReadCloser(rc, streamCancel, "vfs_copy", idleTimeout)
	defer idleRC.Close()

	if size >= 0 {
		cr := &countingReader{r: idleRC}
		putErr := dstBind.Driver.Put(streamCtx, stdpath.Dir(dstCloud), stdpath.Base(dstCloud), cr, size, srcEnt.ModTime)
		if putErr == nil {
			v.deletePlaceholder(dstBind.Mount.VFSPath, dstCloud)
			v.cache.invalidateSubtree(dstBind.Mount.VFSPath, stdpath.Dir(dstCloud))
			return cr.n, nil
		}
		if size == 0 && errors.Is(putErr, errs.ErrNotSupported) {
			if existedRemote {
				_ = v.Remove(metaCtx, dstVFS)
			}
			v.setPlaceholder(dstBind.Mount.VFSPath, dstCloud, srcEnt.ModTime)
			v.cache.invalidateSubtree(dstBind.Mount.VFSPath, stdpath.Dir(dstCloud))
			return 0, nil
		}
		return cr.n, putErr
	}

	wh, wErr := v.OpenWrite(streamCtx, dstVFS)
	if wErr != nil {
		return 0, wErr
	}
	written, cErr := io.Copy(wh, idleRC)
	closeErr := wh.Close()
	if cErr != nil {
		return written, cErr
	}
	return written, closeErr
}

func (v *VFS) ensureDirForCopy(parentCtx context.Context, dirVFS string) (created bool, err error) {
	ctx, cancel := context.WithTimeout(parentCtx, defaultFileOpMetaTimeout)
	defer cancel()

	ent, stErr := v.Stat(ctx, dirVFS)
	if stErr == nil {
		if !ent.IsDir {
			return false, errs.WrapWithDetail(errs.ErrNotDir, "vfs", "copy", "target_is_file", "目标同名路径已是文件，无法合并为文件夹", nil)
		}
		return false, nil
	}
	if !errors.Is(stErr, errs.ErrNotFound) {
		return false, stErr
	}
	if mkErr := v.MakeDir(ctx, dirVFS); mkErr != nil {
		if errors.Is(mkErr, errs.ErrAlreadyExists) {
			return false, nil
		}
		return false, mkErr
	}
	return true, nil
}

func (v *VFS) copyDirectoryRecursive(
	parentCtx context.Context,
	srcRootVFS string,
	dstRootVFS string,
	policy ConflictPolicy,
	idleTimeout time.Duration,
) (bytesCopied int64, filesCopied int, dirsCreated int, err error) {
	createdRoot, err := v.ensureDirForCopy(parentCtx, dstRootVFS)
	if err != nil {
		return 0, 0, 0, err
	}
	if createdRoot {
		dirsCreated++
	}

	type dirPair struct {
		srcDir string
		dstDir string
		depth  int
	}
	queue := []dirPair{{srcDir: srcRootVFS, dstDir: dstRootVFS, depth: 0}}

	for len(queue) > 0 {
		if ctxErr := parentCtx.Err(); ctxErr != nil {
			return bytesCopied, filesCopied, dirsCreated, errs.Wrap(errs.ErrCanceled, "vfs", "copy", ctxErr)
		}
		cur := queue[0]
		queue = queue[1:]

		if cur.depth > maxRecursiveCopyDepth {
			return bytesCopied, filesCopied, dirsCreated, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "copy", "max_depth_exceeded", "目录嵌套层级超过 64 层上限", nil)
		}

		listCtx, listCancel := context.WithTimeout(parentCtx, defaultFileOpListTimeout)
		entries, listErr := v.List(listCtx, cur.srcDir)
		listCancel()
		if listErr != nil {
			return bytesCopied, filesCopied, dirsCreated, listErr
		}

		for _, child := range entries {
			if ctxErr := parentCtx.Err(); ctxErr != nil {
				return bytesCopied, filesCopied, dirsCreated, errs.Wrap(errs.ErrCanceled, "vfs", "copy", ctxErr)
			}
			childSrc := stdpath.Join(cur.srcDir, child.Name)
			childDst := stdpath.Join(cur.dstDir, child.Name)

			if child.IsDir {
				createdSub, subErr := v.ensureDirForCopy(parentCtx, childDst)
				if subErr != nil {
					return bytesCopied, filesCopied, dirsCreated, subErr
				}
				if createdSub {
					dirsCreated++
				}
				queue = append(queue, dirPair{srcDir: childSrc, dstDir: childDst, depth: cur.depth + 1})
				continue
			}

			opCtx, opCancel := context.WithTimeout(parentCtx, defaultFileOpMetaTimeout)
			_, targetChildDst, skip, _, cErr := v.ResolveConflict(opCtx, cur.dstDir, child.Name, policy)
			if cErr != nil {
				opCancel()
				return bytesCopied, filesCopied, dirsCreated, cErr
			}
			if skip {
				opCancel()
				continue
			}

			n, fileErr := v.copySingleFileStream(parentCtx, opCtx, childSrc, targetChildDst, child, policy, idleTimeout)
			opCancel()
			if fileErr != nil {
				return bytesCopied, filesCopied, dirsCreated, fileErr
			}
			bytesCopied += n
			filesCopied++
		}
	}

	return bytesCopied, filesCopied, dirsCreated, nil
}

// MoveEntry 统一执行同盘重命名/移动与跨盘移动：
// - 同盘优先调用原生 Move/Rename，兼容 0B 本地占位移动及目录合并；
// - 跨盘移动先完整复制并校验目标类型/字节数一致，确认无误后再删除源文件，失败绝不丢源。
func (v *VFS) MoveEntry(parentCtx, metaCtx context.Context, srcVFSPath, dstDirVFSPath string, opts FileOpOptions) (MoveResult, error) {
	if v == nil {
		return MoveResult{}, errs.Wrap(errs.ErrNotSupported, "vfs", "move", nil)
	}
	if parentCtx == nil {
		parentCtx = metaCtx
	}
	if metaCtx == nil {
		metaCtx = parentCtx
	}

	cleanSrc := cleanVFSPath(srcVFSPath)
	cleanDstDir := cleanVFSPath(dstDirVFSPath)
	if cleanSrc == "/" || cleanDstDir == "/" {
		return MoveResult{}, errs.WrapWithDetail(errs.ErrPermission, "vfs", "move", "root_forbidden", "请选择具体网盘内的源条目和目标文件夹", nil)
	}

	srcBind, srcCloud, err := v.Resolve(cleanSrc)
	if err != nil {
		return MoveResult{}, err
	}
	if cleanSrc == srcBind.Mount.VFSPath {
		return MoveResult{}, errs.WrapWithDetail(errs.ErrPermission, "vfs", "move", "mount_root_forbidden", "不能移动或重命名顶层网盘挂载点", nil)
	}
	dstBind, dstDirCloud, err := v.Resolve(cleanDstDir)
	if err != nil {
		return MoveResult{}, err
	}
	if srcBind.Mount.ReadOnly {
		return MoveResult{}, errs.WrapWithDetail(errs.ErrPermission, srcBind.Driver.DriverName(), "move", "read_only_mount", "源网盘挂载点为只读模式，禁止移动", nil)
	}
	if dstBind.Mount.ReadOnly {
		return MoveResult{}, errs.WrapWithDetail(errs.ErrPermission, dstBind.Driver.DriverName(), "move", "read_only_mount", "目标网盘挂载点为只读模式，禁止写入", nil)
	}

	isCrossMount := srcBind.Mount.VFSPath != dstBind.Mount.VFSPath
	srcCaps := driver.InspectCapabilities(UnwrapDriver(srcBind.Driver), srcBind.Driver.DriverName())
	dstCaps := driver.InspectCapabilities(UnwrapDriver(dstBind.Driver), dstBind.Driver.DriverName())
	if isCrossMount {
		if !srcCaps.CanDelete {
			return MoveResult{}, errs.WrapWithDetail(errs.ErrNotSupported, srcBind.Driver.DriverName(), "move", "src_delete_unsupported", "源网盘驱动不支持删除操作，无法执行跨盘移动", nil)
		}
		if !dstCaps.CanUpload && !dstCaps.CanMkdir {
			return MoveResult{}, errs.WrapWithDetail(errs.ErrNotSupported, dstBind.Driver.DriverName(), "move", "dst_write_unsupported", "目标网盘驱动不支持写入操作，无法执行跨盘移动", nil)
		}
	} else if !srcCaps.CanMove && !srcCaps.CanRename {
		return MoveResult{}, errs.WrapWithDetail(errs.ErrNotSupported, srcBind.Driver.DriverName(), "move", "driver_unsupported", "当前网盘驱动不支持移动或重命名", nil)
	}

	srcEnt, err := v.Stat(metaCtx, cleanSrc)
	if err != nil {
		return MoveResult{}, err
	}
	dstDirEnt, err := v.Stat(metaCtx, cleanDstDir)
	if err != nil {
		return MoveResult{}, err
	}
	if !dstDirEnt.IsDir {
		return MoveResult{}, errs.WrapWithDetail(errs.ErrNotDir, "vfs", "move", "dst_not_dir", "目标路径不是文件夹", nil)
	}
	if srcEnt.IsDir && (cleanDstDir == cleanSrc || strings.HasPrefix(cleanDstDir, cleanSrc+"/")) {
		return MoveResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "move", "move_into_self", "不能把文件夹移动到其自身或子目录内", nil)
	}

	leafName := strings.TrimSpace(opts.NewName)
	if leafName != "" {
		if !isValidVFSLeafName(leafName) {
			return MoveResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "move", "invalid_name", "目标名称不能为空且不能包含路径分隔符", nil)
		}
	} else {
		leafName = stdpath.Base(cleanSrc)
	}

	origDstVFS := stdpath.Join(cleanDstDir, leafName)
	if origDstVFS == cleanSrc {
		return MoveResult{SrcPath: cleanSrc, DstPath: origDstVFS, IsDir: srcEnt.IsDir}, nil
	}

	policy, polErr := NormalizeConflictPolicy(string(opts.OnConflict), ConflictAsk)
	if polErr != nil {
		return MoveResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "move", "invalid_policy", polErr.Error(), polErr)
	}

	finalLeaf, finalDstVFS, skip, _, cErr := v.ResolveConflict(metaCtx, cleanDstDir, leafName, policy)
	if cErr != nil {
		return MoveResult{SrcPath: cleanSrc, DstPath: finalDstVFS, IsDir: srcEnt.IsDir, CrossMount: isCrossMount}, cErr
	}
	if skip {
		return MoveResult{SrcPath: cleanSrc, DstPath: finalDstVFS, IsDir: srcEnt.IsDir, CrossMount: isCrossMount, Skipped: true}, nil
	}

	dstExistEnt, dstExistErr := v.Stat(metaCtx, finalDstVFS)
	dstExists := dstExistErr == nil
	if dstExistErr != nil && !errors.Is(dstExistErr, errs.ErrNotFound) {
		return MoveResult{}, dstExistErr
	}
	if dstExists && srcEnt.IsDir != dstExistEnt.IsDir {
		return MoveResult{}, errs.WrapWithDetail(errs.ErrConflict, "vfs", "move", "overwrite_type_mismatch", "目标位置存在不同类型的同名条目，无法覆盖", nil)
	}

	crossCryptScope := false
	if !isCrossMount {
		if cd, ok := srcBind.Driver.(*CryptDriver); ok && cd != nil && cd.ScopePrefix() != "" {
			if cd.isScopeRoot(srcCloud) || cd.isScopeAncestor(srcCloud) {
				return MoveResult{}, errs.WrapWithDetail(errs.ErrPermission, cd.DriverName(), "move", "crypt_scope_protected", "不能移动私密保险箱根目录或其上级路径", nil)
			}
			srcIn := cd.isInsideScope(srcCloud)
			dstIn := cd.isScopeOrInside(dstDirCloud)
			crossCryptScope = srcIn != dstIn
		}
	}

	// 同盘快速移动路径（非跨盘、非跨加密边界、非合并覆盖已有目录）。
	if !isCrossMount && !crossCryptScope && !(srcEnt.IsDir && dstExists) {
		if ph, isPH := v.getPlaceholder(srcBind.Mount.VFSPath, srcCloud); isPH {
			if dstExists && policy == ConflictOverwrite {
				if pErr := v.PrepareOverwriteTarget(metaCtx, finalDstVFS); pErr != nil {
					return MoveResult{}, pErr
				}
			}
			_, finalDstCloud, rErr := v.Resolve(finalDstVFS)
			if rErr != nil {
				return MoveResult{}, rErr
			}
			v.setPlaceholder(srcBind.Mount.VFSPath, finalDstCloud, ph.modTime)
			v.deletePlaceholder(srcBind.Mount.VFSPath, srcCloud)
			v.cache.invalidateSubtree(srcBind.Mount.VFSPath, stdpath.Dir(srcCloud))
			v.cache.invalidateSubtree(srcBind.Mount.VFSPath, stdpath.Dir(finalDstCloud))
			return MoveResult{
				SrcPath:    cleanSrc,
				DstPath:    finalDstVFS,
				IsDir:      false,
				FilesMoved: 1,
			}, nil
		}

		if mvErr := v.MoveOrRename(metaCtx, cleanSrc, finalDstVFS); mvErr == nil {
			res := MoveResult{
				SrcPath:    cleanSrc,
				DstPath:    finalDstVFS,
				IsDir:      srcEnt.IsDir,
				BytesMoved: srcEnt.Size,
			}
			if !srcEnt.IsDir {
				res.FilesMoved = 1
			}
			return res, nil
		} else if !errors.Is(mvErr, errs.ErrNotSupported) {
			return MoveResult{SrcPath: cleanSrc, DstPath: finalDstVFS, IsDir: srcEnt.IsDir}, mvErr
		}
	}

	// 跨盘移动（或同盘合并目录/跨加密作用域/无原生 Move）：先复制 -> 校验目标 -> 再删除源。
	cpRes, cpErr := v.CopyEntry(parentCtx, metaCtx, cleanSrc, cleanDstDir, FileOpOptions{
		OnConflict:  policy,
		NewName:     finalLeaf,
		IdleTimeout: opts.IdleTimeout,
	})
	if cpErr != nil {
		return MoveResult{
			SrcPath:    cleanSrc,
			DstPath:    cpRes.DstPath,
			IsDir:      srcEnt.IsDir,
			CrossMount: isCrossMount,
		}, cpErr
	}

	verifyCtx, vCancel := context.WithTimeout(parentCtx, defaultFileOpMetaTimeout)
	dstStat, vErr := v.Stat(verifyCtx, cpRes.DstPath)
	vCancel()
	if vErr != nil {
		return MoveResult{
			SrcPath:    cleanSrc,
			DstPath:    cpRes.DstPath,
			IsDir:      srcEnt.IsDir,
			CrossMount: isCrossMount,
		}, errs.WrapWithDetail(errs.ErrNetwork, "vfs", "move", "verify_target_failed", "目标网盘校验失败，已保留源文件未被删除", vErr)
	}
	if dstStat.IsDir != srcEnt.IsDir {
		return MoveResult{
			SrcPath:    cleanSrc,
			DstPath:    cpRes.DstPath,
			IsDir:      srcEnt.IsDir,
			CrossMount: isCrossMount,
		}, errs.WrapWithDetail(errs.ErrNetwork, "vfs", "move", "verify_type_mismatch", "目标条目类型与源不一致，已保留源文件未被删除", nil)
	}
	if !srcEnt.IsDir && srcEnt.Size >= 0 && dstStat.Size != srcEnt.Size {
		return MoveResult{
			SrcPath:    cleanSrc,
			DstPath:    cpRes.DstPath,
			IsDir:      srcEnt.IsDir,
			CrossMount: isCrossMount,
		}, errs.WrapWithDetail(errs.ErrNetwork, "vfs", "move", "verify_size_mismatch", fmt.Sprintf("目标文件校验大小不匹配（源 %d 字节 / 目标 %d 字节），已保留源文件未被删除", srcEnt.Size, dstStat.Size), nil)
	}
	if srcEnt.IsDir && cpRes.FilesCopied > 0 {
		listCtx, lCancel := context.WithTimeout(parentCtx, defaultFileOpListTimeout)
		dstChildren, lErr := v.List(listCtx, cpRes.DstPath)
		lCancel()
		if lErr != nil || len(dstChildren) == 0 {
			return MoveResult{
				SrcPath:    cleanSrc,
				DstPath:    cpRes.DstPath,
				IsDir:      true,
				CrossMount: isCrossMount,
			}, errs.WrapWithDetail(errs.ErrNetwork, "vfs", "move", "verify_dir_failed", "目标文件夹内容校验未通过，已保留源文件未被删除", lErr)
		}
	}

	rmCtx, rCancel := context.WithTimeout(parentCtx, defaultFileOpMetaTimeout)
	rmErr := v.Remove(rmCtx, cleanSrc)
	rCancel()
	if rmErr != nil {
		return MoveResult{
			SrcPath:     cleanSrc,
			DstPath:     cpRes.DstPath,
			IsDir:       srcEnt.IsDir,
			CrossMount:  isCrossMount,
			BytesMoved:  cpRes.BytesCopied,
			FilesMoved:  cpRes.FilesCopied,
			DirsCreated: cpRes.DirsCreated,
		}, errs.WrapWithDetail(errs.ErrNetwork, "vfs", "move", "remove_source_failed", "目标已完整复制并校验通过，但删除源文件失败，请手动检查源网盘", rmErr)
	}

	return MoveResult{
		SrcPath:     cleanSrc,
		DstPath:     cpRes.DstPath,
		IsDir:       srcEnt.IsDir,
		CrossMount:  isCrossMount,
		BytesMoved:  cpRes.BytesCopied,
		FilesMoved:  cpRes.FilesCopied,
		DirsCreated: cpRes.DirsCreated,
	}, nil
}

// StatDirSummary 统计虚拟文件或目录的子项数、文件夹数与总大小（deep=true 时执行有界递归深算）。
func (v *VFS) StatDirSummary(ctx context.Context, vfsPath string, deep bool) (DirStatSummary, error) {
	if v == nil {
		return DirStatSummary{}, errs.Wrap(errs.ErrNotSupported, "vfs", "stat_summary", nil)
	}
	cleanP := cleanVFSPath(vfsPath)
	ent, err := v.Stat(ctx, cleanP)
	if err != nil {
		return DirStatSummary{}, err
	}
	if !ent.IsDir {
		return DirStatSummary{
			TotalSize:    ent.Size,
			DeepComputed: true,
		}, nil
	}

	if !deep {
		children, lErr := v.List(ctx, cleanP)
		if lErr != nil {
			return DirStatSummary{}, lErr
		}
		var sum DirStatSummary
		sum.ItemCount = len(children)
		for _, ch := range children {
			if ch.IsDir {
				sum.FolderCount++
			} else {
				sum.FileCount++
				sum.TotalSize += ch.Size
			}
		}
		sum.DeepComputed = false
		return sum, nil
	}

	type walkNode struct {
		path  string
		depth int
	}
	queue := []walkNode{{path: cleanP, depth: 0}}
	visited := make(map[string]struct{})
	var sum DirStatSummary
	complete := true

	for len(queue) > 0 {
		if ctx.Err() != nil {
			return sum, errs.Wrap(errs.ErrCanceled, "vfs", "stat_summary", ctx.Err())
		}
		cur := queue[0]
		queue = queue[1:]

		if _, ok := visited[cur.path]; ok {
			continue
		}
		visited[cur.path] = struct{}{}

		listCtx, cancel := context.WithTimeout(ctx, defaultFileOpListTimeout)
		children, lErr := v.List(listCtx, cur.path)
		cancel()
		if lErr != nil {
			return sum, lErr
		}

		for _, ch := range children {
			sum.ItemCount++
			if ch.IsDir {
				sum.FolderCount++
				if cur.depth+1 < maxStatDeepDepth && sum.ItemCount < maxStatDeepEntries {
					queue = append(queue, walkNode{path: ch.Path, depth: cur.depth + 1})
				} else {
					complete = false
				}
			} else {
				sum.FileCount++
				sum.TotalSize += ch.Size
			}
			if sum.ItemCount >= maxStatDeepEntries {
				complete = false
				break
			}
		}
		if sum.ItemCount >= maxStatDeepEntries {
			break
		}
	}

	sum.DeepComputed = complete
	return sum, nil
}
