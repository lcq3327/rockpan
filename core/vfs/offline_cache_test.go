package vfs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

func newOfflineCacheTestEnv(t *testing.T, capBytes int64, nowPtr *atomic.Int64) (*store.Store, *VFS, *fakedriver.FakeDriver, *OfflineCacheManager) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "vfs_oc.db"))
	if err != nil {
		t.Fatalf("Open store 失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	const accID = "acc-oc-vfs"
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        "Quark",
		Label:         "离线缓存测试盘",
		PrimaryDriver: "Quark",
	}, store.Credential{
		AccountID: accID,
		Cipher:    []byte{1, 2, 3},
		Nonce:     []byte("123456789012"),
	}); err != nil {
		t.Fatal(err)
	}

	v := New(Config{StagingDir: filepath.Join(tmp, "staging")})
	drv := fakedriver.New(accID, "Quark", nil)
	if err := v.Mount(store.Mount{
		ID:        "mnt-oc-vfs",
		AccountID: accID,
		VFSPath:   "/quark",
		Profile:   ProfileStream,
	}, drv); err != nil {
		t.Fatal(err)
	}

	mgr := NewOfflineCacheManager(OfflineCacheConfig{
		Store:    st,
		VFS:      v,
		CacheDir: filepath.Join(tmp, "offline-cache"),
		CapBytes: capBytes,
		NowFn: func() time.Time {
			if nowPtr != nil {
				return time.Unix(nowPtr.Load(), 0)
			}
			return time.Unix(1750000000, 0)
		},
	})
	return st, v, drv, mgr
}

func TestOfflineCachePinSyncAndOfflineRead(t *testing.T) {
	ctx := context.Background()
	var nowSec atomic.Int64
	nowSec.Store(1750000000)

	st, _, drv, mgr := newOfflineCacheTestEnv(t, 0, &nowSec)
	if mgr.EffectiveCapBytes() != store.DefaultOfflineCacheCapBytes {
		t.Fatalf("默认容量应为 512 MiB，实际=%d", mgr.EffectiveCapBytes())
	}

	payload := []byte("离线可读文档正文：RockPan Offline Cache Payload 2026")
	if err := drv.Put(ctx, "/", "handbook.txt", bytes.NewReader(payload), int64(len(payload)), time.Unix(1750000000, 0)); err != nil {
		t.Fatal(err)
	}

	pinned, err := mgr.PinFile(ctx, "acc-oc-vfs", "/quark/handbook.txt")
	if err != nil {
		t.Fatalf("PinFile 失败: %v", err)
	}
	if pinned.Status != store.OfflineCacheStatusPending || !pinned.Pinned {
		t.Fatalf("Pin 后状态应为 pending 且 pinned=true: %+v", pinned)
	}

	nowSec.Store(1750000010)
	syncRes, err := mgr.SyncAll(ctx)
	if err != nil {
		t.Fatalf("SyncAll 失败: %v", err)
	}
	if syncRes.Synced != 1 || syncRes.UsedBytes != int64(len(payload)) {
		t.Fatalf("SyncAll 结果异常: %+v", syncRes)
	}

	// 确认无残留 .part 文件
	entries, err := os.ReadDir(mgr.effectiveCacheDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if strings.HasSuffix(ent.Name(), ".part") {
			t.Fatalf("同步完成后不应残留 .part 临时文件: %s", ent.Name())
		}
	}

	// 注入全驱动断网故障，验证离线仍可读取本地副本且刷新 last_accessed_at
	drv.SetFaultHook(func(op, _ string) error {
		return errs.Wrap(errs.ErrNetwork, "Quark", op, errors.New("offline mode"))
	})

	nowSec.Store(1750000500)
	f, meta, err := mgr.OpenCachedFile(ctx, pinned.ID)
	if err != nil {
		t.Fatalf("断网后 OpenCachedFile 失败: %v", err)
	}
	gotBytes, rErr := io.ReadAll(f)
	_ = f.Close()
	if rErr != nil || !bytes.Equal(gotBytes, payload) {
		t.Fatalf("离线读取内容不匹配: err=%v len=%d", rErr, len(gotBytes))
	}
	if meta.LastAccessedAt != 1750000500 {
		t.Fatalf("OpenCachedFile 未更新 last_accessed_at: got=%d want=1750000500", meta.LastAccessedAt)
	}

	stored, err := st.GetOfflineCacheItem(ctx, pinned.ID)
	if err != nil || stored.LastAccessedAt != 1750000500 {
		t.Fatalf("库表 last_accessed_at 未同步刷新: %+v err=%v", stored, err)
	}
}

