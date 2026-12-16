package xfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	stdpath "path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

type syncHashTestDriver struct {
	*fakedriver.FakeDriver
	mu     sync.RWMutex
	hashes map[string]string
}

func newSyncHashTestDriver(accID, drvName string) *syncHashTestDriver {
	return &syncHashTestDriver{
		FakeDriver: fakedriver.New(accID, drvName, nil),
		hashes:     make(map[string]string),
	}
}

func (d *syncHashTestDriver) setHash(p, h string) {
	d.mu.Lock()
	d.hashes[p] = h
	d.mu.Unlock()
}

func (d *syncHashTestDriver) List(ctx context.Context, dirPath string) ([]driver.Entry, error) {
	entries, err := d.FakeDriver.List(ctx, dirPath)
	if err != nil {
		return nil, err
	}
	d.mu.RLock()
	for i := range entries {
		if h, ok := d.hashes[entries[i].Path]; ok {
			entries[i].Hash = h
		}
	}
	d.mu.RUnlock()
	return entries, nil
}

func (d *syncHashTestDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	ent, err := d.FakeDriver.Stat(ctx, relPath)
	if err != nil {
		return driver.Entry{}, err
	}
	d.mu.RLock()
	if h, ok := d.hashes[ent.Path]; ok {
		ent.Hash = h
	}
	d.mu.RUnlock()
	return ent, nil
}

func setupSyncEngineTestEnv(t *testing.T, accID string, now time.Time) (*store.Store, *vfs.VFS, *Engine, *syncHashTestDriver, string) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()

	st, err := store.Open(ctx, filepath.Join(tmp, "sync_engine.db"))
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "Quark",
		Label:         "同步测试盘",
		PrimaryDriver: "Quark",
		Status:        "ok",
	}, store.Credential{
		AccountID: accID,
		Cipher:    []byte("cipher"),
		Nonce:     []byte("0123456789ab"),
	}); err != nil {
		t.Fatalf("SaveAccountWithCredential failed: %v", err)
	}

	v := vfs.New(vfs.Config{
		StagingDir: filepath.Join(tmp, "vfs-stage"),
		Now:        func() time.Time { return now },
	})
	drv := newSyncHashTestDriver(accID, "Quark")
	if err := v.Mount(store.Mount{
		ID:        "mnt-" + accID,
		AccountID: accID,
		VFSPath:   "/pan",
		Profile:   vfs.ProfileDocs,
	}, drv); err != nil {
		t.Fatalf("v.Mount failed: %v", err)
	}

	eng := NewEngine(Config{
		Store:         st,
		VFS:           v,
		MaxConcurrent: 2,
	})
	if err := eng.Start(ctx); err != nil {
		t.Fatalf("eng.Start failed: %v", err)
	}
	t.Cleanup(eng.Close)

	return st, v, eng, drv, tmp
}

