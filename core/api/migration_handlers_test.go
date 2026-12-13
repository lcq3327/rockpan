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
