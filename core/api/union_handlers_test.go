package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/share"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

type p506QuotaDriver struct {
	*fakedriver.FakeDriver
	quotaFn func(ctx context.Context) (driver.QuotaInfo, error)
}

func (d *p506QuotaDriver) Quota(ctx context.Context) (driver.QuotaInfo, error) {
	if d.quotaFn != nil {
		return d.quotaFn(ctx)
	}
	return d.FakeDriver.Quota(ctx)
}

type p506TestEnv struct {
	st  *store.Store
	vl  *vault.Vault
	vfs *vfs.VFS
	srv *Server
}

func p506SetupServer(t *testing.T) *p506TestEnv {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()

	dbDir := filepath.Join(tmp, "appdata")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, filepath.Join(dbDir, "p506.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	memSeal, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	vl := vault.New(memSeal)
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
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		VFS:        v,
		CryptKDF: &vfs.CryptKDFParams{
			Time:      1,
			MemoryKiB: 1024,
			Threads:   1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })

	return &p506TestEnv{
		st:  st,
		vl:  vl,
		vfs: v,
		srv: srv,
	}
}

func p506SeedDrive(
	t *testing.T,
	env *p506TestEnv,
	id string,
	driverName string,
	label string,
	vfsPath string,
	readOnly bool,
	drv driver.FSDriver,
	cryptScope *string,
) {
	t.Helper()
	ctx := context.Background()

	if err := env.st.SaveAccountWithCredential(ctx, store.Account{
		ID:            id,
		Driver:        driverName,
		Label:         label,
		PrimaryDriver: driverName,
		Status:        "ok",
	}, store.Credential{
		AccountID: id,
		Cipher:    []byte("p506-test-cipher"),
		Nonce:     []byte("0123456789ab"),
	}); err != nil {
		t.Fatalf("SaveAccountWithCredential(%s) failed: %v", id, err)
	}

	m := store.Mount{
		ID:        "mnt-" + id,
		AccountID: id,
		VFSPath:   vfsPath,
		Profile:   vfs.ProfileDocs,
		ReadOnly:  readOnly,
		AutoMount: true,
	}
	if err := env.st.SaveMount(ctx, m); err != nil {
		t.Fatalf("SaveMount(%s) failed: %v", id, err)
	}

	mountedDrv := drv
	if cryptScope != nil {
		salt, err := vfs.GenerateCryptSalt()
		if err != nil {
			t.Fatalf("GenerateCryptSalt failed: %v", err)
		}
		pass := []byte("p506-crypt-" + id)
		cipherBlob, nonce, err := env.vl.SealCredential("crypt:"+m.ID, pass)
		if err != nil {
			t.Fatalf("SealCredential failed: %v", err)
		}
		cEnv := cryptMountEnvelope{
			Enabled:      true,
			EncryptNames: true,
			ScopePrefix:  *cryptScope,
			SaltB64:      base64.RawStdEncoding.EncodeToString(salt),
			CipherB64:    base64.RawStdEncoding.EncodeToString(cipherBlob),
			NonceB64:     base64.RawStdEncoding.EncodeToString(nonce),
			UpdatedAt:    time.Now().Unix(),
		}
		rawEnv, _ := json.Marshal(cEnv)
		if err := env.st.SetPref(ctx, prefCryptMountPrefix+m.ID, string(rawEnv)); err != nil {
			t.Fatalf("SetPref crypt envelope failed: %v", err)
		}
		cd, err := vfs.NewCryptDriver(drv, vfs.CryptOptions{
			Passphrase:   string(pass),
			Salt:         salt,
			EncryptNames: true,
			ScopePrefix:  *cryptScope,
			KDF:          *env.srv.cfg.CryptKDF,
		})
		if err != nil {
			t.Fatalf("NewCryptDriver failed: %v", err)
		}
		mountedDrv = cd
	}

	if err := env.vfs.Mount(m, mountedDrv); err != nil {
		t.Fatalf("vfs.Mount(%s) failed: %v", id, err)
	}
}

func (e *p506TestEnv) doJSON(t *testing.T, method, path string, body any) (int, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.srv.BaseURL()+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.srv.AuthKey())
	req.Header.Set("X-RockPan-Client", "webview")
	req.Header.Set("Origin", e.srv.BaseURL())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	cli := &http.Client{Timeout: 15 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, raw
}

