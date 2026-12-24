package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

func setupFolderUploadTestServer(t *testing.T) (*Server, *store.Store, *vfs.VFS, *fakedriver.FakeDriver, string, string) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	dbDir := filepath.Join(tmp, "rockpan-data")
	if err := os.MkdirAll(dbDir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, filepath.Join(dbDir, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	accID := "acc-fup-1"
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "Quark",
		Label:         "文件夹上传测试盘",
		PrimaryDriver: "Quark",
	}, store.Credential{
		AccountID: accID,
		Cipher:    []byte{1},
		Nonce:     []byte("123456789012"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMount(ctx, store.Mount{
		ID:        "mnt-fup-1",
		AccountID: accID,
		VFSPath:   "/quark",
		Profile:   vfs.ProfileDocs,
	}); err != nil {
		t.Fatal(err)
	}

	fake := fakedriver.New(accID, "Quark", nil)
	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "stage")})
	if err := v.Mount(store.Mount{
		ID:        "mnt-fup-1",
		AccountID: accID,
		VFSPath:   "/quark",
		Profile:   vfs.ProfileDocs,
	}, fake); err != nil {
		t.Fatal(err)
	}

	eng := xfer.NewEngine(xfer.Config{
		Store:               st,
		VFS:                 v,
		MaxConcurrent:       2,
		IdleTimeout:         5 * time.Second,
		ChunkSize:           64 * 1024,
		MultiChunkThreshold: 100 * 1024 * 1024,
		Watchdog:            xfer.WatchdogConfig{Disabled: true},
	})
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		VFS:        v,
		Xfer:       eng,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })

	return srv, st, v, fake, accID, tmp
}

func TestFolderUploadEnsureDirAndMkdirFlags(t *testing.T) {
	ctx := context.Background()
	srv, _, v, fake, accID, _ := setupFolderUploadTestServer(t)
	cli := &http.Client{}

	// 1. POST /api/drives/{id}/upload 带 ensure_dir=1 自动建多层目录并写入文件。
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("dir", "/嵌套目录/二级/三级")
	_ = mw.WriteField("on_conflict", "rename")
	_ = mw.WriteField("ensure_dir", "1")
	fw, err := mw.CreateFormFile("file", "notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("nested-folder-upload-ok")
	_, _ = fw.Write(payload)
	_ = mw.Close()

	req, err := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/drives/"+accID+"/upload", &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+srv.authKey)
	req.Header.Set("X-RockPan-Client", "webview")
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ensure_dir=1 上传失败: HTTP %d %s", resp.StatusCode, string(raw))
	}
	ent, err := v.Stat(ctx, "/quark/嵌套目录/二级/三级/notes.txt")
	if err != nil || ent.IsDir || ent.Size != int64(len(payload)) {
		t.Fatalf("期望自动创建多层目录并落盘 notes.txt，实际 ent=%+v err=%v", ent, err)
	}

	// 2. POST /api/drives/{id}/mkdir 支持 recursive=true 与 ensure_existing=true。
	code, raw := doAuthedAPI(t, cli, srv, http.MethodPost, "/api/drives/"+accID+"/mkdir", map[string]any{
		"parent_path":     "/a/b/c",
		"name":            "empty_leaf",
		"recursive":       true,
		"ensure_existing": true,
	})
	if code != http.StatusOK {
		t.Fatalf("recursive mkdir 失败: HTTP %d %s", code, string(raw))
	}
	if ent, err := v.Stat(ctx, "/quark/a/b/c/empty_leaf"); err != nil || !ent.IsDir {
		t.Fatalf("期望 /quark/a/b/c/empty_leaf 已创建为目录，实际 ent=%+v err=%v", ent, err)
	}

	// 幂等再次创建返回 200 且 already_exists=true。
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/drives/"+accID+"/mkdir", map[string]any{
		"parent_path":     "/a/b/c",
		"name":            "empty_leaf",
		"recursive":       true,
		"ensure_existing": true,
	})
	if code != http.StatusOK {
		t.Fatalf("幂等 mkdir 失败: HTTP %d %s", code, string(raw))
	}
	var mkResp map[string]any
	_ = json.Unmarshal(raw, &mkResp)
	if mkResp["already_exists"] != true {
		t.Fatalf("期望 already_exists=true，实际=%s", string(raw))
	}

	// 同名普通文件存在时必须报错，不能吞错为成功。
	_ = fake.Put(ctx, "/", "occupied", bytes.NewReader([]byte("x")), 1, time.Now())
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/drives/"+accID+"/mkdir", map[string]any{
		"parent_path":     "/",
		"name":            "occupied",
		"ensure_existing": true,
	})
	if code != http.StatusConflict && code != http.StatusBadRequest {
		t.Fatalf("同名普通文件存在时 ensure_existing 应报错 (409/400)，实际 HTTP %d %s", code, string(raw))
	}
}

