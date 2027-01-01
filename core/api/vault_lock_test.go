package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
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

type flakyCloseDriver struct {
	*fakedriver.FakeDriver
	closeCalls atomic.Int32
	failErr    atomic.Pointer[error]
}

func (d *flakyCloseDriver) Close(ctx context.Context) error {
	d.closeCalls.Add(1)
	if p := d.failErr.Load(); p != nil && *p != nil {
		return *p
	}
	return d.FakeDriver.Close(ctx)
}

func TestHandleVaultLockProbeTimeoutAndCleanupFailuresKeepUnlockedAndRetryable(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	st, err := store.Open(ctx, filepath.Join(dir, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	vl := vault.New(nil)
	env, err := vl.InitNew("Vault-Lock-ProbeCleanup-2026!")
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
	cipherBlob, nonce, err := vl.SealCredential("acc-lock-1", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-lock-1",
		Driver:        "Fake",
		Label:         "锁箱清理测试盘",
		PrimaryDriver: "Fake",
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-lock-1",
		Cipher:    cipherBlob,
		Nonce:     nonce,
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

	flaky := &flakyCloseDriver{FakeDriver: fakedriver.New("acc-lock-1", "Fake", nil)}
	drvMgr.RegisterCustomDriver("acc-lock-1", flaky)

	probeEntered := make(chan struct{}, 1)
	probeRelease := make(chan struct{})
	var probeReleaseOnce sync.Once
	unblockProbe := func() { probeReleaseOnce.Do(func() { close(probeRelease) }) }
	defer unblockProbe()

	probeSched := driver.NewProbeScheduler(driver.ProbeSchedulerConfig{
		Store:          st,
		Vault:          vl,
		DisableStagger: true,
		ProbeFunc: func(callCtx context.Context, _ store.Account) (bool, error) {
			select {
			case probeEntered <- struct{}{}:
			default:
			}
			<-probeRelease
			return false, callCtx.Err()
		},
	})

	srv, err := NewServer(Config{
		ListenAddr:           "127.0.0.1:0",
		Store:                st,
		Vault:                vl,
		DriverMgr:            drvMgr,
		VFS:                  vfs.New(vfs.Config{StagingDir: filepath.Join(dir, "staging")}),
		ProbeScheduler:       probeSched,
		VaultLockWaitTimeout: 120 * time.Millisecond,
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

	// 1. 手动 RunNow 阻塞期间，/api/vault/lock 必须在有界时间内返回 503 且保持 DEK 解锁。
	runDone := make(chan error, 1)
	go func() {
		_, rErr := probeSched.RunNow(ctx)
		runDone <- rErr
	}()
	select {
	case <-probeEntered:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待手动 RunNow 进入阻塞超时")
	}
	if resp, body := postLock(); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("探活阻塞期间 /api/vault/lock 期望 503，实际=%d body=%s", resp.StatusCode, body)
	}
	if !vl.IsUnlocked() {
		t.Fatalf("探活停止超时中止后 DEK 必须保持解锁")
	}
	unblockProbe()
	select {
	case <-runDone:
	case <-time.After(5 * time.Second):
		t.Fatalf("释放探活门闩后 RunNow 应及时退出")
	}

	// 2. 配对节点列表 JSON 损坏时，loadPairedPeersStrict 必须报错并中止锁箱（不得静默跳过）。
	if err := st.SetPref(ctx, prefMobilePairedPeers, "{bad-json"); err != nil {
		t.Fatal(err)
	}
	closeErr := errors.New("temporary close failure")
	flaky.failErr.Store(&closeErr)
	if resp, body := postLock(); resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("CloseAccount 与配对列表同时出错期望 500，实际=%d body=%s", resp.StatusCode, body)
	}
	if !vl.IsUnlocked() {
		t.Fatalf("清理失败后不得调用 Vault.Lock()")
	}
	if got := flaky.closeCalls.Load(); got != 1 {
		t.Fatalf("首次锁定应调用 1 次 Close，实际=%d", got)
	}

	// 3. 修复配对列表但 CloseAccount 返回超时错误：返回 503，保留 DEK，且句柄仍留在 DriverMgr 可重试。
	if err := st.SetPref(ctx, prefMobilePairedPeers, "[]"); err != nil {
		t.Fatal(err)
	}
	timeoutErr := context.DeadlineExceeded
	flaky.failErr.Store(&timeoutErr)
	if resp, body := postLock(); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("CloseAccount 超时期望 503，实际=%d body=%s", resp.StatusCode, body)
	}
	if !vl.IsUnlocked() {
		t.Fatalf("CloseAccount 超时后必须保留 DEK 解锁态")
	}
	if got := flaky.closeCalls.Load(); got != 2 {
		t.Fatalf("CloseAccount 失败后句柄必须保留以支持二次重试 Close，期望 calls=2 实际=%d", got)
	}

	// 4. 故障恢复后再次锁定：第 3 次调用 Close 成功，正常完成锁箱。
	flaky.failErr.Store(nil)
	if resp, body := postLock(); resp.StatusCode != http.StatusOK {
		t.Fatalf("清理恢复后再次 /api/vault/lock 期望 200，实际=%d body=%s", resp.StatusCode, body)
	}
	if vl.IsUnlocked() {
		t.Fatalf("成功锁定后 Vault 应处于锁定态")
	}
	if got := flaky.closeCalls.Load(); got != 3 {
		t.Fatalf("恢复后锁定应再次调用 Close 并成功移除句柄，期望 calls=3 实际=%d", got)
	}
}

type blockingListDriver struct {
	*fakedriver.FakeDriver
	listEntered chan struct{}
	listRelease chan struct{}
	closeCalls  atomic.Int32
}

func (d *blockingListDriver) List(ctx context.Context, dirPath string) ([]driver.Entry, error) {
	select {
	case d.listEntered <- struct{}{}:
	default:
	}
	<-d.listRelease
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return d.FakeDriver.List(ctx, dirPath)
}

func (d *blockingListDriver) Close(ctx context.Context) error {
	d.closeCalls.Add(1)
	return d.FakeDriver.Close(ctx)
}

func TestHandleVaultLockLazyCachedProbeSchedulerAndActiveAccountCleanup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	st, err := store.Open(ctx, filepath.Join(dir, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	vl := vault.New(nil)
	env, err := vl.InitNew("Vault-Lock-LazyProbe-2026!")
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
	cipherBlob, nonce, err := vl.SealCredential("acc-lazy-probe", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-lazy-probe",
		Driver:        "Fake",
		Label:         "懒创建探活盘",
		PrimaryDriver: "Fake",
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-lazy-probe",
		Cipher:    cipherBlob,
		Nonce:     nonce,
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

	listEntered := make(chan struct{}, 1)
	listRelease := make(chan struct{})
	var releaseOnce sync.Once
	unblockList := func() { releaseOnce.Do(func() { close(listRelease) }) }
	defer unblockList()

	blkDrv := &blockingListDriver{
		FakeDriver:  fakedriver.New("acc-lazy-probe", "Fake", nil),
		listEntered: listEntered,
		listRelease: listRelease,
	}
	drvMgr.RegisterCustomDriver("acc-lazy-probe", blkDrv)

	// 额外注册一个不在 Store.ListAccounts 中的内存态自定义实例，验证 ActiveAccountIDs() 兜底关闭。
	extraDrv := &flakyCloseDriver{FakeDriver: fakedriver.New("acc-extra-inmem", "Fake", nil)}
	drvMgr.RegisterCustomDriver("acc-extra-inmem", extraDrv)

	// 刻意不调用 SetProbeScheduler（模拟无头 rockpan-core 与 Android 运行态）。
	srv, err := NewServer(Config{
		ListenAddr:           "127.0.0.1:0",
		Store:                st,
		Vault:                vl,
		DriverMgr:            drvMgr,
		VFS:                  vfs.New(vfs.Config{StagingDir: filepath.Join(dir, "staging")}),
		VaultLockWaitTimeout: 120 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	postAPI := func(path, body string) (*http.Response, string) {
		t.Helper()
		req, rErr := http.NewRequest(http.MethodPost, srv.BaseURL()+path, strings.NewReader(body))
		if rErr != nil {
			t.Fatal(rErr)
		}
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Content-Type", "application/json")
		resp, dErr := http.DefaultClient.Do(req)
		if dErr != nil {
			t.Fatal(dErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, string(raw)
	}

	// 1. 经 HTTP POST /api/probes/run 懒创建单实例 ProbeScheduler 并进入阻塞态。
	probeDone := make(chan int, 1)
	go func() {
		resp, _ := postAPI("/api/probes/run", `{}`)
		probeDone <- resp.StatusCode
	}()
	select {
	case <-listEntered:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待 /api/probes/run 进入驱动 List 阻塞超时")
	}

	// 2. 此时调用 /api/vault/lock 必须命中同一个已缓存单实例并在有界超时后返回 503 且保持解锁态。
	if resp, body := postAPI("/api/vault/lock", `{}`); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("未调用 SetProbeScheduler 时手动探活阻塞期间 /api/vault/lock 期望 503，实际=%d body=%s", resp.StatusCode, body)
	}
	if !vl.IsUnlocked() {
		t.Fatalf("503 中止后 Vault 必须保持解锁态")
	}

	// 3. 释放阻塞待探活返回后，再次 /api/vault/lock 必须返回 200、锁定 Vault 并关闭全部活跃实例（含内存自定义实例）。
	unblockList()
	select {
	case <-probeDone:
	case <-time.After(5 * time.Second):
		t.Fatalf("释放阻塞后等待 /api/probes/run 返回超时")
	}

	if resp, body := postAPI("/api/vault/lock", `{}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("释放探活阻塞后 /api/vault/lock 期望 200，实际=%d body=%s", resp.StatusCode, body)
	}
	if vl.IsUnlocked() {
		t.Fatalf("锁箱完成后 Vault 应已锁定")
	}
	if blkDrv.closeCalls.Load() != 1 || extraDrv.closeCalls.Load() != 1 {
		t.Fatalf("锁箱应关闭全部已加载账号及内存自定义实例，实际 blk=%d extra=%d", blkDrv.closeCalls.Load(), extraDrv.closeCalls.Load())
	}
	if ids := drvMgr.ActiveAccountIDs(); len(ids) != 0 {
		t.Fatalf("锁箱完成后 DriverMgr.ActiveAccountIDs 应为空，实际=%v", ids)
	}
}
