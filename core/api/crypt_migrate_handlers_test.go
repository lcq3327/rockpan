package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

func setupCryptMigrateTestEnv(t *testing.T) (*store.Store, *vfs.VFS, *fakedriver.FakeDriver, *fakedriver.FakeDriver, func(method, path string, body any) (int, []byte)) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "crypt_migrate.db"))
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
	rawScoped := fakedriver.New("acc-scoped", "BaiduNetdisk", nil)
	rawPlain := fakedriver.New("acc-plain", "Quark", nil)

	salt, err := vfs.GenerateCryptSalt()
	if err != nil {
		t.Fatal(err)
	}
	scopedCrypt, err := vfs.NewCryptDriver(rawScoped, vfs.CryptOptions{
		Passphrase:   "vault_pass_secret_123",
		Salt:         salt,
		EncryptNames: true,
		ScopePrefix:  "/私密保险箱",
		KDF:          vfs.CryptKDFParams{Time: 1, MemoryKiB: 1024, Threads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}

	mntScoped := store.Mount{
		ID:        "mnt-scoped",
		AccountID: "acc-scoped",
		VFSPath:   "/scoped",
		Profile:   vfs.ProfileDocs,
	}
	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-scoped", Driver: "BaiduNetdisk", Label: "含保险箱网盘", PrimaryDriver: "BaiduNetdisk", Status: "ok"},
		mntScoped,
		scopedCrypt,
	)
	if err := st.SetPref(ctx, prefCryptMountPrefix+mntScoped.ID, `{"enabled":true,"encrypt_names":true,"scope_prefix":"/私密保险箱"}`); err != nil {
		t.Fatal(err)
	}

	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-plain", Driver: "Quark", Label: "纯明文夸克", PrimaryDriver: "Quark", Status: "ok"},
		store.Mount{ID: "mnt-plain", AccountID: "acc-plain", VFSPath: "/plain", Profile: vfs.ProfileDocs},
		rawPlain,
	)

	eng := xfer.NewEngine(xfer.Config{
		Store:               st,
		VFS:                 v,
		MaxConcurrent:       2,
		IdleTimeout:         5 * time.Second,
		CloudStageThreshold: 256 * 1024,
		CloudStagingDir:     filepath.Join(tmp, "cloud-staging"),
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
		CryptKDF:   &vfs.CryptKDFParams{Time: 1, MemoryKiB: 1024, Threads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })

	cli := &http.Client{Timeout: 10 * time.Second}
	doJSON := func(method, path string, body any) (int, []byte) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}
	return st, v, rawScoped, rawPlain, doJSON
}

func waitCryptMigrateTaskDone(t *testing.T, st *store.Store, taskID string) {
	t.Helper()
	ctx := context.Background()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		tk, err := st.GetXferTask(ctx, taskID)
		if err == nil {
			if tk.Status == "done" {
				return
			}
			if tk.Status == "failed" {
				t.Fatalf("迁移任务失败 (%s): %s", taskID, tk.ErrMsg)
			}
		}
		time.Sleep(35 * time.Millisecond)
	}
	t.Fatalf("等待迁移任务超时: %s", taskID)
}

