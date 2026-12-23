package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/share"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

func TestWorkspaceDefaultLocationAuthAndValidation(t *testing.T) {
	env := p506SetupServer(t)

	// 未鉴权请求必须 401。
	req, err := http.NewRequest(http.MethodGet, env.srv.BaseURL()+"/api/settings/default-location", nil)
	if err != nil {
		t.Fatal(err)
	}
	cli := &http.Client{Timeout: 5 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauth, got %d", resp.StatusCode)
	}

	// 默认值为 root。
	code, raw := env.doJSON(t, http.MethodGet, "/api/settings/default-location", nil)
	if code != http.StatusOK {
		t.Fatalf("GET default-location failed: %d %s", code, string(raw))
	}
	var loc WorkspaceDefaultLocationDTO
	if err := json.Unmarshal(raw, &loc); err != nil {
		t.Fatal(err)
	}
	if loc.Kind != "root" {
		t.Fatalf("expected default kind=root, got %+v", loc)
	}

	// 拒绝不存在的网盘 ID。
	code, _ = env.doJSON(t, http.MethodPost, "/api/settings/default-location", map[string]any{
		"kind":     "drive",
		"drive_id": "non-existent",
		"path":     "/",
	})
	if code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown drive, got %d", code)
	}

	// 拒绝越界路径。
	drv := fakedriver.New("acc-def-1", "WebDAV", nil)
	p506SeedDrive(t, env, "acc-def-1", "WebDAV", "主盘", "/acc-def-1", false, drv, nil)
	code, _ = env.doJSON(t, http.MethodPost, "/api/settings/default-location", map[string]any{
		"kind":     "drive",
		"drive_id": "acc-def-1",
		"path":     "/../escape",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for path traversal, got %d", code)
	}
}

