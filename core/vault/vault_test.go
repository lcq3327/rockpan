package vault

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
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

func TestPlatformNativeSealerOnLinuxHeadless(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("仅在 Linux 环境运行 0600 密钥文件与 machine-id 绑定封装器测试")
	}

	tmpDir := t.TempDir()
	keyPath := filepath.Join(tmpDir, "vault.key")
	machPath := filepath.Join(tmpDir, "machine-id")
	if err := os.WriteFile(machPath, []byte("0123456789abcdef0123456789abcdef\n"), 0o644); err != nil {
		t.Fatalf("写入测试 machine-id 失败: %v", err)
	}

	t.Setenv("ROCKPAN_VAULT_KEY_FILE", keyPath)
	t.Setenv("ROCKPAN_MACHINE_ID_FILE", machPath)
	t.Setenv("ROCKPAN_BIND_MACHINE_ID", "0")

	// 1. 纯 0600 密钥文件模式（兼容无状态 Docker / NAS）。
	v1 := New(nil)
	env1, err := v1.InitNew("")
	if err != nil {
		t.Fatalf("Linux 无主密码初始化失败: %v", err)
	}
	st, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("期望生成 vault.key: %v", err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("vault.key 权限必须为 0600，实际: %o", st.Mode().Perm())
	}

	// 人为放宽权限到 0644，验证 Unseal 时会自动收紧回 0600。
	if err := os.Chmod(keyPath, 0o644); err != nil {
		t.Fatalf("chmod 0644 失败: %v", err)
	}
	v1Reload := New(nil)
	if err := v1Reload.Unlock(env1, ""); err != nil {
		t.Fatalf("Linux 密钥文件解封失败: %v", err)
	}
	stAfter, _ := os.Stat(keyPath)
	if stAfter.Mode().Perm() != 0o600 {
		t.Fatalf("期望自动收紧回 0600，实际: %o", stAfter.Mode().Perm())
	}

	// 2. 开启 machine-id 绑定 + 主密码双因子模式。
	t.Setenv("ROCKPAN_BIND_MACHINE_ID", "1")
	v2 := New(nil)
	env2, err := v2.InitNew("Headless-NAS-Strong-2026!")
	if err != nil {
		t.Fatalf("Linux machine-id 双因子初始化失败: %v", err)
	}
	v2Reload := New(nil)
	if err := v2Reload.Unlock(env2, "Headless-NAS-Strong-2026!"); err != nil {
		t.Fatalf("Linux machine-id 双因子解锁失败: %v", err)
	}

	// 更换宿主机 machine-id 后必须拒绝解封。
	if err := os.WriteFile(machPath, []byte("fedcba9876543210fedcba9876543210\n"), 0o644); err != nil {
		t.Fatalf("改写 machine-id 失败: %v", err)
	}
	v2WrongHost := New(nil)
	if err := v2WrongHost.Unlock(env2, "Headless-NAS-Strong-2026!"); !errors.Is(err, ErrWrongMasterPassword) {
		t.Fatalf("machine-id 变更后必须返回 ErrWrongMasterPassword，实际: %v", err)
	}
}

func TestVaultEnvelopeTamperAndModeMismatch(t *testing.T) {
	sealer, err := NewMemorySealer()
	if err != nil {
		t.Fatalf("NewMemorySealer 失败: %v", err)
	}

	// 无主密码信封传入非空密码必须拒绝。
	vNoPwd := New(sealer)
	envNoPwd, err := vNoPwd.InitNew("")
	if err != nil {
		t.Fatalf("InitNew 空密码失败: %v", err)
	}
	if err := New(sealer).Unlock(envNoPwd, "unexpected-password"); !errors.Is(err, ErrWrongMasterPassword) {
		t.Fatalf("无主密码信封传入非空密码应返回 ErrWrongMasterPassword，实际: %v", err)
	}

	// 篡改 WrappedDEK 任意字节必须拒绝解封。
	tampered := envNoPwd
	tampered.WrappedDEK = append([]byte(nil), envNoPwd.WrappedDEK...)
	tampered.WrappedDEK[len(tampered.WrappedDEK)-1] ^= 0xff
	if err := New(sealer).Unlock(tampered, ""); !errors.Is(err, ErrWrongMasterPassword) {
		t.Fatalf("篡改密文后应返回 ErrWrongMasterPassword，实际: %v", err)
	}
}

func TestAndroidKeystoreSealerBridgeAndWipe(t *testing.T) {
	ClearAndroidHardwareKEK()
	t.Cleanup(ClearAndroidHardwareKEK)

	sealer := NewAndroidKeystoreSealer()
	// 1. 未注入 AndroidKeyStore 根密钥时绝不允许降级裸奔。
	if IsAndroidKeystoreReady() {
		t.Fatalf("初始状态不应标记为就绪")
	}
	if _, err := New(sealer).InitNew(""); err == nil {
		t.Fatalf("未注入 Keystore 硬件密钥时 InitNew 必须拒绝")
	}

	// 2. 过短种子必须拒绝。
	if err := SetAndroidHardwareKEK([]byte("short-seed")); err == nil {
		t.Fatalf("不足 32 字节的根种子应被拒绝")
	}

	// 3. 注入模拟 AndroidKeyStore 解封出的 32B 硬件密钥，测试无主密码与主密码双因子往返。
	hwSeed := bytes.Repeat([]byte{0x5a}, 32)
	if err := SetAndroidHardwareKEK(hwSeed); err != nil {
		t.Fatalf("SetAndroidHardwareKEK 失败: %v", err)
	}
	if !IsAndroidKeystoreReady() {
		t.Fatalf("注入后 IsAndroidKeystoreReady 应为 true")
	}

	v1 := New(sealer)
	env, err := v1.InitNew("Android-DualFactor-2026!")
	if err != nil {
		t.Fatalf("Android Keystore 双因子 InitNew 失败: %v", err)
	}
	credPlain := []byte(`{"cookie":"__pus=abc; __puus=xyz"}`)
	cBlob, nonce, err := v1.SealCredential("acc-quark-android", credPlain)
	if err != nil {
		t.Fatalf("SealCredential 失败: %v", err)
	}

	vReload := New(sealer)
	if err := vReload.Unlock(env, "Android-DualFactor-2026!"); err != nil {
		t.Fatalf("Android Keystore 双因子 Unlock 失败: %v", err)
	}
	got, err := vReload.OpenCredential("acc-quark-android", cBlob, nonce)
	if err != nil || !bytes.Equal(got, credPlain) {
		t.Fatalf("解密账号凭据不匹配: err=%v", err)
	}

	// 4. 更换硬件根密钥（模拟将数据库拖到另一台安卓设备）后，即使主密码正确也必须拒绝解封！
	otherDeviceSeed := bytes.Repeat([]byte{0xa5}, 32)
	_ = SetAndroidHardwareKEK(otherDeviceSeed)
	if err := New(sealer).Unlock(env, "Android-DualFactor-2026!"); !errors.Is(err, ErrWrongMasterPassword) {
		t.Fatalf("跨设备硬件密钥不匹配必须拒绝解封，实际: %v", err)
	}

	// 5. ClearAndroidHardwareKEK 后立即擦除并回到拒绝态。
	ClearAndroidHardwareKEK()
	if IsAndroidKeystoreReady() {
		t.Fatalf("ClearAndroidHardwareKEK 后应回到未就绪态")
	}
}
