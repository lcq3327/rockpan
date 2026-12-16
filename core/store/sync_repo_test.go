package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/lcq3327/rockpan/core/errs"
)

func seedSyncTestAccount(t *testing.T, st *Store, accID string) {
	t.Helper()
	if err := st.SaveAccountWithCredential(context.Background(), Account{
		ID:            accID,
		Driver:        "Quark",
		Label:         "测试同步盘-" + accID,
		PrimaryDriver: "Quark",
		Status:        "ok",
	}, Credential{
		AccountID: accID,
		Cipher:    []byte("cipher-" + accID),
		Nonce:     []byte("0123456789ab"),
	}); err != nil {
		t.Fatalf("SaveAccountWithCredential(%s) failed: %v", accID, err)
	}
}

func TestSyncRepoCRUDValidationAndForeignKeys(t *testing.T) {
	ctx := context.Background()
	st := openTestStoreS704(t)
	seedSyncTestAccount(t, st, "acc-sync-1")

	// 1. 枚举与必填字段校验
	if _, err := st.SaveSyncPair(ctx, SyncPair{
		Name:           "非法冲突策略",
		LocalDir:       `D:\Sync\Docs`,
		AccountID:      "acc-sync-1",
		RemoteDir:      "/quark/SyncDocs",
		ConflictPolicy: "overwrite_silent",
		DeletePolicy:   SyncDeletePolicyTrashOnly,
	}); err == nil {
		t.Fatal("expected error for invalid conflict_policy")
	}

	if _, err := st.SaveSyncPair(ctx, SyncPair{
		Name:           "非法删除策略",
		LocalDir:       `D:\Sync\Docs`,
		AccountID:      "acc-sync-1",
		RemoteDir:      "/quark/SyncDocs",
		ConflictPolicy: SyncConflictPolicyKeepBoth,
		DeletePolicy:   "drop_all",
	}); err == nil {
		t.Fatal("expected error for invalid delete_policy")
	}

	// 2. 外键约束：account_id 不存在时必须拒绝写入
	if _, err := st.SaveSyncPair(ctx, SyncPair{
		Name:      "孤儿同步对",
		LocalDir:  `D:\Sync\Orphan`,
		AccountID: "acc-nonexistent",
		RemoteDir: "/quark/Orphan",
	}); err == nil {
		t.Fatal("expected foreign key error when account_id does not exist")
	}

	// 3. 新增与默认值填充 + 查询
	created, err := st.SaveSyncPair(ctx, SyncPair{
		Name:      "工作文档双向同步",
		LocalDir:  `D:\Work\Docs`,
		AccountID: "acc-sync-1",
		RemoteDir: "/quark/WorkDocs",
		DeviceID:  "win-desktop",
		WifiOnly:  true,
		Enabled:   true,
	})
	if err != nil {
		t.Fatalf("SaveSyncPair(create) failed: %v", err)
	}
	if created.ID == "" || created.ConflictPolicy != SyncConflictPolicyKeepBoth || created.DeletePolicy != SyncDeletePolicyTrashOnly {
		t.Fatalf("unexpected defaults on created sync_pair: %+v", created)
	}
	if created.ScheduleCron != defaultSyncPairCron || !created.WifiOnly || !created.Enabled {
		t.Fatalf("unexpected schedule/flags on created sync_pair: %+v", created)
	}

	got, err := st.GetSyncPair(ctx, created.ID)
	if err != nil || got.Name != "工作文档双向同步" || got.DeviceID != "win-desktop" {
		t.Fatalf("GetSyncPair mismatch: got=%+v err=%v", got, err)
	}

	// 4. 更新运行状态 & 更新配置时保留运行状态
	if err := st.UpdateSyncPairRunStatus(ctx, created.ID, 1700001111, "ok", "推送 2 个，拉取 1 个"); err != nil {
		t.Fatalf("UpdateSyncPairRunStatus failed: %v", err)
	}

	updated, err := st.SaveSyncPair(ctx, SyncPair{
		ID:             created.ID,
		Name:           "工作文档双向同步-已更新",
		LocalDir:       `D:\Work\Docs`,
		AccountID:      "acc-sync-1",
		RemoteDir:      "/quark/WorkDocs",
		DeviceID:       "win-laptop",
		ConflictPolicy: SyncConflictPolicyLocalWins,
		DeletePolicy:   SyncDeletePolicyNeverDelete,
		IgnoreRules:    "*.log\ntmp/",
		ScheduleCron:   "0 * * * *",
		WifiOnly:       false,
		Enabled:        false,
	})
	if err != nil {
		t.Fatalf("SaveSyncPair(update) failed: %v", err)
	}
	if updated.Name != "工作文档双向同步-已更新" ||
		updated.ConflictPolicy != SyncConflictPolicyLocalWins ||
		updated.DeletePolicy != SyncDeletePolicyNeverDelete ||
		updated.WifiOnly ||
		updated.Enabled ||
		updated.LastRunAt != 1700001111 ||
		updated.LastStatus != "ok" {
		t.Fatalf("SaveSyncPair(update) mismatch: %+v", updated)
	}

	pairs, err := st.ListSyncPairs(ctx)
	if err != nil || len(pairs) != 1 || pairs[0].ID != created.ID {
		t.Fatalf("ListSyncPairs mismatch: len=%d err=%v pairs=%+v", len(pairs), err, pairs)
	}

	// 5. 基线状态仓储 CRUD + 外键约束
	if err := st.UpsertSyncState(ctx, SyncStateEntry{
		PairID:  "sp-nonexistent",
		RelPath: "a.txt",
	}); err == nil {
		t.Fatal("expected foreign key error for sync_state with missing pair_id")
	}

	if err := st.UpsertSyncState(ctx, SyncStateEntry{
		PairID:          created.ID,
		RelPath:         `sub\report.md`,
		IsDir:           false,
		BaseSize:        128,
		BaseLocalMTime:  1700000100,
		BaseRemoteMTime: 1700000101,
		BaseHash:        "sha256:abc",
		LastAction:      "push",
	}); err != nil {
		t.Fatalf("UpsertSyncState(insert) failed: %v", err)
	}
	if err := st.UpsertSyncState(ctx, SyncStateEntry{
		PairID:          created.ID,
		RelPath:         "sub/report.md",
		BaseSize:        256,
		BaseLocalMTime:  1700000200,
		BaseRemoteMTime: 1700000200,
		BaseHash:        "sha256:def",
		LastAction:      "pull",
	}); err != nil {
		t.Fatalf("UpsertSyncState(update) failed: %v", err)
	}

	states, err := st.ListSyncStates(ctx, created.ID)
	if err != nil || len(states) != 1 || states[0].RelPath != "sub/report.md" || states[0].BaseSize != 256 || states[0].BaseHash != "sha256:def" {
		t.Fatalf("ListSyncStates mismatch: err=%v states=%+v", err, states)
	}

	if err := st.DeleteSyncState(ctx, created.ID, "sub/report.md"); err != nil {
		t.Fatalf("DeleteSyncState failed: %v", err)
	}
	statesAfter, err := st.ListSyncStates(ctx, created.ID)
	if err != nil || len(statesAfter) != 0 {
		t.Fatalf("expected empty states after delete, got %+v err=%v", statesAfter, err)
	}

	// 6. 冲突台账仓储 CRUD + 枚举与外键校验
	if _, err := st.InsertSyncConflict(ctx, SyncConflict{
		PairID:       created.ID,
		RelPath:      "notes.txt",
		ConflictPath: "notes.conflict-dev-1.txt",
		Side:         "invalid_side",
	}); err == nil {
		t.Fatal("expected error for invalid sync_conflict side")
	}

	if _, err := st.InsertSyncConflict(ctx, SyncConflict{
		PairID:       "sp-missing",
		RelPath:      "notes.txt",
		ConflictPath: "notes.conflict-dev-1.txt",
		Side:         SyncConflictSideBoth,
	}); err == nil {
		t.Fatal("expected foreign key error for sync_conflict with missing pair_id")
	}

	c1, err := st.InsertSyncConflict(ctx, SyncConflict{
		PairID:       created.ID,
		RelPath:      "notes.txt",
		ConflictPath: "notes.conflict-win-laptop-20261216-120000.txt",
		Side:         SyncConflictSideBoth,
		Reason:       "both_modified",
	})
	if err != nil {
		t.Fatalf("InsertSyncConflict(c1) failed: %v", err)
	}
	c2, err := st.InsertSyncConflict(ctx, SyncConflict{
		PairID:       created.ID,
		RelPath:      "todo.md",
		ConflictPath: "todo.conflict-win-laptop-20261216-120001.md",
		Side:         SyncConflictSideLocal,
		Reason:       "both_modified",
	})
	if err != nil {
		t.Fatalf("InsertSyncConflict(c2) failed: %v", err)
	}

	gotC1, err := st.GetSyncConflict(ctx, c1.ID)
	if err != nil || gotC1.Resolved || gotC1.RelPath != "notes.txt" {
		t.Fatalf("GetSyncConflict mismatch: %+v err=%v", gotC1, err)
	}

	if err := st.ResolveSyncConflict(ctx, c1.ID, "resolved:use_local"); err != nil {
		t.Fatalf("ResolveSyncConflict failed: %v", err)
	}
	if err := st.ResolveSyncConflict(ctx, "sc-not-exist", "x"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing conflict, got %v", err)
	}

	unresolved, err := st.ListSyncConflicts(ctx, created.ID, false)
	if err != nil || len(unresolved) != 1 || unresolved[0].ID != c2.ID {
		t.Fatalf("ListSyncConflicts(includeResolved=false) mismatch: %+v err=%v", unresolved, err)
	}
	allConflicts, err := st.ListSyncConflicts(ctx, created.ID, true)
	if err != nil || len(allConflicts) != 2 {
		t.Fatalf("ListSyncConflicts(includeResolved=true) mismatch: %+v err=%v", allConflicts, err)
	}

	// 7. 级联删除验证：删除 sync_pair 后 state 与 conflict 全部清除
	if err := st.UpsertSyncState(ctx, SyncStateEntry{
		PairID:     created.ID,
		RelPath:    "keep.txt",
		BaseSize:   10,
		LastAction: "push",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteSyncPair(ctx, created.ID); err != nil {
		t.Fatalf("DeleteSyncPair failed: %v", err)
	}
	if _, err := st.GetSyncPair(ctx, created.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after DeleteSyncPair, got %v", err)
	}
	if leftStates, err := st.ListSyncStates(ctx, created.ID); err != nil || len(leftStates) != 0 {
		t.Fatalf("expected cascade delete of sync_state, got %+v err=%v", leftStates, err)
	}
	if leftConflicts, err := st.ListSyncConflicts(ctx, created.ID, true); err != nil || len(leftConflicts) != 0 {
		t.Fatalf("expected cascade delete of sync_conflict, got %+v err=%v", leftConflicts, err)
	}
}

func TestSyncRepoConcurrentReadWriteRace(t *testing.T) {
	ctx := context.Background()
	st := openTestStoreS704(t)
	seedSyncTestAccount(t, st, "acc-sync-race")

	pair, err := st.SaveSyncPair(ctx, SyncPair{
		Name:      "并发竞态测试同步对",
		LocalDir:  `D:\Sync\Race`,
		AccountID: "acc-sync-race",
		RemoteDir: "/quark/Race",
	})
	if err != nil {
		t.Fatalf("SaveSyncPair failed: %v", err)
	}

	const workers = 8
	const iters = 20
	var wg sync.WaitGroup
	errCh := make(chan error, workers*iters)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				rel := fmt.Sprintf("dir-%d/file-%d.txt", workerID, i)
				if err := st.UpsertSyncState(ctx, SyncStateEntry{
					PairID:          pair.ID,
					RelPath:         rel,
					BaseSize:        int64(i + 1),
					BaseLocalMTime:  int64(1700000000 + i),
					BaseRemoteMTime: int64(1700000000 + i),
					BaseHash:        fmt.Sprintf("sha256:%d-%d", workerID, i),
					LastAction:      "push",
				}); err != nil {
					errCh <- err
					return
				}
				if i%5 == 0 {
					c, err := st.InsertSyncConflict(ctx, SyncConflict{
						PairID:       pair.ID,
						RelPath:      rel,
						ConflictPath: fmt.Sprintf("dir-%d/file-%d.conflict-dev-%d.txt", workerID, i, i),
						Side:         SyncConflictSideBoth,
						Reason:       "both_modified",
					})
					if err != nil {
						errCh <- err
						return
					}
					if err := st.ResolveSyncConflict(ctx, c.ID, "resolved:keep_both"); err != nil {
						errCh <- err
						return
					}
				}
				if _, err := st.ListSyncStates(ctx, pair.ID); err != nil {
					errCh <- err
					return
				}
				if _, err := st.ListSyncConflicts(ctx, pair.ID, true); err != nil {
					errCh <- err
					return
				}
				if err := st.UpdateSyncPairRunStatus(ctx, pair.ID, int64(1700001000+i), "ok", "concurrent"); err != nil {
					errCh <- err
					return
				}
				if _, err := st.GetSyncPair(ctx, pair.ID); err != nil {
					errCh <- err
					return
				}
			}
		}(w)
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent sync repo error: %v", err)
	}

	states, err := st.ListSyncStates(ctx, pair.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != workers*iters {
		t.Fatalf("expected %d sync_state rows, got %d", workers*iters, len(states))
	}
}
