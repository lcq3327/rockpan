package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestStorageAnalyticsAggregationsColdEmptyAndIsolation(t *testing.T) {
	ctx := context.Background()
	st := openTestStoreS704(t)

	// 写入两个账号用于测试 label 解析回退
	if err := st.SaveAccountWithCredential(ctx, Account{
		ID:     "acc-baidu",
		Driver: "BaiduNetdisk",
		Label:  "我的百度盘",
		Status: "ok",
	}, Credential{
		AccountID: "acc-baidu",
		Cipher:    []byte("cipher-a"),
		Nonce:     []byte("0123456789ab"),
	}); err != nil {
		t.Fatalf("SaveAccountWithCredential(acc-baidu) failed: %v", err)
	}

	nowUnix := int64(1800000000)
	oldMTime := nowUnix - 200*86400
	recentMTime := nowUnix - 10*86400

	entries := []FileIndexEntry{
		// 挂载根目录（depth=1, is_dir=true），严禁出现在 empty_dirs 与 top_dirs
		{AccountID: "acc-baidu", VFSPath: "/baidu-1", Name: "baidu-1", Size: 0, MTime: recentMTime, IsDir: true},
		// 回收站保留目录（即使空），严禁出现在 empty_dirs
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/.rockpan_trash", Name: ".rockpan_trash", Size: 0, MTime: oldMTime, IsDir: true},
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/.rockpan_trash/orphan", Name: "orphan", Size: 0, MTime: oldMTime, IsDir: true},
		// 带点号目录（is_dir=true），严禁误算进文件计数与分类统计
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/Movie.2026.x264-abd", Name: "Movie.2026.x264-abd", Size: 0, MTime: oldMTime, IsDir: true},
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/v1.0", Name: "v1.0", Size: 0, MTime: oldMTime, IsDir: true},
		// 0 字节无后缀普通文件（is_dir=false），必须计入文件计数与 other 分类
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/misc/README", Name: "README", Size: 0, MTime: oldMTime, IsDir: false},
		// 各分类明文文件
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/movies/blockbuster.mp4", Name: "blockbuster.mp4", Size: 5000, MTime: oldMTime},
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/movies/sub/clip.mkv", Name: "clip.mkv", Size: 3000, MTime: recentMTime},
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/photos/pic.jpg", Name: "pic.jpg", Size: 1200, MTime: 0}, // mtime=0 不进 cold_files
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/docs/report.pdf", Name: "report.pdf", Size: 800, MTime: oldMTime},
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/backup/pkg.zip", Name: "pkg.zip", Size: 600, MTime: recentMTime},
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/music/song.flac", Name: "song.flac", Size: 400, MTime: recentMTime},
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/misc/data.bin", Name: "data.bin", Size: 200, MTime: oldMTime},
		// 非空目录与嵌套空目录
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/movies", Name: "movies", Size: 0, MTime: recentMTime, IsDir: true},
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/movies/sub", Name: "sub", Size: 0, MTime: recentMTime, IsDir: true},
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/archive_empty", Name: "archive_empty", Size: 0, MTime: oldMTime, IsDir: true},
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/archive_empty/leaf_empty", Name: "leaf_empty", Size: 0, MTime: oldMTime, IsDir: true},
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/solo_empty", Name: "solo_empty", Size: 0, MTime: oldMTime, IsDir: true},
		// 父目录下仅有一个被加密隔离的子目录
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/mixed_parent", Name: "mixed_parent", Size: 0, MTime: recentMTime, IsDir: true},
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/mixed_parent/vault_sub", Name: "vault_sub", Size: 0, MTime: recentMTime, IsDir: true},
		{AccountID: "acc-baidu", VFSPath: "/baidu-1/mixed_parent/vault_sub/secret.mkv", Name: "secret.mkv", Size: 99999, MTime: oldMTime},
		// 第二个明文账号（经 opts.AccountLabels 传入标签）
		{AccountID: "acc-quark", VFSPath: "/quark-1/video/big.mp4", Name: "big.mp4", Size: 20000, MTime: oldMTime},
		// 整盘加密账号（应被 ExcludePathFn 全部隔离）
		{AccountID: "acc-vault", VFSPath: "/vault-1/secret.pdf", Name: "secret.pdf", Size: 88888, MTime: oldMTime},
		{AccountID: "acc-vault", VFSPath: "/vault-1/empty_vault_dir", Name: "empty_vault_dir", Size: 0, MTime: oldMTime, IsDir: true},
	}
	if err := st.UpsertFileIndexEntries(ctx, entries); err != nil {
		t.Fatalf("UpsertFileIndexEntries failed: %v", err)
	}

	report, err := st.ComputeStorageAnalytics(ctx, StorageAnalyticsOptions{
		NowUnix: nowUnix,
		AccountLabels: map[string]string{
			"acc-quark": "夸克主力盘",
		},
		ExcludePathFn: func(accountID, vfsPath string) bool {
			if accountID == "acc-vault" {
				return true
			}
			return vfsPath == "/baidu-1/mixed_parent/vault_sub" || strings.HasPrefix(vfsPath, "/baidu-1/mixed_parent/vault_sub/")
		},
	})
	if err != nil {
		t.Fatalf("ComputeStorageAnalytics failed: %v", err)
	}

	if report.ColdDays != 180 || !report.EncryptedIsolated {
		t.Fatalf("unexpected report flags: cold_days=%d encrypted_isolated=%v", report.ColdDays, report.EncryptedIsolated)
	}

	// acc-baidu 明文总字节 = 5000+3000+1200+800+600+400+200 = 11200；acc-quark = 20000；总计 = 31200
	wantTotal := int64(31200)
	if report.TotalIndexedBytes != wantTotal {
		t.Fatalf("total_indexed_bytes = %d, want %d", report.TotalIndexedBytes, wantTotal)
	}

	// by_account 按 total_bytes 降序排列且不含 acc-vault
	if len(report.ByAccount) != 2 {
		t.Fatalf("expected 2 non-encrypted accounts, got %+v", report.ByAccount)
	}
	if report.ByAccount[0].AccountID != "acc-quark" || report.ByAccount[0].Label != "夸克主力盘" || report.ByAccount[0].TotalBytes != 20000 || report.ByAccount[0].FileCount != 1 {
		t.Fatalf("unexpected top account: %+v", report.ByAccount[0])
	}
	if report.ByAccount[1].AccountID != "acc-baidu" || report.ByAccount[1].Label != "我的百度盘" || report.ByAccount[1].TotalBytes != 11200 || report.ByAccount[1].FileCount != 8 {
		t.Fatalf("unexpected second account: %+v", report.ByAccount[1])
	}

	// by_category 包含 6 个分类并统计正确
	catMap := make(map[string]CategoryStorageStat, len(report.ByCategory))
	for _, c := range report.ByCategory {
		catMap[c.Category] = c
	}
	for _, cat := range []string{"video", "image", "doc", "archive", "audio", "other"} {
		if _, ok := catMap[cat]; !ok {
			t.Fatalf("missing category %q in %+v", cat, report.ByCategory)
		}
	}
	if catMap["video"].TotalBytes != 28000 || catMap["video"].FileCount != 3 {
		t.Fatalf("unexpected video category stat: %+v", catMap["video"])
	}
	if catMap["image"].TotalBytes != 1200 || catMap["doc"].TotalBytes != 800 || catMap["archive"].TotalBytes != 600 || catMap["audio"].TotalBytes != 400 || catMap["other"].TotalBytes != 200 || catMap["other"].FileCount != 2 {
		t.Fatalf("unexpected category stats: %+v", catMap)
	}

	// top_dirs 递归聚合且不包含一级挂载根
	if len(report.TopDirs) == 0 {
		t.Fatalf("expected non-empty top_dirs")
	}
	for _, d := range report.TopDirs {
		if d.VFSPath == "/baidu-1" || d.VFSPath == "/quark-1" || strings.Contains(d.VFSPath, "vault") {
			t.Fatalf("top_dirs leaked mount root or vault path: %+v", d)
		}
	}
	var moviesStat *DirStorageStat
	for i := range report.TopDirs {
		if report.TopDirs[i].VFSPath == "/baidu-1/movies" {
			moviesStat = &report.TopDirs[i]
			break
		}
	}
	if moviesStat == nil || moviesStat.TotalBytes != 8000 || moviesStat.FileCount != 2 {
		t.Fatalf("expected /baidu-1/movies recursive total=8000 count=2, got %+v", moviesStat)
	}

	// top_files 按大小降序且不含秘密文件（8 个非零文件 + README 0 字节文件 = 9）
	if len(report.TopFiles) != 9 {
		t.Fatalf("expected 9 plaintext files in top_files, got %d", len(report.TopFiles))
	}
	if report.TopFiles[0].VFSPath != "/quark-1/video/big.mp4" || report.TopFiles[1].VFSPath != "/baidu-1/movies/blockbuster.mp4" {
		t.Fatalf("unexpected top_files order: %+v", report.TopFiles[:2])
	}

	// cold_files 仅含 mtime > 0 且 < now - 180*86400 的明文文件（big.mp4, blockbuster.mp4, report.pdf, data.bin, README）
	if len(report.ColdFiles) != 5 {
		t.Fatalf("expected 5 cold files, got %+v", report.ColdFiles)
	}
	for _, cf := range report.ColdFiles {
		if cf.Name == "pic.jpg" || cf.Name == "secret.pdf" || cf.Name == "secret.mkv" || cf.Name == "Movie.2026.x264-abd" || cf.Name == "v1.0" {
			t.Fatalf("unexpected cold file leaked: %+v", cf)
		}
	}

	// empty_dirs 已与局部索引解耦，ComputeStorageAnalytics 始终返回空切片（严禁误报未展开目录）
	if report.EmptyDirs == nil || len(report.EmptyDirs) != 0 {
		t.Fatalf("expected EmptyDirs decoupled (empty slice), got: %+v", report.EmptyDirs)
	}

	// JSON 契约键名验证
	rawJSON, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("json.Marshal(report) failed: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(rawJSON, &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	for _, key := range []string{
		"total_indexed_bytes", "by_account", "by_category", "top_dirs",
		"top_files", "cold_files", "empty_dirs", "cold_days", "encrypted_isolated",
	} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("missing expected JSON key %q in %s", key, string(rawJSON))
		}
	}
}

