package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

type p507Env struct {
	st      *store.Store
	vl      *vault.Vault
	vfs     *vfs.VFS
	eng     *xfer.Engine
	srv     *Server
	srcDrv  *fakedriver.FakeDriver
	dstDrv  *fakedriver.FakeDriver
	secDrv  *p507NativeTrashDriver
	tmpDir  string
	nowTime time.Time
}

type p507NativeTrashDriver struct {
	*fakedriver.FakeDriver
	mu          sync.Mutex
	nativeTrash map[string]driver.TrashEntry
}

func newP507NativeTrashDriver(accID, drvName string) *p507NativeTrashDriver {
	return &p507NativeTrashDriver{
		FakeDriver:  fakedriver.New(accID, drvName, nil),
		nativeTrash: make(map[string]driver.TrashEntry),
	}
}

func (d *p507NativeTrashDriver) ListTrash(_ context.Context) ([]driver.TrashEntry, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]driver.TrashEntry, 0, len(d.nativeTrash))
	for _, it := range d.nativeTrash {
		out = append(out, it)
	}
	return out, nil
}

func (d *p507NativeTrashDriver) RestoreTrash(_ context.Context, trashID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.nativeTrash[trashID]; !ok {
		return errs.ErrNotFound
	}
	delete(d.nativeTrash, trashID)
	return nil
}

func (d *p507NativeTrashDriver) PurgeTrash(_ context.Context, trashID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.nativeTrash[trashID]; !ok {
		return errs.ErrNotFound
	}
	delete(d.nativeTrash, trashID)
	return nil
}

func setupP507TestEnv(t *testing.T) *p507Env {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	now := time.Now().Truncate(time.Second)

	dbDir := filepath.Join(tmp, "appdata")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, filepath.Join(dbDir, "p507.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	vl := vault.New(sealer)
	env, err := vl.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	}); err != nil {
		t.Fatal(err)
	}

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "vfs-staging")})
	srcDrv := fakedriver.New("acc-p507-src", "BaiduNetdisk", nil)
	dstDrv := fakedriver.New("acc-p507-dst", "Quark", nil)
	secDrv := newP507NativeTrashDriver("acc-p507-sec", "AliyundriveOpen")

	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-p507-src", Driver: "BaiduNetdisk", Label: "源百度盘", PrimaryDriver: "BaiduNetdisk", Status: "ok"},
		store.Mount{ID: "mnt-p507-src", AccountID: "acc-p507-src", VFSPath: "/src", Profile: vfs.ProfileDocs},
		srcDrv,
	)
	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-p507-dst", Driver: "Quark", Label: "目标夸克盘", PrimaryDriver: "Quark", Status: "ok"},
		store.Mount{ID: "mnt-p507-dst", AccountID: "acc-p507-dst", VFSPath: "/dst", Profile: vfs.ProfileDocs},
		dstDrv,
	)

	// 为 acc-p507-sec 配置 Crypt 加密挂载（作用域 /私密保险箱）
	salt, err := vfs.GenerateCryptSalt()
	if err != nil {
		t.Fatal(err)
	}
	passBytes := []byte("p507-crypt-pass-2026")
	cBlob, cNonce, err := vl.SealCredential("crypt:mnt-p507-sec", passBytes)
	vault.WipeBytes(passBytes)
	if err != nil {
		t.Fatal(err)
	}
	cryptEnvJSON, _ := json.Marshal(cryptMountEnvelope{
		Enabled:      true,
		EncryptNames: true,
		ScopePrefix:  "/私密保险箱",
		SaltB64:      base64.RawStdEncoding.EncodeToString(salt),
		CipherB64:    base64.RawStdEncoding.EncodeToString(cBlob),
		NonceB64:     base64.RawStdEncoding.EncodeToString(cNonce),
		UpdatedAt:    now.Unix(),
	})
	if err := st.SetPref(ctx, prefCryptMountPrefix+"mnt-p507-sec", string(cryptEnvJSON)); err != nil {
		t.Fatal(err)
	}
	cryptSecDrv, err := vfs.NewCryptDriver(secDrv, vfs.CryptOptions{
		Passphrase:   "p507-crypt-pass-2026",
		Salt:         salt,
		EncryptNames: true,
		ScopePrefix:  "/私密保险箱",
		KDF:          vfs.CryptKDFParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cryptSecDrv.Close(context.Background()) })

	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-p507-sec", Driver: "AliyundriveOpen", Label: "加密阿里云盘", PrimaryDriver: "AliyundriveOpen", Status: "ok"},
		store.Mount{ID: "mnt-p507-sec", AccountID: "acc-p507-sec", VFSPath: "/sec", Profile: vfs.ProfileDocs},
		cryptSecDrv,
	)

	eng := xfer.NewEngine(xfer.Config{
		Store:         st,
		VFS:           v,
		MaxConcurrent: 1,
	})
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		VFS:        v,
		Xfer:       eng,
		Platform:   newS801MockPlatform(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	return &p507Env{
		st:      st,
		vl:      vl,
		vfs:     v,
		eng:     eng,
		srv:     srv,
		srcDrv:  srcDrv,
		dstDrv:  dstDrv,
		secDrv:  secDrv,
		tmpDir:  tmp,
		nowTime: now,
	}
}

