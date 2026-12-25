package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/lcq3327/rockpan/core/errs"
)

func TestIdempotentMigrationAndCascadeDelete(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "rockpan.db")

	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	// 重复执行 3 次迁移，验证完全幂等无报错。
	for i := 0; i < 3; i++ {
		if err := st.Migrate(ctx); err != nil {
			t.Fatalf("第 %d 次重复 Migrate 失败: %v", i+1, err)
		}
	}

	acc := Account{
		ID:            "acc-gdrive-01",
		Driver:        "GoogleDrive",
		Label:         "工作谷歌盘",
		Proxy:         "http://127.0.0.1:7890",
		PrimaryDriver: "GoogleDrive",
	}
	cred := Credential{
		AccountID: acc.ID,
		Cipher:    []byte{0xde, 0xad, 0xbe, 0xef},
		Nonce:     []byte("123456789012"),
	}
	if err := st.SaveAccountWithCredential(ctx, acc, cred); err != nil {
		t.Fatalf("SaveAccountWithCredential 失败: %v", err)
	}

	mnt := Mount{
		ID:        "mnt-01",
		AccountID: acc.ID,
		VFSPath:   "/gdrive",
		Letter:    "Z:",
		Profile:   "docs",
		AutoMount: true,
	}
	if err := st.SaveMount(ctx, mnt); err != nil {
		t.Fatalf("SaveMount 失败: %v", err)
	}
	if err := st.AppendProbeLog(ctx, ProbeLog{AccountID: acc.ID, OK: true, LatencyMs: 42}); err != nil {
		t.Fatalf("AppendProbeLog 失败: %v", err)
	}

	gotAcc, err := st.GetAccount(ctx, acc.ID)
	if err != nil || gotAcc.Proxy != "http://127.0.0.1:7890" {
		t.Fatalf("GetAccount 异常: got=%+v err=%v", gotAcc, err)
	}

	// 删除账号后，外键 ON DELETE CASCADE 必须同步删除 credential、mount 与 probe_log。
	if err := st.DeleteAccount(ctx, acc.ID); err != nil {
		t.Fatalf("DeleteAccount 失败: %v", err)
	}
	if _, err := st.GetCredential(ctx, acc.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("级联删除后 credential 应返回 ErrNotFound，实际: %v", err)
	}
	if _, err := st.GetMount(ctx, mnt.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("级联删除后 mount 应返回 ErrNotFound，实际: %v", err)
	}
	probes, err := st.ListRecentProbes(ctx, acc.ID, 10)
	if err != nil || len(probes) != 0 {
		t.Fatalf("级联删除后 probe_log 应为空，实际: len=%d err=%v", len(probes), err)
	}
}

