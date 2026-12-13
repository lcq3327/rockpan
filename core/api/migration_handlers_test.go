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
	"path/filepath"
	"strings"
	"testing"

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
