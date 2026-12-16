package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/lcq3327/rockpan/core/errs"
)

func seedMobileCacheTestAccount(t *testing.T, ctx context.Context, st *Store, accID string) {
	t.Helper()
	if err := st.SaveAccountWithCredential(ctx, Account{
		ID:            accID,
		Driver:        "Quark",
		Label:         "移动测试网盘",
		PrimaryDriver: "Quark",
	}, Credential{
		AccountID: accID,
		Cipher:    []byte{1, 2, 3},
		Nonce:     []byte("123456789012"),
	}); err != nil {
		t.Fatalf("预置测试账号失败: %v", err)
	}
}

func TestOfflineCacheRepoCRUDAndLRUSorting(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "mobile_cache.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	const accID = "acc-oc-1"
	seedMobileCacheTestAccount(t, ctx, st, accID)

	// 1. 校验非法路径拒绝
	for _, badPath := range []string{"", "/", "/../secret.txt", "/dir/../a.txt"} {
		if _, uErr := st.UpsertOfflineCacheItem(ctx, OfflineCacheItem{
			AccountID: accID,
			VFSPath:   badPath,
		}); uErr == nil {
			t.Fatalf("非法 vfs_path %q 应被拒绝", badPath)
		}
	}

	// 2. 插入 3 条缓存记录（包含固定与非固定、不同访问时间）
	it1, err := st.UpsertOfflineCacheItem(ctx, OfflineCacheItem{
		AccountID:      accID,
		VFSPath:        `\quark\docs\old_pinned.pdf`,
		LocalCachePath: "/tmp/oc1.bin",
		SizeBytes:      100,
		Status:         OfflineCacheStatusCached,
		Pinned:         true,
		LastAccessedAt: 1000,
		UpdatedAt:      1000,
	})
	if err != nil {
		t.Fatalf("Upsert(it1) 失败: %v", err)
	}
	if it1.VFSPath != "/quark/docs/old_pinned.pdf" {
		t.Fatalf("路径未规范化: %q", it1.VFSPath)
	}

	it2, err := st.UpsertOfflineCacheItem(ctx, OfflineCacheItem{
		AccountID:      accID,
		VFSPath:        "/quark/docs/unpinned_new.pdf",
		LocalCachePath: "/tmp/oc2.bin",
		SizeBytes:      200,
		Status:         OfflineCacheStatusCached,
		Pinned:         false,
		LastAccessedAt: 3000,
		UpdatedAt:      3000,
	})
	if err != nil {
		t.Fatalf("Upsert(it2) 失败: %v", err)
	}

	it3, err := st.UpsertOfflineCacheItem(ctx, OfflineCacheItem{
		AccountID:      accID,
		VFSPath:        "/quark/docs/unpinned_old.pdf",
		LocalCachePath: "/tmp/oc3.bin",
		SizeBytes:      300,
		Status:         OfflineCacheStatusCached,
		Pinned:         false,
		LastAccessedAt: 500,
		UpdatedAt:      500,
	})
	if err != nil {
		t.Fatalf("Upsert(it3) 失败: %v", err)
	}

	// 3. 验证唯一键幂等覆盖保留 ID 并更新字节计数
	it1Updated, err := st.UpsertOfflineCacheItem(ctx, OfflineCacheItem{
		AccountID:      accID,
		VFSPath:        "/quark/docs/old_pinned.pdf",
		LocalCachePath: "/tmp/oc1.bin",
		SizeBytes:      150,
		Status:         OfflineCacheStatusCached,
		Pinned:         true,
		LastAccessedAt: 1000,
		UpdatedAt:      1100,
	})
	if err != nil || it1Updated.ID != it1.ID || it1Updated.SizeBytes != 150 {
		t.Fatalf("幂等 Upsert 结果异常: got=%+v wantID=%s err=%v", it1Updated, it1.ID, err)
	}

	gotByPath, err := st.GetOfflineCacheItemByPath(ctx, accID, "/quark/docs/old_pinned.pdf")
	if err != nil || gotByPath.ID != it1.ID {
		t.Fatalf("GetOfflineCacheItemByPath 异常: got=%+v err=%v", gotByPath, err)
	}

	totalBytes, err := st.SumOfflineCacheBytes(ctx)
	if err != nil || totalBytes != 650 {
		t.Fatalf("SumOfflineCacheBytes = %d, want 650 (err=%v)", totalBytes, err)
	}

	// 4. 验证 LRU 淘汰排序：非固定且最久未访问靠前，固定项排最后
	evictOrder, err := st.ListEvictableCacheItems(ctx)
	if err != nil || len(evictOrder) != 3 {
		t.Fatalf("ListEvictableCacheItems 异常: len=%d err=%v", len(evictOrder), err)
	}
	if evictOrder[0].ID != it3.ID || evictOrder[1].ID != it2.ID || evictOrder[2].ID != it1.ID {
		t.Fatalf("LRU 淘汰顺序错误: got=[%s, %s, %s] want=[%s, %s, %s]",
			evictOrder[0].ID, evictOrder[1].ID, evictOrder[2].ID,
			it3.ID, it2.ID, it1.ID)
	}

	// 5. Touch 刷新 it3 访问时间为 5000 后，it2 变为最久未访问
	if err := st.TouchOfflineCacheItem(ctx, it3.ID, 5000); err != nil {
		t.Fatalf("TouchOfflineCacheItem 失败: %v", err)
	}
	evictAfterTouch, err := st.ListEvictableCacheItems(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if evictAfterTouch[0].ID != it2.ID || evictAfterTouch[1].ID != it3.ID || evictAfterTouch[2].ID != it1.ID {
		t.Fatalf("Touch 后 LRU 顺序异常: got=[%s, %s, %s]",
			evictAfterTouch[0].ID, evictAfterTouch[1].ID, evictAfterTouch[2].ID)
	}

	// 6. 删除并验证缺失返回 ErrNotFound
	if err := st.DeleteOfflineCacheItem(ctx, it2.ID); err != nil {
		t.Fatalf("DeleteOfflineCacheItem 失败: %v", err)
	}
	if _, err := st.GetOfflineCacheItem(ctx, it2.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("已删除项应返回 ErrNotFound，实际=%v", err)
	}
	if err := st.DeleteOfflineCacheItem(ctx, "missing-oc"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("删除不存在条目应返回 ErrNotFound，实际=%v", err)
	}
	listAfterDel, err := st.ListOfflineCacheItems(ctx)
	if err != nil || len(listAfterDel) != 2 {
		t.Fatalf("ListOfflineCacheItems 期望 2 条，实际 len=%d err=%v", len(listAfterDel), err)
	}
}

func TestMobilePhotoBackupRepoCRUDAndStats(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "mobile_backup.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	if _, err := st.GetMobilePhotoBackup(ctx); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("未配置时 GetMobilePhotoBackup 应返回 ErrNotFound，实际=%v", err)
	}

	const accID = "acc-mpb-1"
	seedMobileCacheTestAccount(t, ctx, st, accID)

	saved, err := st.SaveMobilePhotoBackup(ctx, MobilePhotoBackupConfig{
		AccountID:      accID,
		TargetDir:      `/quark/手机相册备份`,
		SourceDirsJSON: `["/storage/emulated/0/DCIM/Camera","/storage/emulated/0/Pictures"]`,
		WifiOnly:       true,
		ChargingOnly:   false,
		BatteryMinPct:  25,
		IntervalMin:    30,
		Enabled:        true,
	})
	if err != nil {
		t.Fatalf("SaveMobilePhotoBackup 失败: %v", err)
	}
	if saved.ID == "" || saved.TargetDir != "/quark/手机相册备份" || !saved.WifiOnly || saved.BatteryMinPct != 25 {
		t.Fatalf("保存结果不符合预期: %+v", saved)
	}

	// 更新统计字段
	if err := st.UpdateMobilePhotoBackupStats(ctx, saved.ID, 1750000100, 12, 4, ""); err != nil {
		t.Fatalf("UpdateMobilePhotoBackupStats 失败: %v", err)
	}
	got, err := st.GetMobilePhotoBackup(ctx)
	if err != nil {
		t.Fatalf("GetMobilePhotoBackup 失败: %v", err)
	}
	if got.LastScanAt != 1750000100 || got.UploadedCount != 12 || got.SkippedCount != 4 || got.LastErr != "" {
		t.Fatalf("统计字段更新异常: %+v", got)
	}

	// 再次保存配置时应保留已有统计数据
	updated, err := st.SaveMobilePhotoBackup(ctx, MobilePhotoBackupConfig{
		AccountID:      accID,
		TargetDir:      "/quark/CameraV2",
		SourceDirsJSON: `["/storage/emulated/0/DCIM/Camera"]`,
		WifiOnly:       false,
		ChargingOnly:   true,
		BatteryMinPct:  40,
		IntervalMin:    60,
		Enabled:        true,
	})
	if err != nil {
		t.Fatalf("二次 SaveMobilePhotoBackup 失败: %v", err)
	}
	if updated.ID != saved.ID || updated.UploadedCount != 12 || updated.SkippedCount != 4 || !updated.ChargingOnly {
		t.Fatalf("二次保存应保留已有统计并更新配置: %+v", updated)
	}

	if err := st.UpdateMobilePhotoBackupStats(ctx, "nonexistent", 1750000200, 0, 0, "err"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("更新不存在备份配置统计应返回 ErrNotFound，实际=%v", err)
	}

	// 删除账号级联清理 mobile_photo_backup
	if err := st.DeleteAccount(ctx, accID); err != nil {
		t.Fatalf("DeleteAccount 失败: %v", err)
	}
	if _, err := st.GetMobilePhotoBackup(ctx); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("级联删除后应返回 ErrNotFound，实际=%v", err)
	}
}

