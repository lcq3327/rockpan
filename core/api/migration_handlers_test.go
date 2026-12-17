package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/gdrive"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

func newTestDeviceServer(t *testing.T, sealer vault.PlatformSealer, masterPwd string) (*Server, *store.Store, *vault.Vault) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "rockpan.db"))
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	vlt := vault.New(sealer)
	env, err := vlt.InitNew(masterPwd)
	if err != nil {
		t.Fatalf("InitNew failed: %v", err)
	}
	if err := st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	}); err != nil {
		t.Fatalf("SaveVaultMeta failed: %v", err)
	}

	vfsInst := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	xfEng := xfer.NewEngine(xfer.Config{Store: st, VFS: vfsInst})
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vlt,
		VFS:        vfsInst,
		Xfer:       xfEng,
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	return srv, st, vlt
}

func TestMigrationCrossDeviceFiveDomainsExportAndImportClosure(t *testing.T) {
	lightKDF := vault.KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	prevKDF := migrationTestKDF
	migrationTestKDF = &lightKDF
	defer func() { migrationTestKDF = prevKDF }()

	ctx := context.Background()
	sealerA, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	sealerB, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}

	// 设备 A 初始化并写入全部 5 类 Vault 域及运行偏好
	srvA, stA, vltA := newTestDeviceServer(t, sealerA, "DeviceA-Master-Secret!")

	// 域 1: account
	accCredPlain := []byte(`{"refresh_token":"device_a_secret_oauth_rt_999"}`)
	accCipherA, accNonceA, err := vltA.SealCredential("acc-baidu", accCredPlain)
	if err != nil {
		t.Fatal(err)
	}
	if err := stA.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-baidu",
		Driver:        "BaiduNetdisk",
		Label:         "工作盘",
		Proxy:         "http://127.0.0.1:7890",
		PrimaryDriver: "BaiduNetdisk",
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-baidu",
		Cipher:    accCipherA,
		Nonce:     accNonceA,
	}); err != nil {
		t.Fatal(err)
	}

	// 挂载与域 2: crypt:<mountID>
	mnt := store.Mount{
		ID:        "mnt-baidu",
		AccountID: "acc-baidu",
		VFSPath:   "/work",
		Profile:   vfs.ProfileDocs,
		AutoMount: true,
		LinkMode:  "auto",
	}
	if err := stA.SaveMount(ctx, mnt); err != nil {
		t.Fatal(err)
	}
	cryptPassPlain := []byte("VaultScopePassphrase88")
	cryptCipherA, cryptNonceA, err := vltA.SealCredential("crypt:mnt-baidu", cryptPassPlain)
	if err != nil {
		t.Fatal(err)
	}
	cryptEnvRaw, _ := json.Marshal(cryptMountEnvelope{
		Enabled:      true,
		EncryptNames: true,
		ScopePrefix:  "/私密保险箱",
		SaltB64:      base64.RawStdEncoding.EncodeToString([]byte("0123456789abcdef")),
		CipherB64:    base64.RawStdEncoding.EncodeToString(cryptCipherA),
		NonceB64:     base64.RawStdEncoding.EncodeToString(cryptNonceA),
	})
	if err := stA.SetPref(ctx, prefCryptMountPrefix+"mnt-baidu", string(cryptEnvRaw)); err != nil {
		t.Fatal(err)
	}

	// 域 3: external:rpc_auth
	rpcSecretPlain := []byte("motrix_rpc_token_xyz")
	rpcCipherA, rpcNonceA, err := vltA.SealCredential(vaultExternalRPCAAD, rpcSecretPlain)
	if err != nil {
		t.Fatal(err)
	}
	extEnvRaw, _ := json.Marshal(externalBridgeEnvelope{
		RPCEndpoint:     "http://127.0.0.1:16800/jsonrpc",
		DefaultDir:      `D:\Downloads\RockPan`,
		SecretCipherB64: base64.RawStdEncoding.EncodeToString(rpcCipherA),
		SecretNonceB64:  base64.RawStdEncoding.EncodeToString(rpcNonceA),
	})
	if err := stA.SetPref(ctx, prefExternalBridgeSettings, string(extEnvRaw)); err != nil {
		t.Fatal(err)
	}

	// 域 4: gateway:lan
	lanPassPlain := []byte("LanShareStrongPassword_2026")
	lanCipherA, lanNonceA, err := vltA.SealCredential(lanGatewayCredAAD, lanPassPlain)
	if err != nil {
		t.Fatal(err)
	}
	lanEnvRaw, _ := json.Marshal(lanGatewayPref{
		Enabled:   false,
		BindIP:    "192.168.10.20",
		Port:      8730,
		BasicUser: "rockpan",
		CipherB64: base64.StdEncoding.EncodeToString(lanCipherA),
		NonceB64:  base64.StdEncoding.EncodeToString(lanNonceA),
	})
	if err := stA.SetPref(ctx, prefGatewayLANState, string(lanEnvRaw)); err != nil {
		t.Fatal(err)
	}

	// 域 5: pair:<peerID>
	peerCodePlain := []byte("PeerDesktopToken987654")
	peerCipherA, peerNonceA, err := vltA.SealCredential(pairCredAADPrefix+"peer-home", peerCodePlain)
	if err != nil {
		t.Fatal(err)
	}
	peersRaw, _ := json.Marshal([]PairedPeerRecord{{
		ID:        "peer-home",
		Label:     "书房台式机",
		WebDAVURL: "http://192.168.10.1:8730",
		Username:  "rockpan",
		VFSPath:   "/peer-home",
		ReadOnly:  true,
		CipherB64: base64.StdEncoding.EncodeToString(peerCipherA),
		NonceB64:  base64.StdEncoding.EncodeToString(peerNonceA),
	}})
	if err := stA.SetPref(ctx, prefMobilePairedPeers, string(peersRaw)); err != nil {
		t.Fatal(err)
	}

	// 备份规则 + 限速/仅 Wi-Fi 策略
	if err := stA.SaveBackupJob(ctx, store.BackupJob{
		ID:           "job-daily",
		AccountID:    "acc-baidu",
		Label:        "文档每日备份",
		LocalDir:     `D:\Docs`,
		RemoteVFSDir: "/work/Backup",
		Enabled:      true,
		ScheduleCron: "0 2 * * *",
		DeletePolicy: store.BackupDeleteMirror,
		VerifyHash:   true,
		WifiOnly:     true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := srvA.cfg.Xfer.SetGlobalRateLimits(ctx, 512*1024, 2*1024*1024); err != nil {
		t.Fatal(err)
	}
	if err := srvA.cfg.Xfer.SetWifiOnly(ctx, true); err != nil {
		t.Fatal(err)
	}

	// 导出弱口令必须被 400 拒绝
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/migration/export", bytes.NewBufferString(`{"passphrase":"too-short"}`))
	srvA.routeAPI(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for short export passphrase, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 正确强口令导出 .rpbak
	migPass := "MigrateBundle2026!#Strong"
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/migration/export", bytes.NewBufferString(`{"passphrase":"`+migPass+`"}`))
	srvA.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("export failed: %d body=%s", rec.Code, rec.Body.String())
	}
	disp := rec.Header().Get("Content-Disposition")
	if !strings.Contains(disp, ".rpbak") {
		t.Fatalf("expected .rpbak filename in Content-Disposition, got %q", disp)
	}
	rpbakBytes := rec.Body.Bytes()
	if !bytes.HasPrefix(rpbakBytes, []byte(vault.MigrationMagic)) {
		t.Fatalf("expected RPBAK001 header")
	}
	if bytes.Contains(rpbakBytes, []byte("device_a_secret_oauth_rt_999")) ||
		bytes.Contains(rpbakBytes, []byte("VaultScopePassphrase88")) ||
		bytes.Contains(rpbakBytes, []byte("motrix_rpc_token_xyz")) ||
		bytes.Contains(rpbakBytes, []byte(migPass)) {
		t.Fatalf(".rpbak bundle leaked plaintext secret material")
	}

	// 设备 B（全新 MemorySealer 与全新 Vault 主密码）
	srvB, stB, vltB := newTestDeviceServer(t, sealerB, "BrandNewDeviceB-Secret!")

	// 1) 错误口令导入返回 403，且不得污染设备 B 数据库
	var badBody bytes.Buffer
	mw := multipart.NewWriter(&badBody)
	_ = mw.WriteField("passphrase", "WrongPassphrase-12345")
	_ = mw.WriteField("conflict_policy", "overwrite")
	fw, _ := mw.CreateFormFile("file", "rockpan-backup.rpbak")
	_, _ = fw.Write(rpbakBytes)
	_ = mw.Close()

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/migration/import", &badBody)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	srvB.routeAPI(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong passphrase import, got %d body=%s", rec.Code, rec.Body.String())
	}
	if accsB, _ := stB.ListAccounts(ctx); len(accsB) != 0 {
		t.Fatalf("failed import must leave device B store untouched, got %d accounts", len(accsB))
	}

	// 2) 篡改包头 AAD 返回 403，且不写入任何记录
	hLen := int(binary.BigEndian.Uint32(rpbakBytes[len(vault.MigrationMagic) : len(vault.MigrationMagic)+4]))
	var tamperedHdr vault.MigrationHeader
	_ = json.Unmarshal(rpbakBytes[len(vault.MigrationMagic)+4:len(vault.MigrationMagic)+4+hLen], &tamperedHdr)
	tamperedHdr.AccountCnt = 999
	tamperedHdrRaw, _ := json.Marshal(tamperedHdr)
	var tamperedBundle bytes.Buffer
	tamperedBundle.WriteString(vault.MigrationMagic)
	var lb [4]byte
	binary.BigEndian.PutUint32(lb[:], uint32(len(tamperedHdrRaw)))
	tamperedBundle.Write(lb[:])
	tamperedBundle.Write(tamperedHdrRaw)
	tamperedBundle.Write(rpbakBytes[len(vault.MigrationMagic)+4+hLen:])

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/migration/import", bytes.NewBufferString(`{"bundle_b64":"`+base64.StdEncoding.EncodeToString(tamperedBundle.Bytes())+`","passphrase":"`+migPass+`"}`))
	req.Header.Set("Content-Type", "application/json")
	srvB.routeAPI(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for tampered AAD import, got %d body=%s", rec.Code, rec.Body.String())
	}
	if accsB, _ := stB.ListAccounts(ctx); len(accsB) != 0 {
		t.Fatalf("tampered import must leave device B store untouched")
	}

	// 3) 正确口令上传 multipart 导入至设备 B，验证五域重封与配置完整恢复
	var okBody bytes.Buffer
	mwOk := multipart.NewWriter(&okBody)
	_ = mwOk.WriteField("passphrase", migPass)
	_ = mwOk.WriteField("conflict_policy", "overwrite")
	fwOk, _ := mwOk.CreateFormFile("file", "rockpan-backup.rpbak")
	_, _ = fwOk.Write(rpbakBytes)
	_ = mwOk.Close()

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/migration/import", &okBody)
	req.Header.Set("Content-Type", mwOk.FormDataContentType())
	srvB.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid import failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var sum MigrationImportSummaryDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.AccountsRestored != 1 || sum.MountsRestored != 1 || sum.BackupsRestored != 1 || len(sum.VaultDomainsSealed) != 5 {
		t.Fatalf("unexpected migration import summary: %+v", sum)
	}

	// 核验设备 B 全部 5 类 Vault 域均可使用设备 B 自身 Vault 解密还原，且密文已重封装为设备 B 新密文
	credB, err := stB.GetCredential(ctx, "acc-baidu")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(credB.Cipher, accCipherA) {
		t.Fatalf("expected re-sealed ciphertext on device B")
	}
	if plainB, err := vltB.OpenCredential("acc-baidu", credB.Cipher, credB.Nonce); err != nil || !bytes.Equal(plainB, accCredPlain) {
		t.Fatalf("device B account credential decrypt mismatch: plain=%q err=%v", string(plainB), err)
	}

	cEnvB, ok := srvB.loadCryptMountEnvelope(ctx, "mnt-baidu")
	if !ok || !cEnvB.Enabled || cEnvB.ScopePrefix != "/私密保险箱" {
		t.Fatalf("crypt mount envelope missing on device B: %+v", cEnvB)
	}
	cBlobB, _ := base64.RawStdEncoding.DecodeString(cEnvB.CipherB64)
	cNonceB, _ := base64.RawStdEncoding.DecodeString(cEnvB.NonceB64)
	if pCryptB, err := vltB.OpenCredential("crypt:mnt-baidu", cBlobB, cNonceB); err != nil || !bytes.Equal(pCryptB, cryptPassPlain) {
		t.Fatalf("device B crypt secret mismatch: err=%v", err)
	}

	extEnvB, err := srvB.loadExternalBridgeEnvelope(ctx)
	if err != nil || extEnvB.DefaultDir != `D:\Downloads\RockPan` {
		t.Fatalf("external bridge envelope mismatch on device B: %+v err=%v", extEnvB, err)
	}
	if rpcSecretB, err := srvB.unsealExternalRPCSecret(extEnvB); err != nil || rpcSecretB != string(rpcSecretPlain) {
		t.Fatalf("device B external rpc secret mismatch: %q err=%v", rpcSecretB, err)
	}

	lanPrefB, ok := srvB.loadLANGatewayPref(ctx)
	if !ok || lanPrefB.BindIP != "192.168.10.20" {
		t.Fatalf("lan pref mismatch on device B: %+v", lanPrefB)
	}
	lBlobB, _ := base64.StdEncoding.DecodeString(lanPrefB.CipherB64)
	lNonceB, _ := base64.StdEncoding.DecodeString(lanPrefB.NonceB64)
	if pLanB, err := vltB.OpenCredential(lanGatewayCredAAD, lBlobB, lNonceB); err != nil || !bytes.Equal(pLanB, lanPassPlain) {
		t.Fatalf("device B lan secret mismatch: err=%v", err)
	}

	peersB := srvB.loadPairedPeers(ctx)
	if len(peersB) != 1 || peersB[0].ID != "peer-home" {
		t.Fatalf("paired peers mismatch on device B: %+v", peersB)
	}
	pBlobB, _ := base64.StdEncoding.DecodeString(peersB[0].CipherB64)
	pNonceB, _ := base64.StdEncoding.DecodeString(peersB[0].NonceB64)
	if pPeerB, err := vltB.OpenCredential(pairCredAADPrefix+"peer-home", pBlobB, pNonceB); err != nil || !bytes.Equal(pPeerB, peerCodePlain) {
		t.Fatalf("device B peer secret mismatch: err=%v", err)
	}

	// 核验备份任务及实时限速/仅 Wi-Fi 状态
	jobsB, err := stB.ListBackupJobs(ctx)
	if err != nil || len(jobsB) != 1 || jobsB[0].ScheduleCron != "0 2 * * *" || jobsB[0].DeletePolicy != store.BackupDeleteMirror {
		t.Fatalf("backup jobs mismatch on device B: %+v err=%v", jobsB, err)
	}
	limB := srvB.cfg.Xfer.GetRateLimits()
	if limB.GlobalUploadBPS != 512*1024 || limB.GlobalDownloadBPS != 2*1024*1024 || !srvB.cfg.Xfer.GetNetworkPolicy().WifiOnly {
		t.Fatalf("expected restored rate limits & wifi_only on device B, got lim=%+v wifi=%v", limB, srvB.cfg.Xfer.GetNetworkPolicy().WifiOnly)
	}

	// 4) 保险箱锁定后禁止导出或导入迁移包
	vltB.Lock()
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/migration/export", bytes.NewBufferString(`{"passphrase":"`+migPass+`"}`))
	srvB.routeAPI(rec, req)
	if rec.Code != http.StatusLocked && rec.Code != http.StatusForbidden {
		t.Fatalf("expected 423/403 for locked vault export, got %d body=%s", rec.Code, rec.Body.String())
	}
	if err := vltB.Unlock(storeVaultEnvHelper(t, ctx, stB), "BrandNewDeviceB-Secret!"); err != nil {
		t.Fatalf("re-unlock device B failed: %v", err)
	}

	// 4) 使用 skip 策略再次导入，已有账号应当计数为 skipped
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/migration/import", bytes.NewBufferString(`{"bundle_b64":"`+base64.StdEncoding.EncodeToString(rpbakBytes)+`","passphrase":"`+migPass+`","conflict_policy":"skip"}`))
	req.Header.Set("Content-Type", "application/json")
	srvB.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("skip re-import failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var skipSum MigrationImportSummaryDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &skipSum)
	if skipSum.AccountsSkipped != 1 || skipSum.AccountsRestored != 0 {
		t.Fatalf("expected skip summary accounts_skipped=1, got %+v", skipSum)
	}
}