func (e *p507Env) doJSON(t *testing.T, method, path string, body any) (int, []byte) {
	t.Helper()
	resp, raw := callS803API(t, e.srv, method, path, body)
	return resp.StatusCode, raw
}

func TestAutoRulesAPIWorkflowAndGuards(t *testing.T) {
	ctx := context.Background()
	env := setupP507TestEnv(t)

	// 1. 安全守卫：禁止本地规则读取 RockPan 受保护数据目录（LOCALAPPDATA\RockPan 或自定义 vault key）
	protDir := filepath.Join(env.tmpDir, "localappdata", "RockPan")
	_ = os.MkdirAll(protDir, 0o700)
	t.Setenv("LOCALAPPDATA", filepath.Join(env.tmpDir, "localappdata"))
	code, raw := env.doJSON(t, http.MethodPost, "/api/auto-rules", map[string]any{
		"name":              "非法读取密钥目录",
		"source_kind":       "local",
		"source_dir":        protDir,
		"target_account_id": "acc-p507-dst",
		"target_dir":        "/dst/Leak",
		"action":            "copy_to",
		"schedule_cron":     "*/30 * * * *",
	})
	if code != http.StatusForbidden {
		t.Fatalf("protected local dir expected 403, got %d: %s", code, string(raw))
	}

	// 2. encrypt_in 目标目录不在 Crypt 加密作用域内必须返回 400
	localSrc := filepath.Join(env.tmpDir, "local_photos")
	_ = os.MkdirAll(localSrc, 0o700)
	code, raw = env.doJSON(t, http.MethodPost, "/api/auto-rules", map[string]any{
		"name":              "加密入库校验",
		"source_kind":       "local",
		"source_dir":        localSrc,
		"target_account_id": "acc-p507-dst",
		"target_dir":        "/dst/PlainDir",
		"action":            "encrypt_in",
		"schedule_cron":     "*/30 * * * *",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("encrypt_in targeting plaintext dir expected 400, got %d: %s", code, string(raw))
	}

	// 3. 创建合法本地->云端规则（含稳定期 min_age_sec=60），测试 List / Patch / DryRun / Run / Delete
	stableFile := filepath.Join(localSrc, "IMG_001.jpg")
	freshFile := filepath.Join(localSrc, "IMG_002.jpg")
	_ = os.WriteFile(stableFile, []byte("stable-jpeg-content-001"), 0o600)
	_ = os.WriteFile(freshFile, []byte("fresh-jpeg-content-002"), 0o600)
	oldTS := time.Now().Add(-180 * time.Second)
	_ = os.Chtimes(stableFile, oldTS, oldTS)

	code, raw = env.doJSON(t, http.MethodPost, "/api/auto-rules", map[string]any{
		"name":              "相册自动加密归档",
		"source_kind":       "local",
		"source_dir":        localSrc,
		"target_account_id": "acc-p507-sec",
		"target_dir":        "/私密保险箱/照片归档",
		"action":            "encrypt_in",
		"match_exts":        []string{"jpg", ".png"},
		"match_regex":       `^IMG_`,
		"min_bytes":         5,
		"min_age_sec":       60,
		"schedule_cron":     "*/15 * * * *",
		"wifi_only":         false,
		"enabled":           true,
	})
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("create encrypt_in rule failed %d: %s", code, string(raw))
	}
	var createOut struct {
		Rule AutoRuleDTO `json:"rule"`
	}
	if err := json.Unmarshal(raw, &createOut); err != nil {
		t.Fatal(err)
	}
	ruleID := createOut.Rule.ID
	if createOut.Rule.TargetDir != "/sec/私密保险箱/照片归档" {
		t.Fatalf("expected resolved TargetDir /sec/私密保险箱/照片归档, got %q", createOut.Rule.TargetDir)
	}

	// GET /api/auto-rules 列出规则
	code, raw = env.doJSON(t, http.MethodGet, "/api/auto-rules", nil)
	if code != http.StatusOK {
		t.Fatalf("list auto-rules failed %d: %s", code, string(raw))
	}
	var listOut struct {
		Rules []AutoRuleDTO `json:"rules"`
	}
	_ = json.Unmarshal(raw, &listOut)
	if len(listOut.Rules) != 1 || len(listOut.Rules[0].MatchExts) != 2 {
		t.Fatalf("unexpected auto-rules list: %+v", listOut)
	}

	// Dry-Run：IMG_002.jpg 因刚写入 (<60s) 跳过，IMG_001.jpg 命中待处理，不入队任务
	code, raw = env.doJSON(t, http.MethodPost, "/api/auto-rules/"+ruleID+"/dry-run", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("dry-run failed %d: %s", code, string(raw))
	}
	var dryRes xfer.AutoRuleRunResult
	_ = json.Unmarshal(raw, &dryRes)
	if dryRes.MatchedCount != 2 || dryRes.SkippedCount != 1 || dryRes.QueuedCount != 0 {
		t.Fatalf("unexpected dry-run result: %+v", dryRes)
	}

	// Run：仅将 IMG_001.jpg 入队加密上传
	code, raw = env.doJSON(t, http.MethodPost, "/api/auto-rules/"+ruleID+"/run", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("run failed %d: %s", code, string(raw))
	}
	var runRes xfer.AutoRuleRunResult
	_ = json.Unmarshal(raw, &runRes)
	if runRes.QueuedCount != 1 || runRes.SkippedCount != 1 {
		t.Fatalf("unexpected run result: %+v", runRes)
	}

	// 4. 创建云盘 move_to 规则，在删除保护开关关闭时返回 403 delete_gate_disabled
	_ = env.srcDrv.MakeDir(ctx, "/", "Inbox")
	_ = env.srcDrv.Put(ctx, "/Inbox", "move_me.txt", bytes.NewReader([]byte("move-data")), 9, time.Now().Add(-120*time.Second))
	code, raw = env.doJSON(t, http.MethodPost, "/api/auto-rules", map[string]any{
		"name":              "云端自动搬迁",
		"source_kind":       "cloud",
		"source_account_id": "acc-p507-src",
		"source_dir":        "/src/Inbox",
		"target_account_id": "acc-p507-dst",
		"target_dir":        "/dst/Archive",
		"action":            "move_to",
		"min_age_sec":       60,
		"schedule_cron":     "0 * * * *",
	})
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("create move_to rule failed %d: %s", code, string(raw))
	}
	var moveCreate struct {
		Rule AutoRuleDTO `json:"rule"`
	}
	_ = json.Unmarshal(raw, &moveCreate)

	code, raw = env.doJSON(t, http.MethodPost, "/api/auto-rules/"+moveCreate.Rule.ID+"/run", map[string]any{})
	if code != http.StatusForbidden || !strings.Contains(string(raw), "delete_gate_disabled") {
		t.Fatalf("expected 403 delete_gate_disabled for move_to without gate, got %d: %s", code, string(raw))
	}

	// Patch 切换为 copy_to 并禁用规则，然后 Delete
	code, raw = env.doJSON(t, http.MethodPatch, "/api/auto-rules/"+moveCreate.Rule.ID, map[string]any{
		"action":  "copy_to",
		"enabled": false,
	})
	if code != http.StatusOK {
		t.Fatalf("patch auto-rule failed %d: %s", code, string(raw))
	}
	code, raw = env.doJSON(t, http.MethodDelete, "/api/auto-rules/"+moveCreate.Rule.ID, nil)
	if code != http.StatusOK {
		t.Fatalf("delete auto-rule failed %d: %s", code, string(raw))
	}
}