func TestMigrationV2XferAndBackupCascade(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "xfer.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	acc := Account{ID: "acc-xf-1", Driver: "Quark", Label: "夸克备份盘", PrimaryDriver: "Quark"}
	if err := st.SaveAccountWithCredential(ctx, acc, Credential{
		AccountID: acc.ID,
		Cipher:    []byte{1, 2, 3},
		Nonce:     []byte("123456789012"),
	}); err != nil {
		t.Fatal(err)
	}

	task := XferTask{
		ID:         "xf-001",
		AccountID:  acc.ID,
		Direction:  "download",
		LocalPath:  `D:\Downloads\video.mp4`,
		VFSPath:    "/quark/video.mp4",
		TotalBytes: 16 * 1024 * 1024,
		Status:     "queued",
	}
	if err := st.SaveXferTask(ctx, task); err != nil {
		t.Fatalf("SaveXferTask 失败: %v", err)
	}
	if err := st.SaveXferChunks(ctx, []XferChunk{
		{TaskID: task.ID, ChunkIdx: 0, OffsetBytes: 0, LengthBytes: 8 * 1024 * 1024},
		{TaskID: task.ID, ChunkIdx: 1, OffsetBytes: 8 * 1024 * 1024, LengthBytes: 8 * 1024 * 1024},
	}); err != nil {
		t.Fatalf("SaveXferChunks 失败: %v", err)
	}
	if err := st.MarkXferChunkDone(ctx, task.ID, 8*1024*1024); err != nil {
		t.Fatal(err)
	}

	job := BackupJob{
		ID:           "bk-001",
		AccountID:    acc.ID,
		Label:        "桌面文档备份",
		LocalDir:     `D:\Docs`,
		RemoteVFSDir: "/quark/Backup",
		Enabled:      true,
	}
	if err := st.SaveBackupJob(ctx, job); err != nil {
		t.Fatalf("SaveBackupJob 失败: %v", err)
	}

	// 验证账号删除后级联清理 xfer_task、xfer_chunk 与 backup_job
	if err := st.DeleteAccount(ctx, acc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetXferTask(ctx, task.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("级联删除后 xfer_task 应不存在: %v", err)
	}
	chunks, _ := st.ListXferChunks(ctx, task.ID)
	if len(chunks) != 0 {
		t.Fatalf("级联删除后 xfer_chunk 应为空: %+v", chunks)
	}
	jobs, _ := st.ListBackupJobs(ctx)
	if len(jobs) != 0 {
		t.Fatalf("级联删除后 backup_job 应为空: %+v", jobs)
	}
}

func TestConcurrentCredentialUpdatesNoBusy(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "concurrent.db")

	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	const workers = 10
	for i := 0; i < workers; i++ {
		id := fmt.Sprintf("acc-%02d", i)
		err := st.SaveAccountWithCredential(ctx,
			Account{ID: id, Driver: "139Yun", Label: id},
			Credential{AccountID: id, Cipher: []byte{1}, Nonce: []byte("123456789012")},
		)
		if err != nil {
			t.Fatalf("预置账号失败: %v", err)
		}
	}

	var wg sync.WaitGroup
	errCh := make(chan error, workers*5)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := fmt.Sprintf("acc-%02d", idx)
			for round := 0; round < 5; round++ {
				payload := []byte(fmt.Sprintf("cipher-%d-%d", idx, round))
				if err := st.UpdateCredential(ctx, id, payload, []byte("nonce12bytes")); err != nil {
					errCh <- err
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errCh)

	for e := range errCh {
		t.Fatalf("并发写凭据发生错误（不应出现 SQLITE_BUSY）: %v", e)
	}

	last, err := st.GetCredential(ctx, "acc-09")
	if err != nil || !bytes.Equal(last.Cipher, []byte("cipher-9-4")) {
		t.Fatalf("最终凭据内容不符合预期: got=%q err=%v", string(last.Cipher), err)
	}
}

func TestMigrationV3BackupBatchIndexAndFTS5(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "v3.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	// 1. 验证连续重复 Migrate 3 次幂等且 schema_version 包含版本 3
	for i := 0; i < 3; i++ {
		if mErr := st.Migrate(ctx); mErr != nil {
			t.Fatalf("重复 Migrate #%d 失败: %v", i+1, mErr)
		}
	}
	var verCount int
	if qErr := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_version WHERE version = 3;`).Scan(&verCount); qErr != nil || verCount != 1 {
		t.Fatalf("schema_version 缺少版本 3: count=%d err=%v", verCount, qErr)
	}

	// 2. 验证 backup_job 扩展 5 列存取及 DeletePolicy 默认 "keep"
	acc := Account{ID: "acc-v3-1", Driver: "139Yun", Label: "测试盘", PrimaryDriver: "139Yun"}
	if sErr := st.SaveAccountWithCredential(ctx, acc, Credential{
		AccountID: acc.ID,
		Cipher:    []byte{9, 8, 7},
		Nonce:     []byte("123456789012"),
	}); sErr != nil {
		t.Fatal(sErr)
	}

	job := BackupJob{
		ID:           "bk-v3-1",
		AccountID:    acc.ID,
		Label:        "相册备份",
		LocalDir:     `D:\Photos`,
		RemoteVFSDir: "/139/Photos",
		Enabled:      true,
		ScheduleCron: "0 */6 * * *",
		IgnoreRules:  "*.tmp\nnode_modules/\n",
		VerifyHash:   true,
		WifiOnly:     true,
	}
	if sErr := st.SaveBackupJob(ctx, job); sErr != nil {
		t.Fatalf("SaveBackupJob V3 失败: %v", sErr)
	}
	gotJob, gErr := st.GetBackupJob(ctx, job.ID)
	if gErr != nil {
		t.Fatalf("GetBackupJob 失败: %v", gErr)
	}
	if gotJob.ScheduleCron != "0 */6 * * *" || gotJob.DeletePolicy != BackupDeleteKeep || !gotJob.VerifyHash || !gotJob.WifiOnly {
		t.Fatalf("backup_job V3 扩展列读回不一致: %+v", gotJob)
	}
	jobs, lErr := st.ListBackupJobs(ctx)
	if lErr != nil || len(jobs) != 1 || jobs[0].IgnoreRules != "*.tmp\nnode_modules/\n" {
		t.Fatalf("ListBackupJobs V3 异常: jobs=%+v err=%v", jobs, lErr)
	}

	// 3. 验证 backup_state 插入及随 backup_job 删除级联清理
	if _, eErr := st.db.ExecContext(ctx, `
		INSERT INTO backup_state(job_id, rel_path, size, mtime, hash, synced_at, fail_count, last_err)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)
	`, job.ID, "2026/a.jpg", 1024, 1700000000, "sha256:abcd", 1700000100, 1, "temp error"); eErr != nil {
		t.Fatalf("插入 backup_state 失败: %v", eErr)
	}
	if dErr := st.DeleteBackupJob(ctx, job.ID); dErr != nil {
		t.Fatalf("DeleteBackupJob 失败: %v", dErr)
	}
	var stateCnt int
	if qErr := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM backup_state WHERE job_id = ?;`, job.ID).Scan(&stateCnt); qErr != nil || stateCnt != 0 {
		t.Fatalf("backup_job 删除后 backup_state 应级联清空: count=%d err=%v", stateCnt, qErr)
	}

	// 4. 验证 op_log 写入与按 batch_id 查询
	if _, eErr := st.db.ExecContext(ctx, `
		INSERT INTO op_log(batch_id, op_type, src_path, dst_path, status, err_msg, ts)
		VALUES('batch-01', 'copy', '/139/a.txt', '/baidu/a.txt', 'ok', '', 1700000200)
	`); eErr != nil {
		t.Fatalf("插入 op_log 失败: %v", eErr)
	}
	var opType string
	if qErr := st.db.QueryRowContext(ctx, `SELECT op_type FROM op_log WHERE batch_id = 'batch-01';`).Scan(&opType); qErr != nil || opType != "copy" {
		t.Fatalf("查询 op_log 失败: opType=%q err=%v", opType, qErr)
	}

	// 5. 验证 file_index_fts (FTS5 trigram) 中文与英文子串检索
	if _, eErr := st.db.ExecContext(ctx, `
		INSERT INTO file_index_fts(account_id, vfs_path, name, ext, size, mtime)
		VALUES(?, ?, ?, ?, ?, ?), (?, ?, ?, ?, ?, ?)
	`, acc.ID, "/139/工作/2026年项目设计方案.pdf", "2026年项目设计方案.pdf", ".pdf", 204800, 1700000300,
		acc.ID, "/139/docs/ArchitectureSpec.md", "ArchitectureSpec.md", ".md", 4096, 1700000301); eErr != nil {
		t.Fatalf("插入 file_index_fts 失败: %v", eErr)
	}

	// >=3 字符中文走 FTS5 trigram MATCH
	var matchedName string
	if qErr := st.db.QueryRowContext(ctx, `SELECT name FROM file_index_fts WHERE file_index_fts MATCH ?;`, `"设计方"`).Scan(&matchedName); qErr != nil || matchedName != "2026年项目设计方案.pdf" {
		t.Fatalf("FTS5 trigram 中文3字 MATCH 失败: name=%q err=%v", matchedName, qErr)
	}
	// 1~2 字符短中文词走 LIKE 兜底
	matchedName = ""
	if qErr := st.db.QueryRowContext(ctx, `SELECT name FROM file_index_fts WHERE name LIKE ?;`, `%设计%`).Scan(&matchedName); qErr != nil || matchedName != "2026年项目设计方案.pdf" {
		t.Fatalf("FTS5 短词 LIKE 查询失败: name=%q err=%v", matchedName, qErr)
	}
	// >=3 字符英文大小写不敏感 trigram MATCH
	matchedName = ""
	if qErr := st.db.QueryRowContext(ctx, `SELECT name FROM file_index_fts WHERE file_index_fts MATCH ?;`, `"architect"`).Scan(&matchedName); qErr != nil || matchedName != "ArchitectureSpec.md" {
		t.Fatalf("FTS5 trigram 英文 MATCH 失败: name=%q err=%v", matchedName, qErr)
	}
}