func storeVaultEnvHelper(t *testing.T, ctx context.Context, st *store.Store) vault.Envelope {
	t.Helper()
	vm, err := st.GetVaultMeta(ctx)
	if err != nil {
		t.Fatalf("GetVaultMeta failed: %v", err)
	}
	return vault.Envelope{
		HasMasterPwd: vm.HasMasterPwd,
		WrappedDEK:   vm.WrappedDEK,
		Nonce:        vm.Nonce,
		Salt:         vm.Salt,
	}
}

func newV22MigrationTestDevice(t *testing.T, sealer vault.PlatformSealer, masterPwd string) (*Server, *store.Store, *vault.Vault, *driver.Manager) {
	t.Helper()
	baidu.Register()
	gdrive.Register()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "rockpan_v22.db"))
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	vlt := vault.New(sealer)
	env, err := vlt.InitNew(masterPwd)
	if err != nil {
		t.Fatalf("InitNew failed: %v", err)
	}
	if err := st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	}); err != nil {
		t.Fatalf("SaveVaultMeta failed: %v", err)
	}

	mgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: tmp,
		TempDir: tmp,
		Store:   st,
		Vault:   vlt,
	})
	if err != nil {
		t.Fatalf("driver.NewManager failed: %v", err)
	}

	vfsInst := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	xfEng := xfer.NewEngine(xfer.Config{Store: st, VFS: vfsInst})
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vlt,
		DriverMgr:  mgr,
		VFS:        vfsInst,
		Xfer:       xfEng,
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	return srv, st, vlt, mgr
}

