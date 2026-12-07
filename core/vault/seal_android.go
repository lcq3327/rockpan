//go:build android

package vault

// NewPlatformSealer 在 Android 平台返回绑定到 AndroidKeyStore（TEE/StrongBox）硬件密钥桥的封装器。
func NewPlatformSealer() PlatformSealer {
	return NewAndroidKeystoreSealer()
}
