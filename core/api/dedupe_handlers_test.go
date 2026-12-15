package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
)

type stubHashDriver struct {
	driver.FSDriver
	hashes map[string]string
}

func (d *stubHashDriver) List(ctx context.Context, dirPath string) ([]driver.Entry, error) {
	items, err := d.FSDriver.List(ctx, dirPath)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if h, ok := d.hashes[items[i].Path]; ok {
			items[i].Hash = h
		}
	}
	return items, nil
}

func TestBuildDedupeGroupsHashAndConflictRejection(t *testing.T) {
	const (
		sumA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		sumB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		md5A = "11111111111111111111111111111111"
		md5B = "22222222222222222222222222222222"
	)

	files := []DedupeFileDTO{
		// Exact hash match across two drives with different filenames (sha256 prefix & raw 64-hex uppercase)
		{DriveID: "d1", Path: "/工作/设计A.psd", Name: "设计A.psd", Size: 2048, ModTime: 200, Hash: "sha256:" + sumA, CanDelete: true},
		{DriveID: "d2", Path: "/备份/设计A_copy.psd", Name: "设计A_copy.psd", Size: 2048, ModTime: 100, Hash: sumA, CanDelete: true},

		// Smart fallback name+size with raw md5 missing on second file (no conflict -> grouped as likely)
		{DriveID: "d1", Path: "/手册/guide.pdf", Name: "guide.pdf", Size: 4096, ModTime: 300, Hash: md5A, CanDelete: true},
		{DriveID: "d2", Path: "/下载/Guide.pdf", Name: "Guide.pdf", Size: 4096, ModTime: 250, Hash: "", CanDelete: true},

		// Larger conflict case: same name + same size, SAME algo (md5), DIFFERENT values -> MUST NOT group
		{DriveID: "d1", Path: "/视频/clip.mp4", Name: "clip.mp4", Size: 1048576, ModTime: 500, Hash: "md5:" + md5A, CanDelete: true},
		{DriveID: "d2", Path: "/视频/clip.mp4", Name: "clip.mp4", Size: 1048576, ModTime: 400, Hash: "md5:" + md5B, CanDelete: true},

		// Different hash algorithms on same name+size without conflict (sha256 vs md5) -> smart fallback likely
		{DriveID: "d1", Path: "/归档/note.txt", Name: "note.txt", Size: 512, ModTime: 150, Hash: "sha256:" + sumB, CanDelete: true},
		{DriveID: "d3", Path: "/备忘/note.txt", Name: "note.txt", Size: 512, ModTime: 120, Hash: "md5:" + md5A, CanDelete: false},
	}

	smartGroups := buildDedupeGroups(files, DedupeModeSmart)
	if len(smartGroups) != 3 {
		t.Fatalf("smart 模式期望 3 个重复组，实际=%d (%+v)", len(smartGroups), smartGroups)
	}
	// Verify descending reclaimable bytes order: guide.pdf (4096) > 设计A (2048) > note.txt (512)
	if smartGroups[0].Name != "guide.pdf" || smartGroups[0].Confidence != "likely" || smartGroups[0].ReclaimableBytes != 4096 {
		t.Fatalf("第一组排序或统计异常: %+v", smartGroups[0])
	}
	if smartGroups[1].MatchType != "hash" || smartGroups[1].Confidence != "exact" || !smartGroups[1].CrossDrive {
		t.Fatalf("第二组精确摘要匹配异常: %+v", smartGroups[1])
	}
	if smartGroups[2].Name != "note.txt" || smartGroups[2].DeletableCount != 1 {
		t.Fatalf("第三组跨盘可删除计数异常: %+v", smartGroups[2])
	}
	for _, g := range smartGroups {
		if g.Name == "clip.mp4" {
			t.Fatalf("同算法不同摘要的 clip.mp4 绝不应被归为重复组: %+v", g)
		}
	}

	hashOnlyGroups := buildDedupeGroups(files, DedupeModeHashOnly)
	if len(hashOnlyGroups) != 1 || hashOnlyGroups[0].MatchType != "hash" {
		t.Fatalf("hash_only 模式应仅保留 1 个 exact 组，实际=%+v", hashOnlyGroups)
	}

	nameSizeGroups := buildDedupeGroups(files, DedupeModeNameSize)
	if len(nameSizeGroups) != 2 {
		t.Fatalf("name_size 模式应有 2 个非冲突同名同大小组，实际=%+v", nameSizeGroups)
	}
	for _, g := range nameSizeGroups {
		if g.Name == "clip.mp4" || g.MatchType != "name_size" || g.Confidence != "likely" {
			t.Fatalf("name_size 模式分组异常: %+v", g)
		}
	}
}

