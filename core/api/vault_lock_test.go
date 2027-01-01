package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/share"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

func TestHandleVaultLockAbortsOnCallbackTimeoutAndListAccountsError(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	st, err := store.Open(ctx, filepath.Join(dir, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	vl := vault.New(nil)
	env, err := vl.InitNew("Vault-Lock-Guard-2026!")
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

	drvMgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: dir,
		TempDir: filepath.Join(dir, "tmp"),
		Store:   st,
		Vault:   vl,
	})
	if err != nil {
		t.Fatal(err)
	}

	blockCallback := true
	srv, err := NewServer(Config{
		ListenAddr:           "127.0.0.1:0",
		Store:                st,
		Vault:                vl,
		DriverMgr:            drvMgr,
		VFS:                  vfs.New(vfs.Config{StagingDir: filepath.Join(dir, "staging")}),
		VaultLockWaitTimeout: 120 * time.Millisecond,
		OnVaultLocked: func(waitCtx context.Context) error {
			if blockCallback {
				<-waitCtx.Done()
				return waitCtx.Err()
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	postLock := func() (*http.Response, string) {
		t.Helper()
		req, rErr := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/vault/lock", strings.NewReader(`{}`))
		if rErr != nil {
			t.Fatal(rErr)
		}
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		resp, dErr := http.DefaultClient.Do(req)
		if dErr != nil {
			t.Fatal(dErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, string(raw)
	}

	// 1. OnVaultLocked 超时返回错误时，必须返回 503 且绝不锁箱。
	if resp, body := postLock(); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("OnVaultLocked 超时期望 503，实际=%d body=%s", resp.StatusCode, body)
	}
	if !vl.IsUnlocked() {
		t.Fatalf("OnVaultLocked 超时中止后 Vault 必须保持未锁态")
	}

	// 2. Store.ListAccounts(cleanCtx) 失败时不得静默跳过 CloseAccount 并继续擦除 DEK。
	blockCallback = false
	_ = st.Close()
	if resp, body := postLock(); resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("ListAccounts 失败期望 500 中止锁定，实际=%d body=%s", resp.StatusCode, body)
	}
	if !vl.IsUnlocked() {
		t.Fatalf("ListAccounts 失败时不得静默跳过 CloseAccount 并锁定 Vault")
	}
}

func TestRestoreTempShareAndPairedPeerMountsHonorCanceledContext(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	st, err := store.Open(ctx, filepath.Join(dir, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	vl := vault.New(nil)
	if _, err := vl.InitNew(""); err != nil {
		t.Fatal(err)
	}
	vfsInst := vfs.New(vfs.Config{StagingDir: filepath.Join(dir, "staging")})
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		VFS:        vfsInst,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 预置一条未过期临时分享挂载记录。
	metaRaw, _ := json.Marshal([]share.TempShareMountMeta{{
		ID:        "tmp-share-cancel-1",
		AccountID: "acc-1",
		Provider:  "baidu",
		ShareID:   "1abc",
		VFSPath:   "/share-cancel-1",
		Title:     "ShareCancel",
		CreatedAt: time.Now().Unix(),
		ExpiresAt: time.Now().Add(24 * time.Hour).Unix(),
	}})
	if err := st.SetPref(ctx, prefShareTempMountList, string(metaRaw)); err != nil {
		t.Fatal(err)
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	srv.RestoreTempShareMounts(canceledCtx)
	srv.RestorePairedPeerMounts(canceledCtx)
	if len(vfsInst.ListMounts()) != 0 {
		t.Fatalf("已取消上下文下恢复函数应立即退出而不挂载，实际 mounts=%d", len(vfsInst.ListMounts()))
	}
}