func TestMobileCacheRepoConcurrentRace(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "mobile_cache_race.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	const accID = "acc-oc-race"
	seedMobileCacheTestAccount(t, ctx, st, accID)

	const workers = 6
	const perWorker = 8
	var wg sync.WaitGroup
	errCh := make(chan error, workers*perWorker)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				item, uErr := st.UpsertOfflineCacheItem(ctx, OfflineCacheItem{
					AccountID:      accID,
					VFSPath:        fmt.Sprintf("/quark/item-%d-%d.jpg", worker, i),
					LocalCachePath: fmt.Sprintf("/tmp/oc-%d-%d.bin", worker, i),
					SizeBytes:      int64(100 + i),
					Status:         OfflineCacheStatusCached,
					Pinned:         i%2 == 0,
					LastAccessedAt: int64(1000 + worker*10 + i),
				})
				if uErr != nil {
					errCh <- uErr
					return
				}
				if tErr := st.TouchOfflineCacheItem(ctx, item.ID, int64(2000+worker*10+i)); tErr != nil {
					errCh <- tErr
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)

	for rErr := range errCh {
		t.Fatalf("并发操作离线缓存仓储失败: %v", rErr)
	}

	items, err := st.ListOfflineCacheItems(ctx)
	if err != nil || len(items) != workers*perWorker {
		t.Fatalf("并发写入数量异常: len=%d want=%d err=%v", len(items), workers*perWorker, err)
	}
}