func TestMigrationV22SevenDomainsVolumeNameProxyAndOAuthAppClosure(t *testing.T) {
	lightKDF := vault.KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	prevKDF := migrationTestKDF
	migrationTestKDF = &lightKDF
	defer func() { migrationTestKDF = prevKDF }()

	ctx := context.Background()
	sealerA, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	sealerB, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}

	srvA, stA, vltA, _ := newV22MigrationTestDevice(t, sealerA, "DeviceA-V22-MasterPass!")

	// 1. 域 1: account (BaiduNetdisk + GoogleDrive) + 自定义挂载 volume_name
	accCipherA, accNonceA, _ := vltA.SealCredential("acc-baidu", []byte(`{"refresh_token":"v22_baidu_rt"}`))
	if err := stA.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-baidu",
		Driver:        baidu.DriverName,
		Label:         "工作主百度盘",
		PrimaryDriver: baidu.DriverName,
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-baidu",
		Cipher:    accCipherA,
		Nonce:     accNonceA,
	}); err != nil {
		t.Fatal(err)
	}
	gAccCipherA, gAccNonceA, _ := vltA.SealCredential("acc-gdrive", []byte(`{"refresh_token":"v22_gdrive_rt"}`))
	if err := stA.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-gdrive",
		Driver:        gdrive.DriverName,
		Label:         "海外资料盘",
		PrimaryDriver: gdrive.DriverName,
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-gdrive",
		Cipher:    gAccCipherA,
		Nonce:     gAccNonceA,
	}); err != nil {
		t.Fatal(err)
	}
	if err := stA.SaveMount(ctx, store.Mount{
		ID:         "mnt-baidu",
		AccountID:  "acc-baidu",
		VFSPath:    "/baidu-work",
		Profile:    vfs.ProfileDocs,
		AutoMount:  true,
		VolumeName: "办公主云盘",
	}); err != nil {
		t.Fatal(err)
	}

	// 域 2~5 同步写入
	cryptCipherA, cryptNonceA, _ := vltA.SealCredential("crypt:mnt-baidu", []byte("crypt_v22_pass"))
	cEnvRaw, _ := json.Marshal(cryptMountEnvelope{
		Enabled:      true,
		EncryptNames: true,
		ScopePrefix:  "/保险箱",
		SaltB64:      base64.RawStdEncoding.EncodeToString([]byte("0123456789abcdef")),
		CipherB64:    base64.RawStdEncoding.EncodeToString(cryptCipherA),
		NonceB64:     base64.RawStdEncoding.EncodeToString(cryptNonceA),
	})
	_ = stA.SetPref(ctx, prefCryptMountPrefix+"mnt-baidu", string(cEnvRaw))

	rpcCipherA, rpcNonceA, _ := vltA.SealCredential(vaultExternalRPCAAD, []byte("rpc_sec_v22"))
	extRaw, _ := json.Marshal(externalBridgeEnvelope{
		RPCEndpoint:     "http://127.0.0.1:16800/jsonrpc",
		SecretCipherB64: base64.RawStdEncoding.EncodeToString(rpcCipherA),
		SecretNonceB64:  base64.RawStdEncoding.EncodeToString(rpcNonceA),
	})
	_ = stA.SetPref(ctx, prefExternalBridgeSettings, string(extRaw))

	lanCipherA, lanNonceA, _ := vltA.SealCredential(lanGatewayCredAAD, []byte("lan_sec_v22"))
	lanRaw, _ := json.Marshal(lanGatewayPref{
		BindIP:    "127.0.0.1",
		Port:      8730,
		BasicUser: "rockpan",
		CipherB64: base64.StdEncoding.EncodeToString(lanCipherA),
		NonceB64:  base64.StdEncoding.EncodeToString(lanNonceA),
	})
	_ = stA.SetPref(ctx, prefGatewayLANState, string(lanRaw))

	peerCipherA, peerNonceA, _ := vltA.SealCredential(pairCredAADPrefix+"peer-1", []byte("peer_sec_v22"))
	peersRaw, _ := json.Marshal([]PairedPeerRecord{{
		ID:        "peer-1",
		Label:     "备份主机",
		WebDAVURL: "http://192.168.1.9:8730",
		Username:  "rockpan",
		CipherB64: base64.StdEncoding.EncodeToString(peerCipherA),
		NonceB64:  base64.StdEncoding.EncodeToString(peerNonceA),
	}})
	_ = stA.SetPref(ctx, prefMobilePairedPeers, string(peersRaw))

	// 2. 域 6: 全局代理与可选认证口令 (proxy:global) + 单盘精细路由
	proxyAuthPlain := "socks_auth_secret_v22!"
	proxyCipherA, proxyNonceA, err := vltA.SealCredential(VaultProxyGlobalAAD, []byte(proxyAuthPlain))
	if err != nil {
		t.Fatal(err)
	}
	proxyEnvRaw, _ := json.Marshal(driver.NetworkProxyEnvelope{
		Enabled:           true,
		Type:              "socks5h",
		Host:              "127.0.0.1",
		Port:              7891,
		Username:          "proxyuser",
		AuthPassCipherB64: base64.RawStdEncoding.EncodeToString(proxyCipherA),
		AuthPassNonceB64:  base64.RawStdEncoding.EncodeToString(proxyNonceA),
		DriveModes: map[string]string{
			"acc-baidu":  ProxyModeDirect,
			"acc-gdrive": ProxyModeGlobal,
		},
		ProxiedDriveIDs: []string{"acc-gdrive"},
		UpdatedAt:       1700000800,
	})
	if err := stA.SetPref(ctx, PrefNetworkProxy, string(proxyEnvRaw)); err != nil {
		t.Fatal(err)
	}

	// 3. 域 7: 应用内自建 OAuth 凭据 (oauth_app:BaiduNetdisk & oauth_app:GoogleDrive)
	baiduOAuthPlain, _ := json.Marshal(oauthAppSealedPayload{
		ClientID:     "baidu_custom_cid_123456",
		ClientSecret: "baidu_custom_secret_v22_xyz",
	})
	baiduOAuthCipherA, baiduOAuthNonceA, err := vltA.SealCredential(VaultOAuthAppAADPrefix+baidu.DriverName, baiduOAuthPlain)
	if err != nil {
		t.Fatal(err)
	}
	baiduOAuthPrefRaw, _ := json.Marshal(oauthAppPrefEnvelope{
		Driver:       baidu.DriverName,
		ClientIDMask: "ba****56",
		CipherB64:    base64.RawStdEncoding.EncodeToString(baiduOAuthCipherA),
		NonceB64:     base64.RawStdEncoding.EncodeToString(baiduOAuthNonceA),
		UpdatedAt:    1700000810,
	})
	if err := stA.SetPref(ctx, PrefOAuthAppPrefix+baidu.DriverName, string(baiduOAuthPrefRaw)); err != nil {
		t.Fatal(err)
	}

	gdriveOAuthPlain, _ := json.Marshal(oauthAppSealedPayload{
		ClientID:     "google_custom_cid_999888.apps.googleusercontent.com",
		ClientSecret: "google_custom_secret_v22_abc",
	})
	gdriveOAuthCipherA, gdriveOAuthNonceA, err := vltA.SealCredential(VaultOAuthAppAADPrefix+gdrive.DriverName, gdriveOAuthPlain)
	if err != nil {
		t.Fatal(err)
	}
	gdriveOAuthPrefRaw, _ := json.Marshal(oauthAppPrefEnvelope{
		Driver:       gdrive.DriverName,
		ClientIDMask: "go****om",
		CipherB64:    base64.RawStdEncoding.EncodeToString(gdriveOAuthCipherA),
		NonceB64:     base64.RawStdEncoding.EncodeToString(gdriveOAuthNonceA),
		UpdatedAt:    1700000820,
	})
	if err := stA.SetPref(ctx, PrefOAuthAppPrefix+gdrive.DriverName, string(gdriveOAuthPrefRaw)); err != nil {
		t.Fatal(err)
	}

	// 导出 V2.2 .rpbak 并校验 0 明文泄漏
	migPass := "V22-Migration-Strong-2026!"
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/migration/export", bytes.NewBufferString(`{"passphrase":"`+migPass+`"}`))
	srvA.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("V2.2 export failed: %d body=%s", rec.Code, rec.Body.String())
	}
	v22Bundle := rec.Body.Bytes()
	if bytes.Contains(v22Bundle, []byte(proxyAuthPlain)) ||
		bytes.Contains(v22Bundle, []byte("baidu_custom_secret_v22_xyz")) ||
		bytes.Contains(v22Bundle, []byte("google_custom_secret_v22_abc")) ||
		bytes.Contains(v22Bundle, []byte("办公主云盘")) {
		t.Fatalf("V2.2 .rpbak leaked plaintext secrets or volume labels")
	}

	// 导入至设备 B（不同 Sealer KEK + 带 DriverMgr）
	srvB, stB, vltB, mgrB := newV22MigrationTestDevice(t, sealerB, "DeviceB-V22-MasterPass!")
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/migration/import", bytes.NewBufferString(`{"bundle_b64":"`+base64.StdEncoding.EncodeToString(v22Bundle)+`","passphrase":"`+migPass+`","conflict_policy":"overwrite"}`))
	req.Header.Set("Content-Type", "application/json")
	srvB.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("V2.2 import failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var sum MigrationImportSummaryDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.AccountsRestored != 2 || sum.MountsRestored != 1 || len(sum.VaultDomainsSealed) != 7 {
		t.Fatalf("expected 7 vault domains sealed, 2 accounts and 1 mount restored, got %+v", sum)
	}

	// 1) 验证 Mount.VolumeName 完整恢复
	mntB, err := stB.GetMount(ctx, "mnt-baidu")
	if err != nil || mntB.VolumeName != "办公主云盘" {
		t.Fatalf("expected restored mount volume_name '办公主云盘', got %+v err=%v", mntB, err)
	}

	// 2) 验证全局代理设置、单盘路由、新 KEK 重封的代理口令及 DriverMgr 热路由同步
	proxyEnvB, err := srvB.loadProxyEnvelope(ctx)
	if err != nil || !proxyEnvB.Enabled || proxyEnvB.Host != "127.0.0.1" || proxyEnvB.Port != 7891 {
		t.Fatalf("restored proxy envelope mismatch on device B: %+v err=%v", proxyEnvB, err)
	}
	if proxyEnvB.DriveModes["acc-baidu"] != ProxyModeDirect || proxyEnvB.DriveModes["acc-gdrive"] != ProxyModeGlobal {
		t.Fatalf("expected fine-grained drive modes restored, got %+v", proxyEnvB.DriveModes)
	}
	if proxyEnvB.AuthPassCipherB64 == base64.RawStdEncoding.EncodeToString(proxyCipherA) {
		t.Fatalf("expected proxy password re-sealed under device B Vault")
	}
	unsealedProxyURL, _, uErr := driver.UnsealGlobalProxyURL(proxyEnvB, vltB)
	if uErr != nil {
		t.Fatalf("failed to unseal restored proxy URL on device B: err=%v", uErr)
	}
	parsedProxyB, pErr := url.Parse(unsealedProxyURL)
	if pErr != nil || parsedProxyB.Scheme != "socks5h" || parsedProxyB.Host != "127.0.0.1:7891" || parsedProxyB.User == nil {
		t.Fatalf("invalid restored proxy URL on device B: url=%q err=%v", unsealedProxyURL, pErr)
	}
	parsedAuthPass, _ := parsedProxyB.User.Password()
	if parsedProxyB.User.Username() != "proxyuser" || parsedAuthPass != proxyAuthPlain {
		t.Fatalf("proxy userinfo mismatch on device B: user=%q pass=%q", parsedProxyB.User.Username(), parsedAuthPass)
	}
	fallbacks := mgrB.Transport().DomainFallbacks()
	if fallbacks["googleapis.com"] == "" {
		t.Fatalf("expected DriverMgr proxy routing refreshed on device B after import, got %+v", fallbacks)
	}

	// 3) 验证应用内自建 OAuth 凭据按新 KEK 重封并可解密读取
	bEnvB, okB := srvB.loadOAuthAppEnvelope(ctx, baidu.DriverName)
	if !okB || bEnvB.CipherB64 == base64.RawStdEncoding.EncodeToString(baiduOAuthCipherA) {
		t.Fatalf("expected re-sealed Baidu OAuth envelope on device B, ok=%v", okB)
	}
	bCID, bSec, bOK := srvB.loadVaultOAuthApp(ctx, baidu.DriverName)
	if !bOK || bCID != "baidu_custom_cid_123456" || string(bSec) != "baidu_custom_secret_v22_xyz" {
		t.Fatalf("restored Baidu OAuth mismatch: ok=%v cid=%q", bOK, bCID)
	}
	vault.WipeBytes(bSec)

	gCID, gSec, gOK := srvB.loadVaultOAuthApp(ctx, gdrive.DriverName)
	if !gOK || gCID != "google_custom_cid_999888.apps.googleusercontent.com" || string(gSec) != "google_custom_secret_v22_abc" {
		t.Fatalf("restored Google OAuth mismatch: ok=%v cid=%q", gOK, gCID)
	}
	vault.WipeBytes(gSec)

	// 4) 验证 skip 冲突策略下不覆盖设备 B 已有全局代理和自建 OAuth，同时验证 v2.1.0 五域老迁移包向后兼容
	customProxyB, _ := json.Marshal(driver.NetworkProxyEnvelope{
		Enabled: false,
		Type:    "http",
		Host:    "10.0.0.2",
		Port:    8080,
	})
	_ = stB.SetPref(ctx, PrefNetworkProxy, string(customProxyB))

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/migration/import", bytes.NewBufferString(`{"bundle_b64":"`+base64.StdEncoding.EncodeToString(v22Bundle)+`","passphrase":"`+migPass+`","conflict_policy":"skip"}`))
	req.Header.Set("Content-Type", "application/json")
	srvB.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("V2.2 skip import failed: %d body=%s", rec.Code, rec.Body.String())
	}
	afterSkipProxy, _ := srvB.loadProxyEnvelope(ctx)
	if afterSkipProxy.Host != "10.0.0.2" || afterSkipProxy.Port != 8080 {
		t.Fatalf("skip policy must preserve existing PrefNetworkProxy on device B, got %+v", afterSkipProxy)
	}

	// 5) 构造无 VolumeName、无 proxy 域、无 oauth_app 域的 v2.1.0 旧式迁移包导入新设备 C
	srvC, stC, _, _ := newV22MigrationTestDevice(t, sealerB, "DeviceC-Legacy-Compat!")
	v21Payload := vault.MigrationPayload{
		Accounts: []vault.MigrationAccount{{ID: "acc-legacy", Driver: baidu.DriverName, Label: "旧版网盘"}},
		MountsJSON: `[{"ID":"mnt-legacy","AccountID":"acc-legacy","VFSPath":"/legacy","Profile":"stream","AutoMount":true}]`,
		VaultEntries: []vault.MigrationVaultEntry{
			{Domain: vault.MigrationDomainAccount, KeyID: "acc-legacy", ValueB64: base64.StdEncoding.EncodeToString([]byte(`{"refresh_token":"v21_rt"}`))},
		},
	}
	v21Bundle, err := vault.SealMigrationBundle(v21Payload, migPass, lightKDF)
	if err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/migration/import", bytes.NewBufferString(`{"bundle_b64":"`+base64.StdEncoding.EncodeToString(v21Bundle)+`","passphrase":"`+migPass+`","conflict_policy":"overwrite"}`))
	req.Header.Set("Content-Type", "application/json")
	srvC.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("v2.1.0 backward compat import failed: %d body=%s", rec.Code, rec.Body.String())
	}
	legacyMnt, err := stC.GetMount(ctx, "mnt-legacy")
	if err != nil || legacyMnt.VolumeName != "" {
		t.Fatalf("expected legacy mount imported with empty volume_name cleanly, got %+v err=%v", legacyMnt, err)
	}
}