func TestBatchUploadRecursiveAndEmptyFolders(t *testing.T) {
	ctx := context.Background()
	srv, st, v, _, accID, tmp := setupFolderUploadTestServer(t)
	cli := &http.Client{}

	// 1. 构造含多层子目录、空目录、多个文件及敏感文件 vault.key 的本地目录树。
	srcRoot := filepath.Join(tmp, "project_alpha")
	subDocs := filepath.Join(srcRoot, "docs", "2026")
	subEmpty := filepath.Join(srcRoot, "empty_sub")
	for _, d := range []string{subDocs, subEmpty} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f1 := filepath.Join(srcRoot, "readme.md")
	f2 := filepath.Join(subDocs, "spec.txt")
	fSecret := filepath.Join(srcRoot, "vault.key")
	_ = os.WriteFile(f1, []byte("alpha-readme"), 0o600)
	_ = os.WriteFile(f2, []byte("alpha-spec-123456"), 0o600)
	_ = os.WriteFile(fSecret, []byte("do-not-upload"), 0o600)

	code, raw := doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/batch", map[string]any{
		"account_id":     accID,
		"direction":      "upload",
		"local_paths":    []string{srcRoot},
		"target_vfs_dir": "/quark",
		"on_conflict":    "rename",
	})
	if code != http.StatusOK {
		t.Fatalf("递归批量上传失败: HTTP %d %s", code, string(raw))
	}
	var batchResp struct {
		OK            bool             `json:"ok"`
		BatchID       string           `json:"batch_id"`
		EnqueuedCount int              `json:"enqueued_count"`
		CreatedDirs   int              `json:"created_dirs"`
		TotalFiles    int              `json:"total_files"`
		TotalDirs     int              `json:"total_dirs"`
		TotalBytes    int64            `json:"total_bytes"`
		Tasks         []store.XferTask `json:"tasks"`
	}
	if err := json.Unmarshal(raw, &batchResp); err != nil {
		t.Fatal(err)
	}
	if !batchResp.OK || batchResp.BatchID == "" {
		t.Fatalf("期望返回 ok=true 与非空 batch_id，实际=%s", string(raw))
	}
	if batchResp.EnqueuedCount != 2 || batchResp.TotalFiles != 2 {
		t.Fatalf("期望入队 2 个非敏感文件（跳过 vault.key），实际=%+v", batchResp)
	}
	if batchResp.CreatedDirs != 4 || batchResp.TotalDirs != 4 {
		t.Fatalf("期望创建 4 个目录（根/docs/docs\\2026/empty_sub），实际=%+v", batchResp)
	}
	if batchResp.TotalBytes != int64(len("alpha-readme")+len("alpha-spec-123456")) {
		t.Fatalf("期望 total_bytes 准确匹配，实际=%d", batchResp.TotalBytes)
	}
	for _, tk := range batchResp.Tasks {
		if tk.BatchID != batchResp.BatchID {
			t.Fatalf("任务未关联统一 batch_id: got=%q want=%q", tk.BatchID, batchResp.BatchID)
		}
	}

	// 验证空目录已在云端创建。
	if ent, err := v.Stat(ctx, "/quark/project_alpha/empty_sub"); err != nil || !ent.IsDir {
		t.Fatalf("期望空子目录已创建，实际 ent=%+v err=%v", ent, err)
	}
	// 等待队列上传完成并确认 vault.key 不在云端。
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		tasks, _ := st.ListXferTasks(ctx, 20)
		doneCnt := 0
		for _, tk := range tasks {
			if tk.BatchID != batchResp.BatchID {
				continue
			}
			if tk.Status == "done" {
				doneCnt++
			} else if tk.Status == "failed" {
				t.Fatalf("批量上传任务失败: %+v", tk)
			}
		}
		if doneCnt == 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := v.Stat(ctx, "/quark/project_alpha/docs/2026/spec.txt"); err != nil {
		t.Fatalf("期望嵌套文件上传完成: %v", err)
	}
	if _, err := v.Stat(ctx, "/quark/project_alpha/vault.key"); err == nil {
		t.Fatalf("敏感文件 vault.key 不应被上传至云端")
	}

	// 2. 纯空文件夹（含嵌套空子目录）上传返回 HTTP 200 且 created_dirs >= 2、enqueued_count == 0。
	pureEmpty := filepath.Join(tmp, "pure_empty")
	if err := os.MkdirAll(filepath.Join(pureEmpty, "nested_empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	code, raw = doAuthedAPI(t, cli, srv, http.MethodPost, "/api/xfer/batch", map[string]any{
		"account_id":     accID,
		"direction":      "upload",
		"local_paths":    []string{pureEmpty},
		"target_vfs_dir": "/quark",
		"on_conflict":    "rename",
	})
	if code != http.StatusOK {
		t.Fatalf("纯空文件夹批量上传应返回 200，实际 HTTP %d %s", code, string(raw))
	}
	var emptyResp struct {
		OK            bool             `json:"ok"`
		EnqueuedCount int              `json:"enqueued_count"`
		CreatedDirs   int              `json:"created_dirs"`
		TotalDirs     int              `json:"total_dirs"`
		Tasks         []store.XferTask `json:"tasks"`
	}
	if err := json.Unmarshal(raw, &emptyResp); err != nil {
		t.Fatal(err)
	}
	if !emptyResp.OK || emptyResp.EnqueuedCount != 0 || emptyResp.CreatedDirs != 2 || emptyResp.Tasks == nil {
		t.Fatalf("纯空文件夹响应异常: %s", string(raw))
	}
	if ent, err := v.Stat(ctx, "/quark/pure_empty/nested_empty"); err != nil || !ent.IsDir {
		t.Fatalf("期望嵌套空目录已创建: ent=%+v err=%v", ent, err)
	}
}