func TestTrashAPIDualTrackCryptAndPurgeGate(t *testing.T) {
	ctx := context.Background()
	env := setupP507TestEnv(t)

	// 1. 准备 Track A 明文软删除条目、Track A Crypt 加密区软删除条目、以及 Track B 原生回收站条目
	_ = env.dstDrv.Put(ctx, "/", "plain_del.txt", bytes.NewReader([]byte("plain-trash-bytes")), 17, env.nowTime)
	_ = env.vfs.MakeDir(ctx, "/sec/私密保险箱/机密")
	wh, err := env.vfs.OpenWrite(ctx, "/sec/私密保险箱/机密/top_secret.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = wh.Write([]byte("crypt-trash-payload"))
	if err := wh.Close(); err != nil {
		t.Fatal(err)
	}

	env.secDrv.nativeTrash["ali-native-1"] = driver.TrashEntry{
		ID:        "ali-native-1",
		Name:      "cloud_bin_item.zip",
		OrigPath:  "/Backups/cloud_bin_item.zip",
		Size:      1024,
		DeletedAt: env.nowTime.Add(-time.Minute),
		ExpiresAt: env.nowTime.Add(15 * 24 * time.Hour),
	}

	tm := &vfs.TrashManager{VFS: env.vfs, Store: env.st, Vault: env.vl}
	plainView, err := tm.SoftDelete(ctx, "/dst/plain_del.txt", 30)
	if err != nil {
		t.Fatalf("SoftDelete plain failed: %v", err)
	}
	secView, err := tm.SoftDelete(ctx, "/sec/私密保险箱/机密/top_secret.txt", 30)
	if err != nil {
		t.Fatalf("SoftDelete crypt failed: %v", err)
	}

	// 验证 SQLite 中加密条目零明文
	secDB, err := env.st.GetTrashItem(ctx, secView.ID)
	if err != nil || secDB.DisplayName != "" || secDB.OrigVFSPath != "" || secDB.TrashVFSPath != "" {
		t.Fatalf("D-020 violation in DB: %+v err=%v", secDB, err)
	}

	// 2. GET /api/trash 聚合 Track A + Track B，且不暴露 sealed_meta_b64
	code, raw := env.doJSON(t, http.MethodGet, "/api/trash", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/trash failed %d: %s", code, string(raw))
	}
	if strings.Contains(string(raw), "sealed_meta_b64") {
		t.Fatalf("API response should not leak sealed_meta_b64: %s", string(raw))
	}
	var listOut struct {
		Items       []TrashItemDTO `json:"items"`
		AllowDelete bool           `json:"allow_delete"`
	}
	if err := json.Unmarshal(raw, &listOut); err != nil {
		t.Fatal(err)
	}
	if len(listOut.Items) != 3 || listOut.AllowDelete {
		t.Fatalf("expected 3 trash items and allow_delete=false, got %+v", listOut)
	}

	var nativeDTOID string
	var foundCrypt bool
	for _, it := range listOut.Items {
		if it.ID == secView.ID && it.IsEncrypted && it.DisplayName == "top_secret.txt" {
			foundCrypt = true
		}
		if it.Track == store.TrashTrackDriverNative && it.TrashVFSPath == "ali-native-1" {
			nativeDTOID = it.ID
		}
	}
	if !foundCrypt || nativeDTOID == "" {
		t.Fatalf("missing crypt or native trash item in API response: %+v", listOut.Items)
	}

	// 3. POST /api/trash/restore 一键还原加密区条目 & 原生轨道条目
	code, raw = env.doJSON(t, http.MethodPost, "/api/trash/restore", map[string]any{
		"ids":         []string{secView.ID, nativeDTOID},
		"on_conflict": "rename",
	})
	if code != http.StatusOK {
		t.Fatalf("POST /api/trash/restore failed %d: %s", code, string(raw))
	}
	var restOut struct {
		OK       bool `json:"ok"`
		Restored int  `json:"restored"`
	}
	_ = json.Unmarshal(raw, &restOut)
	if !restOut.OK || restOut.Restored != 2 {
		t.Fatalf("unexpected restore response: %+v", restOut)
	}
	if _, err := env.vfs.Stat(ctx, "/sec/私密保险箱/机密/top_secret.txt"); err != nil {
		t.Fatalf("expected restored crypt file at original path, got %v", err)
	}

	// 4. POST /api/trash/purge 在云端删除保护开关关闭时必须返回 403 delete_gate_disabled
	code, raw = env.doJSON(t, http.MethodPost, "/api/trash/purge", map[string]any{
		"ids": []string{plainView.ID},
	})
	if code != http.StatusForbidden || !strings.Contains(string(raw), "delete_gate_disabled") {
		t.Fatalf("expected 403 delete_gate_disabled when delete gate is off, got %d: %s", code, string(raw))
	}

	// 开启开关后 POST /api/trash/purge 成功物理清空
	if err := env.st.SetPref(ctx, prefVFSAllowDelete, "1"); err != nil {
		t.Fatal(err)
	}
	code, raw = env.doJSON(t, http.MethodPost, "/api/trash/purge", map[string]any{
		"ids": []string{plainView.ID},
	})
	if code != http.StatusOK {
		t.Fatalf("POST /api/trash/purge failed %d: %s", code, string(raw))
	}
	if _, err := env.vfs.Stat(ctx, plainView.TrashVFSPath); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("expected purged trash file removed, got %v", err)
	}
	if _, err := env.st.GetTrashItem(ctx, plainView.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("expected purged trash DB row removed, got %v", err)
	}
}
