//go:build windows

package vault

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var dpapiEntropy = []byte("rockpan:windows:dpapi:v1")

type dpapiSealer struct{}

// NewPlatformSealer 返回绑定当前 Windows 登录用户会话的 DPAPI 密钥封装器（无需管理员权限，无需 cgo）。
func NewPlatformSealer() PlatformSealer {
	return dpapiSealer{}
}

func makeDataBlob(b []byte) windows.DataBlob {
	if len(b) == 0 {
		return windows.DataBlob{}
	}
	return windows.DataBlob{
		Size: uint32(len(b)),
		Data: &b[0],
	}
}

func (dpapiSealer) Seal(plaintext []byte) ([]byte, error) {
	if len(plaintext) == 0 {
		return nil, errors.New("dpapi: 待封装明文不能为空")
	}
	inBlob := makeDataBlob(plaintext)
	entBlob := makeDataBlob(dpapiEntropy)
	var outBlob windows.DataBlob

	err := windows.CryptProtectData(
		&inBlob,
		nil,
		&entBlob,
		0,
		nil,
		windows.CRYPTPROTECT_UI_FORBIDDEN,
		&outBlob,
	)
	if err != nil {
		return nil, fmt.Errorf("dpapi CryptProtectData 失败: %w", err)
	}
	defer func() {
		if outBlob.Data != nil {
			_, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))
		}
	}()

	src := unsafe.Slice(outBlob.Data, outBlob.Size)
	out := make([]byte, len(src))
	copy(out, src)
	return out, nil
}

func (dpapiSealer) Unseal(ciphertext []byte) ([]byte, error) {
	if len(ciphertext) == 0 {
		return nil, errors.New("dpapi: 待解封密文不能为空")
	}
	inBlob := makeDataBlob(ciphertext)
	entBlob := makeDataBlob(dpapiEntropy)
	var outBlob windows.DataBlob

	err := windows.CryptUnprotectData(
		&inBlob,
		nil,
		&entBlob,
		0,
		nil,
		windows.CRYPTPROTECT_UI_FORBIDDEN,
		&outBlob,
	)
	if err != nil {
		return nil, fmt.Errorf("dpapi CryptUnprotectData 失败: %w", err)
	}
	defer func() {
		if outBlob.Data != nil {
			// 先清零系统分配的明文缓冲再释放句柄。
			clear(unsafe.Slice(outBlob.Data, outBlob.Size))
			_, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))
		}
	}()

	src := unsafe.Slice(outBlob.Data, outBlob.Size)
	out := make([]byte, len(src))
	copy(out, src)
	return out, nil
}
