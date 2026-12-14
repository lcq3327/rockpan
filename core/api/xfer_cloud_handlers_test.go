package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

func setupCloudAPITestEnv(t *testing.T) (*store.Store, *vfs.VFS, *fakedriver.FakeDriver, *fakedriver.FakeDriver, func(method, path string, body any) (int, []byte)) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "api_cloud_xfer.db"))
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
	plat := newS801MockPlatform()

	srcDrv := fakedriver.New("acc-api-src", "BaiduNetdisk", nil)
	dstDrv := fakedriver.New("acc-api-dst", "Quark", nil)

	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-api-src", Driver: "BaiduNetdisk", Label: "源百度盘", PrimaryDriver: "BaiduNetdisk", Status: "ok"},
		store.Mount{ID: "mnt-api-src", AccountID: "acc-api-src", VFSPath: "/src", Profile: "docs", VolumeName: "百度网盘 - A001"},
		srcDrv,
	)
	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-api-dst", Driver: "Quark", Label: "目标夸克盘", PrimaryDriver: "Quark", Status: "ok"},
		store.Mount{ID: "mnt-api-dst", AccountID: "acc-api-dst", VFSPath: "/dst", Profile: "docs", VolumeName: "夸克网盘 - B002"},
		dstDrv,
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
		Platform:   plat,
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

	return st, v, srcDrv, dstDrv, doJSON
}

func TestCloudXferBatchAndSettingsAPI(t *testing.T) {
	ctx := context.Background()
	st, v, srcDrv, _, doJSON := setupCloudAPITestEnv(t)

	_ = srcDrv.Put(ctx, "/", "doc.txt", bytes.NewReader([]byte("hello-cloud-api")), 15, time.Now())
	_ = srcDrv.Put(ctx, "/", "move.txt", bytes.NewReader([]byte("move-me-safely")), 14, time.Now())

	// 1. 验证 GET/POST /api/xfer/cloud-settings
	code, raw := doJSON(http.MethodGet, "/api/xfer/cloud-settings", nil)
	if code != http.StatusOK {
		t.Fatalf("GET cloud-settings 状态异常 %d: %s", code, string(raw))
	}
	var setResp map[string]any
	_ = json.Unmarshal(raw, &setResp)
	if setResp["default_conflict_policy"] != "rename" {
		t.Fatalf("默认冲突策略应为 rename: %v", setResp)
	}

	if code, raw = doJSON(http.MethodPost, "/api/xfer/cloud-settings", map[string]any{
		"default_conflict_policy": "invalid",
	}); code != http.StatusBadRequest {
		t.Fatalf("非法策略应返回 400，实际 %d: %s", code, string(raw))
	}

	if code, raw = doJSON(http.MethodPost, "/api/xfer/cloud-settings", map[string]any{
		"default_conflict_policy": "skip",
	}); code != http.StatusOK {
		t.Fatalf("POST cloud-settings skip 失败 %d: %s", code, string(raw))
	}

	// 2. 验证 POST /api/xfer/cloud-batch copy 异步入队并完成
	code, raw = doJSON(http.MethodPost, "/api/xfer/cloud-batch", map[string]any{
		"src_paths": []string{"/src/doc.txt"},
		"dst_dir":   "/dst",
		"mode":      "copy",
	})
	if code != http.StatusOK {
		t.Fatalf("POST cloud-batch copy 失败 %d: %s", code, string(raw))
	}
	var copyResp struct {
		OK             bool             `json:"ok"`
		ConflictPolicy string           `json:"conflict_policy"`
		EnqueuedCount  int              `json:"enqueued_count"`
		Tasks          []store.XferTask `json:"tasks"`
	}
	if err := json.Unmarshal(raw, &copyResp); err != nil || !copyResp.OK || copyResp.EnqueuedCount != 1 {
		t.Fatalf("cloud-batch copy 返回体异常: %s", string(raw))
	}
	if copyResp.ConflictPolicy != "skip" {
		t.Fatalf("未显式指定 on_conflict 时应继承持久化的 skip 策略，实际: %s", copyResp.ConflictPolicy)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tk, gErr := st.GetXferTask(ctx, copyResp.Tasks[0].ID)
		if gErr == nil && tk.Status == "done" {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if ent, sErr := v.Stat(ctx, "/dst/doc.txt"); sErr != nil || ent.Size != 15 {
		t.Fatalf("异步跨盘复制目标文件异常: ent=%+v err=%v", ent, sErr)
	}

	// 3. 验证 delete_gate 关闭时 POST /api/xfer/cloud-batch move 返回 403 + delete_gate_disabled
	code, raw = doJSON(http.MethodPost, "/api/xfer/cloud-batch", map[string]any{
		"src_paths": []string{"/src/move.txt"},
		"dst_dir":   "/dst",
		"mode":      "move",
	})
	if code != http.StatusForbidden {
		t.Fatalf("关闭删除保护时跨盘移动应返回 403，实际 %d: %s", code, string(raw))
	}
	var errPayload map[string]any
	_ = json.Unmarshal(raw, &errPayload)
	if errPayload["code"] != "delete_gate_disabled" {
		t.Fatalf("错误码应为 delete_gate_disabled: %v", errPayload)
	}

	// 4. 开启 allow_delete 后跨盘移动成功并清理源文件
	if c, r := doJSON(http.MethodPost, "/api/vfs/settings", map[string]any{"allow_delete": true}); c != http.StatusOK {
		t.Fatalf("开启 allow_delete 失败 %d: %s", c, string(r))
	}
	code, raw = doJSON(http.MethodPost, "/api/xfer/cloud-batch", map[string]any{
		"src_paths":   []string{"/src/move.txt"},
		"dst_dir":     "/dst",
		"mode":        "move",
		"on_conflict": "rename",
	})
	if code != http.StatusOK {
		t.Fatalf("开启删除保护后跨盘移动应成功 %d: %s", code, string(raw))
	}
	var moveResp struct {
		Tasks []store.XferTask `json:"tasks"`
	}
	_ = json.Unmarshal(raw, &moveResp)
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tk, gErr := st.GetXferTask(ctx, moveResp.Tasks[0].ID)
		if gErr == nil && tk.Status == "done" {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if _, sErr := v.Stat(ctx, "/dst/move.txt"); sErr != nil {
		t.Fatalf("跨盘移动后目标文件应存在: %v", sErr)
	}
	if _, sErr := v.Stat(ctx, "/src/move.txt"); sErr == nil {
		t.Fatalf("跨盘移动完成后源文件应已被清理")
	}
}