func TestUnionDriveBridgeLifecycleAndOps(t *testing.T) {
	env := p506SetupServer(t)
	ctx := context.Background()

	// 先种入两个常规盘和一个临时分享盘。
	d1 := &p506QuotaDriver{
		FakeDriver: fakedriver.New("acc-a", "WebDAV", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{Total: 1000, Used: 250}, nil
		},
	}
	d2 := &p506QuotaDriver{
		FakeDriver: fakedriver.New("acc-b", "WebDAV", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{Total: 2000, Used: 500}, nil
		},
	}
	p506SeedDrive(t, env, "acc-a", "WebDAV", "网盘A", "/acc-a", false, d1, nil)
	p506SeedDrive(t, env, "acc-b", "WebDAV", "网盘B", "/acc-b", false, d2, nil)
	if err := env.st.SaveMount(ctx, store.Mount{ID: "mnt-acc-a", AccountID: "acc-a", VFSPath: "/acc-a", Letter: "R:"}); err != nil {
		t.Fatal(err)
	}
	if err := env.srv.saveTempShareMountList(ctx, []share.TempShareMountMeta{
		{
			ID:        "shmnt-test-1",
			AccountID: "acc-a",
			Provider:  "quark",
			Title:     "临时分享测试",
			VFSPath:   "/shmnt-test-1",
			CreatedAt: time.Now().Unix(),
			ExpiresAt: time.Now().Add(time.Hour).Unix(),
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 预先写入不同成员文件与同名目录。
	if err := env.vfs.MakeDir(ctx, "/acc-a/shared"); err != nil {
		t.Fatal(err)
	}
	if err := env.vfs.MakeDir(ctx, "/acc-b/shared"); err != nil {
		t.Fatal(err)
	}
	if err := env.vfs.PutStream(ctx, "/acc-a/hello.txt", strings.NewReader("hello from A"), 12, time.Now(), true); err != nil {
		t.Fatal(err)
	}
	if err := env.vfs.PutStream(ctx, "/acc-b/shared/note.md", strings.NewReader("# from B"), 8, time.Now(), true); err != nil {
		t.Fatal(err)
	}

	// 创建多盘合并池：应自动将 default_location 设为该池根目录。
	code, raw := env.doJSON(t, http.MethodPost, "/api/unions", map[string]any{
		"name":         "工作聚合池",
		"write_policy": store.UnionWriteMostFree,
		"read_policy":  store.UnionReadAllMerge,
		"enabled":      true,
		"members": []store.UnionMember{
			{AccountID: "acc-a", RootPath: "/", Priority: 1, ReadOnly: false},
			{AccountID: "acc-b", RootPath: "/", Priority: 2, ReadOnly: false},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("create union failed: %d %s", code, string(raw))
	}
	var created UnionPoolDTO
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatal(err)
	}

	// 校验 GET /api/settings/default-location。
	code, raw = env.doJSON(t, http.MethodGet, "/api/settings/default-location", nil)
	if code != http.StatusOK {
		t.Fatalf("GET default-location failed: %d %s", code, string(raw))
	}
	var defLoc WorkspaceDefaultLocationDTO
	if err := json.Unmarshal(raw, &defLoc); err != nil {
		t.Fatal(err)
	}
	if defLoc.Kind != "drive" || defLoc.DriveID != created.ID || defLoc.Path != "/" {
		t.Fatalf("expected default_location pointing to %s /, got %+v", created.ID, defLoc)
	}

	// 校验 GET /api/drives 排序：合并池必须在所有已连接网盘和临时分享上方。
	code, raw = env.doJSON(t, http.MethodGet, "/api/drives", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/drives failed: %d %s", code, string(raw))
	}
	var listResp struct {
		Drives          []DriveEntityDTO            `json:"drives"`
		DefaultLocation WorkspaceDefaultLocationDTO `json:"default_location"`
	}
	if err := json.Unmarshal(raw, &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Drives) != 4 {
		t.Fatalf("expected 4 drives (1 union + 2 regular + 1 temp share), got %d", len(listResp.Drives))
	}
	first := listResp.Drives[0]
	if first.ID != created.ID || !first.IsUnionPool || !first.Mounted || first.Status != "ok" {
		t.Fatalf("expected union pool first and mounted, got %+v", first)
	}
	if first.Quota.Total != 3000 || first.Quota.Used != 750 {
		t.Fatalf("expected aggregated quota 750/3000, got %+v", first.Quota)
	}
	if first.UnionMemberCount != 2 {
		t.Fatalf("expected union_member_count=2, got %d", first.UnionMemberCount)
	}
	if listResp.Drives[1].IsUnionPool || listResp.Drives[2].IsUnionPool {
		t.Fatalf("non-union drives should follow union pool")
	}
	if !listResp.Drives[3].IsTempShare {
		t.Fatalf("temp share drive should be last, got %+v", listResp.Drives[3])
	}
	if listResp.DefaultLocation.Kind != "drive" || listResp.DefaultLocation.DriveID != created.ID {
		t.Fatalf("expected listDrives default_location=%s, got %+v", created.ID, listResp.DefaultLocation)
	}

	// 校验 GET /api/drives/{poolID}/files 聚合、源路径标注与子目录浏览。
	code, raw = env.doJSON(t, http.MethodGet, "/api/drives/"+created.ID+"/files?path=/&sort_by=name&order=asc", nil)
	if code != http.StatusOK {
		t.Fatalf("GET union drive files failed: %d %s", code, string(raw))
	}
	var filesResp struct {
		DriveID string              `json:"drive_id"`
		Entries []DriveFileEntryDTO `json:"entries"`
	}
	if err := json.Unmarshal(raw, &filesResp); err != nil {
		t.Fatal(err)
	}
	if len(filesResp.Entries) != 2 {
		t.Fatalf("expected 2 merged root entries, got %+v", filesResp.Entries)
	}
	if !filesResp.Entries[0].IsDir || filesResp.Entries[0].Name != "shared" || filesResp.Entries[0].SourceCount != 2 {
		t.Fatalf("expected merged dir 'shared' with source_count=2, got %+v", filesResp.Entries[0])
	}
	if filesResp.Entries[1].Name != "hello.txt" || filesResp.Entries[1].SourceDriveID != "acc-a" || filesResp.Entries[1].SourcePath != "/hello.txt" {
		t.Fatalf("expected hello.txt sourced from acc-a /hello.txt, got %+v", filesResp.Entries[1])
	}
	if strings.Contains(filesResp.Entries[1].SourcePath, "/acc-a/") {
		t.Fatalf("source_path must not leak internal vfs_path: %q", filesResp.Entries[1].SourcePath)
	}

	// 校验 /api/drives/{poolID}/upload 路由到剩余空间最大的成员（acc-b）。
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("dir", "/")
	fw, _ := mw.CreateFormFile("file", "uploaded.txt")
	_, _ = fw.Write([]byte("union upload data"))
	_ = mw.Close()
	upReq, _ := http.NewRequest(http.MethodPost, env.srv.BaseURL()+"/api/drives/"+created.ID+"/upload", &buf)
	upReq.Header.Set("Authorization", "Bearer "+env.srv.AuthKey())
	upReq.Header.Set("X-RockPan-Client", "webview")
	upReq.Header.Set("Origin", env.srv.BaseURL())
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upResp, err := (&http.Client{Timeout: 10 * time.Second}).Do(upReq)
	if err != nil {
		t.Fatal(err)
	}
	upBody, _ := io.ReadAll(upResp.Body)
	_ = upResp.Body.Close()
	if upResp.StatusCode != http.StatusOK {
		t.Fatalf("union drive upload failed: %d %s", upResp.StatusCode, string(upBody))
	}
	if !strings.Contains(string(upBody), `"target_account_id":"acc-b"`) {
		t.Fatalf("expected upload routed to acc-b (most free), got %s", string(upBody))
	}

	// 校验 mkdir / create-file / write-target / stat / preview / save-text。
	code, raw = env.doJSON(t, http.MethodPost, "/api/drives/"+created.ID+"/mkdir", map[string]any{
		"parent_path": "/",
		"name":        "newdir",
	})
	if code != http.StatusOK {
		t.Fatalf("union mkdir failed: %d %s", code, string(raw))
	}

	code, raw = env.doJSON(t, http.MethodPost, "/api/drives/"+created.ID+"/create-file", map[string]any{
		"parent_path": "/newdir",
		"name":        "draft.md",
	})
	if code != http.StatusOK {
		t.Fatalf("union create-file failed: %d %s", code, string(raw))
	}

	code, raw = env.doJSON(t, http.MethodGet, "/api/drives/"+created.ID+"/write-target?dir=/newdir", nil)
	if code != http.StatusOK || !strings.Contains(string(raw), `"target_account_id":"acc-b"`) {
		t.Fatalf("union write-target failed: %d %s", code, string(raw))
	}

	code, raw = env.doJSON(t, http.MethodGet, "/api/drives/"+created.ID+"/stat?path=/", nil)
	if code != http.StatusOK {
		t.Fatalf("union stat root failed: %d %s", code, string(raw))
	}
	var stDTO DriveEntryStatDTO
	if err := json.Unmarshal(raw, &stDTO); err != nil {
		t.Fatal(err)
	}
	if !stDTO.IsDir || stDTO.Name != "工作聚合池" || stDTO.ItemCount < 4 {
		t.Fatalf("unexpected union root stat: %+v", stDTO)
	}

	code, raw = env.doJSON(t, http.MethodGet, "/api/drives/"+created.ID+"/preview?path=/shared/note.md", nil)
	if code != http.StatusOK || string(raw) != "# from B" {
		t.Fatalf("union preview failed: %d %q", code, string(raw))
	}

	code, raw = env.doJSON(t, http.MethodPost, "/api/drives/"+created.ID+"/save-text", map[string]any{
		"path":    "/shared/note.md",
		"content": "# updated via union",
		"force":   true,
	})
	if code != http.StatusOK {
		t.Fatalf("union save-text failed: %d %s", code, string(raw))
	}

	code, raw = env.doJSON(t, http.MethodGet, "/api/drives/"+created.ID+"/preview?path=/shared/note.md", nil)
	if code != http.StatusOK || string(raw) != "# updated via union" {
		t.Fatalf("union preview after save failed: %d %q", code, string(raw))
	}

	// 校验快捷收藏支持合并池 virtual drive。
	code, raw = env.doJSON(t, http.MethodPost, "/api/quick-access/favorites", map[string]any{
		"drive_id": created.ID,
		"path":     "/shared",
		"name":     "shared",
		"is_dir":   true,
	})
	if code != http.StatusOK {
		t.Fatalf("quick access favorite on union failed: %d %s", code, string(raw))
	}
	if !strings.Contains(string(raw), `"drive_name":"工作聚合池"`) {
		t.Fatalf("expected union drive_name in favorites, got %s", string(raw))
	}

	// 校验停用后从 /api/drives 消失并自动清空 default_location。
	code, raw = env.doJSON(t, http.MethodPatch, "/api/unions/"+created.ID, map[string]any{"enabled": false})
	if code != http.StatusOK {
		t.Fatalf("disable union failed: %d %s", code, string(raw))
	}
	code, raw = env.doJSON(t, http.MethodGet, "/api/drives", nil)
	if code != http.StatusOK {
		t.Fatal(code)
	}
	if err := json.Unmarshal(raw, &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.DefaultLocation.Kind != "root" {
		t.Fatalf("expected default_location reset to root after disable, got %+v", listResp.DefaultLocation)
	}
	for _, d := range listResp.Drives {
		if d.ID == created.ID {
			t.Fatalf("disabled union pool should not appear in /api/drives")
		}
	}

	// 重新启用并设为默认，验证删除同样清空 default_location。
	code, _ = env.doJSON(t, http.MethodPatch, "/api/unions/"+created.ID, map[string]any{"enabled": true})
	if code != http.StatusOK {
		t.Fatalf("re-enable union failed: %d", code)
	}
	code, _ = env.doJSON(t, http.MethodPost, "/api/settings/default-location", map[string]any{
		"kind":     "drive",
		"drive_id": created.ID,
		"path":     "/",
	})
	if code != http.StatusOK {
		t.Fatalf("set default-location failed: %d", code)
	}
	code, _ = env.doJSON(t, http.MethodDelete, "/api/unions/"+created.ID, nil)
	if code != http.StatusOK {
		t.Fatalf("delete union failed: %d", code)
	}
	code, raw = env.doJSON(t, http.MethodGet, "/api/settings/default-location", nil)
	if code != http.StatusOK {
		t.Fatal(code)
	}
	if err := json.Unmarshal(raw, &defLoc); err != nil {
		t.Fatal(err)
	}
	if defLoc.Kind != "root" {
		t.Fatalf("expected default_location reset to root after delete, got %+v", defLoc)
	}
}

func TestWorkspaceDefaultLocationMigrationRoundTrip(t *testing.T) {
	oldKDF := migrationTestKDF
	migrationTestKDF = &vault.KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	t.Cleanup(func() { migrationTestKDF = oldKDF })

	src := p506SetupServer(t)
	ctx := context.Background()
	p506SeedDrive(t, src, "acc-mig", "WebDAV", "迁移盘", "/acc-mig", false, fakedriver.New("acc-mig", "WebDAV", nil), nil)
	cipherBlob, nonce, err := src.vl.SealCredential("acc-mig", []byte(`{"url":"https://example.invalid"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := src.st.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-mig",
		Driver:        "WebDAV",
		Label:         "迁移盘",
		PrimaryDriver: "WebDAV",
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-mig",
		Cipher:    cipherBlob,
		Nonce:     nonce,
	}); err != nil {
		t.Fatal(err)
	}

	code, raw := src.doJSON(t, http.MethodPost, "/api/unions", map[string]any{
		"name":    "迁移合并池",
		"enabled": true,
		"members": []store.UnionMember{
			{AccountID: "acc-mig", RootPath: "/", Priority: 1},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("create union failed: %d %s", code, string(raw))
	}
	var created UnionPoolDTO
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatal(err)
	}

	code, bundleBytes := src.doJSON(t, http.MethodPost, "/api/migration/export", map[string]any{
		"passphrase": "test-migration-passphrase-123",
	})
	if code != http.StatusOK {
		t.Fatalf("export failed: %d %s", code, string(bundleBytes))
	}

	dst := p506SetupServer(t)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("passphrase", "test-migration-passphrase-123")
	_ = mw.WriteField("conflict_policy", "overwrite")
	fw, _ := mw.CreateFormFile("file", filepath.Base("backup.rpbak"))
	_, _ = fw.Write(bundleBytes)
	_ = mw.Close()

	req, _ := http.NewRequest(http.MethodPost, dst.srv.BaseURL()+"/api/migration/import", &body)
	req.Header.Set("Authorization", "Bearer "+dst.srv.AuthKey())
	req.Header.Set("X-RockPan-Client", "webview")
	req.Header.Set("Origin", dst.srv.BaseURL())
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	impRaw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("import failed: %d %s", resp.StatusCode, string(impRaw))
	}

	savedPref, err := dst.st.GetPref(ctx, PrefWorkspaceDefaultLocation)
	if err != nil {
		t.Fatalf("expected PrefWorkspaceDefaultLocation restored, got err=%v", err)
	}
	var loc WorkspaceDefaultLocationDTO
	if err := json.Unmarshal([]byte(savedPref), &loc); err != nil {
		t.Fatal(err)
	}
	if loc.Kind != "drive" || loc.DriveID != created.ID || loc.Path != "/" {
		t.Fatalf("unexpected restored default_location: %+v", loc)
	}
}
