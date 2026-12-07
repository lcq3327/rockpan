//go:build !windows && !linux && !android

package vault

import "errors"

type unsupportedSealer struct{}

// NewPlatformSealer 在尚未接入原生封装器的平台（如 Android，将在切片 3 接入 Android Keystore）返回明确占位提示。
func NewPlatformSealer() PlatformSealer {
	return unsupportedSealer{}
}

func (unsupportedSealer) Seal(_ []byte) ([]byte, error) {
	return nil, errors.New("当前平台尚未实现原生密钥封装器（请在切片 3 接入 Android Keystore）")
}

func (unsupportedSealer) Unseal(_ []byte) ([]byte, error) {
	return nil, errors.New("当前平台尚未实现原生密钥解封器")
}
