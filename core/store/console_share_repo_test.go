package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

func seedConsoleShareAccount(t *testing.T, st *Store, accID string) {
	t.Helper()
	ctx := context.Background()
	if err := st.SaveAccountWithCredential(ctx, Account{
		ID:            accID,
		Driver:        "BaiduNetdisk",
		Label:         "NAS 分享源账号",
		PrimaryDriver: "BaiduNetdisk",
		Status:        "ok",
	}, Credential{
		AccountID: accID,
		Cipher:    []byte{0x01, 0x02, 0x03},
		Nonce:     []byte("123456789012"),
	}); err != nil {
		t.Fatalf("seedConsoleShareAccount 失败: %v", err)
	}
}

func sha256HexForTest(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func TestConsoleShareRepoCRUDExpiryLimitAndRace(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "console_share.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer st.Close()

	seedConsoleShareAccount(t, st, "acc-nas-1")
	now := time.Now().Unix()

	// 1. 验证输入校验拦截根目录、越界段与无效提取码配置。
	for _, bad := range []ConsoleShareLink{
		{ShareKeyHash: sha256HexForTest("k1"), AccountID: "acc-nas-1", VFSPath: "/", Enabled: true},
		{ShareKeyHash: sha256HexForTest("k2"), AccountID: "acc-nas-1", VFSPath: "/baidu/../secret", Enabled: true},
		{ShareKeyHash: sha256HexForTest("k3"), AccountID: "acc-nas-1", VFSPath: "/baidu/pub.txt", HasPass: true, PassHash: "", Enabled: true},
	} {
		if _, err := st.SaveConsoleShareLink(ctx, bad); err == nil {
			t.Fatalf("非法输入应被拒绝: %+v", bad)
		}
	}

	// 2. 创建有效分享外链并验证按 ID / KeyHash 查询与列表排序。
	activeSaved, err := st.SaveConsoleShareLink(ctx, ConsoleShareLink{
		ShareKeyHash: sha256HexForTest("plain-key-active"),
		AccountID:    "acc-nas-1",
		VFSPath:      "/baidu/docs/report.pdf",
		Title:        "",
		IsDir:        false,
		HasPass:      true,
		PassHash:     "$argon2id$v=19$m=65536,t=3,p=4$c2FsdA$aGFzaA",
		ExpiresAt:    now + 3600,
		MaxDownloads: 3,
		Enabled:      true,
		CreatedAt:    now + 10,
	})
	if err != nil {
		t.Fatalf("SaveConsoleShareLink active 失败: %v", err)
	}
	if activeSaved.ID == "" || activeSaved.Title != "report.pdf" {
		t.Fatalf("默认值规范化异常: %+v", activeSaved)
	}

	expiredSaved, err := st.SaveConsoleShareLink(ctx, ConsoleShareLink{
		ID:           "csl-expired",
		ShareKeyHash: sha256HexForTest("plain-key-expired"),
		AccountID:    "acc-nas-1",
		VFSPath:      "/baidu/old",
		IsDir:        true,
		ExpiresAt:    now - 10,
		Enabled:      true,
		CreatedAt:    now,
	})
	if err != nil {
		t.Fatalf("SaveConsoleShareLink expired 失败: %v", err)
	}

	disabledSaved, err := st.SaveConsoleShareLink(ctx, ConsoleShareLink{
		ID:           "csl-disabled",
		ShareKeyHash: sha256HexForTest("plain-key-disabled"),
		AccountID:    "acc-nas-1",
		VFSPath:      "/baidu/disabled.bin",
		Enabled:      false,
		CreatedAt:    now - 10,
	})
	if err != nil {
		t.Fatalf("SaveConsoleShareLink disabled 失败: %v", err)
	}

	gotByID, err := st.GetConsoleShareLinkByID(ctx, activeSaved.ID)
	if err != nil || gotByID.VFSPath != "/baidu/docs/report.pdf" {
		t.Fatalf("GetConsoleShareLinkByID 异常: got=%+v err=%v", gotByID, err)
	}
	gotByHash, err := st.GetConsoleShareLinkByKeyHash(ctx, sha256HexForTest("plain-key-active"))
	if err != nil || gotByHash.ID != activeSaved.ID {
		t.Fatalf("GetConsoleShareLinkByKeyHash 异常: got=%+v err=%v", gotByHash, err)
	}

	listed, err := st.ListConsoleShareLinks(ctx)
	if err != nil || len(listed) != 3 {
		t.Fatalf("ListConsoleShareLinks 期望 3 条，实际=%d err=%v", len(listed), err)
	}
	if listed[0].ID != activeSaved.ID || listed[1].ID != expiredSaved.ID || listed[2].ID != disabledSaved.ID {
		t.Fatalf("ListConsoleShareLinks 排序异常: %+v", listed)
	}

	cnt, err := st.CountActiveConsoleShareLinks(ctx, now)
	if err != nil || cnt != 1 {
		t.Fatalf("CountActiveConsoleShareLinks 期望 1，实际=%d err=%v", cnt, err)
	}

	// 3. 验证过期、禁用与并发下载上限原子控制（-race）。
	if _, err := st.IncrementConsoleShareDownload(ctx, expiredSaved.ID, now); !errors.Is(err, errs.ErrPermission) {
		t.Fatalf("过期外链递增应返回 ErrPermission，实际: %v", err)
	}
	if _, err := st.IncrementConsoleShareDownload(ctx, disabledSaved.ID, now); !errors.Is(err, errs.ErrPermission) {
		t.Fatalf("停用外链递增应返回 ErrPermission，实际: %v", err)
	}
	if _, err := st.IncrementConsoleShareDownload(ctx, "csl-missing", now); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("不存在外链递增应返回 ErrNotFound，实际: %v", err)
	}

	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		okCount   int
		denyCount int
	)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, incErr := st.IncrementConsoleShareDownload(ctx, activeSaved.ID, now)
			mu.Lock()
			defer mu.Unlock()
			if incErr == nil {
				okCount++
			} else if errors.Is(incErr, errs.ErrPermission) {
				denyCount++
			} else {
				t.Errorf("并发递增返回非预期错误: %v", incErr)
			}
		}()
	}
	wg.Wait()
	if okCount != 3 || denyCount != 5 {
		t.Fatalf("MaxDownloads=3 并发 8 次期望成功 3 拒绝 5，实际 ok=%d deny=%d", okCount, denyCount)
	}

	afterLimit, err := st.GetConsoleShareLinkByID(ctx, activeSaved.ID)
	if err != nil || afterLimit.DownloadCount != 3 {
		t.Fatalf("达到上限后 download_count 期望 3，实际=%d err=%v", afterLimit.DownloadCount, err)
	}
	cntAfterLimit, err := st.CountActiveConsoleShareLinks(ctx, now)
	if err != nil || cntAfterLimit != 0 {
		t.Fatalf("达到下载上限后有效分享数应为 0，实际=%d err=%v", cntAfterLimit, err)
	}

	// 4. 验证删除与不存在删除返回 ErrNotFound，及账号级联删除。
	if err := st.DeleteConsoleShareLink(ctx, disabledSaved.ID); err != nil {
		t.Fatalf("DeleteConsoleShareLink 失败: %v", err)
	}
	if err := st.DeleteConsoleShareLink(ctx, disabledSaved.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("重复删除应返回 ErrNotFound，实际: %v", err)
	}
	if err := st.DeleteAccount(ctx, "acc-nas-1"); err != nil {
		t.Fatalf("DeleteAccount 失败: %v", err)
	}
	remain, err := st.ListConsoleShareLinks(ctx)
	if err != nil || len(remain) != 0 {
		t.Fatalf("账号删除后 console_share_link 应级联清空，实际=%+v err=%v", remain, err)
	}
}

func TestConsoleShareRepoConcurrentSaveAndRead(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "console_share_race.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	seedConsoleShareAccount(t, st, "acc-race-1")

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			saved, saveErr := st.SaveConsoleShareLink(ctx, ConsoleShareLink{
				ShareKeyHash: sha256HexForTest(fmt.Sprintf("key-%d", idx)),
				AccountID:    "acc-race-1",
				VFSPath:      fmt.Sprintf("/baidu/item-%d.txt", idx),
				Enabled:      true,
			})
			if saveErr != nil {
				t.Errorf("SaveConsoleShareLink(%d) 失败: %v", idx, saveErr)
				return
			}
			if _, getErr := st.GetConsoleShareLinkByID(ctx, saved.ID); getErr != nil {
				t.Errorf("GetConsoleShareLinkByID(%d) 失败: %v", idx, getErr)
			}
			if _, listErr := st.ListConsoleShareLinks(ctx); listErr != nil {
				t.Errorf("ListConsoleShareLinks(%d) 失败: %v", idx, listErr)
			}
		}()
	}
	wg.Wait()
}