func TestMigrationCrossDeviceP5DomainsAndTrashReseal(t *testing.T) {
	lightKDF := vault.KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	prevKDF := migrationTestKDF
	migrationTestKDF = &lightKDF
	defer func() { migrationTestKDF = prevKDF }()

	ctx := context.Background()
	sealerA, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	sealerB, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}

	srvA, stA, vltA, _ := newV22MigrationTestDevice(t, sealerA, "DeviceA-P5-MasterPass!")

	// 1. 种子账号与挂载
	accCredCipher, accCredNonce, err := vltA.SealCredential("acc-p5-a", []byte(`{"refresh_token":"rt_p5_a"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := stA.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-p5-a",
		Driver:        baidu.DriverName,
		Label:         "工作主盘",
		PrimaryDriver: baidu.DriverName,
		Status:        "ok",
	}, store.Credential{AccountID: "acc-p5-a", Cipher: accCredCipher, Nonce: accCredNonce}); err != nil {
		t.Fatal(err)
	}
	if err := stA.SaveMount(ctx, store.Mount{
		ID: "mnt-p5-a", AccountID: "acc-p5-a", VFSPath: "/work", Profile: vfs.ProfileStream,
	}); err != nil {
		t.Fatal(err)
	}

	// 2. 写入 P5 union_pool / auto_rule / media.prefs.v1 / trash.config.v1 / 明文与加密 trash_item
	if _, err := stA.CreateUnionPool(ctx, store.UnionPool{
		ID:          "union-media",
		Name:        "影音全盘池",
		MembersJSON: `[{"account_id":"acc-p5-a","root_path":"/Media","priority":1,"read_only":false}]`,
		WritePolicy: store.UnionWriteMostFree,
		ReadPolicy:  store.UnionReadAllMerge,
		Enabled:     true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := stA.CreateAutoRule(ctx, store.AutoRule{
		ID:              "ar-p5-1",
		Name:            "归档视频",
		SourceKind:      store.AutoRuleSourceLocal,
		SourceDir:       `D:\Capture`,
		TargetAccountID: "acc-p5-a",
		TargetDir:       "/work/Videos",
		Action:          store.AutoRuleActionCopy,
		MatchExtJSON:    `[".mp4"]`,
		ScheduleCron:    "*/15 * * * *",
		WifiOnly:        true,
		Enabled:         true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := stA.SetPref(ctx, store.PrefMediaPrefs, `{"playback_rate":1.75,"auto_play_next":true,"subtitle_lang":"zh","volume":0.85}`); err != nil {
		t.Fatal(err)
	}
	if err := stA.SetPref(ctx, store.PrefTrashConfig, `{"enabled":true,"retention_days":45}`); err != nil {
		t.Fatal(err)
	}
	if _, err := stA.InsertTrashItem(ctx, store.TrashItem{
		ID:           "tr-plain-1",
		AccountID:    "acc-p5-a",
		Track:        store.TrashTrackVFSSoft,
		IsEncrypted:  false,
		DisplayName:  "草稿.txt",
		OrigVFSPath:  "/work/草稿.txt",
		TrashVFSPath: "/work/.rockpan_trash/draft.txt",
		SizeBytes:    256,
		DeletedAt:    1700000100,
		ExpiresAt:    1703000100,
	}); err != nil {
		t.Fatal(err)
	}

	encTrashID := "tr-enc-99"
	encMetaPlain := `{"display_name":"最高机密财报.xlsx","orig_vfs_path":"/work/vault/最高机密财报.xlsx","trash_vfs_path":"/work/vault/.rockpan_trash/cipher-name"}`
	tCipher, tNonce, err := vltA.SealCredential(vfs.TrashVaultAADPrefix+encTrashID, []byte(encMetaPlain))
	if err != nil {
		t.Fatal(err)
	}
	tEnvBytes, _ := json.Marshal(migrationSealedTrashEnvelope{Nonce: tNonce, Cipher: tCipher})
	tSealedA := base64.StdEncoding.EncodeToString(tEnvBytes)
	if _, err := stA.InsertTrashItem(ctx, store.TrashItem{
		ID:            encTrashID,
		AccountID:     "acc-p5-a",
		Track:         store.TrashTrackVFSSoft,
		IsEncrypted:   true,
		SealedMetaB64: tSealedA,
		SizeBytes:     8192,
		DeletedAt:     1700000200,
		ExpiresAt:     1703000200,
	}); err != nil {
		t.Fatal(err)
	}

	// 3. 导出 .rpbak 并校验绝不泄露加密回收站明文文件名/路径
	migPass := "P5-CrossDevice-Pass-2026!"
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/migration/export", bytes.NewBufferString(`{"passphrase":"`+migPass+`"}`))
	srvA.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("P5 export failed: %d body=%s", rec.Code, rec.Body.String())
	}
	bundleBytes := rec.Body.Bytes()
	if bytes.Contains(bundleBytes, []byte("最高机密财报.xlsx")) || bytes.Contains(bundleBytes, []byte("影音全盘池")) {
		t.Fatalf(".rpbak 导出包不得泄露任何明文加密文件名或合并池名称")
	}

	// 4. 导入至设备 B（不同 Sealer 与主密码）
	srvB, stB, vltB, _ := newV22MigrationTestDevice(t, sealerB, "DeviceB-P5-MasterPass!")
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/migration/import", bytes.NewBufferString(`{"bundle_b64":"`+base64.StdEncoding.EncodeToString(bundleBytes)+`","passphrase":"`+migPass+`","conflict_policy":"overwrite"}`))
	req.Header.Set("Content-Type", "application/json")
	srvB.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("P5 import failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var sum MigrationImportSummaryDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.UnionPoolsRestored != 1 || sum.AutoRulesRestored != 1 || sum.TrashItemsRestored != 2 || len(sum.VaultDomainsSealed) < 2 {
		t.Fatalf("P5 导入汇总计数异常: %+v", sum)
	}

	// 校验 UnionPool、AutoRule、Prefs 完整还原
	gotPool, err := stB.GetUnionPool(ctx, "union-media")
	if err != nil || gotPool.Name != "影音全盘池" {
		t.Fatalf("合并池恢复失败: %+v err=%v", gotPool, err)
	}
	gotRule, err := stB.GetAutoRule(ctx, "ar-p5-1")
	if err != nil || gotRule.Name != "归档视频" || !gotRule.WifiOnly {
		t.Fatalf("自动整理规则恢复失败: %+v err=%v", gotRule, err)
	}
	if rawMP, err := stB.GetPref(ctx, store.PrefMediaPrefs); err != nil || !strings.Contains(rawMP, "1.75") {
		t.Fatalf("media.prefs.v1 未恢复: raw=%q err=%v", rawMP, err)
	}
	if rawTC, err := stB.GetPref(ctx, store.PrefTrashConfig); err != nil || !strings.Contains(rawTC, "45") {
		t.Fatalf("trash.config.v1 未恢复: raw=%q err=%v", rawTC, err)
	}

	// 校验加密回收站条目：数据库明文列仍为 0 明文，且已用设备 B Vault 重封（设备 A 无法解封，设备 B TrashManager 正常解封）
	rawTrashRow, err := stB.GetTrashItem(ctx, encTrashID)
	if err != nil {
		t.Fatalf("GetTrashItem failed: %v", err)
	}
	if rawTrashRow.DisplayName != "" || rawTrashRow.OrigVFSPath != "" || rawTrashRow.TrashVFSPath != "" {
		t.Fatalf("设备 B SQLite 加密回收站明文列非空: %+v", rawTrashRow)
	}
	if rawTrashRow.SealedMetaB64 == "" || rawTrashRow.SealedMetaB64 == tSealedA {
		t.Fatalf("期望使用设备 B Vault 重新封装 sealed_meta_b64，实际未重封")
	}

	tmB := &vfs.TrashManager{Store: stB, Vault: vltB}
	viewsB, err := tmB.ListAll(ctx, "acc-p5-a")
	if err != nil || len(viewsB) != 2 {
		t.Fatalf("设备 B TrashManager.ListAll 失败: len=%d err=%v", len(viewsB), err)
	}
	foundEnc := false
	for _, vw := range viewsB {
		if vw.ID == encTrashID {
			foundEnc = true
			if vw.Locked || vw.DisplayName != "最高机密财报.xlsx" || vw.OrigVFSPath != "/work/vault/最高机密财报.xlsx" {
				t.Fatalf("设备 B 解封加密回收站元数据不一致: %+v", vw)
			}
		}
	}
	if !foundEnc {
		t.Fatalf("设备 B 未找到重封后的加密回收站条目 %s", encTrashID)
	}

	// 验证旧设备 Vault 无法解封新设备密文
	tmWrongVault := &vfs.TrashManager{Store: stB, Vault: vltA}
	wrongViews, _ := tmWrongVault.ListAll(ctx, "acc-p5-a")
	for _, vw := range wrongViews {
		if vw.ID == encTrashID && !vw.Locked {
			t.Fatalf("设备 A Vault 不应能解封设备 B 重封后的加密回收站密文")
		}
	}

	// 5. 验证 skip 冲突策略保留设备 B 已修改的合并池名称
	gotPool.Name = "设备B本地定制池名"
	if _, err := stB.UpdateUnionPool(ctx, gotPool); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/migration/import", bytes.NewBufferString(`{"bundle_b64":"`+base64.StdEncoding.EncodeToString(bundleBytes)+`","passphrase":"`+migPass+`","conflict_policy":"skip"}`))
	req.Header.Set("Content-Type", "application/json")
	srvB.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("P5 skip import failed: %d body=%s", rec.Code, rec.Body.String())
	}
	afterSkipPool, _ := stB.GetUnionPool(ctx, "union-media")
	if afterSkipPool.Name != "设备B本地定制池名" {
		t.Fatalf("skip 策略下应保留设备 B 本地修改，实际=%q", afterSkipPool.Name)
	}
}

func TestMigrationBackwardCompatV21AndV22Archives(t *testing.T) {
	lightKDF := vault.KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	prevKDF := migrationTestKDF
	migrationTestKDF = &lightKDF
	defer func() { migrationTestKDF = prevKDF }()

	ctx := context.Background()
	sealerB, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	pass := "Legacy-Archive-Compat-2026"

	// 1. 旧版 V2.1.0 包（仅含五域，无 P5 扩展字段）
	v21Payload := vault.MigrationPayload{
		FormatVersion: 1,
		Accounts: []vault.MigrationAccount{
			{ID: "acc-v21", Driver: baidu.DriverName, Label: "V21老盘"},
		},
		MountsJSON: `[{"id":"mnt-v21","account_id":"acc-v21","vfs_path":"/v21","profile":"stream"}]`,
		Prefs: map[string]string{
			xfer.PrefXferSpeedTier: "normal",
		},
		VaultEntries: []vault.MigrationVaultEntry{
			{Domain: vault.MigrationDomainAccount, KeyID: "acc-v21", ValueB64: base64.StdEncoding.EncodeToString([]byte(`{"refresh_token":"v21_rt"}`))},
		},
	}
	v21Bundle, err := vault.SealMigrationBundle(v21Payload, pass, lightKDF)
	if err != nil {
		t.Fatal(err)
	}

	// 2. 旧版 V2.2.0 包（含代理与自建 OAuth 7 域，无 P5 扩展字段）
	v22Payload := vault.MigrationPayload{
		FormatVersion: 1,
		Accounts: []vault.MigrationAccount{
			{ID: "acc-v22", Driver: gdrive.DriverName, Label: "V22谷歌盘"},
		},
		MountsJSON: `[{"id":"mnt-v22","account_id":"acc-v22","vfs_path":"/v22","volume_name":"GDrive-22","profile":"transfer"}]`,
		Prefs: map[string]string{
			PrefNetworkProxy: `{"enabled":false,"type":"http","host":"127.0.0.1","port":7890}`,
		},
		VaultEntries: []vault.MigrationVaultEntry{
			{Domain: vault.MigrationDomainAccount, KeyID: "acc-v22", ValueB64: base64.StdEncoding.EncodeToString([]byte(`{"refresh_token":"v22_rt"}`))},
			{Domain: vault.MigrationDomainProxy, KeyID: VaultProxyGlobalAAD, ValueB64: base64.StdEncoding.EncodeToString([]byte("proxy_p22"))},
		},
	}
	v22Bundle, err := vault.SealMigrationBundle(v22Payload, pass, lightKDF)
	if err != nil {
		t.Fatal(err)
	}

	srvDest, stDest, _, _ := newV22MigrationTestDevice(t, sealerB, "Dest-Compat-Pass!")
	for _, tc := range []struct {
		name      string
		bundle    []byte
		wantAccID string
	}{
		{name: "v2.1.0", bundle: v21Bundle, wantAccID: "acc-v21"},
		{name: "v2.2.0", bundle: v22Bundle, wantAccID: "acc-v22"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/migration/import", bytes.NewBufferString(`{"bundle_b64":"`+base64.StdEncoding.EncodeToString(tc.bundle)+`","passphrase":"`+pass+`","conflict_policy":"overwrite"}`))
		req.Header.Set("Content-Type", "application/json")
		srvDest.routeAPI(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s 兼容导入失败: status=%d body=%s", tc.name, rec.Code, rec.Body.String())
		}
		if _, err := stDest.GetAccount(ctx, tc.wantAccID); err != nil {
			t.Fatalf("%s 账号未还原: %v", tc.name, err)
		}
	}
}

func TestMigrationCrossDeviceP6SyncMobileAndConsoleShares(t *testing.T) {
	lightKDF := vault.KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	prevKDF := migrationTestKDF
	migrationTestKDF = &lightKDF
	defer func() { migrationTestKDF = prevKDF }()

	ctx := context.Background()
	sealerA, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	sealerB, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}

	srvA, stA, vltA, _ := newV22MigrationTestDevice(t, sealerA, "DeviceA-P6-MasterPass!")

	// 1. 种子账号与挂载
	accCipherA, accNonceA, err := vltA.SealCredential("acc-p6-main", []byte(`{"refresh_token":"rt_p6_main"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := stA.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-p6-main",
		Driver:        baidu.DriverName,
		Label:         "P6主力云盘",
		PrimaryDriver: baidu.DriverName,
		Status:        "ok",
	}, store.Credential{AccountID: "acc-p6-main", Cipher: accCipherA, Nonce: accNonceA}); err != nil {
		t.Fatal(err)
	}
	if err := stA.SaveMount(ctx, store.Mount{
		ID: "mnt-p6-main", AccountID: "acc-p6-main", VFSPath: "/work", Profile: vfs.ProfileStream,
	}); err != nil {
		t.Fatal(err)
	}

	// 2. 写入 P6 三类核心实体与 offline.cache.v1 配额偏好
	if _, err := stA.SaveSyncPair(ctx, store.SyncPair{
		ID:             "sp-p6-1",
		Name:           "Obsidian 笔记双向同步",
		LocalDir:       `D:\ObsidianVault`,
		AccountID:      "acc-p6-main",
		RemoteDir:      "/work/Notes",
		DeviceID:       "win-workstation",
		ConflictPolicy: store.SyncConflictPolicyKeepBoth,
		DeletePolicy:   store.SyncDeletePolicyTrashOnly,
		IgnoreRules:    "*.tmp\n.obsidian/workspace*",
		ScheduleCron:   "*/10 * * * *",
		WifiOnly:       true,
		Enabled:        true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := stA.SaveMobilePhotoBackup(ctx, store.MobilePhotoBackupConfig{
		ID:             "mobile-photo-default",
		AccountID:      "acc-p6-main",
		TargetDir:      "/work/手机相册自动备份",
		SourceDirsJSON: `["/storage/emulated/0/DCIM/Camera","/storage/emulated/0/Pictures/Screenshots"]`,
		WifiOnly:       true,
		ChargingOnly:   true,
		BatteryMinPct:  35,
		IntervalMin:    45,
		Enabled:        true,
	}); err != nil {
		t.Fatal(err)
	}
	const sampleShareKeyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	const samplePassHash = "argon2id$salt$secretHashP6"
	if _, err := stA.SaveConsoleShareLink(ctx, store.ConsoleShareLink{
		ID:            "csl-p6-1",
		ShareKeyHash:  sampleShareKeyHash,
		AccountID:     "acc-p6-main",
		VFSPath:       "/work/公开安装包.zip",
		Title:         "内网共享分发包",
		IsDir:         false,
		HasPass:       true,
		PassHash:      samplePassHash,
		ExpiresAt:     1893456000,
		MaxDownloads:  20,
		DownloadCount: 3,
		Enabled:       true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := stA.SetPref(ctx, store.PrefOfflineCacheConfig, `{"cap_bytes":1073741824}`); err != nil {
		t.Fatal(err)
	}

	// 3. 导出 .rpbak 并校验 0 明文泄漏
	migPass := "P6-CrossDevice-Pass-2026!"
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/migration/export", bytes.NewBufferString(`{"passphrase":"`+migPass+`"}`))
	srvA.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("P6 export failed: %d body=%s", rec.Code, rec.Body.String())
	}
	bundleBytes := rec.Body.Bytes()
	for _, secretText := range []string{"Obsidian 笔记双向同步", "ObsidianVault", "手机相册自动备份", "内网共享分发包", sampleShareKeyHash, samplePassHash} {
		if bytes.Contains(bundleBytes, []byte(secretText)) {
			t.Fatalf(".rpbak 导出包不得泄露明文配置片段 %q", secretText)
		}
	}

	// 4. 导入至设备 B（不同 Sealer 与主密码，overwrite）
	srvB, stB, _, _ := newV22MigrationTestDevice(t, sealerB, "DeviceB-P6-MasterPass!")
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/migration/import", bytes.NewBufferString(`{"bundle_b64":"`+base64.StdEncoding.EncodeToString(bundleBytes)+`","passphrase":"`+migPass+`","conflict_policy":"overwrite"}`))
	req.Header.Set("Content-Type", "application/json")
	srvB.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("P6 import failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var sum MigrationImportSummaryDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.SyncPairsRestored != 1 || !sum.MobilePhotoBackupRestored || sum.ConsoleSharesRestored != 1 {
		t.Fatalf("P6 导入汇总计数异常: %+v", sum)
	}

	gotPair, err := stB.GetSyncPair(ctx, "sp-p6-1")
	if err != nil || gotPair.Name != "Obsidian 笔记双向同步" || !gotPair.WifiOnly || gotPair.ScheduleCron != "*/10 * * * *" {
		t.Fatalf("sync_pair 恢复不一致: %+v err=%v", gotPair, err)
	}
	gotPhoto, err := stB.GetMobilePhotoBackup(ctx)
	if err != nil || gotPhoto.TargetDir != "/work/手机相册自动备份" || !gotPhoto.ChargingOnly || gotPhoto.BatteryMinPct != 35 {
		t.Fatalf("mobile_photo_backup 恢复不一致: %+v err=%v", gotPhoto, err)
	}
	gotShare, err := stB.GetConsoleShareLinkByKeyHash(ctx, sampleShareKeyHash)
	if err != nil || gotShare.Title != "内网共享分发包" || !gotShare.HasPass || gotShare.PassHash != samplePassHash || gotShare.MaxDownloads != 20 {
		t.Fatalf("console_share_link 恢复不一致: %+v err=%v", gotShare, err)
	}
	if rawCacheCfg, err := stB.GetPref(ctx, store.PrefOfflineCacheConfig); err != nil || !strings.Contains(rawCacheCfg, "1073741824") {
		t.Fatalf("offline.cache.v1 未恢复: raw=%q err=%v", rawCacheCfg, err)
	}

	// 5. 修改设备 B 本地记录后按 skip 策略导入，确认保留本地修改不覆盖
	gotPair.Name = "设备B本地定制同步对"
	if _, err := stB.SaveSyncPair(ctx, gotPair); err != nil {
		t.Fatal(err)
	}
	gotPhoto.TargetDir = "/work/设备B相册"
	if _, err := stB.SaveMobilePhotoBackup(ctx, gotPhoto); err != nil {
		t.Fatal(err)
	}
	gotShare.Title = "设备B本地外链标题"
	if _, err := stB.SaveConsoleShareLink(ctx, gotShare); err != nil {
		t.Fatal(err)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/migration/import", bytes.NewBufferString(`{"bundle_b64":"`+base64.StdEncoding.EncodeToString(bundleBytes)+`","passphrase":"`+migPass+`","conflict_policy":"skip"}`))
	req.Header.Set("Content-Type", "application/json")
	srvB.routeAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("P6 skip import failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var skipSum MigrationImportSummaryDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &skipSum); err != nil {
		t.Fatal(err)
	}
	if skipSum.SyncPairsRestored != 0 || skipSum.MobilePhotoBackupRestored || skipSum.ConsoleSharesRestored != 0 {
		t.Fatalf("skip 策略下不应覆盖已存在的 P6 配置，实际=%+v", skipSum)
	}
	afterPair, _ := stB.GetSyncPair(ctx, "sp-p6-1")
	afterPhoto, _ := stB.GetMobilePhotoBackup(ctx)
	afterShare, _ := stB.GetConsoleShareLinkByKeyHash(ctx, sampleShareKeyHash)
	if afterPair.Name != "设备B本地定制同步对" || afterPhoto.TargetDir != "/work/设备B相册" || afterShare.Title != "设备B本地外链标题" {
		t.Fatalf("skip 策略未完整保留设备 B 本地定制配置")
	}
}
