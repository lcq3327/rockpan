package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

func seedBackupTestJob(t *testing.T, ctx context.Context, st *Store, accID, jobID string) {
	t.Helper()
	if err := st.SaveAccountWithCredential(ctx, Account{
		ID:            accID,
		Driver:        "139Yun",
		Label:         "测试备份盘",
		PrimaryDriver: "139Yun",
	}, Credential{
		AccountID: accID,
		Cipher:    []byte{1, 2, 3},
		Nonce:     []byte("123456789012"),
	}); err != nil {
		t.Fatalf("预置账号失败: %v", err)
	}
	if err := st.SaveBackupJob(ctx, BackupJob{
		ID:           jobID,
		AccountID:    accID,
		Label:        "文档备份",
		LocalDir:     `D:\Docs`,
		RemoteVFSDir: "/139/Backup",
		Enabled:      true,
	}); err != nil {
		t.Fatalf("预置备份规则失败: %v", err)
	}
}

func TestBackupStateCRUDAndFailures(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "backup_state.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	const accID = "acc-bk-state-1"
	const jobID = "bk-state-1"
	seedBackupTestJob(t, ctx, st, accID, jobID)

	// 1. 新增与路径规范化（Windows 反斜杠与 ./ 前缀统一为 / 相对路径）
	if err := st.UpsertBackupState(ctx, BackupState{
		JobID:     jobID,
		RelPath:   `.\docs\a.md`,
		Size:      128,
		MTime:     1700000000,
		Hash:      "sha256:aaaa",
		SyncedAt:  1700000100,
		FailCount: 0,
		LastErr:   "",
	}); err != nil {
		t.Fatalf("UpsertBackupState(a.md) 失败: %v", err)
	}
	if err := st.UpsertBackupState(ctx, BackupState{
		JobID:     jobID,
		RelPath:   "docs/b.md",
		Size:      256,
		MTime:     1700000005,
		Hash:      "sha256:bbbb",
		SyncedAt:  1700000200,
		FailCount: 3,
		LastErr:   "network timeout",
	}); err != nil {
		t.Fatalf("UpsertBackupState(b.md) 失败: %v", err)
	}

	gotA, err := st.GetBackupState(ctx, jobID, "/docs/a.md")
	if err != nil {
		t.Fatalf("GetBackupState 失败: %v", err)
	}
	if gotA.RelPath != "docs/a.md" || gotA.Size != 128 || gotA.Hash != "sha256:aaaa" {
		t.Fatalf("GetBackupState 字段不符合预期: %+v", gotA)
	}
	if _, err := st.GetBackupState(ctx, jobID, "missing.md"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("缺失路径应返回 ErrNotFound，实际=%v", err)
	}

	// 2. 覆盖更新并验证列表与失败筛选
	if err := st.UpsertBackupState(ctx, BackupState{
		JobID:     jobID,
		RelPath:   "docs/a.md",
		Size:      512,
		MTime:     1700000300,
		Hash:      "sha256:a2",
		SyncedAt:  1700000350,
		FailCount: 0,
	}); err != nil {
		t.Fatalf("覆盖 UpsertBackupState 失败: %v", err)
	}

	allStates, err := st.ListBackupStatesByJob(ctx, jobID)
	if err != nil || len(allStates) != 2 {
		t.Fatalf("ListBackupStatesByJob 期望 2 条，实际 len=%d err=%v", len(allStates), err)
	}
	if allStates[0].RelPath != "docs/a.md" || allStates[0].Size != 512 {
		t.Fatalf("排序或覆盖结果异常: %+v", allStates)
	}

	failures, err := st.ListBackupFailures(ctx, jobID)
	if err != nil || len(failures) != 1 || failures[0].RelPath != "docs/b.md" || failures[0].FailCount != 3 {
		t.Fatalf("ListBackupFailures 结果异常: len=%d got=%+v err=%v", len(failures), failures, err)
	}

	// 3. 删除单条状态与规则级联清空
	if err := st.DeleteBackupState(ctx, jobID, `docs\a.md`); err != nil {
		t.Fatalf("DeleteBackupState 失败: %v", err)
	}
	if _, err := st.GetBackupState(ctx, jobID, "docs/a.md"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("删除后应返回 ErrNotFound，实际=%v", err)
	}
	if err := st.DeleteBackupJob(ctx, jobID); err != nil {
		t.Fatalf("DeleteBackupJob 失败: %v", err)
	}
	rem, err := st.ListBackupStatesByJob(ctx, jobID)
	if err != nil || len(rem) != 0 {
		t.Fatalf("规则级联删除后 backup_state 应为空，实际=%+v err=%v", rem, err)
	}
}