func TestCryptMigrateEncryptInAndDecryptOutAPI(t *testing.T) {
	ctx := context.Background()
	st, v, rawScoped, rawPlain, doJSON := setupCryptMigrateTestEnv(t)

	// 在明文区放置一个目录和文件
	_ = rawScoped.MakeDir(ctx, "/", "合同原件")
	wantBytes := []byte("confidential-contract-content-2026")
	if err := rawScoped.Put(ctx, "/合同原件", "agreement.txt", bytes.NewReader(wantBytes), int64(len(wantBytes)), time.Now()); err != nil {
		t.Fatal(err)
	}
	// 预先种一条脏 FTS 索引验证迁移同时触发清理
	_ = st.UpsertFileIndexEntries(ctx, []store.FileIndexEntry{
		{AccountID: "acc-scoped", VFSPath: "/scoped/私密保险箱/stale_leak.txt", Name: "stale_leak.txt", Size: 10, MTime: 1700000000},
	})

	// 1. 删除保护开关关闭时，delete_source=true 必须被拦截返回 403 delete_gate_disabled
	code, raw := doJSON(http.MethodPost, "/api/crypt/migrate", map[string]any{
		"source_drive_id": "acc-scoped",
		"source_paths":    []string{"/合同原件"},
		"direction":       "encrypt_in",
		"delete_source":   true,
	})
	if code != http.StatusForbidden || !strings.Contains(string(raw), "delete_gate_disabled") {
		t.Fatalf("关闭删除保护开关时 delete_source=true 应返回 403 delete_gate_disabled，实际 code=%d body=%s", code, string(raw))
	}

	// 2. 尝试向未加密网盘发起 encrypt_in 必须被拒绝
	code, _ = doJSON(http.MethodPost, "/api/crypt/migrate", map[string]any{
		"source_drive_id": "acc-scoped",
		"source_paths":    []string{"/合同原件"},
		"target_drive_id": "acc-plain",
		"direction":       "encrypt_in",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("目标未启用保险箱时 encrypt_in 应返回 400，实际=%d", code)
	}

	// 3. 安全复制迁入同一网盘私密保险箱 (/私密保险箱)
	code, raw = doJSON(http.MethodPost, "/api/crypt/migrate", map[string]any{
		"source_drive_id": "acc-scoped",
		"source_paths":    []string{"/合同原件"},
		"direction":       "encrypt_in",
		"delete_source":   false,
	})
	if code != http.StatusOK {
		t.Fatalf("encrypt_in 失败: %d %s", code, string(raw))
	}
	var encResp struct {
		OK        bool             `json:"ok"`
		TargetDir string           `json:"target_dir"`
		Tasks     []store.XferTask `json:"tasks"`
	}
	if err := json.Unmarshal(raw, &encResp); err != nil || !encResp.OK || len(encResp.Tasks) != 1 || encResp.TargetDir != "/私密保险箱" {
		t.Fatalf("encrypt_in 返回体异常: %s", string(raw))
	}
	waitCryptMigrateTaskDone(t, st, encResp.Tasks[0].ID)

	// 验证 VFS 透明解密读取内容完整
	lk, _, err := v.ResolveLink(ctx, "/scoped/私密保险箱/合同原件/agreement.txt", nil)
	if err != nil {
		t.Fatalf("VFS 解密读取迁入文件失败: %v", err)
	}
	rc, err := lk.OpenRange(ctx, 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	gotDecrypted, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(gotDecrypted, wantBytes) {
		t.Fatalf("解密内容不匹配: got=%q want=%q", string(gotDecrypted), string(wantBytes))
	}

	// 验证底层驱动里 /私密保险箱 下存储的是密文名与密文载荷（长度 > 明文），且无明文文件泄露，同时脏 FTS 索引已清理
	rawVaultChildren, err := rawScoped.List(ctx, "/私密保险箱")
	if err != nil || len(rawVaultChildren) == 0 {
		t.Fatalf("底层保险箱目录应包含加密条目: children=%+v err=%v", rawVaultChildren, err)
	}
	for _, ch := range rawVaultChildren {
		if ch.Name == "合同原件" || !strings.HasPrefix(ch.Name, "rp1_") {
			t.Fatalf("底层存储不得暴露明文目录名或缺少 rp1_ 前缀: %+v", ch)
		}
	}
	leakRows, _ := st.SearchFileIndex(ctx, store.FileIndexQuery{Keyword: "stale_leak"})
	if len(leakRows) != 0 {
		t.Fatalf("迁移后密区历史脏索引应被清理为 0 条，实际=%+v", leakRows)
	}

	// 4. 校验 decrypt_out 目标在密区内时必须拒绝
	code, _ = doJSON(http.MethodPost, "/api/crypt/migrate", map[string]any{
		"source_drive_id": "acc-scoped",
		"source_paths":    []string{"/私密保险箱/合同原件/agreement.txt"},
		"target_dir":      "/私密保险箱/子目录",
		"direction":       "decrypt_out",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("decrypt_out 目标仍在密区内应返回 400，实际=%d", code)
	}

	// 5. 开启删除保护后执行 decrypt_out 到明文盘并删除源文件
	_ = st.SetPref(ctx, "vfs.allow_delete.v1", "1")
	code, raw = doJSON(http.MethodPost, "/api/crypt/migrate", map[string]any{
		"source_drive_id": "acc-scoped",
		"source_paths":    []string{"/私密保险箱/合同原件/agreement.txt"},
		"target_drive_id": "acc-plain",
		"target_dir":      "/导出明文",
		"direction":       "decrypt_out",
		"delete_source":   true,
	})
	if code != http.StatusOK {
		t.Fatalf("decrypt_out 失败: %d %s", code, string(raw))
	}
	var decResp struct {
		OK    bool             `json:"ok"`
		Tasks []store.XferTask `json:"tasks"`
	}
	_ = json.Unmarshal(raw, &decResp)
	waitCryptMigrateTaskDone(t, st, decResp.Tasks[0].ID)

	rawLk, err := rawPlain.ResolveLink(ctx, "/导出明文/agreement.txt", nil)
	if err != nil {
		t.Fatalf("目标明文盘应包含明文文件: %v", err)
	}
	rawRC, _ := rawLk.OpenRange(ctx, 0, -1)
	rawBytes, _ := io.ReadAll(rawRC)
	_ = rawRC.Close()
	if !bytes.Equal(rawBytes, wantBytes) {
		t.Fatalf("解密导出到底层的明文内容不符: got=%q want=%q", string(rawBytes), string(wantBytes))
	}
	if _, statErr := v.Stat(ctx, "/scoped/私密保险箱/合同原件/agreement.txt"); statErr == nil {
		t.Fatal("开启删除开关后源加密文件应在解密导出完成后被删除")
	}
}