func TestOfflineCacheCryptIsolationAndTransitionPurge(t *testing.T) {
	ctx := context.Background()
	var nowSec atomic.Int64
	nowSec.Store(1750001000)

	st, v, rawDrv, mgr := newOfflineCacheTestEnv(t, 0, &nowSec)
	if err := rawDrv.MakeDir(ctx, "/", "私密保险箱"); err != nil {
		t.Fatal(err)
	}
	plainOutside := []byte("public-readme-content")
	if err := rawDrv.Put(ctx, "/", "public.txt", bytes.NewReader(plainOutside), int64(len(plainOutside)), time.Now()); err != nil {
		t.Fatal(err)
	}
	secretContent := []byte("top-secret-plaintext-must-never-touch-disk-cache")

	// 1. 挂载局部加密驱动（/私密保险箱 加密，/public.txt 明文）
	salt, err := GenerateCryptSalt()
	if err != nil {
		t.Fatal(err)
	}
	scopedCrypt, err := NewCryptDriver(rawDrv, CryptOptions{
		Passphrase:   "offline-cache-d020-passphrase",
		Salt:         salt,
		EncryptNames: true,
		ScopePrefix:  "/私密保险箱",
		KDF:          fastTestCryptKDF(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer scopedCrypt.Close(ctx)

	if err := v.Mount(store.Mount{
		ID:        "mnt-oc-vfs",
		AccountID: "acc-oc-vfs",
		VFSPath:   "/quark",
		Profile:   ProfileStream,
	}, scopedCrypt); err != nil {
		t.Fatal(err)
	}

	wh, err := v.OpenWrite(ctx, "/quark/私密保险箱/secret.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = wh.Write(secretContent)
	if err := wh.Close(); err != nil {
		t.Fatal(err)
	}

	// 加密作用域 Pin 必须返回 ErrPermission (crypt_cache_forbidden)，且零字节落盘
	_, pinErr := mgr.PinFile(ctx, "acc-oc-vfs", "/quark/私密保险箱/secret.txt")
	if !errors.Is(pinErr, errs.ErrPermission) {
		t.Fatalf("加密路径 PinFile 应返回 ErrPermission，实际=%v", pinErr)
	}
	var re *errs.RockError
	if !errors.As(pinErr, &re) || re.Code != "crypt_cache_forbidden" {
		t.Fatalf("错误详情码应为 crypt_cache_forbidden，实际=%v", pinErr)
	}
	if _, dirErr := os.Stat(mgr.effectiveCacheDir()); !os.IsNotExist(dirErr) {
		entries, _ := os.ReadDir(mgr.effectiveCacheDir())
		if len(entries) != 0 {
			t.Fatalf("加密路径被拦截后不应有任何缓存落盘，实际=%d", len(entries))
		}
	}

	// 非加密路径 public.txt 允许正常 Pin + Sync
	pubItem, err := mgr.PinFile(ctx, "acc-oc-vfs", "/quark/public.txt")
	if err != nil {
		t.Fatalf("加密作用域外明文文件 PinFile 失败: %v", err)
	}
	if _, err := mgr.SyncAll(ctx); err != nil {
		t.Fatalf("SyncAll(public.txt) 失败: %v", err)
	}
	cachedItem, err := st.GetOfflineCacheItem(ctx, pubItem.ID)
	if err != nil || cachedItem.LocalCachePath == "" {
		t.Fatalf("public.txt 应已落盘缓存: %+v err=%v", cachedItem, err)
	}
	oldDiskPath := cachedItem.LocalCachePath
	if _, stErr := os.Stat(oldDiskPath); stErr != nil {
		t.Fatalf("缓存文件应存在于磁盘: %v", stErr)
	}

	// 2. 稍后将整盘升级为整盘 CryptDriver（使 /quark/public.txt 落入加密作用域）
	wholeCrypt, err := NewCryptDriver(rawDrv, CryptOptions{
		Passphrase:   "offline-cache-d020-passphrase",
		Salt:         salt,
		EncryptNames: false,
		ScopePrefix:  "",
		KDF:          fastTestCryptKDF(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer wholeCrypt.Close(ctx)

	if err := v.Mount(store.Mount{
		ID:        "mnt-oc-vfs",
		AccountID: "acc-oc-vfs",
		VFSPath:   "/quark",
		Profile:   ProfileStream,
	}, wholeCrypt); err != nil {
		t.Fatal(err)
	}

	// 再次同步时必须自动清除旧缓存磁盘文件并拒绝同步
	_, syncErr := mgr.SyncAll(ctx)
	if !errors.Is(syncErr, errs.ErrPermission) {
		t.Fatalf("路径转为加密后 SyncAll 应拒绝并返回 ErrPermission，实际=%v", syncErr)
	}
	if _, statErr := os.Stat(oldDiskPath); !os.IsNotExist(statErr) {
		t.Fatalf("路径转为加密后必须清除旧磁盘缓存文件，statErr=%v", statErr)
	}
	if used, _ := st.SumOfflineCacheBytes(ctx); used != 0 {
		t.Fatalf("清除旧缓存后 SumOfflineCacheBytes 应为 0，实际=%d", used)
	}
	if _, _, openErr := mgr.OpenCachedFile(ctx, pubItem.ID); !errors.Is(openErr, errs.ErrPermission) {
		t.Fatalf("加密化后 OpenCachedFile 应拦截读取，实际=%v", openErr)
	}
}

func TestOfflineCacheLRUEvictionUnderSmallQuota(t *testing.T) {
	ctx := context.Background()
	var nowSec atomic.Int64
	nowSec.Store(1750002000)

	// 配额仅 100 字节；每个测试文件 45 字节（2 个=90 <= 100，第 3 个=135 > 100 触发淘汰）
	st, _, drv, mgr := newOfflineCacheTestEnv(t, 100, &nowSec)

	files := []string{"a.bin", "b.bin", "c.bin"}
	items := make(map[string]store.OfflineCacheItem)
	for i, name := range files {
		data := bytes.Repeat([]byte{byte('A' + i)}, 45)
		if err := drv.Put(ctx, "/", name, bytes.NewReader(data), int64(len(data)), time.Unix(1750002000, 0)); err != nil {
			t.Fatal(err)
		}
	}

	// Pin 并同步 a (t=2000), b (t=2010)
	nowSec.Store(1750002000)
	itA, err := mgr.PinFile(ctx, "acc-oc-vfs", "/quark/a.bin")
	if err != nil {
		t.Fatal(err)
	}
	itA, _, err = mgr.SyncItem(ctx, itA.ID)
	if err != nil {
		t.Fatal(err)
	}
	items["a"] = itA

	nowSec.Store(1750002010)
	itB, err := mgr.PinFile(ctx, "acc-oc-vfs", "/quark/b.bin")
	if err != nil {
		t.Fatal(err)
	}
	itB, _, err = mgr.SyncItem(ctx, itB.ID)
	if err != nil {
		t.Fatal(err)
	}
	items["b"] = itB

	// 访问 a 使其 last_accessed_at=2050（比 b=2010 更新），这样 b 成为最久未访问项
	nowSec.Store(1750002050)
	fA, _, err := mgr.OpenCachedFile(ctx, itA.ID)
	if err != nil {
		t.Fatal(err)
	}
	_ = fA.Close()

	// Pin 并同步 c (t=2100) -> 总字节 135 > 100，应淘汰最久未访问的 b 并删除 b 的磁盘文件
	nowSec.Store(1750002100)
	itC, err := mgr.PinFile(ctx, "acc-oc-vfs", "/quark/c.bin")
	if err != nil {
		t.Fatal(err)
	}
	itC, evicted, err := mgr.SyncItem(ctx, itC.ID)
	if err != nil {
		t.Fatalf("SyncItem(c) 失败: %v", err)
	}
	if evicted != 1 {
		t.Fatalf("期望淘汰 1 个旧缓存条目，实际 evicted=%d", evicted)
	}

	used, err := st.SumOfflineCacheBytes(ctx)
	if err != nil || used != 90 {
		t.Fatalf("淘汰后总占用应为 90B，实际=%d err=%v", used, err)
	}
	if _, statErr := os.Stat(items["b"].LocalCachePath); !os.IsNotExist(statErr) {
		t.Fatalf("被淘汰条目 b 的磁盘文件应已删除: statErr=%v", statErr)
	}
	if _, statErr := os.Stat(items["a"].LocalCachePath); statErr != nil {
		t.Fatalf("最近访问的 a 应保留在磁盘: %v", statErr)
	}
	if _, statErr := os.Stat(itC.LocalCachePath); statErr != nil {
		t.Fatalf("刚写入的 c 应保留在磁盘: %v", statErr)
	}

	// 验证非固定优先于固定被淘汰：插入一条 pinned=false 且较新的记录 d，调低配额后先淘汰 d
	_, err = st.UpsertOfflineCacheItem(ctx, store.OfflineCacheItem{
		AccountID:      "acc-oc-vfs",
		VFSPath:        "/quark/unpinned.bin",
		LocalCachePath: filepath.Join(mgr.effectiveCacheDir(), "unpinned.cache"),
		SizeBytes:      45,
		Status:         store.OfflineCacheStatusCached,
		Pinned:         false,
		LastAccessedAt: 1750009999,
		UpdatedAt:      1750009999,
	})
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := os.WriteFile(filepath.Join(mgr.effectiveCacheDir(), "unpinned.cache"), bytes.Repeat([]byte{'U'}, 45), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	evUnpinned, err := mgr.EnforceCap(ctx, "")
	if err != nil || evUnpinned != 1 {
		t.Fatalf("EnforceCap 应淘汰 1 条非固定项，实际=%d err=%v", evUnpinned, err)
	}
	if _, err := st.GetOfflineCacheItemByPath(ctx, "acc-oc-vfs", "/quark/unpinned.bin"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("非固定条目应优先于固定条目被淘汰，实际 err=%v", err)
	}
}

func TestOfflineCacheConcurrentRace(t *testing.T) {
	ctx := context.Background()
	var nowSec atomic.Int64
	nowSec.Store(1750003000)

	_, _, drv, mgr := newOfflineCacheTestEnv(t, 1024*1024, &nowSec)
	for i := 0; i < 4; i++ {
		name := fmt.Sprintf("f-%d.txt", i)
		payload := []byte(fmt.Sprintf("concurrent-payload-%d", i))
		if err := drv.Put(ctx, "/", name, bytes.NewReader(payload), int64(len(payload)), time.Unix(1750003000, 0)); err != nil {
			t.Fatal(err)
		}
	}

	ids := make([]string, 4)
	for i := 0; i < 4; i++ {
		it, err := mgr.PinFile(ctx, "acc-oc-vfs", fmt.Sprintf("/quark/f-%d.txt", i))
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = it.ID
	}
	if _, err := mgr.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			nowSec.Add(1)
			if idx%2 == 0 {
				_, _ = mgr.SyncAll(ctx)
				return
			}
			f, _, err := mgr.OpenCachedFile(ctx, ids[idx%len(ids)])
			if err == nil {
				_, _ = io.ReadAll(f)
				_ = f.Close()
			}
		}(g)
	}
	wg.Wait()
}