func TestStorageAnalyticsLimitsClampAndEmptyTable(t *testing.T) {
	ctx := context.Background()
	st := openTestStoreS704(t)

	// 空索引库应返回非 nil 空数组切片与默认参数
	emptyRep, err := st.ComputeStorageAnalytics(ctx, StorageAnalyticsOptions{})
	if err != nil {
		t.Fatalf("ComputeStorageAnalytics on empty table failed: %v", err)
	}
	if emptyRep.TotalIndexedBytes != 0 || emptyRep.ColdDays != 180 || !emptyRep.EncryptedIsolated {
		t.Fatalf("unexpected empty report summary: %+v", emptyRep)
	}
	if emptyRep.ByAccount == nil || emptyRep.TopFiles == nil || emptyRep.ColdFiles == nil || emptyRep.EmptyDirs == nil || emptyRep.TopDirs == nil {
		t.Fatalf("expected non-nil slices on empty report: %+v", emptyRep)
	}

	// 写入 230 个文件、35 个目录与 210 个空目录验证上限截断与 ColdDays 区间收敛
	nowUnix := int64(1800000000)
	entries := make([]FileIndexEntry, 0, 500)
	for i := 0; i < 230; i++ {
		dirIdx := i % 35
		entries = append(entries, FileIndexEntry{
			AccountID: "acc-1",
			VFSPath:   fmt.Sprintf("/drive-1/d%02d/file-%03d.mkv", dirIdx, i),
			Name:      fmt.Sprintf("file-%03d.mkv", i),
			Size:      int64(1000 + i),
			MTime:     nowUnix - int64(10+i)*86400,
		})
	}
	for i := 0; i < 210; i++ {
		entries = append(entries, FileIndexEntry{
			AccountID: "acc-1",
			VFSPath:   fmt.Sprintf("/drive-1/empty-%03d", i),
			Name:      fmt.Sprintf("empty-%03d", i),
			Size:      0,
			MTime:     nowUnix - 86400,
		})
	}
	if err := st.UpsertFileIndexEntries(ctx, entries); err != nil {
		t.Fatalf("UpsertFileIndexEntries batch failed: %v", err)
	}

	// 测试上限截断（默认 200 / 30）与 ColdDays > 3650 钳制到 3650
	repHigh, err := st.ComputeStorageAnalytics(ctx, StorageAnalyticsOptions{
		ColdDays: 9999,
		NowUnix:  nowUnix,
	})
	if err != nil {
		t.Fatalf("ComputeStorageAnalytics(9999) failed: %v", err)
	}
	if repHigh.ColdDays != 3650 {
		t.Fatalf("expected ColdDays clamped to 3650, got %d", repHigh.ColdDays)
	}
	if len(repHigh.TopFiles) != 200 || len(repHigh.TopDirs) != 30 || len(repHigh.EmptyDirs) != 0 {
		t.Fatalf("unexpected capped lengths: top_files=%d top_dirs=%d empty_dirs=%d",
			len(repHigh.TopFiles), len(repHigh.TopDirs), len(repHigh.EmptyDirs))
	}
	if len(repHigh.ColdFiles) != 0 {
		t.Fatalf("expected 0 cold files with 3650-day threshold, got %d", len(repHigh.ColdFiles))
	}

	// 测试 ColdDays < 1 钳制到 1
	repLow, err := st.ComputeStorageAnalytics(ctx, StorageAnalyticsOptions{
		ColdDays: -5,
		NowUnix:  nowUnix,
	})
	if err != nil {
		t.Fatalf("ComputeStorageAnalytics(-5) failed: %v", err)
	}
	if repLow.ColdDays != 1 {
		t.Fatalf("expected ColdDays clamped to 1, got %d", repLow.ColdDays)
	}
	if len(repLow.ColdFiles) != 200 {
		t.Fatalf("expected 200 capped cold files with 1-day threshold, got %d", len(repLow.ColdFiles))
	}
}