func TestMigrationV4MountVolumeName(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "v4.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	// 1. 验证连续重复 Migrate 3 次完全幂等且 schema_version 包含版本 4
	for i := 0; i < 3; i++ {
		if mErr := st.Migrate(ctx); mErr != nil {
			t.Fatalf("重复 Migrate #%d 失败: %v", i+1, mErr)
		}
	}
	var verCount int
	if qErr := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_version WHERE version = 4;`).Scan(&verCount); qErr != nil || verCount != 1 {
		t.Fatalf("schema_version 缺少版本 4: count=%d err=%v", verCount, qErr)
	}

	// 2. 验证 mount.volume_name 存取、中文卷标及更新后一致性
	acc := Account{ID: "acc-v4-1", Driver: "189CloudPC", Label: "天翼云盘-a3f9", PrimaryDriver: "189CloudPC"}
	if sErr := st.SaveAccountWithCredential(ctx, acc, Credential{
		AccountID: acc.ID,
		Cipher:    []byte{1, 2, 3},
		Nonce:     []byte("123456789012"),
	}); sErr != nil {
		t.Fatal(sErr)
	}

	mnt := Mount{
		ID:         "mnt-v4-1",
		AccountID:  acc.ID,
		VFSPath:    "/cloud189",
		Letter:     "W:",
		Profile:    "stream",
		AutoMount:  true,
		VolumeName: "天翼云盘 - A3F9",
	}
	if sErr := st.SaveMount(ctx, mnt); sErr != nil {
		t.Fatalf("SaveMount V4 失败: %v", sErr)
	}

	got, gErr := st.GetMount(ctx, mnt.ID)
	if gErr != nil || got.VolumeName != "天翼云盘 - A3F9" {
		t.Fatalf("GetMount volume_name 读回不一致: got=%+v err=%v", got, gErr)
	}
	gotByPath, pErr := st.GetMountByPath(ctx, mnt.VFSPath)
	if pErr != nil || gotByPath.VolumeName != "天翼云盘 - A3F9" {
		t.Fatalf("GetMountByPath volume_name 读回不一致: got=%+v err=%v", gotByPath, pErr)
	}

	// 更新自定义名称
	mnt.VolumeName = "我的工作云盘"
	if sErr := st.SaveMount(ctx, mnt); sErr != nil {
		t.Fatalf("更新 SaveMount volume_name 失败: %v", sErr)
	}
	all, lErr := st.ListMounts(ctx)
	if lErr != nil || len(all) != 1 || all[0].VolumeName != "我的工作云盘" {
		t.Fatalf("ListMounts 更新后 volume_name 不一致: all=%+v err=%v", all, lErr)
	}
}

func TestMigrationV5CloudXferTask(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v5.db")
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	// 1. 验证幂等迁移及 schema_version 包含版本 5
	for i := 0; i < 3; i++ {
		if mErr := st.Migrate(ctx); mErr != nil {
			t.Fatalf("重复 Migrate #%d 失败: %v", i+1, mErr)
		}
	}
	var verCount int
	if qErr := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_version WHERE version = 5;`).Scan(&verCount); qErr != nil || verCount != 1 {
		t.Fatalf("schema_version 缺少版本 5: count=%d err=%v", verCount, qErr)
	}

	// 2. 插入账号与遗留下载任务 + 分片，验证外键与更新能力
	acc := Account{ID: "acc-v5-1", Driver: "BaiduNetdisk", Label: "百度盘", PrimaryDriver: "BaiduNetdisk"}
	if sErr := st.SaveAccountWithCredential(ctx, acc, Credential{
		AccountID: acc.ID,
		Cipher:    []byte{1, 2, 3},
		Nonce:     []byte("123456789012"),
	}); sErr != nil {
		t.Fatal(sErr)
	}

	dlTask := XferTask{
		ID:         "xf-dl-v5",
		AccountID:  acc.ID,
		Direction:  "download",
		LocalPath:  `D:\Downloads\sample.bin`,
		VFSPath:    "/baidu/sample.bin",
		TotalBytes: 2048,
		Status:     "queued",
	}
	if err := st.SaveXferTask(ctx, dlTask); err != nil {
		t.Fatalf("SaveXferTask download 失败: %v", err)
	}
	if err := st.SaveXferChunks(ctx, []XferChunk{
		{TaskID: dlTask.ID, ChunkIdx: 0, OffsetBytes: 0, LengthBytes: 1024, Done: true},
		{TaskID: dlTask.ID, ChunkIdx: 1, OffsetBytes: 1024, LengthBytes: 1024},
	}); err != nil {
		t.Fatalf("SaveXferChunks 失败: %v", err)
	}

	// 3. 保存 cloud_copy 与 cloud_move 任务
	ccTask := XferTask{
		ID:             "xf-cc-1",
		AccountID:      acc.ID,
		Direction:      "cloud_copy",
		LocalPath:      "",
		SrcVFSPath:     "/baidu/report.pdf",
		VFSPath:        "/quark/report.pdf",
		ConflictPolicy: "rename",
		BatchID:        "cb-001",
		TotalBytes:     4096,
		Status:         "queued",
	}
	if err := st.SaveXferTask(ctx, ccTask); err != nil {
		t.Fatalf("SaveXferTask cloud_copy 失败: %v", err)
	}
	cmTask := XferTask{
		ID:             "xf-cm-1",
		AccountID:      acc.ID,
		Direction:      "cloud_move",
		LocalPath:      `D:\Temp\xf-cm-1.staged`,
		SrcVFSPath:     "/baidu/video.mp4",
		VFSPath:        "/quark/video.mp4",
		ConflictPolicy: "overwrite",
		BatchID:        "cb-001",
		TotalBytes:     100 * 1024 * 1024,
		Status:         "queued",
	}
	if err := st.SaveXferTask(ctx, cmTask); err != nil {
		t.Fatalf("SaveXferTask cloud_move 失败: %v", err)
	}

	if err := st.UpdateXferDestination(ctx, ccTask.ID, "/quark/report (1).pdf"); err != nil {
		t.Fatalf("UpdateXferDestination 失败: %v", err)
	}
	gotCC, err := st.GetXferTask(ctx, ccTask.ID)
	if err != nil {
		t.Fatalf("GetXferTask cloud_copy 失败: %v", err)
	}
	if gotCC.SrcVFSPath != "/baidu/report.pdf" || gotCC.VFSPath != "/quark/report (1).pdf" || gotCC.ConflictPolicy != "rename" || gotCC.BatchID != "cb-001" {
		t.Fatalf("cloud_copy 读回不一致: %+v", gotCC)
	}

	list, err := st.ListXferTasks(ctx, 10)
	if err != nil || len(list) != 3 {
		t.Fatalf("ListXferTasks 数量异常: len=%d err=%v", len(list), err)
	}

	// 4. 验证删除任务仍级联清除 xfer_chunk
	if err := st.DeleteXferTask(ctx, dlTask.ID); err != nil {
		t.Fatalf("DeleteXferTask 失败: %v", err)
	}
	chunks, err := st.ListXferChunks(ctx, dlTask.ID)
	if err != nil || len(chunks) != 0 {
		t.Fatalf("删除 xfer_task 后 xfer_chunk 应级联清除: chunks=%+v err=%v", chunks, err)
	}
}

