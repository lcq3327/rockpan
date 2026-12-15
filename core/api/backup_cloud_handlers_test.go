package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/store"
)

func TestCloudBackupSyncAndMirrorValidationAPI(t *testing.T) {
	ctx := context.Background()
	st, v, srcDrv, _, doJSON := setupCloudAPITestEnv(t)

	_ = srcDrv.MakeDir(ctx, "/", "WorkDocs")
	_ = srcDrv.Put(ctx, "/WorkDocs", "plan.md", bytes.NewReader([]byte("# Sync Plan")), 11, time.Now().Add(-time.Minute))
	_ = srcDrv.Put(ctx, "/WorkDocs", "cache.tmp", bytes.NewReader([]byte("tmp")), 3, time.Now())

	// 1. 重叠或父子目录必须返回 400
	code, raw := doJSON(http.MethodPost, "/api/backups", map[string]any{
		"source_kind":    store.BackupSourceCloud,
		"account_id":     "acc-api-dst",
		"source_vfs_dir": "/src/WorkDocs",
		"remote_vfs_dir": "/src/WorkDocs/Sub",
		"enabled":        true,
	})
	if code != http.StatusBadRequest {
		t.Fatalf("重叠路径应返回 400，实际 %d: %s", code, string(raw))
	}

	// 2. mirror 模式缺少 confirm_mirror 二次确认时应拒绝
	code, raw = doJSON(http.MethodPost, "/api/backups", map[string]any{
		"source_kind":    store.BackupSourceCloud,
		"account_id":     "acc-api-dst",
		"label":          "跨盘镜像备份",
		"source_vfs_dir": "/src/WorkDocs",
		"remote_vfs_dir": "/dst/MirrorBak",
		"delete_policy":  store.BackupDeleteMirror,
		"enabled":        true,
	})
	if code != http.StatusBadRequest {
		t.Fatalf("cloud mirror 缺少 confirm_mirror 应返回 400，实际 %d: %s", code, string(raw))
	}

	// 3. 创建并立即执行跨网盘增量同步规则（自动解析 source_account_id，带 Cron 与忽略规则）
	code, raw = doJSON(http.MethodPost, "/api/backups", map[string]any{
		"source_kind":    store.BackupSourceCloud,
		"account_id":     "acc-api-dst",
		"label":          "工作日冗余同步",
		"source_vfs_dir": "/src/WorkDocs",
		"remote_vfs_dir": "/dst/Redundancy",
		"schedule_cron":  "0 */6 * * *",
		"delete_policy":  store.BackupDeleteKeep,
		"ignore_rules":   "*.tmp\n",
		"verify_hash":    true,
		"enabled":        true,
		"run_now":        true,
	})
	if code != http.StatusOK {
		t.Fatalf("保存并启动云盘增量同步失败 %d: %s", code, string(raw))
	}

	var saveResp struct {
		ID      string `json:"id"`
		Summary struct {
			EnqueuedCount int `json:"enqueued_count"`
			IgnoredCount  int `json:"ignored_count"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(raw, &saveResp); err != nil || saveResp.ID == "" {
		t.Fatalf("返回体解析异常: %s", string(raw))
	}
	if saveResp.Summary.EnqueuedCount != 1 || saveResp.Summary.IgnoredCount != 1 {
		t.Fatalf("同步首扫统计异常: %+v", saveResp.Summary)
	}

	// 验证持久化的 source_kind / source_account_id 字段
	savedJob, err := st.GetBackupJob(ctx, saveResp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if savedJob.SourceKind != store.BackupSourceCloud || savedJob.SourceAccountID != "acc-api-src" || savedJob.SourceVFSDir != "/src/WorkDocs" {
		t.Fatalf("持久化字段不符合预期: %+v", savedJob)
	}

	// 4. 等待后台 cloud_copy 完成并通过 /state 与 /failures 同步落盘状态
	var stateResp struct {
		SyncedCount int `json:"synced_count"`
		FailedCount int `json:"failed_count"`
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		code, raw = doJSON(http.MethodGet, "/api/backups/"+saveResp.ID+"/state", nil)
		if code == http.StatusOK {
			_ = json.Unmarshal(raw, &stateResp)
			if stateResp.SyncedCount == 1 {
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	if _, sErr := v.Stat(ctx, "/dst/Redundancy/plan.md"); sErr != nil {
		t.Fatalf("云端冗余目标文件应已复制完成: %v", sErr)
	}
	if stateResp.SyncedCount != 1 || stateResp.FailedCount != 0 {
		t.Fatalf("state 统计异常: %s", string(raw))
	}

	code, raw = doJSON(http.MethodGet, "/api/backups/"+saveResp.ID+"/failures", nil)
	if code != http.StatusOK {
		t.Fatalf("GET failures 失败 %d: %s", code, string(raw))
	}
}