func readRemoteBytes(t *testing.T, v *vfs.VFS, vfsPath string) []byte {
	t.Helper()
	lk, _, err := v.ResolveLink(context.Background(), vfsPath, make(http.Header))
	if err != nil {
		t.Fatalf("ResolveLink(%s) failed: %v", vfsPath, err)
	}
	rc, err := lk.OpenRange(context.Background(), 0, -1)
	if err != nil {
		t.Fatalf("OpenRange(%s) failed: %v", vfsPath, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("ReadAll(%s) failed: %v", vfsPath, err)
	}
	return data
}

func sha256PrefixedBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func TestSyncEnginePushPullHashSkipAndDryRun(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	st, v, eng, drv, tmp := setupSyncEngineTestEnv(t, "acc-se-1", now)

	localDir := filepath.Join(tmp, "local_sync")
	if err := os.MkdirAll(filepath.Join(localDir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := drv.MakeDir(ctx, "/", "SyncRoot"); err != nil {
		t.Fatal(err)
	}
	if err := drv.MakeDir(ctx, "/SyncRoot", "cloud_sub"); err != nil {
		t.Fatal(err)
	}

	// 1. 仅本地存在 -> push；仅远端存在 -> pull；同 Hash 不同时间 -> skip 并写基线；同大小且时间差 <=2s -> skip
	localOnlyPath := filepath.Join(localDir, "docs", "local_new.txt")
	_ = os.WriteFile(localOnlyPath, []byte("from-local-side"), 0o600)
	_ = os.Chtimes(localOnlyPath, now.Add(-10*time.Second), now.Add(-10*time.Second))

	remoteOnlyContent := []byte("from-remote-side")
	remoteMTime := now.Add(-30 * time.Second)
	_ = drv.Put(ctx, "/SyncRoot/cloud_sub", "remote_new.txt", bytes.NewReader(remoteOnlyContent), int64(len(remoteOnlyContent)), remoteMTime)

	hashMatchContent := []byte("same-hash-diff-mtime")
	_ = os.WriteFile(filepath.Join(localDir, "hash_same.txt"), hashMatchContent, 0o600)
	_ = os.Chtimes(filepath.Join(localDir, "hash_same.txt"), now.Add(-2*time.Hour), now.Add(-2*time.Hour))
	_ = drv.Put(ctx, "/SyncRoot", "hash_same.txt", bytes.NewReader(hashMatchContent), int64(len(hashMatchContent)), now.Add(-5*time.Second))
	drv.setHash("/SyncRoot/hash_same.txt", sha256PrefixedBytes(hashMatchContent))

	mtimeMatchContent := []byte("same-size-mtime-within-2s")
	_ = os.WriteFile(filepath.Join(localDir, "time_same.txt"), mtimeMatchContent, 0o600)
	_ = os.Chtimes(filepath.Join(localDir, "time_same.txt"), now.Add(-100*time.Second), now.Add(-100*time.Second))
	_ = drv.Put(ctx, "/SyncRoot", "time_same.txt", bytes.NewReader(mtimeMatchContent), int64(len(mtimeMatchContent)), now.Add(-99*time.Second))

	pair, err := st.SaveSyncPair(ctx, store.SyncPair{
		Name:           "双向基础测试",
		LocalDir:       localDir,
		AccountID:      "acc-se-1",
		RemoteDir:      "/pan/SyncRoot",
		DeviceID:       "pc-1",
		ConflictPolicy: store.SyncConflictPolicyKeepBoth,
		DeletePolicy:   store.SyncDeletePolicyTrashOnly,
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := SyncEngineConfig{
		Store:  st,
		VFS:    v,
		Engine: eng,
		NowFn:  func() time.Time { return now },
	}

	// Dry-Run 必须只读：不修改本地/远端也不写 sync_state
	dryRep, err := PlanBidirSync(ctx, cfg, pair)
	if err != nil {
		t.Fatalf("PlanBidirSync failed: %v", err)
	}
	if !dryRep.DryRun || dryRep.Pushed != 1 || dryRep.Pulled != 1 || dryRep.Skipped != 2 {
		t.Fatalf("unexpected dry-run report: %+v", dryRep)
	}
	if _, err := os.Stat(filepath.Join(localDir, "cloud_sub", "remote_new.txt")); !os.IsNotExist(err) {
		t.Fatal("dry-run must not write local files")
	}
	if _, err := v.Stat(ctx, "/pan/SyncRoot/docs/local_new.txt"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("dry-run must not upload remote files")
	}
	if states, _ := st.ListSyncStates(ctx, pair.ID); len(states) != 0 {
		t.Fatalf("dry-run must not write sync_state, got %+v", states)
	}

	// 实盘执行同步
	execRep, err := ExecuteBidirSync(ctx, cfg, pair)
	if err != nil {
		t.Fatalf("ExecuteBidirSync failed: %v", err)
	}
	if execRep.DryRun || execRep.Pushed != 1 || execRep.Pulled != 1 || execRep.Skipped != 2 || execRep.Conflicts != 0 {
		t.Fatalf("unexpected exec report: %+v", execRep)
	}

	if gotRemote := readRemoteBytes(t, v, "/pan/SyncRoot/docs/local_new.txt"); string(gotRemote) != "from-local-side" {
		t.Fatalf("remote uploaded content mismatch: %q", string(gotRemote))
	}
	pulledLocal := filepath.Join(localDir, "cloud_sub", "remote_new.txt")
	if gotLocal, err := os.ReadFile(pulledLocal); err != nil || string(gotLocal) != "from-remote-side" {
		t.Fatalf("local downloaded content mismatch: %q err=%v", string(gotLocal), err)
	}
	if fi, err := os.Stat(pulledLocal); err != nil || fi.ModTime().Unix() != remoteMTime.Unix() {
		t.Fatalf("pulled local file mtime not preserved: got=%v want=%v err=%v", fi.ModTime(), remoteMTime, err)
	}
	if _, err := os.Stat(pulledLocal + ".part"); !os.IsNotExist(err) {
		t.Fatal(".part temp file should be cleaned up after atomic rename")
	}

	// 二次执行应全部 skip（无任何传输）
	rep2, err := ExecuteBidirSync(ctx, cfg, pair)
	if err != nil {
		t.Fatalf("second ExecuteBidirSync failed: %v", err)
	}
	if rep2.Pushed != 0 || rep2.Pulled != 0 || rep2.Skipped != 4 {
		t.Fatalf("expected all 4 files skipped on second run, got %+v", rep2)
	}

	// 单边本地更新（同长度同秒修改）-> 必须能靠 BaseHash 识别并推送
	_ = os.WriteFile(localOnlyPath, []byte("from-local-edit"), 0o600)
	// 单边远端更新 -> 必须拉取覆盖本地
	updatedRemote := []byte("from-remote-edit-v2")
	_ = drv.Put(ctx, "/SyncRoot/cloud_sub", "remote_new.txt", bytes.NewReader(updatedRemote), int64(len(updatedRemote)), now.Add(5*time.Second))

	rep3, err := ExecuteBidirSync(ctx, cfg, pair)
	if err != nil {
		t.Fatalf("third ExecuteBidirSync failed: %v", err)
	}
	if rep3.Pushed != 1 || rep3.Pulled != 1 || rep3.Conflicts != 0 {
		t.Fatalf("expected 1 push and 1 pull on single-side edits, got %+v", rep3)
	}
	if got := readRemoteBytes(t, v, "/pan/SyncRoot/docs/local_new.txt"); string(got) != "from-local-edit" {
		t.Fatalf("expected updated local file pushed, got %q", string(got))
	}
	if got, _ := os.ReadFile(pulledLocal); string(got) != "from-remote-edit-v2" {
		t.Fatalf("expected updated remote file pulled, got %q", string(got))
	}
}

func TestSyncEngineConflictsKeepBothAndWins(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 17, 30, 45, 0, time.UTC)
	st, v, eng, drv, tmp := setupSyncEngineTestEnv(t, "acc-se-conf", now)

	localDir := filepath.Join(tmp, "conflict_local")
	_ = os.MkdirAll(filepath.Join(localDir, "notes"), 0o755)
	_ = drv.MakeDir(ctx, "/", "SyncConf")
	_ = drv.MakeDir(ctx, "/SyncConf", "notes")

	localFile := filepath.Join(localDir, "notes", "plan.txt")
	_ = os.WriteFile(localFile, []byte("initial-v1"), 0o600)
	_ = os.Chtimes(localFile, now.Add(-60*time.Second), now.Add(-60*time.Second))

	pair, err := st.SaveSyncPair(ctx, store.SyncPair{
		Name:           "冲突副本测试",
		LocalDir:       localDir,
		AccountID:      "acc-se-conf",
		RemoteDir:      "/pan/SyncConf",
		DeviceID:       "dev-win",
		ConflictPolicy: store.SyncConflictPolicyKeepBoth,
		DeletePolicy:   store.SyncDeletePolicyTrashOnly,
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := SyncEngineConfig{
		Store:  st,
		VFS:    v,
		Engine: eng,
		NowFn:  func() time.Time { return now },
	}
	if _, err := ExecuteBidirSync(ctx, cfg, pair); err != nil {
		t.Fatal(err)
	}

	// 双端同时修改同一个文件
	_ = os.WriteFile(localFile, []byte("local-edit-content"), 0o600)
	_ = os.Chtimes(localFile, now.Add(2*time.Second), now.Add(2*time.Second))
	remoteEdit := []byte("remote-edit-content")
	_ = drv.Put(ctx, "/SyncConf/notes", "plan.txt", bytes.NewReader(remoteEdit), int64(len(remoteEdit)), now.Add(4*time.Second))

	rep, err := ExecuteBidirSync(ctx, cfg, pair)
	if err != nil {
		t.Fatalf("ExecuteBidirSync conflict failed: %v", err)
	}
	if rep.Conflicts != 1 {
		t.Fatalf("expected 1 conflict, got %+v", rep)
	}

	// 原路径现在应是远端版本，本地与远端均应保留 .conflict-dev-win-20261216-173045.txt（本地内容）
	wantConflictRel := "notes/plan.conflict-dev-win-20261216-173045.txt"
	gotOrigLocal, err := os.ReadFile(localFile)
	if err != nil || string(gotOrigLocal) != "remote-edit-content" {
		t.Fatalf("expected remote version at original local path, got %q err=%v", string(gotOrigLocal), err)
	}
	gotConfLocal, err := os.ReadFile(filepath.Join(localDir, filepath.FromSlash(wantConflictRel)))
	if err != nil || string(gotConfLocal) != "local-edit-content" {
		t.Fatalf("expected local conflict copy at %s, got %q err=%v", wantConflictRel, string(gotConfLocal), err)
	}
	gotConfRemote := readRemoteBytes(t, v, "/pan/SyncConf/"+wantConflictRel)
	if string(gotConfRemote) != "local-edit-content" {
		t.Fatalf("expected local conflict copy uploaded to remote, got %q", string(gotConfRemote))
	}

	conflicts, err := st.ListSyncConflicts(ctx, pair.ID, false)
	if err != nil || len(conflicts) != 1 || conflicts[0].ConflictPath != wantConflictRel {
		t.Fatalf("unexpected sync_conflict records: %+v err=%v", conflicts, err)
	}

	// 再跑一次同步：严禁对 .conflict-* 产生二次冲突或把副本再同步生成套娃副本
	repAgain, err := ExecuteBidirSync(ctx, cfg, pair)
	if err != nil {
		t.Fatalf("re-run after conflict failed: %v", err)
	}
	if repAgain.Conflicts != 0 || repAgain.Pushed != 0 || repAgain.Pulled != 0 {
		t.Fatalf("conflict copies must not loop on next sync, got %+v", repAgain)
	}

	// 通过 ResolveSyncConflictWithChoice 选择 use_local，应实际回写本地冲突副本内容到双方原路径并置 resolved=true
	resolvedConf, err := ResolveSyncConflictWithChoice(ctx, cfg, pair, conflicts[0], "use_local")
	if err != nil {
		t.Fatalf("ResolveSyncConflictWithChoice(use_local) failed: %v", err)
	}
	if !resolvedConf.Resolved {
		t.Fatalf("expected conflict resolved=true, got %+v", resolvedConf)
	}
	if got, _ := os.ReadFile(localFile); string(got) != "local-edit-content" {
		t.Fatalf("expected original local path overwritten with local version, got %q", string(got))
	}
	if got := readRemoteBytes(t, v, "/pan/SyncConf/notes/plan.txt"); string(got) != "local-edit-content" {
		t.Fatalf("expected original remote path overwritten with local version, got %q", string(got))
	}

	// 测试 local_wins 与 remote_wins 自动覆盖策略并写 op_log
	pair.ConflictPolicy = store.SyncConflictPolicyLocalWins
	pair, err = st.SaveSyncPair(ctx, pair)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(localFile, []byte("local-wins-v3"), 0o600)
	_ = os.Chtimes(localFile, now.Add(10*time.Second), now.Add(10*time.Second))
	_ = drv.Put(ctx, "/SyncConf/notes", "plan.txt", bytes.NewReader([]byte("remote-loses-v3")), 15, now.Add(12*time.Second))
	repLW, err := ExecuteBidirSync(ctx, cfg, pair)
	if err != nil || repLW.Pushed != 1 {
		t.Fatalf("local_wins expected 1 push, got %+v err=%v", repLW, err)
	}
	if got := readRemoteBytes(t, v, "/pan/SyncConf/notes/plan.txt"); string(got) != "local-wins-v3" {
		t.Fatalf("local_wins did not overwrite remote, got %q", string(got))
	}

	pair.ConflictPolicy = store.SyncConflictPolicyRemoteWins
	pair, err = st.SaveSyncPair(ctx, pair)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(localFile, []byte("local-loses-v4"), 0o600)
	_ = os.Chtimes(localFile, now.Add(20*time.Second), now.Add(20*time.Second))
	_ = drv.Put(ctx, "/SyncConf/notes", "plan.txt", bytes.NewReader([]byte("remote-wins-v4")), 14, now.Add(22*time.Second))
	repRW, err := ExecuteBidirSync(ctx, cfg, pair)
	if err != nil || repRW.Pulled != 1 {
		t.Fatalf("remote_wins expected 1 pull, got %+v err=%v", repRW, err)
	}
	if got, _ := os.ReadFile(localFile); string(got) != "remote-wins-v4" {
		t.Fatalf("remote_wins did not overwrite local, got %q", string(got))
	}

	logs, total, err := st.ListOpLogs(ctx, store.OpLogFilter{OpType: "sync", Limit: 50})
	if err != nil || total == 0 || len(logs) == 0 {
		t.Fatalf("expected op_log entries written for sync operations, total=%d err=%v", total, err)
	}
}

func TestSyncEngineDeletePoliciesTrashGateAndNeverDelete(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)
	st, v, eng, drv, tmp := setupSyncEngineTestEnv(t, "acc-se-del", now)

	localDir := filepath.Join(tmp, "del_local")
	_ = os.MkdirAll(localDir, 0o755)
	_ = drv.MakeDir(ctx, "/", "SyncDel")

	fLocalDel := filepath.Join(localDir, "del_local.txt")
	fRemoteDel := filepath.Join(localDir, "del_remote.txt")
	_ = os.WriteFile(fLocalDel, []byte("delete-me-locally"), 0o600)
	_ = os.WriteFile(fRemoteDel, []byte("delete-me-remotely"), 0o600)

	pair, err := st.SaveSyncPair(ctx, store.SyncPair{
		Name:         "删除策略测试",
		LocalDir:     localDir,
		AccountID:    "acc-se-del",
		RemoteDir:    "/pan/SyncDel",
		DeletePolicy: store.SyncDeletePolicyTrashOnly,
		Enabled:      true,
	})
	if err != nil {
		t.Fatal(err)
	}

	gateEnabled := false
	cfg := SyncEngineConfig{
		Store:             st,
		VFS:               v,
		Engine:            eng,
		Trash:             &vfs.TrashManager{VFS: v, Store: st, Now: func() time.Time { return now }},
		DeleteGateAllowed: func(_ context.Context, _ string) bool { return gateEnabled },
		NowFn:             func() time.Time { return now },
	}

	// 初始同步建立基线
	if _, err := ExecuteBidirSync(ctx, cfg, pair); err != nil {
		t.Fatal(err)
	}

	// 1. trash_only：本地删除 -> 远端移入 /.rockpan_trash；远端删除 -> 本地移入 LocalDir/.rockpan_trash
	_ = os.Remove(fLocalDel)
	_ = drv.Remove(ctx, "/SyncDel/del_remote.txt")

	repTrash, err := ExecuteBidirSync(ctx, cfg, pair)
	if err != nil {
		t.Fatalf("trash_only ExecuteBidirSync failed: %v", err)
	}
	if repTrash.Trashed != 2 || repTrash.Deleted != 0 {
		t.Fatalf("expected 2 trashed, got %+v", repTrash)
	}
	if _, err := v.Stat(ctx, "/pan/SyncDel/del_local.txt"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("expected remote file moved to trash")
	}
	trashItems, err := st.ListTrashItems(ctx, "acc-se-del")
	if err != nil || len(trashItems) != 1 || trashItems[0].OrigVFSPath != "/pan/SyncDel/del_local.txt" {
		t.Fatalf("expected remote file recorded in trash_item, got %+v err=%v", trashItems, err)
	}
	if _, err := os.Stat(fRemoteDel); !os.IsNotExist(err) {
		t.Fatal("expected local file moved out of original path")
	}
	localTrashEntries, err := os.ReadDir(filepath.Join(localDir, vfs.TrashDirName))
	if err != nil || len(localTrashEntries) != 1 || !strings.Contains(localTrashEntries[0].Name(), "del_remote.txt") {
		t.Fatalf("expected local file in .rockpan_trash, got %+v err=%v", localTrashEntries, err)
	}

	// 2. propagate_delete 在删除门控关闭时必须阻断物理删除并记录 skip(delete_gate_disabled)
	fGate := filepath.Join(localDir, "gated.txt")
	_ = os.WriteFile(fGate, []byte("keep-until-gate-open"), 0o600)
	pair.DeletePolicy = store.SyncDeletePolicyPropagateDelete
	pair, err = st.SaveSyncPair(ctx, pair)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ExecuteBidirSync(ctx, cfg, pair); err != nil {
		t.Fatal(err)
	}

	_ = os.Remove(fGate)
	repBlocked, err := ExecuteBidirSync(ctx, cfg, pair)
	if err != nil {
		t.Fatalf("propagate_delete blocked run failed: %v", err)
	}
	if repBlocked.Deleted != 0 || repBlocked.Skipped != 1 {
		t.Fatalf("expected delete blocked with skip=1, got %+v", repBlocked)
	}
	if len(repBlocked.Actions) == 0 || repBlocked.Actions[0].Reason != "delete_gate_disabled" {
		t.Fatalf("expected skip reason delete_gate_disabled, got %+v", repBlocked.Actions)
	}
	if _, err := v.Stat(ctx, "/pan/SyncDel/gated.txt"); err != nil {
		t.Fatalf("remote file must NOT be deleted when delete gate is disabled: %v", err)
	}

	// 开启删除门控后再执行 -> 成功物理删除远端文件并清理 sync_state
	gateEnabled = true
	repProp, err := ExecuteBidirSync(ctx, cfg, pair)
	if err != nil {
		t.Fatalf("propagate_delete allowed run failed: %v", err)
	}
	if repProp.Deleted != 1 {
		t.Fatalf("expected 1 deleted when gate enabled, got %+v", repProp)
	}
	if _, err := v.Stat(ctx, "/pan/SyncDel/gated.txt"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("expected remote file physically deleted when gate enabled")
	}

	// 3. never_delete：单边删除时从留存侧补齐另一侧
	fNever := filepath.Join(localDir, "never.txt")
	_ = os.WriteFile(fNever, []byte("never-delete-payload"), 0o600)
	pair.DeletePolicy = store.SyncDeletePolicyNeverDelete
	pair, err = st.SaveSyncPair(ctx, pair)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ExecuteBidirSync(ctx, cfg, pair); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(fNever)
	repNever, err := ExecuteBidirSync(ctx, cfg, pair)
	if err != nil {
		t.Fatalf("never_delete run failed: %v", err)
	}
	if repNever.Pulled != 1 {
		t.Fatalf("expected never_delete to restore deleted local file via pull, got %+v", repNever)
	}
	if got, err := os.ReadFile(fNever); err != nil || string(got) != "never-delete-payload" {
		t.Fatalf("expected restored file content, got %q err=%v", string(got), err)
	}
}

func TestSyncEngineWifiOnlyIgnoreAndCryptIsolation(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	st, v, eng, drv, tmp := setupSyncEngineTestEnv(t, "acc-se-net", now)

	localDir := filepath.Join(tmp, "wifi_local")
	_ = os.MkdirAll(localDir, 0o755)
	_ = drv.MakeDir(ctx, "/", "WifiDir")
	_ = os.WriteFile(filepath.Join(localDir, "keep.txt"), []byte("keep"), 0o600)
	_ = os.WriteFile(filepath.Join(localDir, "skip.part"), []byte("partial"), 0o600)
	_ = os.WriteFile(filepath.Join(localDir, "ignore.log"), []byte("log-data"), 0o600)
	_ = os.WriteFile(filepath.Join(localDir, "old.conflict-dev-1.txt"), []byte("conflict-copy"), 0o600)

	pair, err := st.SaveSyncPair(ctx, store.SyncPair{
		Name:        "WiFi守卫与忽略测试",
		LocalDir:    localDir,
		AccountID:   "acc-se-net",
		RemoteDir:   "/pan/WifiDir",
		IgnoreRules: "*.log",
		WifiOnly:    true,
		Enabled:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := SyncEngineConfig{Store: st, VFS: v, Engine: eng, NowFn: func() time.Time { return now }}

	// 1. 移动网络 + wifi_only 必须立即跳过且不修改远端
	if err := eng.SetWifiOnly(ctx, true); err != nil {
		t.Fatal(err)
	}
	eng.SetNetworkState("cellular", true)

	repNet, err := ExecuteBidirSync(ctx, cfg, pair)
	if err != nil {
		t.Fatalf("wifi_only skip should not return error: %v", err)
	}
	if !repNet.SkippedNetwork || repNet.Status != "skipped_network" || repNet.Pushed != 0 {
		t.Fatalf("expected skipped_network summary, got %+v", repNet)
	}
	if _, err := v.Stat(ctx, "/pan/WifiDir/keep.txt"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("wifi_only skip must not upload any file")
	}

	// 2. 切回 Wi-Fi 后仅同步 keep.txt（忽略 *.log、*.part 与 *.conflict-*）
	eng.SetNetworkState("wifi", false)
	repOK, err := ExecuteBidirSync(ctx, cfg, pair)
	if err != nil {
		t.Fatalf("sync after wifi restore failed: %v", err)
	}
	if repOK.SkippedNetwork || repOK.Pushed != 1 {
		t.Fatalf("expected only keep.txt pushed, got %+v", repOK)
	}
	for _, skippedName := range []string{"skip.part", "ignore.log", "old.conflict-dev-1.txt"} {
		if _, err := v.Stat(ctx, "/pan/WifiDir/"+skippedName); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("ignored/excluded entry %s should not be pushed", skippedName)
		}
	}

	// 3. Crypt 加密作用域路径必须被严格拒绝
	salt, err := vfs.GenerateCryptSalt()
	if err != nil {
		t.Fatal(err)
	}
	rawSec := fakedriver.New("acc-se-sec", "Quark", nil)
	cryptDrv, err := vfs.NewCryptDriver(rawSec, vfs.CryptOptions{
		Passphrase:   "sync-crypt-pass-1",
		Salt:         salt,
		EncryptNames: true,
		ScopePrefix:  "/私密保险箱",
		KDF:          vfs.CryptKDFParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cryptDrv.Close(context.Background()) })
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID: "acc-se-sec", Driver: "Quark", Label: "加密盘", PrimaryDriver: "Quark",
	}, store.Credential{
		AccountID: "acc-se-sec",
		Cipher:    []byte(base64.StdEncoding.EncodeToString([]byte("x"))),
		Nonce:     []byte("0123456789ab"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := v.Mount(store.Mount{ID: "mnt-se-sec", AccountID: "acc-se-sec", VFSPath: "/sec", Profile: vfs.ProfileDocs}, cryptDrv); err != nil {
		t.Fatal(err)
	}
	_ = v.MakeDir(ctx, "/sec/私密保险箱")

	cryptPair := store.SyncPair{
		ID:        "sp-crypt-reject",
		Name:      "加密区禁止同步",
		LocalDir:  localDir,
		AccountID: "acc-se-sec",
		RemoteDir: "/sec/私密保险箱",
	}
	if _, err := PlanBidirSync(ctx, cfg, cryptPair); !errors.Is(err, errs.ErrPermission) {
		t.Fatalf("expected ErrPermission when syncing encrypted scope, got %v", err)
	}
	if _, err := ExecuteBidirSync(ctx, cfg, cryptPair); !errors.Is(err, errs.ErrPermission) {
		t.Fatalf("expected ErrPermission on ExecuteBidirSync for encrypted scope, got %v", err)
	}
}

func TestSyncEngineConcurrentIsolationRace(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 13, 0, 0, 0, time.UTC)
	st, v, eng, drv, tmp := setupSyncEngineTestEnv(t, "acc-se-race", now)

	const nPairs = 4
	pairs := make([]store.SyncPair, 0, nPairs)
	for i := 0; i < nPairs; i++ {
		dirName := stdpath.Base("pair_" + string(rune('a'+i)))
		localDir := filepath.Join(tmp, dirName)
		_ = os.MkdirAll(localDir, 0o755)
		_ = os.WriteFile(filepath.Join(localDir, "item.txt"), []byte("payload-"+dirName), 0o600)
		_ = drv.MakeDir(ctx, "/", dirName)

		p, err := st.SaveSyncPair(ctx, store.SyncPair{
			Name:      "并发同步-" + dirName,
			LocalDir:  localDir,
			AccountID: "acc-se-race",
			RemoteDir: "/pan/" + dirName,
			Enabled:   true,
		})
		if err != nil {
			t.Fatal(err)
		}
		pairs = append(pairs, p)
	}

	cfg := SyncEngineConfig{Store: st, VFS: v, Engine: eng, NowFn: func() time.Time { return now }}
	var wg sync.WaitGroup
	errCh := make(chan error, nPairs)
	for _, p := range pairs {
		p := p
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := PlanBidirSync(ctx, cfg, p); err != nil {
				errCh <- err
				return
			}
			rep, err := ExecuteBidirSync(ctx, cfg, p)
			if err != nil {
				errCh <- err
				return
			}
			if rep.Pushed != 1 {
				errCh <- errors.New("expected 1 pushed file")
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent sync error: %v", err)
	}
}