func TestMigrationV6CloudBackupJob(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v6.db")
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	// 1. 验证连续重复 Migrate 3 次完全幂等且 schema_version 包含版本 6
	for i := 0; i < 3; i++ {
		if mErr := st.Migrate(ctx); mErr != nil {
			t.Fatalf("重复 Migrate #%d 失败: %v", i+1, mErr)
		}
	}
	var verCount int
	if qErr := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_version WHERE version = 6;`).Scan(&verCount); qErr != nil || verCount != 1 {
		t.Fatalf("schema_version 缺少版本 6: count=%d err=%v", verCount, qErr)
	}

	srcAcc := Account{ID: "acc-v6-src", Driver: "BaiduNetdisk", Label: "源百度盘", PrimaryDriver: "BaiduNetdisk"}
	dstAcc := Account{ID: "acc-v6-dst", Driver: "Quark", Label: "目标夸克盘", PrimaryDriver: "Quark"}
	for _, a := range []Account{srcAcc, dstAcc} {
		if sErr := st.SaveAccountWithCredential(ctx, a, Credential{
			AccountID: a.ID,
			Cipher:    []byte{1, 2, 3},
			Nonce:     []byte("123456789012"),
		}); sErr != nil {
			t.Fatal(sErr)
		}
	}

	// 2. 验证未指定 SourceKind 时默认为 local
	localJob := BackupJob{
		ID:           "bk-v6-local",
		AccountID:    dstAcc.ID,
		Label:        "本地备份",
		LocalDir:     `D:\Work`,
		RemoteVFSDir: "/quark/Work",
		Enabled:      true,
	}
	if err := st.SaveBackupJob(ctx, localJob); err != nil {
		t.Fatalf("SaveBackupJob local 失败: %v", err)
	}
	gotLocal, err := st.GetBackupJob(ctx, localJob.ID)
	if err != nil {
		t.Fatalf("GetBackupJob local 失败: %v", err)
	}
	if gotLocal.SourceKind != BackupSourceLocal || gotLocal.SourceAccountID != "" || gotLocal.SourceVFSDir != "" {
		t.Fatalf("local BackupJob 默认 SourceKind 不符合预期: %+v", gotLocal)
	}

	// 3. 验证 cloud 类型跨盘同步规则完整存取与更新
	cloudJob := BackupJob{
		ID:              "bk-v6-cloud",
		AccountID:       dstAcc.ID,
		Label:           "多盘冗余同步",
		RemoteVFSDir:    "/quark/Redundancy",
		SourceKind:      BackupSourceCloud,
		SourceAccountID: srcAcc.ID,
		SourceVFSDir:    "/baidu/Work",
		Enabled:         true,
		ScheduleCron:    "0 */6 * * *",
		DeletePolicy:    BackupDeleteMirror,
		IgnoreRules:     "*.tmp\nnode_modules/\n",
		VerifyHash:      true,
		WifiOnly:        true,
	}
	if err := st.SaveBackupJob(ctx, cloudJob); err != nil {
		t.Fatalf("SaveBackupJob cloud 失败: %v", err)
	}
	gotCloud, err := st.GetBackupJob(ctx, cloudJob.ID)
	if err != nil {
		t.Fatalf("GetBackupJob cloud 失败: %v", err)
	}
	if gotCloud.SourceKind != BackupSourceCloud ||
		gotCloud.SourceAccountID != srcAcc.ID ||
		gotCloud.SourceVFSDir != "/baidu/Work" ||
		gotCloud.RemoteVFSDir != "/quark/Redundancy" ||
		gotCloud.ScheduleCron != "0 */6 * * *" ||
		gotCloud.DeletePolicy != BackupDeleteMirror ||
		gotCloud.IgnoreRules != "*.tmp\nnode_modules/\n" ||
		!gotCloud.VerifyHash ||
		!gotCloud.WifiOnly {
		t.Fatalf("cloud BackupJob 字段读回不一致: %+v", gotCloud)
	}

	// 更新源目录及目标目录并验证 ListBackupJobs 同步生效
	cloudJob.SourceVFSDir = "/baidu/Work2"
	cloudJob.DeletePolicy = BackupDeleteKeep
	if err := st.SaveBackupJob(ctx, cloudJob); err != nil {
		t.Fatalf("更新 SaveBackupJob cloud 失败: %v", err)
	}
	jobs, err := st.ListBackupJobs(ctx)
	if err != nil || len(jobs) != 2 {
		t.Fatalf("ListBackupJobs 数量异常: jobs=%+v err=%v", jobs, err)
	}
	var found bool
	for _, j := range jobs {
		if j.ID == cloudJob.ID {
			found = true
			if j.SourceVFSDir != "/baidu/Work2" || j.DeletePolicy != BackupDeleteKeep {
				t.Fatalf("ListBackupJobs 更新后字段不一致: %+v", j)
			}
		}
	}
	if !found {
		t.Fatalf("ListBackupJobs 未包含更新后的 cloud 规则")
	}
}

func TestMigrationV7P5CollabAuto(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v7.db")
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	// 1. 验证连续重复 Migrate 3 次幂等且 schema_version 包含版本 7
	for i := 0; i < 3; i++ {
		if mErr := st.Migrate(ctx); mErr != nil {
			t.Fatalf("重复 Migrate #%d 失败: %v", i+1, mErr)
		}
	}
	var verCount int
	if qErr := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_version WHERE version = 7;`).Scan(&verCount); qErr != nil || verCount != 1 {
		t.Fatalf("schema_version 缺少版本 7: count=%d err=%v", verCount, qErr)
	}

	// 2. 插入基础账号并向 5 张 P5 新表写入合法记录
	acc := Account{ID: "acc-v7", Driver: "PikPak", Label: "测试账号", PrimaryDriver: "PikPak"}
	if sErr := st.SaveAccountWithCredential(ctx, acc, Credential{
		AccountID: acc.ID,
		Cipher:    []byte{1, 2, 3},
		Nonce:     []byte("123456789012"),
	}); sErr != nil {
		t.Fatalf("SaveAccountWithCredential 失败: %v", sErr)
	}

	now := int64(1797000000)
	if _, err := st.db.ExecContext(ctx, `INSERT INTO union_pool (id, name, members_json, write_policy, read_policy, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, 1, ?, ?)`,
		"pool-1", "影视聚合池", `[{"account_id":"acc-v7","root_path":"/","priority":1,"read_only":false}]`, UnionWriteMostFree, UnionReadAllMerge, now, now); err != nil {
		t.Fatalf("插入 union_pool 失败: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO auto_rule (id, name, source_kind, source_account_id, source_dir, target_account_id, target_dir, action, created_at, updated_at) VALUES (?, ?, ?, '', ?, ?, ?, ?, ?, ?)`,
		"rule-1", "自动加密收件箱", AutoRuleSourceLocal, `D:\Inbox`, acc.ID, "/私密保险箱", AutoRuleActionEncryptIn, now, now); err != nil {
		t.Fatalf("插入 auto_rule 失败: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO auto_rule_run (id, rule_id, started_at, finished_at, matched_count, queued_count, skipped_count, status, summary_msg) VALUES (?, ?, ?, ?, 2, 2, 0, ?, ?)`,
		"run-1", "rule-1", now, now+5, AutoRuleRunOK, "ok"); err != nil {
		t.Fatalf("插入 auto_rule_run 失败: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO trash_item (id, account_id, track, is_encrypted, display_name, orig_vfs_path, trash_vfs_path, sealed_meta_b64, size_bytes, is_dir, deleted_at, expires_at) VALUES (?, ?, ?, 1, '', '', '', ?, 1024, 0, ?, ?)`,
		"trash-1", acc.ID, TrashTrackVFSSoft, "c2VhbGVk", now, now+86400*30); err != nil {
		t.Fatalf("插入 trash_item 失败: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO offline_task (id, account_id, mode, source_url, target_vfs_dir, task_name, status, progress_pct, total_bytes, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, 10, 4096, ?, ?)`,
		"off-1", acc.ID, OfflineModeNativeCloud, "magnet:?xt=urn:btih:demo", "/downloads", "demo.iso", OfflineStatusRunning, now, now); err != nil {
		t.Fatalf("插入 offline_task 失败: %v", err)
	}

	// 3. 验证 CHECK 约束拦截非法枚举值
	if _, err := st.db.ExecContext(ctx, `INSERT INTO union_pool (id, name, members_json, write_policy, created_at, updated_at) VALUES ('bad', 'bad', '[]', 'invalid_mode', ?, ?)`, now, now); err == nil {
		t.Fatalf("期望 union_pool CHECK 拦截非法 write_policy，但实际写入成功")
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO offline_task (id, account_id, mode, source_url, target_vfs_dir, created_at, updated_at) VALUES ('bad-off', ?, 'fake_mode', 'http://x', '/', ?, ?)`, acc.ID, now, now); err == nil {
		t.Fatalf("期望 offline_task CHECK 拦截非法 mode，但实际写入成功")
	}

	// 4. 验证删除账号时外键 ON DELETE CASCADE 自动级联清理子表
	if err := st.DeleteAccount(ctx, acc.ID); err != nil {
		t.Fatalf("DeleteAccount 失败: %v", err)
	}
	for _, table := range []string{"auto_rule", "auto_rule_run", "trash_item", "offline_task"} {
		var cnt int
		if err := st.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&cnt); err != nil {
			t.Fatalf("查询 %s 失败: %v", table, err)
		}
		if cnt != 0 {
			t.Fatalf("期望账号删除后 %s 级联清空，实际残留 %d 条", table, cnt)
		}
	}
}

func TestMigration008P6SyncMobileNASIdempotentAndFKs(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v8.db")
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	// 1. 验证连续重复 Migrate 3 次完全幂等且 schema_version 包含版本 8
	for i := 0; i < 3; i++ {
		if mErr := st.Migrate(ctx); mErr != nil {
			t.Fatalf("重复 Migrate #%d 失败: %v", i+1, mErr)
		}
	}
	var verCount int
	if qErr := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_version WHERE version = 8;`).Scan(&verCount); qErr != nil || verCount != 1 {
		t.Fatalf("schema_version 缺少版本 8: count=%d err=%v", verCount, qErr)
	}

	// 2. 插入基础账号并向 6 张 P6 新表写入合法记录
	acc := Account{ID: "acc-v8", Driver: "BaiduNetdisk", Label: "P6测试账号", PrimaryDriver: "BaiduNetdisk"}
	if sErr := st.SaveAccountWithCredential(ctx, acc, Credential{
		AccountID: acc.ID,
		Cipher:    []byte{1, 2, 3},
		Nonce:     []byte("123456789012"),
	}); sErr != nil {
		t.Fatalf("SaveAccountWithCredential 失败: %v", sErr)
	}

	now := int64(1798000000)
	if _, err := st.db.ExecContext(ctx, `INSERT INTO sync_pair (id, name, local_dir, account_id, remote_dir, device_id, conflict_policy, delete_policy, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"sp-1", "Obsidian笔记双向同步", `D:\Vault`, acc.ID, "/Obsidian", "win-pc-01", SyncConflictPolicyKeepBoth, SyncDeletePolicyTrashOnly, now, now); err != nil {
		t.Fatalf("插入 sync_pair 失败: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO sync_state (pair_id, rel_path, is_dir, base_size, base_local_mtime, base_remote_mtime, base_hash, last_action, updated_at) VALUES (?, ?, 0, 512, ?, ?, 'sha256:abcd', 'pull', ?)`,
		"sp-1", "daily/2026-12-17.md", now, now, now); err != nil {
		t.Fatalf("插入 sync_state 失败: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO sync_conflict (id, pair_id, rel_path, conflict_path, side, reason, resolved, created_at) VALUES (?, ?, ?, ?, ?, ?, 0, ?)`,
		"sc-1", "sp-1", "daily/2026-12-17.md", "daily/2026-12-17.conflict-win-20261217.md", SyncConflictSideBoth, "both_modified", now); err != nil {
		t.Fatalf("插入 sync_conflict 失败: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO offline_cache_item (id, account_id, vfs_path, local_cache_path, size_bytes, remote_mtime, status, pinned, last_accessed_at, updated_at) VALUES (?, ?, ?, ?, 2048, ?, ?, 1, ?, ?)`,
		"oc-1", acc.ID, "/baidu/book.pdf", "/tmp/cache/oc-1.bin", now, OfflineCacheStatusCached, now, now); err != nil {
		t.Fatalf("插入 offline_cache_item 失败: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO mobile_photo_backup (id, account_id, target_dir, source_dirs_json, wifi_only, charging_only, battery_min_pct, interval_min, enabled, updated_at) VALUES (?, ?, ?, ?, 1, 1, 25, 60, 1, ?)`,
		"mpb-1", acc.ID, "/相册备份", `["DCIM/Camera","Pictures/Screenshots"]`, now); err != nil {
		t.Fatalf("插入 mobile_photo_backup 失败: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO console_share_link (id, share_key_hash, account_id, vfs_path, title, is_dir, has_pass, pass_hash, expires_at, max_downloads, enabled, created_at) VALUES (?, ?, ?, ?, ?, 0, 1, 'argon2id$demo', ?, 10, 1, ?)`,
		"csl-1", "sha256-share-key-1", acc.ID, "/baidu/report.pdf", "项目周报", now+86400, now); err != nil {
		t.Fatalf("插入 console_share_link 失败: %v", err)
	}

	// 3. 验证 CHECK 约束拦截非法策略枚举值
	if _, err := st.db.ExecContext(ctx, `INSERT INTO sync_pair (id, name, local_dir, account_id, remote_dir, conflict_policy, created_at, updated_at) VALUES ('bad-sp', 'bad', '/tmp', ?, '/r', 'overwrite_silently', ?, ?)`, acc.ID, now, now); err == nil {
		t.Fatalf("期望 sync_pair CHECK 拦截非法 conflict_policy，但实际写入成功")
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO sync_pair (id, name, local_dir, account_id, remote_dir, delete_policy, created_at, updated_at) VALUES ('bad-del', 'bad', '/tmp', ?, '/r', 'wipe_all', ?, ?)`, acc.ID, now, now); err == nil {
		t.Fatalf("期望 sync_pair CHECK 拦截非法 delete_policy，但实际写入成功")
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO offline_cache_item (id, account_id, vfs_path, local_cache_path, status, updated_at) VALUES ('bad-oc', ?, '/a', '/b', 'corrupted', ?)`, acc.ID, now); err == nil {
		t.Fatalf("期望 offline_cache_item CHECK 拦截非法 status，但实际写入成功")
	}

	// 4. 验证删除账号时外键 ON DELETE CASCADE 自动级联清理全部 6 张 P6 表
	if err := st.DeleteAccount(ctx, acc.ID); err != nil {
		t.Fatalf("DeleteAccount 失败: %v", err)
	}
	for _, table := range []string{"sync_pair", "sync_state", "sync_conflict", "offline_cache_item", "mobile_photo_backup", "console_share_link"} {
		var cnt int
		if err := st.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&cnt); err != nil {
			t.Fatalf("查询 %s 失败: %v", table, err)
		}
		if cnt != 0 {
			t.Fatalf("期望账号删除后 %s 级联清空，实际残留 %d 条", table, cnt)
		}
	}
}

func TestMigration009FileIndexIsDirIdempotentAndBackfill(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v9.db")
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	// 1. 连续重复 Migrate 3 次幂等且 schema_version 包含版本 9
	for i := 0; i < 3; i++ {
		if mErr := st.Migrate(ctx); mErr != nil {
			t.Fatalf("重复 Migrate #%d 失败: %v", i+1, mErr)
		}
	}
	var verCount int
	if qErr := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_version WHERE version = 9;`).Scan(&verCount); qErr != nil || verCount != 1 {
		t.Fatalf("schema_version 缺少版本 9: count=%d err=%v", verCount, qErr)
	}

	// 2. 校验 file_index_fts 包含显式 is_dir 列
	rows, err := st.db.QueryContext(ctx, `PRAGMA table_info(file_index_fts);`)
	if err != nil {
		t.Fatalf("PRAGMA table_info(file_index_fts) 失败: %v", err)
	}
	defer rows.Close()
	hasIsDir := false
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dflt any
		if sErr := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); sErr != nil {
			t.Fatalf("scan table_info 失败: %v", sErr)
		}
		if name == "is_dir" {
			hasIsDir = true
		}
	}
	if !hasIsDir {
		t.Fatalf("迁移 009 后 file_index_fts 缺少 is_dir 列")
	}
}

func TestOpenConfiguresMemoryTempStoreAndTempDirHelper(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "temp-store.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	var tempStore int
	if err := st.db.QueryRowContext(ctx, `PRAGMA temp_store;`).Scan(&tempStore); err != nil {
		t.Fatalf("查询 PRAGMA temp_store 失败: %v", err)
	}
	if tempStore != 2 {
		t.Fatalf("期望 temp_store=2 (MEMORY)，实际=%d", tempStore)
	}

	customTmp := filepath.Join(t.TempDir(), "sqlite-tmp")
	t.Cleanup(func() {
		_ = setSQLiteTempStoreDir(context.Background(), st.db, "")
	})
	if err := setSQLiteTempStoreDir(ctx, st.db, customTmp); err != nil {
		t.Fatalf("setSQLiteTempStoreDir 失败: %v", err)
	}
	var gotDir string
	if err := st.db.QueryRowContext(ctx, `PRAGMA temp_store_directory;`).Scan(&gotDir); err != nil {
		t.Fatalf("查询 PRAGMA temp_store_directory 失败: %v", err)
	}
	if gotDir != customTmp {
		t.Fatalf("temp_store_directory 不匹配: 期望=%q 实际=%q", customTmp, gotDir)
	}
}
