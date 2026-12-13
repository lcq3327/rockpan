package driver

import (
	"context"
	"errors"
	stdpath "path"
	"strings"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
	"github.com/lcq3327/rockpan/core/errs"
)

// Capabilities 描述单个网盘驱动实例在运行期的原生读写与行为限制，用于 VFS 操作适配与前端权限反馈。
type Capabilities struct {
	CanMkdir          bool
	CanCreateFile     bool
	CanRename         bool
	CanMove           bool
	CanNativeCopy     bool
	CanDelete         bool
	CanUpload         bool
	NoOverwriteUpload bool
	NoZeroByteUpload  bool
	ReadOnlyReason    string
}

// CapabilityReporter 允许驱动或包装器动态报告其真实底层能力。
type CapabilityReporter interface {
	Capabilities() Capabilities
}

var (
	_ Copier             = (*managedDriver)(nil)
	_ CapabilityReporter = (*managedDriver)(nil)
)

// Copy 调用上游驱动原生 Copy/CopyResult 实现同盘服务端快速复制（D-021），由 guard.Runner 统一保护。
func (d *managedDriver) Copy(ctx context.Context, srcPath, dstDirPath string) error {
	cleanSrc := cleanRelPath(srcPath)
	cleanDst := cleanRelPath(dstDirPath)
	if d == nil || d.raw == nil {
		return errs.Wrap(errs.ErrNotSupported, "", "copy", nil)
	}
	if cleanSrc == "/" {
		return errs.WrapWithDetail(errs.ErrPermission, d.drvName, "copy", "copy_root_forbidden", "不能直接复制根目录", nil)
	}
	if cleanDst == cleanSrc || strings.HasPrefix(cleanDst, cleanSrc+"/") {
		return errs.WrapWithDetail(errs.ErrNotSupported, d.drvName, "copy", "copy_into_self", "不能将文件夹复制到其自身或子目录内", nil)
	}

	return d.runner.DoMeta(ctx, "copy", cleanSrc, func(callCtx context.Context) error {
		rCtx := WithAccountRoute(callCtx, d.route)
		srcObj, err := d.resolveObjUnlocked(rCtx, cleanSrc)
		if err != nil {
			return err
		}
		dstObj, err := d.resolveObjUnlocked(rCtx, cleanDst)
		if err != nil {
			return err
		}
		if !dstObj.IsDir() {
			return errs.Wrap(errs.ErrNotDir, d.drvName, "copy", nil)
		}

		switch cp := d.raw.(type) {
		case rockpanfacade.CopyResult:
			created, copyErr := cp.Copy(rCtx, srcObj, dstObj)
			if copyErr != nil {
				return mapDriverErr(d.drvName, "copy", d.spec, copyErr)
			}
			d.invalidatePrefix(cleanDst)
			if created != nil {
				p := stdpath.Join(cleanDst, srcObj.GetName())
				d.putCachedObj(p, ensureObjPath(created, p))
			}
			return nil
		case rockpanfacade.Copy:
			if copyErr := cp.Copy(rCtx, srcObj, dstObj); copyErr != nil {
				return mapDriverErr(d.drvName, "copy", d.spec, copyErr)
			}
			d.invalidatePrefix(cleanDst)
			return nil
		default:
			return errs.Wrap(errs.ErrNotSupported, d.drvName, "copy", nil)
		}
	})
}

// Capabilities 基于上游驱动元信息与能力接口实时推导支持情况。
func (d *managedDriver) Capabilities() Capabilities {
	if d == nil || d.raw == nil {
		return Capabilities{ReadOnlyReason: "驱动尚未初始化"}
	}
	cfg := d.raw.Config()
	noUpload := cfg.NoUpload || cfg.OnlyIndices

	_, hasMkdir := d.raw.(rockpanfacade.Mkdir)
	_, hasMkdirRes := d.raw.(rockpanfacade.MkdirResult)
	_, hasRename := d.raw.(rockpanfacade.Rename)
	_, hasRenameRes := d.raw.(rockpanfacade.RenameResult)
	_, hasMove := d.raw.(rockpanfacade.Move)
	_, hasMoveRes := d.raw.(rockpanfacade.MoveResult)
	_, hasCopy := d.raw.(rockpanfacade.Copy)
	_, hasCopyRes := d.raw.(rockpanfacade.CopyResult)
	_, hasRemove := d.raw.(rockpanfacade.Remove)
	_, hasPut := d.raw.(rockpanfacade.Put)
	_, hasPutRes := d.raw.(rockpanfacade.PutResult)

	canUpload := !noUpload && (hasPut || hasPutRes)
	caps := Capabilities{
		CanMkdir:          !noUpload && (hasMkdir || hasMkdirRes),
		CanCreateFile:     canUpload,
		CanRename:         !noUpload && (hasRename || hasRenameRes),
		CanMove:           !noUpload && (hasMove || hasMoveRes),
		CanNativeCopy:     !noUpload && (hasCopy || hasCopyRes) && !isNativeCopyUnsupportedDriver(d.drvName),
		CanDelete:         !noUpload && hasRemove,
		CanUpload:         canUpload,
		NoOverwriteUpload: cfg.NoOverwriteUpload || DriverNoOverwriteUpload(d.drvName),
		NoZeroByteUpload:  DriverDisallowsZeroByteUpload(d.drvName),
	}
	if !caps.CanMkdir && !caps.CanCreateFile && !caps.CanRename && !caps.CanMove && !caps.CanDelete && !caps.CanUpload {
		caps.ReadOnlyReason = "当前网盘驱动配置为只读，不支持写入、重命名或删除"
	}
	return caps
}

