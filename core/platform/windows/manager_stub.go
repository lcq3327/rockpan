//go:build !windows

package windows

import "github.com/lcq3327/rockpan/core/platform"

// New 在非 Windows 平台返回通用占位实现以便跨平台编译通过。
func New() platform.Platform {
	return platform.NewDefault()
}
