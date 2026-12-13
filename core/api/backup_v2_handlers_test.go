package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

func setupBackupV2APITestServer(t *testing.T, customDrv *fakedriver.FakeDriver) (*store.Store, *vfs.VFS, *xfer.Engine, *Server, string, string) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "api_backup_v2.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	accID := "acc-bk2-api"
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "Quark",
		Label:         "夸克备份2",
		PrimaryDriver: "Quark",
	}, store.Credential{
		AccountID: accID,
		Cipher:    []byte{1},
		Nonce:     []byte("123456789012"),
	}); err != nil {
		t.Fatal(err)
	}

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "stage")})
	drv := customDrv
	if drv == nil {
		drv = fakedriver.New(accID, "Quark", nil)
	}
	if err := v.Mount(store.Mount{
		ID:        "mnt-q2",
		AccountID: accID,
		VFSPath:   "/quark",
		Profile:   vfs.ProfileDocs,
	}, drv); err != nil {
		t.Fatal(err)
	}

	eng := xfer.NewEngine(xfer.Config{Store: st, VFS: v, MaxConcurrent: 2})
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
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	return st, v, eng, srv, accID, tmp
}

func doBackupAPIJSON(t *testing.T, srv *Server, method, path string, payload any) (int, []byte) {
	t.Helper()
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, srv.BaseURL()+path, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	req.Header.Set("X-RockPan-Client", "webview")
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Origin", srv.BaseURL())
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data
}

