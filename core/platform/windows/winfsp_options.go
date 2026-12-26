//go:build windows

package windows

import (
	"fmt"

	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/vfs"
)

func winFspCacheTimeoutsForProfile(profile string) (attrSec, entrySec, negSec int) {
	norm, _ := vfs.NormalizeProfile(profile)
	switch norm {
	case vfs.ProfileTransfer:
		return 0, 0, 0
	case vfs.ProfileObsidian:
		return 2, 2, 1
	case vfs.ProfileBackup, vfs.ProfileDocs:
		return 10, 10, 2
	default: // stream
		return 5, 5, 2
	}
}

// buildWinFspMountOptions 构造 WinFsp FUSE 挂载参数，确保 volname 经 UTF-8 还原、
// 英文逗号全角转义及 32 UTF-16 码元完整字符边界截断，并按挂载场景档调优内核属性缓存 TTL。
func buildWinFspMountOptions(req platform.MountRequest) []string {
	volName := platform.FormatWinFspVolumeLabel(req.VolumeName, platform.DefaultFallbackVolumeName)
	profile := vfs.ProfileStream
	if req.VFS != nil && req.VFSPath != "" {
		if binding, _, err := req.VFS.Resolve(req.VFSPath); err == nil && binding.Mount.Profile != "" {
			profile = binding.Mount.Profile
		}
	}
	attrSec, entrySec, negSec := winFspCacheTimeoutsForProfile(profile)
	opts := []string{
		"-o", "uid=-1,gid=-1",
		"-o", "volname=" + volName,
		"-o", fmt.Sprintf("attr_timeout=%d,entry_timeout=%d,negative_timeout=%d", attrSec, entrySec, negSec),
		"--FileSystemName=RockPan",
	}
	if req.ReadOnly {
		opts = append(opts, "-o", "ro")
	}
	return opts
}