func TestBackupStateConcurrentUpsert(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "backup_state_race.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	const accID = "acc-bk-race"
	const jobID = "bk-race"
	seedBackupTestJob(t, ctx, st, accID, jobID)

	const workers = 8
	const rounds = 10
	var wg sync.WaitGroup
	errCh := make(chan error, workers*rounds)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for r := 0; r < rounds; r++ {
				err := st.UpsertBackupState(ctx, BackupState{
					JobID:     jobID,
					RelPath:   fmt.Sprintf("dir-%d/file-%d.bin", worker, r%3),
					Size:      int64(100 + r),
					MTime:     1700001000 + int64(r),
					Hash:      fmt.Sprintf("sha256:%02d-%02d", worker, r),
					SyncedAt:  1700002000 + int64(r),
					FailCount: r % 2,
					LastErr:   "retryable",
				})
				if err != nil {
					errCh <- err
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)

	for uErr := range errCh {
		t.Fatalf("并发 UpsertBackupState 出错: %v", uErr)
	}
	states, err := st.ListBackupStatesByJob(ctx, jobID)
	if err != nil || len(states) != workers*3 {
		t.Fatalf("并发写入状态计数异常: len=%d want=%d err=%v", len(states), workers*3, err)
	}
}

func TestPruneOldLogsTransactionAndRetentionBoundaries(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "log_prune.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	const accID = "acc-prune-1"
	if err := st.SaveAccountWithCredential(ctx, Account{
		ID:            accID,
		Driver:        "139Yun",
		Label:         "日志清理测试盘",
		PrimaryDriver: "139Yun",
	}, Credential{
		AccountID: accID,
		Cipher:    []byte{1, 2, 3},
		Nonce:     []byte("123456789012"),
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1800000000, 0).UTC()
	probeCutoff := now.Add(-30 * 24 * time.Hour).Unix()
	opCutoff := now.Add(-90 * 24 * time.Hour).Unix()

	// 写入探针日志：2 条超期（<30天前）、1 条恰好在边界（==30天前）、1 条近期
	probeTS := []int64{
		probeCutoff - 86400, // 31 天前（应删除）
		probeCutoff - 1,     // 30 天 + 1 秒前（应删除）
		probeCutoff,         // 恰好 30 天边界（应保留）
		now.Unix() - 3600,   // 1 小时前（应保留）
	}
	for i, ts := range probeTS {
		if err := st.AppendProbeLog(ctx, ProbeLog{
			AccountID: accID,
			TS:        ts,
			OK:        i%2 == 0,
			LatencyMs: 25,
		}); err != nil {
			t.Fatalf("AppendProbeLog 失败: %v", err)
		}
	}

	// 写入操作日志：2 条超期（<90天前）、1 条恰好在边界（==90天前）、1 条近期
	opTS := []int64{
		opCutoff - 86400, // 91 天前（应删除）
		opCutoff - 1,     // 90 天 + 1 秒前（应删除）
		opCutoff,         // 恰好 90 天边界（应保留）
		now.Unix() - 60,  // 1 分钟前（应保留）
	}
	for i, ts := range opTS {
		if _, err := st.RecordBackupOpLog(ctx, OpLog{
			BatchID: fmt.Sprintf("batch-%d", i),
			OpType:  "backup",
			SrcPath: fmt.Sprintf("/139/old-%d.txt", i),
			Status:  OpLogStatusOK,
			TS:      ts,
		}); err != nil {
			t.Fatalf("RecordBackupOpLog 失败: %v", err)
		}
	}

	res, err := st.PruneOldLogs(ctx, now, 0, 0)
	if err != nil {
		t.Fatalf("PruneOldLogs 默认保留期失败: %v", err)
	}
	if res.ProbeLogsDeleted != 2 || res.OpLogsDeleted != 2 {
		t.Fatalf("默认 30/90 天清理计数不符: got=%+v want=(2, 2)", res)
	}

	probes, err := st.ListRecentProbes(ctx, accID, 20)
	if err != nil || len(probes) != 2 {
		t.Fatalf("清理后 probe_log 应剩 2 条，实际 len=%d err=%v", len(probes), err)
	}
	ops, err := st.ListBackupOpLogs(ctx, "", 20)
	if err != nil || len(ops) != 2 {
		t.Fatalf("清理后 op_log 应剩 2 条，实际 len=%d err=%v", len(ops), err)
	}

	// 二次验证自定义较短保留期（7 天 / 7 天），恰好边界的两条旧记录应被删除，仅留最近 1 小时/1 分钟各 1 条
	res2, err := st.PruneOldLogs(ctx, now, 7, 7)
	if err != nil {
		t.Fatalf("PruneOldLogs 自定义 7 天失败: %v", err)
	}
	if res2.ProbeLogsDeleted != 1 || res2.OpLogsDeleted != 1 {
		t.Fatalf("自定义 7 天清理计数不符: got=%+v want=(1, 1)", res2)
	}
}
