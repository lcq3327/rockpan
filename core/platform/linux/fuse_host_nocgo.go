//go:build !linux || !cgo || !fuse

package linux

import (
	"context"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/platform"
)

func nativeFUSESupported() bool {
	return false
}

func startFUSEMount(_ context.Context, _ *Manager, _ string, _ platform.MountRequest) (func() error, error) {
	return nil, errs.WrapWithDetail(
		errs.ErrNotSupported,
		"linux",
		"mount_fuse",
		"cgo_fuse_not_enabled",
		"当前二进制为纯静态构建（CGO_ENABLED=0 或未开启 -tags fuse），请直接连接内置鉴权 WebDAV 网关（127.0.0.1:8730），或使用 CGO_ENABLED=1 go build -tags fuse 编译原生 FUSE 版本",
		nil,
	)
}