func TestFolderUploadConcurrentEnsureDir(t *testing.T) {
	ctx := context.Background()
	srv, _, v, _, accID, _ := setupFolderUploadTestServer(t)
	cli := &http.Client{}

	type uploadOutcome struct {
		name string
		code int
		body string
		err  error
	}
	files := []struct {
		name    string
		content []byte
	}{
		{name: "alpha.txt", content: []byte("concurrent-alpha-payload")},
		{name: "beta.txt", content: []byte("concurrent-beta-payload-012345")},
	}
	outcomes := make([]uploadOutcome, len(files))
	startCh := make(chan struct{})
	var wg sync.WaitGroup
	for i, f := range files {
		wg.Add(1)
		go func(idx int, name string, payload []byte) {
			defer wg.Done()
			<-startCh
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			_ = mw.WriteField("dir", "/并发目录/二级/三级")
			_ = mw.WriteField("on_conflict", "rename")
			_ = mw.WriteField("ensure_dir", "1")
			fw, err := mw.CreateFormFile("file", name)
			if err != nil {
				outcomes[idx] = uploadOutcome{name: name, err: err}
				return
			}
			_, _ = fw.Write(payload)
			_ = mw.Close()

			req, err := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/drives/"+accID+"/upload", &buf)
			if err != nil {
				outcomes[idx] = uploadOutcome{name: name, err: err}
				return
			}
			req.Header.Set("Content-Type", mw.FormDataContentType())
			req.Header.Set("Authorization", "Bearer "+srv.authKey)
			req.Header.Set("X-RockPan-Client", "webview")
			resp, err := cli.Do(req)
			if err != nil {
				outcomes[idx] = uploadOutcome{name: name, err: err}
				return
			}
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			outcomes[idx] = uploadOutcome{name: name, code: resp.StatusCode, body: string(raw)}
		}(i, f.name, f.content)
	}
	close(startCh)
	wg.Wait()

	for _, oc := range outcomes {
		if oc.err != nil {
			t.Fatalf("并发上传 %s 异常: %v", oc.name, oc.err)
		}
		if oc.code != http.StatusOK {
			t.Fatalf("并发上传 %s 失败: HTTP %d %s", oc.name, oc.code, oc.body)
		}
	}
	for _, f := range files {
		p := fmt.Sprintf("/quark/并发目录/二级/三级/%s", f.name)
		ent, err := v.Stat(ctx, p)
		if err != nil || ent.IsDir || ent.Size != int64(len(f.content)) {
			t.Fatalf("期望并发上传文件 %s 完整落盘，实际 ent=%+v err=%v", p, ent, err)
		}
	}
}
