package vfs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

func openTrashTestStoreAndVault(t *testing.T) (*store.Store, *vault.Vault) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("store.Open(:memory:) failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	vl := vault.New(sealer)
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
	return st, vl
}

func seedTrashAccount(t *testing.T, st *store.Store, accID, drvName string) {
	t.Helper()
	if err := st.SaveAccountWithCredential(context.Background(), store.Account{
		ID:     accID,
		Driver: drvName,
		Label:  accID,
		Status: "ok",
	}, store.Credential{
		AccountID: accID,
		Cipher:    []byte("cred-" + accID),
		Nonce:     []byte("0123456789ab"),
	}); err != nil {
		t.Fatalf("SaveAccountWithCredential failed: %v", err)
	}
}

func readVFSFileBytes(t *testing.T, v *VFS, vfsPath string) []byte {
	t.Helper()
	ctx := context.Background()
	lk, _, err := v.ResolveLink(ctx, vfsPath, make(http.Header))
	if err != nil {
		t.Fatalf("ResolveLink(%s) failed: %v", vfsPath, err)
	}
	rc, err := lk.OpenRange(ctx, 0, -1)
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

func TestTrashSoftDeleteRestoreAndCryptZeroPlaintext(t *testing.T) {
	ctx := context.Background()
	st, vl := openTrashTestStoreAndVault(t)
	seedTrashAccount(t, st, "acc-crypt-trash", "Quark")

	rawCloud := fakedriver.New("acc-crypt-trash", "Quark", nil)
	salt, err := GenerateCryptSalt()
	if err != nil {
		t.Fatal(err)
	}
	cd, err := NewCryptDriver(rawCloud, CryptOptions{
		Passphrase:   "trash-crypt-secret-2026",
		Salt:         salt,
		EncryptNames: true,
		ScopePrefix:  "/私密保险箱",
		KDF:          fastTestCryptKDF(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cd.Close(ctx)

	now := time.Unix(1800000000, 0)
	v := New(Config{
		StagingDir: t.TempDir(),
		Now:        func() time.Time { return now },
	})
	if err := v.Mount(store.Mount{
		ID:        "mnt-crypt-tr",
		AccountID: "acc-crypt-trash",
		VFSPath:   "/quark",
		Profile:   ProfileDocs,
	}, cd); err != nil {
		t.Fatal(err)
	}

	if err := v.MakeDir(ctx, "/quark/私密保险箱/机密合同"); err != nil {
		t.Fatal(err)
	}
	secretName := "绝密并购协议_2026.pdf"
	secretBytes := []byte("CONFIDENTIAL-ACQUISITION-PAYLOAD-1234567890")
	origVFS := "/quark/私密保险箱/机密合同/" + secretName
	wh, err := v.OpenWrite(ctx, origVFS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wh.Write(secretBytes); err != nil {
		t.Fatal(err)
	}
	if err := wh.Close(); err != nil {
		t.Fatal(err)
	}

	tm := &TrashManager{
		VFS:   v,
		Store: st,
		Vault: vl,
		Now:   func() time.Time { return now },
	}

	view, err := tm.SoftDelete(ctx, origVFS, 30)
	if err != nil {
		t.Fatalf("SoftDelete failed: %v", err)
	}
	if !view.IsEncrypted || view.DisplayName != secretName || view.OrigVFSPath != origVFS {
		t.Fatalf("unexpected SoftDelete view: %+v", view)
	}
	if !strings.HasPrefix(view.TrashVFSPath, "/quark/私密保险箱/"+TrashDirName+"/") {
		t.Fatalf("encrypted trash item must stay inside encrypted scope root, got %q", view.TrashVFSPath)
	}

	// 原路径已不可见，但仍禁止对已在回收站里的条目再次软删除
	if _, err := v.Stat(ctx, origVFS); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("expected orig path removed, got stat err=%v", err)
	}
	if _, err := tm.SoftDelete(ctx, view.TrashVFSPath, 30); !errors.Is(err, errs.ErrPermission) {
		t.Fatalf("expected ErrPermission when soft-deleting inside .rockpan_trash, got %v", err)
	}

	// 校验 D-020 硬性零明文规则：SQLite 行绝对不允许存任何明文名字/路径
	dbRow, err := st.GetTrashItem(ctx, view.ID)
	if err != nil {
		t.Fatalf("GetTrashItem failed: %v", err)
	}
	if dbRow.DisplayName != "" || dbRow.OrigVFSPath != "" || dbRow.TrashVFSPath != "" || dbRow.SealedMetaB64 == "" {
		t.Fatalf("D-020 violation: SQLite row leaked plaintext or missed sealed meta: %+v", dbRow)
	}

	// 校验底层云盘存储中不存在明文 .rockpan_trash 或明文文件名
	scopeRawEntries, err := rawCloud.List(ctx, "/私密保险箱")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range scopeRawEntries {
		if strings.Contains(e.Name, TrashDirName) || strings.Contains(e.Name, secretName) || strings.Contains(e.Name, "绝密") {
			t.Fatalf("cloud storage leaked plaintext name in scope root: %+v", e)
		}
	}

	// 锁定 Vault 时列表必须脱敏且不泄露任何明文
	vl.Lock()
	lockedList, err := tm.ListAll(ctx, "acc-crypt-trash")
	if err != nil || len(lockedList) != 1 {
		t.Fatalf("ListAll while locked failed: len=%d err=%v", len(lockedList), err)
	}
	if !lockedList[0].Locked || lockedList[0].DisplayName != trashRedactedDisplayName || lockedList[0].OrigVFSPath != "" || lockedList[0].TrashVFSPath != "" {
		t.Fatalf("locked ListAll leaked plaintext or wrong redacted state: %+v", lockedList[0])
	}

	// 解锁 Vault 后可在内存解封并完整无损还原至原位置
	vaultMeta, err := st.GetVaultMeta(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := vl.Unlock(vault.Envelope{
		HasMasterPwd: vaultMeta.HasMasterPwd,
		WrappedDEK:   vaultMeta.WrappedDEK,
		Nonce:        vaultMeta.Nonce,
		Salt:         vaultMeta.Salt,
	}, ""); err != nil {
		t.Fatalf("Vault.Unlock failed: %v", err)
	}

	restoredPath, err := tm.Restore(ctx, view.ID, string(ConflictRename))
	if err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restoredPath != origVFS {
		t.Fatalf("restoredPath = %q, want %q", restoredPath, origVFS)
	}
	gotBytes := readVFSFileBytes(t, v, origVFS)
	if !bytes.Equal(gotBytes, secretBytes) {
		t.Fatalf("restored bytes mismatch: got=%q want=%q", string(gotBytes), string(secretBytes))
	}
	if _, err := st.GetTrashItem(ctx, view.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("expected DB trash row removed after restore, got err=%v", err)
	}
}

type fakeNativeTrashDriver struct {
	*fakedriver.FakeDriver
	mu           sync.Mutex
	nativeTrash  map[string]driver.TrashEntry
	restoreCalls []string
	purgeCalls   []string
}

func newFakeNativeTrashDriver(accID, drvName string) *fakeNativeTrashDriver {
	return &fakeNativeTrashDriver{
		FakeDriver:  fakedriver.New(accID, drvName, nil),
		nativeTrash: make(map[string]driver.TrashEntry),
	}
}

func (f *fakeNativeTrashDriver) ListTrash(_ context.Context) ([]driver.TrashEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]driver.TrashEntry, 0, len(f.nativeTrash))
	for _, e := range f.nativeTrash {
		out = append(out, e)
	}
	return out, nil
}

func (f *fakeNativeTrashDriver) RestoreTrash(_ context.Context, trashID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.nativeTrash[trashID]; !ok {
		return errs.ErrNotFound
	}
	delete(f.nativeTrash, trashID)
	f.restoreCalls = append(f.restoreCalls, trashID)
	return nil
}

func (f *fakeNativeTrashDriver) PurgeTrash(_ context.Context, trashID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.nativeTrash[trashID]; !ok {
		return errs.ErrNotFound
	}
	delete(f.nativeTrash, trashID)
	f.purgeCalls = append(f.purgeCalls, trashID)
	return nil
}

func TestTrashNativeDriverTrackBAndExpiry(t *testing.T) {
	ctx := context.Background()
	st, vl := openTrashTestStoreAndVault(t)
	seedTrashAccount(t, st, "acc-track-b", "AliyundriveOpen")

	drv := newFakeNativeTrashDriver("acc-track-b", "AliyundriveOpen")
	now := time.Unix(1800000000, 0)
	_ = drv.Put(ctx, "/", "soft-expire.txt", bytes.NewReader([]byte("expire-me")), 9, now)
	drv.nativeTrash["native-1"] = driver.TrashEntry{
		ID:        "native-1",
		Name:      "cloud-deleted.mp4",
		OrigPath:  "/Videos/cloud-deleted.mp4",
		Size:      2048,
		IsDir:     false,
		DeletedAt: now.Add(-1 * time.Hour),
		ExpiresAt: now.Add(10 * 24 * time.Hour),
	}
	drv.nativeTrash["native-2"] = driver.TrashEntry{
		ID:        "native-2",
		Name:      "cloud-purge.zip",
		OrigPath:  "/Archive/cloud-purge.zip",
		Size:      4096,
		IsDir:     false,
		DeletedAt: now.Add(-2 * time.Hour),
		ExpiresAt: now.Add(10 * 24 * time.Hour),
	}

	v := New(Config{
		StagingDir: t.TempDir(),
		Now:        func() time.Time { return now },
	})
	if err := v.Mount(store.Mount{
		ID:        "mnt-track-b",
		AccountID: "acc-track-b",
		VFSPath:   "/ali",
		Profile:   ProfileDocs,
	}, drv); err != nil {
		t.Fatal(err)
	}

	tm := &TrashManager{
		VFS:   v,
		Store: st,
		Vault: vl,
		Now:   func() time.Time { return now },
	}

	// Track A 软删一条保留 5 天的文件
	softView, err := tm.SoftDelete(ctx, "/ali/soft-expire.txt", 5)
	if err != nil {
		t.Fatalf("SoftDelete failed: %v", err)
	}

	// ListAll 同时返回 Track A + Track B 条目
	all, err := tm.ListAll(ctx, "acc-track-b")
	if err != nil {
		t.Fatalf("ListAll failed: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("expected 3 trash entries (1 Track A + 2 Track B), got %d: %+v", len(all), all)
	}

	var native1ID, native2ID string
	for _, it := range all {
		if it.Track == store.TrashTrackDriverNative && it.TrashVFSPath == "native-1" {
			native1ID = it.ID
			if it.OrigVFSPath != "/ali/Videos/cloud-deleted.mp4" {
				t.Fatalf("unexpected Track B orig path: %q", it.OrigVFSPath)
			}
		}
		if it.Track == store.TrashTrackDriverNative && it.TrashVFSPath == "native-2" {
			native2ID = it.ID
		}
	}
	if native1ID == "" || native2ID == "" {
		t.Fatalf("missing Track B IDs in ListAll: %+v", all)
	}

	// Track B Restore 与 Purge 正确透传到驱动
	if _, err := tm.Restore(ctx, native1ID, ""); err != nil {
		t.Fatalf("Track B Restore failed: %v", err)
	}
	if err := tm.Purge(ctx, native2ID); err != nil {
		t.Fatalf("Track B Purge failed: %v", err)
	}
	if len(drv.restoreCalls) != 1 || drv.restoreCalls[0] != "native-1" {
		t.Fatalf("unexpected RestoreTrash calls: %v", drv.restoreCalls)
	}
	if len(drv.purgeCalls) != 1 || drv.purgeCalls[0] != "native-2" {
		t.Fatalf("unexpected PurgeTrash calls: %v", drv.purgeCalls)
	}

	// 未到期前 PurgeExpired 不应清理 Track A
	purgedBefore, err := tm.PurgeExpired(ctx, now.Add(4*24*time.Hour))
	if err != nil || purgedBefore != 0 {
		t.Fatalf("expected 0 purged before expiry, got %d err=%v", purgedBefore, err)
	}

	// 到期后 PurgeExpired 自动物理清除远端 .rockpan_trash 文件并删除 DB 行
	purgedAfter, err := tm.PurgeExpired(ctx, now.Add(6*24*time.Hour))
	if err != nil || purgedAfter != 1 {
		t.Fatalf("expected 1 purged after expiry, got %d err=%v", purgedAfter, err)
	}
	if _, err := v.Stat(ctx, softView.TrashVFSPath); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("expected expired trash file physically removed, got stat err=%v", err)
	}
	if _, err := st.GetTrashItem(ctx, softView.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("expected expired trash DB row removed, got err=%v", err)
	}
}
