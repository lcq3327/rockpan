//go:build !windows

package vault

import "errors"

type unsupportedSealer struct{}

// NewPlatformSealer 在非 Windows 平台返回明确待实现的占位器（Linux libsecret / Android Keystore 在后续对应切片落地）。
func NewPlatformSealer() PlatformSealer {
	return unsupportedSealer{}
}

func (unsupportedSealer) Seal(_ []byte) ([]byte, error) {
	return nil, errors.New("当前平台尚未实现原生密钥封装器（请在切片 3/4 接入 libsecret 或 Android Keystore）")
}

func (unsupportedSealer) Unseal(_ []byte) ([]byte, error) {
	return nil, errors.New("当前平台尚未实现原生密钥解封器")
}
