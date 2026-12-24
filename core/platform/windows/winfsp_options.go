//go:build windows

package windows

import (
	"github.com/lcq3327/rockpan/core/platform"
)

// buildWinFspMountOptions 构造 WinFsp FUSE 挂载参数，确保 volname 经 UTF-8 还原、
// 英文逗号全角转义及 32 UTF-16 码元完整字符边界截断，避免选项拆分或代理对截断乱码。
func buildWinFspMountOptions(req platform.MountRequest) []string {
	volName := platform.FormatWinFspVolumeLabel(req.VolumeName, platform.DefaultFallbackVolumeName)
	opts := []string{
		"-o", "uid=-1,gid=-1",
		"-o", "volname=" + volName,
		"--FileSystemName=RockPan",
	}
	if req.ReadOnly {
		opts = append(opts, "-o", "ro")
	}
	return opts
}
