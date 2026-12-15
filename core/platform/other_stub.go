//go:build !windows

package platform

import (
	"context"
	"runtime"

	"github.com/lcq3327/rockpan/core/errs"
)

func init() {
	RegisterDefaultFactory(func() Platform {
		return &stubPlatform{}
	})
}

type stubPlatform struct{}

func (s *stubPlatform) PreflightCheck(_ context.Context) (PreflightReport, error) {
	return PreflightReport{
		OS:      runtime.GOOS,
		Ready:   false,
		Backend: "stub",
	}, nil
}

func (s *stubPlatform) AvailableDriveLetters() ([]string, error) {
	return nil, nil
}

func (s *stubPlatform) Mount(_ context.Context, _ MountRequest) (ActiveMount, error) {
	return ActiveMount{}, errs.WrapWithDetail(errs.ErrNotSupported, "platform", "mount", "os_stub", "非 Windows 端挂载将在对应平台切片卡中实现", nil)
}

func (s *stubPlatform) Unmount(_ context.Context, _ string) error {
	return nil
}

func (s *stubPlatform) UnmountAll(_ context.Context) error {
	return nil
}

func (s *stubPlatform) ListActiveMounts() []ActiveMount {
	return nil
}
