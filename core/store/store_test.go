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