// TryNativeCopy 尝试通过 driver.Copier 执行同盘服务端原生复制。
// 当驱动未实现 Copier 或明确返回 ErrNotSupported 时返回 used=false, err=nil，供 VFS 无缝降级流式复制。
func TryNativeCopy(ctx context.Context, drv FSDriver, srcPath, dstDirPath string) (used bool, err error) {
	if drv == nil {
		return false, nil
	}
	cp, ok := drv.(Copier)
	if !ok {
		return false, nil
	}
	err = cp.Copy(ctx, srcPath, dstDirPath)
	if err == nil {
		return true, nil
	}
	var re *errs.RockError
	if errors.As(err, &re) && re.Code == "copy_into_self" {
		return true, err
	}
	if errors.Is(err, errs.ErrNotSupported) || rockpanfacade.IsNotSupportError(err) || rockpanfacade.IsNotImplementError(err) {
		return false, nil
	}
	return true, err
}

// DriverNoOverwriteUpload 判断该网盘是否不支持同名文件覆盖上传（需在 overwrite 策略下先删后写）。
func DriverNoOverwriteUpload(driverName string) bool {
	switch strings.ToLower(strings.TrimSpace(driverName)) {
	case "aliyundriveopen", "wopan", "quark", "uc", "189cloudpc":
		return true
	default:
		return false
	}
}

// DriverDisallowsZeroByteUpload 判断该网盘官方接口是否拒绝直接上传 0 字节文件（如百度网盘）。
func DriverDisallowsZeroByteUpload(driverName string) bool {
	return strings.EqualFold(strings.TrimSpace(driverName), "baidunetdisk")
}

func isNativeCopyUnsupportedDriver(driverName string) bool {
	switch strings.ToLower(strings.TrimSpace(driverName)) {
	case "googledrive", "quark", "uc":
		return true
	default:
		return false
	}
}

func isReadOnlyShareOrArchiveDriver(driverName string) bool {
	low := strings.ToLower(strings.TrimSpace(driverName))
	if low == "" {
		return false
	}
	if strings.HasSuffix(low, "share") {
		return true
	}
	switch low {
	case "quarktv", "uctv", "googlephoto", "aliyundriveshare":
		return true
	default:
		return false
	}
}

// DefaultCapabilities 按驱动名返回静态能力基线，供未激活内存驱动实例时同步检查与权限展示。
func DefaultCapabilities(driverName string) Capabilities {
	if isReadOnlyShareOrArchiveDriver(driverName) {
		return Capabilities{
			ReadOnlyReason: "当前网盘或分享源为只读模式，不支持新建、重命名、移动或删除",
		}
	}
	return Capabilities{
		CanMkdir:          true,
		CanCreateFile:     true,
		CanRename:         true,
		CanMove:           true,
		CanNativeCopy:     !isNativeCopyUnsupportedDriver(driverName),
		CanDelete:         true,
		CanUpload:         true,
		NoOverwriteUpload: DriverNoOverwriteUpload(driverName),
		NoZeroByteUpload:  DriverDisallowsZeroByteUpload(driverName),
	}
}

// InspectCapabilities 综合运行态 FSDriver 实例与驱动静态基线返回精准能力模型。
func InspectCapabilities(drv FSDriver, driverName string) Capabilities {
	if drv != nil {
		if rep, ok := drv.(CapabilityReporter); ok {
			return rep.Capabilities()
		}
		if strings.TrimSpace(driverName) == "" {
			driverName = drv.DriverName()
		}
	}
	return DefaultCapabilities(driverName)
}