func TestDedupeScanAndSafeCleanLifecycle(t *testing.T) {
	ctx := context.Background()
	srv, st, v, vl, _, doJSON := setupS801TestEnv(t)
	_ = srv

	// 1. 初始状态应返回 idle 空快照
	code, raw := doJSON(http.MethodGet, "/api/dedupe/scans/latest", nil)
	if code != http.StatusOK {
		t.Fatalf("GET latest 失败: %d %s", code, string(raw))
	}
	var idleRes DedupeScanDTO
	if err := json.Unmarshal(raw, &idleRes); err != nil {
		t.Fatalf("解析 idle 响应失败: %v", err)
	}
	if idleRes.Status != "idle" || len(idleRes.Groups) != 0 {
		t.Fatalf("初始扫描应为 idle 且无重复组，实际=%+v", idleRes)
	}

	// 2. 准备两个可写盘 + 一个只读盘并写入跨盘重复文件
	now := time.Now()
	srcRaw := fakedriver.New("acc-dd-src", "BaiduNetdisk", nil)
	dstRaw := fakedriver.New("acc-dd-dst", "Quark", nil)
	roRaw := fakedriver.New("acc-dd-ro", "UC", nil)

	const dupHash = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	payload := bytes.Repeat([]byte("D"), 256)
	_ = srcRaw.MakeDir(ctx, "/", "docs")
	_ = srcRaw.Put(ctx, "/docs", "report.pdf", bytes.NewReader(payload), int64(len(payload)), now.Add(-1*time.Minute))
	_ = dstRaw.Put(ctx, "/", "report_backup.pdf", bytes.NewReader(payload), int64(len(payload)), now.Add(-10*time.Minute))
	_ = roRaw.Put(ctx, "/", "report.pdf", bytes.NewReader(payload), int64(len(payload)), now.Add(-20*time.Minute))
	// 唯一文件不应进入重复组
	_ = srcRaw.Put(ctx, "/", "unique.txt", bytes.NewReader([]byte("only-one")), 8, now)

	srcDrv := &stubHashDriver{FSDriver: srcRaw, hashes: map[string]string{"/docs/report.pdf": "sha256:" + dupHash}}
	dstDrv := &stubHashDriver{FSDriver: dstRaw, hashes: map[string]string{"/report_backup.pdf": "sha256:" + dupHash}}

	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-dd-src", Driver: "BaiduNetdisk", Label: "百度工作", PrimaryDriver: "BaiduNetdisk", Status: "ok"},
		store.Mount{ID: "mnt-dd-src", AccountID: "acc-dd-src", VFSPath: "/dd-src", Profile: "docs", VolumeName: "百度网盘 - D001"},
		srcDrv,
	)
	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-dd-dst", Driver: "Quark", Label: "夸克归档", PrimaryDriver: "Quark", Status: "ok"},
		store.Mount{ID: "mnt-dd-dst", AccountID: "acc-dd-dst", VFSPath: "/dd-dst", Profile: "docs", VolumeName: "夸克网盘 - D002"},
		dstDrv,
	)
	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-dd-ro", Driver: "UC", Label: "只读备份", PrimaryDriver: "UC", Status: "ok"},
		store.Mount{ID: "mnt-dd-ro", AccountID: "acc-dd-ro", VFSPath: "/dd-ro", Profile: "docs", ReadOnly: true, VolumeName: "UC网盘 - D003"},
		roRaw,
	)

	// 3. 参数校验 (<0 min_size_bytes / 非法 match_mode)
	badCode, _ := doJSON(http.MethodPost, "/api/dedupe/scans", map[string]any{
		"min_size_bytes": -1,
	})
	if badCode != http.StatusBadRequest {
		t.Fatalf("负数 min_size_bytes 应返回 400，实际=%d", badCode)
	}
	badModeCode, _ := doJSON(http.MethodPost, "/api/dedupe/scans", map[string]any{
		"match_mode": "unknown_mode",
	})
	if badModeCode != http.StatusBadRequest {
		t.Fatalf("非法 match_mode 应返回 400，实际=%d", badModeCode)
	}

	// 4. 发起异步全量扫描 (min_size_bytes=0)
	startCode, startRaw := doJSON(http.MethodPost, "/api/dedupe/scans", map[string]any{
		"min_size_bytes": 0,
		"match_mode":     "smart",
	})
	if startCode != http.StatusOK {
		t.Fatalf("启动扫描失败: %d %s", startCode, string(startRaw))
	}
	var started DedupeScanDTO
	if err := json.Unmarshal(startRaw, &started); err != nil {
		t.Fatalf("解析扫描启动响应失败: %v", err)
	}

	var completed DedupeScanDTO
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		pCode, pRaw := doJSON(http.MethodGet, "/api/dedupe/scans/"+started.ID, nil)
		if pCode != http.StatusOK {
			t.Fatalf("轮询扫描失败: %d %s", pCode, string(pRaw))
		}
		if err := json.Unmarshal(pRaw, &completed); err != nil {
			t.Fatalf("解析扫描状态失败: %v", err)
		}
		if completed.Status != "running" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if completed.Status != "completed" {
		t.Fatalf("扫描应正常完成，实际状态=%s err=%s", completed.Status, completed.Error)
	}
	if completed.GroupCount != 1 || completed.ExactGroupCount != 1 || completed.ReclaimableBytes != 256 {
		t.Fatalf("查重分组与可释放空间统计异常: %+v", completed)
	}
	if !completed.Groups[0].CrossDrive || len(completed.Groups[0].Files) != 2 {
		t.Fatalf("精确摘要组异常: %+v", completed.Groups[0])
	}

	// 按 name_size 模式扫描全部三盘，验证只读盘副本 can_delete=false
	nsCode, nsRaw := doJSON(http.MethodPost, "/api/dedupe/scans", map[string]any{
		"min_size_bytes": 0,
		"match_mode":     "name_size",
	})
	if nsCode != http.StatusOK {
		t.Fatalf("name_size 扫描启动失败: %d %s", nsCode, string(nsRaw))
	}
	var nsStart, nsDone DedupeScanDTO
	_ = json.Unmarshal(nsRaw, &nsStart)
	for time.Now().Before(time.Now().Add(5 * time.Second)) {
		_, r := doJSON(http.MethodGet, "/api/dedupe/scans/"+nsStart.ID, nil)
		_ = json.Unmarshal(r, &nsDone)
		if nsDone.Status != "running" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if nsDone.Status != "completed" || nsDone.GroupCount != 1 || len(nsDone.Groups[0].Files) != 2 {
		t.Fatalf("name_size 扫描应命中 2 个 report.pdf (src 与 ro): %+v", nsDone)
	}
	roFound := false
	for _, f := range nsDone.Groups[0].Files {
		if f.DriveID == "acc-dd-ro" {
			roFound = true
			if f.CanDelete || f.DeleteDisabledReason == "" {
				t.Fatalf("只读网盘副本应禁止勾选删除并附带原因: %+v", f)
			}
		}
	}
	if !roFound {
		t.Fatalf("未包含只读网盘重复项: %+v", nsDone.Groups[0].Files)
	}

	// 5. 关闭云端删除保护开关时清理必须返回 403 delete_gate_disabled
	gateCode, gateRaw := doJSON(http.MethodPost, "/api/dedupe/clean", map[string]any{
		"scan_id":       started.ID,
		"items":         []map[string]string{{"drive_id": "acc-dd-dst", "path": "/report_backup.pdf"}},
		"confirm_count": 1,
		"confirm_text":  "DELETE",
	})
	if gateCode != http.StatusForbidden {
		t.Fatalf("关闭删除保护时应返回 403，实际=%d %s", gateCode, string(gateRaw))
	}

	// 6. 开启删除保护开关并校验各种安全护栏
	if c, _ := doJSON(http.MethodPost, "/api/vfs/settings", map[string]bool{"allow_delete": true}); c != http.StatusOK {
		t.Fatalf("开启 allow_delete 失败: %d", c)
	}

	if c, _ := doJSON(http.MethodPost, "/api/dedupe/clean", map[string]any{
		"scan_id":       started.ID,
		"items":         []map[string]string{{"drive_id": "acc-dd-dst", "path": "/../secret"}},
		"confirm_count": 1,
		"confirm_text":  "DELETE",
	}); c != http.StatusBadRequest {
		t.Fatalf(".. 越界路径应返回 400，实际=%d", c)
	}

	if c, _ := doJSON(http.MethodPost, "/api/dedupe/clean", map[string]any{
		"scan_id":       started.ID,
		"items":         []map[string]string{{"drive_id": "acc-dd-dst", "path": "/report_backup.pdf"}},
		"confirm_count": 2,
		"confirm_text":  "DELETE",
	}); c != http.StatusBadRequest {
		t.Fatalf("confirm_count 不匹配应返回 400，实际=%d", c)
	}

	if c, _ := doJSON(http.MethodPost, "/api/dedupe/clean", map[string]any{
		"scan_id":       started.ID,
		"items":         []map[string]string{{"drive_id": "acc-dd-dst", "path": "/report_backup.pdf"}},
		"confirm_count": 1,
		"confirm_text":  "NOPE",
	}); c != http.StatusBadRequest {
		t.Fatalf("confirm_text 非 DELETE 应返回 400，实际=%d", c)
	}

	if c, r := doJSON(http.MethodPost, "/api/dedupe/clean", map[string]any{
		"scan_id": started.ID,
		"items": []map[string]string{
			{"drive_id": "acc-dd-src", "path": "/docs/report.pdf"},
			{"drive_id": "acc-dd-dst", "path": "/report_backup.pdf"},
		},
		"confirm_count": 2,
		"confirm_text":  "DELETE",
	}); c != http.StatusBadRequest {
		t.Fatalf("全组全删拦截应返回 400，实际=%d %s", c, string(r))
	}

	// 7. 正常安全删除 1 个冗余副本并校验 VFS 与结果裁剪
	cleanCode, cleanRaw := doJSON(http.MethodPost, "/api/dedupe/clean", map[string]any{
		"scan_id":       started.ID,
		"items":         []map[string]string{{"drive_id": "acc-dd-dst", "path": "/report_backup.pdf"}},
		"confirm_count": 1,
		"confirm_text":  "DELETE",
	})
	if cleanCode != http.StatusOK {
		t.Fatalf("安全清理失败: %d %s", cleanCode, string(cleanRaw))
	}
	var cleanRes DedupeCleanResponse
	if err := json.Unmarshal(cleanRaw, &cleanRes); err != nil {
		t.Fatalf("解析清理响应失败: %v", err)
	}
	if !cleanRes.OK || cleanRes.DeletedCount != 1 || cleanRes.FreedBytes != 256 {
		t.Fatalf("清理结果统计异常: %+v", cleanRes)
	}
	if cleanRes.Scan == nil || cleanRes.Scan.GroupCount != 0 || cleanRes.Scan.ReclaimableBytes != 0 {
		t.Fatalf("清理后应移除已解决的重复组: %+v", cleanRes.Scan)
	}
	if _, err := v.Stat(ctx, "/dd-dst/report_backup.pdf"); err == nil {
		t.Fatalf("被清理副本不应继续存在于目标网盘")
	}
	if ent, err := v.Stat(ctx, "/dd-src/docs/report.pdf"); err != nil || ent.Size != 256 {
		t.Fatalf("保留副本应完好无损: ent=%+v err=%v", ent, err)
	}

	// 8. 扫描取消测试（确保可迅速停止且无竞态泄漏）
	var hitHook atomic.Bool
	srcRaw.SetFaultHook(func(op, p string) error {
		if op == "List" && hitHook.CompareAndSwap(false, true) {
			time.Sleep(150 * time.Millisecond)
		}
		return nil
	})
	defer srcRaw.SetFaultHook(nil)

	cStartCode, cStartRaw := doJSON(http.MethodPost, "/api/dedupe/scans", map[string]any{
		"drive_ids":      []string{"acc-dd-src"},
		"min_size_bytes": 0,
	})
	if cStartCode != http.StatusOK {
		t.Fatalf("启动待取消扫描失败: %d", cStartCode)
	}
	var cJob DedupeScanDTO
	_ = json.Unmarshal(cStartRaw, &cJob)
	cancelCode, cancelRaw := doJSON(http.MethodPost, "/api/dedupe/scans/"+cJob.ID+"/cancel", nil)
	if cancelCode != http.StatusOK {
		t.Fatalf("取消扫描失败: %d %s", cancelCode, string(cancelRaw))
	}
	var cancelled DedupeScanDTO
	_ = json.Unmarshal(cancelRaw, &cancelled)
	if cancelled.Status != "cancelled" && cancelled.Status != "completed" {
		t.Fatalf("取消后状态应为 cancelled 或 completed，实际=%s", cancelled.Status)
	}
}