func (e *p506TestEnv) doUpload(t *testing.T, poolID, dir, onConflict, filename string, content []byte) (int, []byte) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if dir != "" {
		_ = mw.WriteField("dir", dir)
	}
	if onConflict != "" {
		_ = mw.WriteField("on_conflict", onConflict)
	}
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}

	req, err := http.NewRequest(http.MethodPost, e.srv.BaseURL()+"/api/unions/"+poolID+"/upload", &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.srv.AuthKey())
	req.Header.Set("X-RockPan-Client", "webview")
	req.Header.Set("Origin", e.srv.BaseURL())
	req.Header.Set("Content-Type", mw.FormDataContentType())

	cli := &http.Client{Timeout: 15 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, raw
}

func TestStorageQuotasHonestFallbackAPI(t *testing.T) {
	ctx := context.Background()
	env := p506SetupServer(t)
	const gib = int64(1 << 30)

	drvQuota := &p506QuotaDriver{
		FakeDriver: fakedriver.New("acc-baidu", "BaiduNetdisk", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{Total: 100 * gib, Used: 20 * gib}, nil
		},
	}
	drvNoSup := &p506QuotaDriver{
		FakeDriver: fakedriver.New("acc-139", "139Yun", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{}, errs.ErrNotSupported
		},
	}
	drvNetErr := &p506QuotaDriver{
		FakeDriver: fakedriver.New("acc-pikpak", "PikPak", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{}, errs.Wrap(errs.ErrNetwork, "PikPak", "quota", errors.New("upstream timeout"))
		},
	}
	drvCrypt := &p506QuotaDriver{
		FakeDriver: fakedriver.New("acc-crypt", "Quark", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{Total: 50 * gib, Used: 10 * gib}, nil
		},
	}

	partialScope := "/私密保险箱"
	p506SeedDrive(t, env, "acc-baidu", "BaiduNetdisk", "百度主力", "/baidu", false, drvQuota, nil)
	p506SeedDrive(t, env, "acc-139", "139Yun", "移动云盘", "/yun139", false, drvNoSup, nil)
	p506SeedDrive(t, env, "acc-pikpak", "PikPak", "PikPak 盘", "/pikpak", false, drvNetErr, nil)
	p506SeedDrive(t, env, "acc-crypt", "Quark", "含保险箱夸克", "/quark", false, drvCrypt, &partialScope)

	// 写入索引统计测试数据：确保 acc-139 有明文索引大小，acc-crypt 加密目录下密文不计入 indexed_bytes
	if err := env.st.UpsertFileIndexEntries(ctx, []store.FileIndexEntry{
		{AccountID: "acc-baidu", VFSPath: "/baidu/work.pdf", Name: "work.pdf", Ext: "pdf", Size: 4096, MTime: 1700000000},
		{AccountID: "acc-139", VFSPath: "/yun139/movie.mp4", Name: "movie.mp4", Ext: "mp4", Size: 8192, MTime: 1700000000},
		{AccountID: "acc-crypt", VFSPath: "/quark/public.txt", Name: "public.txt", Ext: "txt", Size: 1024, MTime: 1700000000},
		{AccountID: "acc-crypt", VFSPath: "/quark/私密保险箱/secret.bin", Name: "secret.bin", Ext: "bin", Size: 999999, MTime: 1700000000},
	}); err != nil {
		t.Fatalf("UpsertFileIndexEntries failed: %v", err)
	}

	code, raw := env.doJSON(t, http.MethodGet, "/api/storage/quotas", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/storage/quotas failed: status=%d body=%s", code, string(raw))
	}
	var resp struct {
		Items []StorageQuotaItemDTO `json:"items"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("unmarshal quotas failed: %v", err)
	}
	if len(resp.Items) != 4 {
		t.Fatalf("expected 4 quota items, got %d: %+v", len(resp.Items), resp.Items)
	}

	byID := make(map[string]StorageQuotaItemDTO, len(resp.Items))
	for _, it := range resp.Items {
		byID[it.AccountID] = it
	}

	baiduItem := byID["acc-baidu"]
	if !baiduItem.QuotaSupported || baiduItem.TotalBytes != 100*gib || baiduItem.UsedBytes != 20*gib || baiduItem.FreeBytes != 80*gib || baiduItem.IndexedBytes != 4096 || baiduItem.ErrMsg != "" {
		t.Fatalf("unexpected baidu quota item: %+v", baiduItem)
	}

	noSupItem := byID["acc-139"]
	if noSupItem.QuotaSupported || noSupItem.TotalBytes != 0 || noSupItem.UsedBytes != 0 || noSupItem.FreeBytes != 0 || noSupItem.IndexedBytes != 8192 || noSupItem.ErrMsg != "" {
		t.Fatalf("expected honest unsupported fallback without fake numbers or err_msg, got %+v", noSupItem)
	}

	errItem := byID["acc-pikpak"]
	if errItem.QuotaSupported || errItem.ErrMsg == "" {
		t.Fatalf("expected err_msg populated for hard quota failure while keeping siblings intact: %+v", errItem)
	}

	cryptItem := byID["acc-crypt"]
	if !cryptItem.QuotaSupported || cryptItem.IndexedBytes != 1024 {
		t.Fatalf("expected crypt scoped path excluded from indexed_bytes (want 1024), got %+v", cryptItem)
	}
}

func TestUnionPoolCRUDCryptBlockAndRoutingAPI(t *testing.T) {
	ctx := context.Background()
	env := p506SetupServer(t)
	const gib = int64(1 << 30)

	drv20 := &p506QuotaDriver{
		FakeDriver: fakedriver.New("acc-20g", "BaiduNetdisk", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{Total: 100 * gib, Used: 80 * gib}, nil
		},
	}
	drv80 := &p506QuotaDriver{
		FakeDriver: fakedriver.New("acc-80g", "Quark", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{Total: 100 * gib, Used: 20 * gib}, nil
		},
	}
	drvNoSup := &p506QuotaDriver{
		FakeDriver: fakedriver.New("acc-139", "139Yun", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{}, errs.ErrNotSupported
		},
	}
	drvWholeCrypt := fakedriver.New("acc-whole-crypt", "BaiduNetdisk", nil)
	drvScopeCrypt := fakedriver.New("acc-scope-crypt", "Quark", nil)

	wholeScope := ""
	partialScope := "/私密保险箱"
	p506SeedDrive(t, env, "acc-20g", "BaiduNetdisk", "20G盘", "/d20", false, drv20, nil)
	p506SeedDrive(t, env, "acc-80g", "Quark", "80G盘", "/d80", false, drv80, nil)
	p506SeedDrive(t, env, "acc-139", "139Yun", "139无配额盘", "/d139", false, drvNoSup, nil)
	p506SeedDrive(t, env, "acc-whole-crypt", "BaiduNetdisk", "整盘加密", "/dcrypt-full", false, drvWholeCrypt, &wholeScope)
	p506SeedDrive(t, env, "acc-scope-crypt", "Quark", "局部加密", "/dcrypt-scope", false, drvScopeCrypt, &partialScope)

	// 1. 注册临时分享并校验禁止纳入合并池
	if err := env.srv.saveTempShareMountList(ctx, []share.TempShareMountMeta{
		{ID: "shmnt-p506", AccountID: "acc-80g", Provider: "quark", ShareID: "s1", Title: "临时分享", VFSPath: "/share-p506", CreatedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Hour).Unix()},
	}); err != nil {
		t.Fatalf("saveTempShareMountList failed: %v", err)
	}
	code, raw := env.doJSON(t, http.MethodPost, "/api/unions", map[string]any{
		"name": "非法临时分享池",
		"members": []map[string]any{
			{"account_id": "shmnt-p506", "root_path": "/", "priority": 1},
		},
	})
	if code != http.StatusBadRequest {
		t.Fatalf("temp share member expected 400, got %d: %s", code, string(raw))
	}

	// 2. D-020 红线强校验：整盘加密 / 局部加密根重叠 / 局部加密子路径均必须返回 400 union_crypt_forbidden
	cryptCases := []struct {
		name      string
		accountID string
		rootPath  string
	}{
		{"whole_drive_crypt", "acc-whole-crypt", "/"},
		{"partial_scope_ancestor_root", "acc-scope-crypt", "/"},
		{"partial_scope_exact", "acc-scope-crypt", "/私密保险箱"},
		{"partial_scope_inside", "acc-scope-crypt", "/私密保险箱/secret"},
	}
	for _, tc := range cryptCases {
		t.Run(tc.name, func(t *testing.T) {
			c, r := env.doJSON(t, http.MethodPost, "/api/unions", map[string]any{
				"name": "禁止加密池-" + tc.name,
				"members": []map[string]any{
					{"account_id": "acc-20g", "root_path": "/", "priority": 1},
					{"account_id": tc.accountID, "root_path": tc.rootPath, "priority": 2},
				},
			})
			if c != http.StatusBadRequest {
				t.Fatalf("%s expected 400, got %d: %s", tc.name, c, string(r))
			}
			var errResp struct {
				Code string `json:"code"`
			}
			_ = json.Unmarshal(r, &errResp)
			if errResp.Code != "union_crypt_forbidden" {
				t.Fatalf("%s expected code=union_crypt_forbidden, got %s", tc.name, string(r))
			}
		})
	}

	// 3. 创建合法三盘合并池（20G + 80G + 139无配额盘）
	code, raw = env.doJSON(t, http.MethodPost, "/api/unions", map[string]any{
		"name":         "影音聚合池",
		"write_policy": "most_free",
		"read_policy":  "all_merge",
		"members": []map[string]any{
			{"account_id": "acc-20g", "root_path": "/", "priority": 1, "read_only": false},
			{"account_id": "acc-80g", "root_path": "/", "priority": 2, "read_only": false},
			{"account_id": "acc-139", "root_path": "/", "priority": 3, "read_only": false},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("POST /api/unions failed: status=%d body=%s", code, string(raw))
	}
	var pool UnionPoolDTO
	if err := json.Unmarshal(raw, &pool); err != nil {
		t.Fatalf("unmarshal created pool failed: %v", err)
	}
	if pool.ID == "" || pool.Name != "影音聚合池" || !pool.Enabled || len(pool.Members) != 3 {
		t.Fatalf("unexpected created pool DTO: %+v", pool)
	}

	// 4. 在成员盘种下同名目录与文件，测试 GET /api/unions/{id}/ls 合并与同名目录融合
	_ = drv20.MakeDir(ctx, "/", "Movies")
	_ = drv20.Put(ctx, "/", "alpha.txt", bytes.NewReader([]byte("alpha")), 5, time.Now())
	_ = drv80.MakeDir(ctx, "/", "Movies")
	_ = drv80.Put(ctx, "/", "beta.txt", bytes.NewReader([]byte("beta")), 4, time.Now())

	code, raw = env.doJSON(t, http.MethodGet, "/api/unions/"+pool.ID+"/ls?path=/", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/unions/%s/ls failed: %d %s", pool.ID, code, string(raw))
	}
	var lsResp struct {
		OK           bool                   `json:"ok"`
		PoolID       string                 `json:"pool_id"`
		Path         string                 `json:"path"`
		Entries      []vfs.UnionEntry       `json:"entries"`
		MemberErrors []vfs.UnionMemberError `json:"member_errors"`
	}
	if err := json.Unmarshal(raw, &lsResp); err != nil {
		t.Fatalf("unmarshal lsResp failed: %v", err)
	}
	if !lsResp.OK || lsResp.PoolID != pool.ID || len(lsResp.MemberErrors) != 0 {
		t.Fatalf("unexpected ls metadata: %+v", lsResp)
	}
	entMap := make(map[string]vfs.UnionEntry, len(lsResp.Entries))
	for _, ent := range lsResp.Entries {
		entMap[ent.Name] = ent
	}
	if movies, ok := entMap["Movies"]; !ok || !movies.IsDir || movies.SourceCount != 2 || movies.SourceAccountID != "acc-20g" {
		t.Fatalf("expected fused Movies dir with source_count=2, got %+v", movies)
	}
	if beta, ok := entMap["beta.txt"]; !ok || beta.SourceAccountID != "acc-80g" {
		t.Fatalf("expected beta.txt from acc-80g, got %+v", beta)
	}

	// 5. most_free 写入选盘：20G vs 80G 稳定写向 80G 盘，并自动创建嵌套子目录与记录 op_log
	code, raw = env.doUpload(t, pool.ID, "/inbox/2026", "ask", "report.txt", []byte("hello-union-80g"))
	if code != http.StatusOK {
		t.Fatalf("POST /api/unions/%s/upload failed: %d %s", pool.ID, code, string(raw))
	}
	var upResp struct {
		OK              bool   `json:"ok"`
		TargetAccountID string `json:"target_account_id"`
		Path            string `json:"path"`
		Name            string `json:"name"`
		Size            int64  `json:"size"`
	}
	if err := json.Unmarshal(raw, &upResp); err != nil {
		t.Fatalf("unmarshal upload resp failed: %v", err)
	}
	if !upResp.OK || upResp.TargetAccountID != "acc-80g" || upResp.Path != "/inbox/2026/report.txt" || upResp.Name != "report.txt" || upResp.Size != 15 {
		t.Fatalf("unexpected upload response: %+v", upResp)
	}
	if _, statErr := drv80.Stat(ctx, "/inbox/2026/report.txt"); statErr != nil {
		t.Fatalf("expected uploaded file on drv80, got Stat err: %v", statErr)
	}

	// 同名冲突 ask 策略返回 409 conflict
	code, _ = env.doUpload(t, pool.ID, "/inbox/2026", "ask", "report.txt", []byte("dup"))
	if code != http.StatusConflict {
		t.Fatalf("expected 409 on upload conflict with ask policy, got %d", code)
	}

	// 同名冲突 rename 策略自动重命名
	code, raw = env.doUpload(t, pool.ID, "/inbox/2026", "rename", "report.txt", []byte("renamed"))
	if code != http.StatusOK {
		t.Fatalf("expected 200 on upload conflict with rename policy, got %d: %s", code, string(raw))
	}
	if !strings.Contains(string(raw), "report (1).txt") {
		t.Fatalf("expected renamed filename report (1).txt, got %s", string(raw))
	}

	// 校验 op_log 已落盘 union_upload 审计记录
	opLogs, _, err := env.st.ListOpLogs(ctx, store.OpLogFilter{OpType: "union_upload", Limit: 10})
	if err != nil || len(opLogs) == 0 {
		t.Fatalf("expected union_upload entries in op_log, got len=%d err=%v", len(opLogs), err)
	}

	// 6. PATCH 切换为 round_robin（两盘），验证上传轮询交替落盘
	code, raw = env.doJSON(t, http.MethodPatch, "/api/unions/"+pool.ID, map[string]any{
		"write_policy": "round_robin",
		"members": []map[string]any{
			{"account_id": "acc-20g", "root_path": "/", "priority": 1},
			{"account_id": "acc-80g", "root_path": "/", "priority": 2},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("PATCH /api/unions/%s failed: %d %s", pool.ID, code, string(raw))
	}
	var targets [2]string
	for i := 0; i < 2; i++ {
		c, r := env.doUpload(t, pool.ID, "/", "overwrite", "rr.txt", []byte("rr"))
		if c != http.StatusOK {
			t.Fatalf("rr upload %d failed: %d %s", i, c, string(r))
		}
		var u struct {
			TargetAccountID string `json:"target_account_id"`
		}
		_ = json.Unmarshal(r, &u)
		targets[i] = u.TargetAccountID
	}
	if targets[0] != "acc-20g" || targets[1] != "acc-80g" {
		t.Fatalf("expected round_robin targets [acc-20g acc-80g], got %v", targets)
	}

	// 7. 若成员盘事后开启 Crypt，PATCH / ls / upload 必须即时拦截并返回 400 union_crypt_forbidden
	if err := env.st.SetPref(ctx, prefCryptMountPrefix+"mnt-acc-20g", `{"enabled":true,"encrypt_names":true,"scope_prefix":""}`); err != nil {
		t.Fatalf("SetPref crypt failed: %v", err)
	}
	code, raw = env.doJSON(t, http.MethodGet, "/api/unions/"+pool.ID+"/ls?path=/", nil)
	if code != http.StatusBadRequest || !strings.Contains(string(raw), "union_crypt_forbidden") {
		t.Fatalf("expected 400 union_crypt_forbidden on ls after crypt enabled, got %d: %s", code, string(raw))
	}
	code, raw = env.doUpload(t, pool.ID, "/", "overwrite", "blocked.txt", []byte("no"))
	if code != http.StatusBadRequest || !strings.Contains(string(raw), "union_crypt_forbidden") {
		t.Fatalf("expected 400 union_crypt_forbidden on upload after crypt enabled, got %d: %s", code, string(raw))
	}

	// 8. DELETE 删除合并池并验证列表清空
	code, raw = env.doJSON(t, http.MethodDelete, "/api/unions/"+pool.ID, nil)
	if code != http.StatusOK {
		t.Fatalf("DELETE /api/unions/%s failed: %d %s", pool.ID, code, string(raw))
	}
	code, raw = env.doJSON(t, http.MethodGet, "/api/unions", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/unions after delete failed: %d %s", code, string(raw))
	}
	var listResp struct {
		Pools []UnionPoolDTO `json:"pools"`
	}
	_ = json.Unmarshal(raw, &listResp)
	if len(listResp.Pools) != 0 {
		t.Fatalf("expected 0 pools after delete, got %+v", listResp.Pools)
	}
}
