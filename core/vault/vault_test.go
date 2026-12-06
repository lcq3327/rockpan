package vault

import (
	"bytes"
	"errors"
	"runtime"
	"testing"
)

func TestVaultMasterPasswordAndAadBinding(t *testing.T) {
	sealer, err := NewMemorySealer()
	if err != nil {
		t.Fatalf("NewMemorySealer 失败: %v", err)
	}

	v1 := New(sealer)
	env, err := v1.InitNew("Correct-Horse-Battery-Staple!")
	if err != nil {
		t.Fatalf("InitNew 失败: %v", err)
	}
	if !env.HasMasterPwd || !v1.IsUnlocked() {
		t.Fatalf("期望初始化后处于主密码已解锁状态")
	}

	rawCred := []byte(`{"refresh_token":"rt_secret_1234567890","client_id":"cid"}`)
	cipherBlob, nonce, err := v1.SealCredential("acc-baidu-01", rawCred)
	if err != nil {
		t.Fatalf("SealCredential 失败: %v", err)
	}
	if bytes.Contains(cipherBlob, []byte("rt_secret")) {
		t.Fatalf("密文中不应出现任何明文片段")
	}

	// 1. 正常重启后使用正确主密码解锁并还原凭据。
	v2 := New(sealer)
	if err := v2.Unlock(env, "Correct-Horse-Battery-Staple!"); err != nil {
		t.Fatalf("正确密码 Unlock 失败: %v", err)
	}
	gotPlain, err := v2.OpenCredential("acc-baidu-01", cipherBlob, nonce)
	if err != nil {
		t.Fatalf("OpenCredential 失败: %v", err)
	}
	if !bytes.Equal(gotPlain, rawCred) {
		t.Fatalf("解密结果不匹配: got %s", string(gotPlain))
	}

	// 2. 错误主密码必须拒绝解锁。
	vWrong := New(sealer)
	if err := vWrong.Unlock(env, "Wrong-Password"); !errors.Is(err, ErrWrongMasterPassword) {
		t.Fatalf("错误主密码应返回 ErrWrongMasterPassword，实际: %v", err)
	}

	// 3. 把账号 A 的密文 + Nonce 挪用到账号 B 必须因 AAD 校验失败而拒绝解密！
	if _, err := v2.OpenCredential("acc-other-99", cipherBlob, nonce); !errors.Is(err, ErrCredentialDecrypt) {
		t.Fatalf("跨账号密文挪用必须返回 ErrCredentialDecrypt，实际: %v", err)
	}

	// 4. 修改主密码后无需重加密已有凭据，新密码解锁仍能正常读取旧凭据密文。
	newEnv, err := v2.ChangeMasterPassword(env, "Correct-Horse-Battery-Staple!", "New-Strong-Pass-2026!")
	if err != nil {
		t.Fatalf("ChangeMasterPassword 失败: %v", err)
	}
	v3 := New(sealer)
	if err := v3.Unlock(newEnv, "New-Strong-Pass-2026!"); err != nil {
		t.Fatalf("新主密码解锁失败: %v", err)
	}
	gotAfterRotate, err := v3.OpenCredential("acc-baidu-01", cipherBlob, nonce)
	if err != nil || !bytes.Equal(gotAfterRotate, rawCred) {
		t.Fatalf("改密后读取原账号凭据失败: %v", err)
	}

	// 5. Lock 后拒绝任何加解密调用。
	v3.Lock()
	if _, err := v3.OpenCredential("acc-baidu-01", cipherBlob, nonce); !errors.Is(err, ErrVaultLocked) {
		t.Fatalf("Lock 后应返回 ErrVaultLocked，实际: %v", err)
	}
}

func TestPlatformNativeSealerOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("仅在 Windows 本机验证原生 DPAPI 封装往返")
	}
	v := New(nil) // 使用默认 Windows DPAPI Sealer
	env, err := v.InitNew("")
	if err != nil {
		t.Fatalf("无主密码 DPAPI InitNew 失败: %v", err)
	}
	if env.HasMasterPwd {
		t.Fatalf("空密码初始化时 HasMasterPwd 应为 false")
	}

	secret := []byte(`{"authorization":"Basic dXNlcjpwYXNz"}`)
	c, n, err := v.SealCredential("acc-139-01", secret)
	if err != nil {
		t.Fatalf("DPAPI Vault SealCredential 失败: %v", err)
	}

	vReload := New(nil)
	if err := vReload.Unlock(env, ""); err != nil {
		t.Fatalf("DPAPI Vault Unlock 失败: %v", err)
	}
	plain, err := vReload.OpenCredential("acc-139-01", c, n)
	if err != nil || !bytes.Equal(plain, secret) {
		t.Fatalf("DPAPI Vault OpenCredential 失败: %v", err)
	}
}