func TestBackupV2SaveValidationAndMirrorConfirm(t *testing.T) {
	st, _, _, srv, accID, tmp := setupBackupV2APITestServer(t, nil)
	srcDir := filepath.Join(tmp, "src")
	_ = os.MkdirAll(srcDir, 0o700)

	// 1. 非法 Cron 表达式 -> 400
	code, raw := doBackupAPIJSON(t, srv, http.MethodPost, "/api/backups", map[string]any{
		"account_id":     accID,
		"label":          "测试规则",
		"local_dir":      srcDir,
		"remote_vfs_dir": "/quark/Bk",
		"schedule_cron":  "99 * * * *",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("非法 schedule_cron 应返回 400，实际=%d body=%s", code, string(raw))
	}

	// 2. 非法 delete_policy -> 400
	code, raw = doBackupAPIJSON(t, srv, http.MethodPost, "/api/backups", map[string]any{
		"account_id":     accID,
		"label":          "测试规则",
		"local_dir":      srcDir,
		"remote_vfs_dir": "/quark/Bk",
		"delete_policy":  "destroy_all",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("非法 delete_policy 应返回 400，实际=%d body=%s", code, string(raw))
	}

	// 3. mirror 未提供 confirm_mirror 或不匹配 -> 400
	code, raw = doBackupAPIJSON(t, srv, http.MethodPost, "/api/backups", map[string]any{
		"account_id":     accID,
		"label":          "相册镜像备份",
		"local_dir":      srcDir,
		"remote_vfs_dir": "/quark/Bk",
		"delete_policy":  "mirror",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("未确认 mirror 应被拒绝(400)，实际=%d body=%s", code, string(raw))
	}
	code, raw = doBackupAPIJSON(t, srv, http.MethodPost, "/api/backups", map[string]any{
		"account_id":     accID,
		"label":          "相册镜像备份",
		"local_dir":      srcDir,
		"remote_vfs_dir": "/quark/Bk",
		"delete_policy":  "mirror",
		"confirm_mirror": "错误的名称",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("confirm_mirror 不匹配应被拒绝(400)，实际=%d body=%s", code, string(raw))
	}

	// 4. confirm_mirror 与 label 完全一致 -> 200 并持久化全部 5 个 V2 字段
	verifyFalse := false
	code, raw = doBackupAPIJSON(t, srv, http.MethodPost, "/api/backups", map[string]any{
		"id":             "bk-api-v2",
		"account_id":     accID,
		"label":          "相册镜像备份",
		"local_dir":      srcDir,
		"remote_vfs_dir": "/quark/Bk",
		"enabled":        true,
		"schedule_cron":  "@daily",
		"delete_policy":  "mirror",
		"confirm_mirror": "相册镜像备份",
		"ignore_rules":   "*.log\nbuild/\n",
		"verify_hash":    verifyFalse,
		"wifi_only":      true,
	})
	if code != http.StatusOK {
		t.Fatalf("合法 mirror 保存失败: code=%d body=%s", code, string(raw))
	}

	job, err := st.GetBackupJob(context.Background(), "bk-api-v2")
	if err != nil {
		t.Fatal(err)
	}
	if job.ScheduleCron != "@daily" || job.DeletePolicy != "mirror" || job.IgnoreRules != "*.log\nbuild/\n" || job.VerifyHash || !job.WifiOnly {
		t.Fatalf("V2 字段持久化不一致: %+v", job)
	}
}

func TestBackupV2StateFailuresAndPreviewIgnoreEndpoints(t *testing.T) {
	ctx := context.Background()
	accID := "acc-bk2-api"
	drv := fakedriver.New(accID, "Quark", nil)
	var failCalls atomic.Int32
	drv.SetFaultHook(func(op, p string) error {
		if op == "put" && strings.HasSuffix(p, "/fail_item.txt") {
			failCalls.Add(1)
			return errs.Wrap(errs.ErrNetwork, "Quark", "put", nil)
		}
		return nil
	})

	_, _, eng, srv, _, tmp := setupBackupV2APITestServer(t, drv)

	srcDir := filepath.Join(tmp, "work")
	_ = os.MkdirAll(filepath.Join(srcDir, "node_modules"), 0o700)
	_ = os.WriteFile(filepath.Join(srcDir, ".gitignore"), []byte("*.log\n"), 0o600)
	_ = os.WriteFile(filepath.Join(srcDir, "ok.txt"), []byte("ok-data"), 0o600)
	_ = os.WriteFile(filepath.Join(srcDir, "fail_item.txt"), []byte("fail-data"), 0o600)
	_ = os.WriteFile(filepath.Join(srcDir, "debug.log"), []byte("ignored-log"), 0o600)
	_ = os.WriteFile(filepath.Join(srcDir, "cache.part"), []byte("ignored-part"), 0o600)
	_ = os.WriteFile(filepath.Join(srcDir, "node_modules", "lib.js"), []byte("ignored-dir"), 0o600)

	// 1. 预览忽略规则端点（真实目录 + 虚拟 paths + 错误输入）
	code, raw := doBackupAPIJSON(t, srv, http.MethodPost, "/api/backups/preview-ignore", map[string]any{
		"local_dir":    srcDir,
		"ignore_rules": "*.bak\n",
	})
	if code != http.StatusOK {
		t.Fatalf("preview-ignore 失败: %d %s", code, string(raw))
	}
	var prev BackupIgnorePreviewDTO
	_ = json.Unmarshal(raw, &prev)
	// 纳入: .gitignore, ok.txt, fail_item.txt = 3; 忽略: debug.log, cache.part, node_modules/ = 3
	if prev.IncludedCount != 3 || prev.IgnoredCount != 3 {
		t.Fatalf("preview-ignore 统计不符合预期: %+v", prev)
	}

	code, raw = doBackupAPIJSON(t, srv, http.MethodPost, "/api/backups/preview-ignore", map[string]any{
		"ignore_rules": "*.custom\n",
		"paths":        []string{"keep.md", "a.custom", "Thumbs.db"},
	})
	if code != http.StatusOK {
		t.Fatalf("preview-ignore paths 模式失败: %d %s", code, string(raw))
	}
	var memPrev BackupIgnorePreviewDTO
	_ = json.Unmarshal(raw, &memPrev)
	if memPrev.IncludedCount != 1 || memPrev.IgnoredCount != 2 {
		t.Fatalf("preview-ignore paths 统计异常: %+v", memPrev)
	}

	code, _ = doBackupAPIJSON(t, srv, http.MethodPost, "/api/backups/preview-ignore", map[string]any{})
	if code != http.StatusBadRequest {
		t.Fatalf("空预览请求应返回 400，实际=%d", code)
	}
	code, _ = doBackupAPIJSON(t, srv, http.MethodPost, "/api/backups/preview-ignore", map[string]any{
		"local_dir": filepath.Join(tmp, "not_exists_dir"),
	})
	if code != http.StatusNotFound {
		t.Fatalf("不存在目录预览应返回 404，实际=%d", code)
	}

	// 2. 创建并运行含成功与 3 次失败文件的备份规则
	code, raw = doBackupAPIJSON(t, srv, http.MethodPost, "/api/backups", map[string]any{
		"id":             "bk-state-api",
		"account_id":     accID,
		"label":          "状态与失败查询测试",
		"local_dir":      srcDir,
		"remote_vfs_dir": "/quark/ApiBackup",
		"enabled":        true,
		"run_now":        true,
	})
	if code != http.StatusOK {
		t.Fatalf("保存并触发备份失败: %d %s", code, string(raw))
	}

	// 轮询等待异步 3 次重试落盘完毕
	deadline := time.Now().Add(6 * time.Second)
	var failResp struct {
		JobID    string             `json:"job_id"`
		Count    int                `json:"count"`
		Failures []BackupFailureDTO `json:"failures"`
	}
	for time.Now().Before(deadline) {
		fCode, fRaw := doBackupAPIJSON(t, srv, http.MethodGet, "/api/backups/bk-state-api/failures", nil)
		if fCode == http.StatusOK {
			_ = json.Unmarshal(fRaw, &failResp)
			if failResp.Count == 1 && len(failResp.Failures) == 1 && failResp.Failures[0].FailCount == 3 && !eng.BackupScheduler().IsPathPending("bk-state-api", "fail_item.txt") {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	if failResp.Count != 1 || len(failResp.Failures) != 1 || failResp.Failures[0].RelPath != "fail_item.txt" || failResp.Failures[0].FailCount != 3 || failResp.Failures[0].LastErr == "" {
		t.Fatalf("/api/backups/{id}/failures 返回异常: %+v", failResp)
	}
	if failCalls.Load() != 3 {
		t.Fatalf("fail_item.txt 期望重试 3 次，实际 put 次数=%d", failCalls.Load())
	}

	// 3. 查询 /api/backups/{id}/state 验证汇总与明细
	sCode, sRaw := doBackupAPIJSON(t, srv, http.MethodGet, "/api/backups/bk-state-api/state", nil)
	if sCode != http.StatusOK {
		t.Fatalf("/api/backups/{id}/state 失败: %d %s", sCode, string(sRaw))
	}
	var stateResp struct {
		JobID       string              `json:"job_id"`
		Total       int                 `json:"total"`
		SyncedCount int                 `json:"synced_count"`
		FailedCount int                 `json:"failed_count"`
		States      []store.BackupState `json:"states"`
	}
	_ = json.Unmarshal(sRaw, &stateResp)
	if stateResp.Total != 3 || stateResp.SyncedCount != 2 || stateResp.FailedCount != 1 {
		t.Fatalf("/api/backups/{id}/state 统计异常: %+v", stateResp)
	}

	// 4. 不存在任务查询返回 404
	code, _ = doBackupAPIJSON(t, srv, http.MethodGet, "/api/backups/no-such-job/state", nil)
	if code != http.StatusNotFound {
		t.Fatalf("不存在任务 state 应返回 404，实际=%d", code)
	}
	code, _ = doBackupAPIJSON(t, srv, http.MethodGet, "/api/backups/no-such-job/failures", nil)
	if code != http.StatusNotFound {
		t.Fatalf("不存在任务 failures 应返回 404，实际=%d", code)
	}
	_ = ctx
}
