package api

import (
	"context"
	"encoding/base64"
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
	"github.com/lcq3327/rockpan/core/driver/cloud189"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	webdavdrv "github.com/lcq3327/rockpan/core/driver/webdav"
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

type countingProbeDriver struct {
	*fakedriver.FakeDriver
	listCalls  atomic.Int32
	closeCalls atomic.Int32
}

func (d *countingProbeDriver) List(ctx context.Context, dirPath string) ([]driver.Entry, error) {
	d.listCalls.Add(1)
	return d.FakeDriver.List(ctx, dirPath)
}

func (d *countingProbeDriver) Close(ctx context.Context) error {
	d.closeCalls.Add(1)
	return d.FakeDriver.Close(ctx)
}

func TestServerCloseSealsLazyAndLateSetProbeScheduler(t *testing.T) {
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
	cipherBlob, nonce, err := vl.SealCredential("acc-closed-probe", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-closed-probe",
		Driver:        "Fake",
		Label:         "关停封门测试盘",
		PrimaryDriver: "Fake",
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-closed-probe",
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
	cntDrv := &countingProbeDriver{FakeDriver: fakedriver.New("acc-closed-probe", "Fake", nil)}
	if err := drvMgr.RegisterCustomDriver("acc-closed-probe", cntDrv); err != nil {
		t.Fatal(err)
	}

	// 刻意不调用 SetProbeScheduler（模拟无头/Android），先 Close 再并发懒获取与注入新调度器。
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		DriverMgr:  drvMgr,
		VFS:        vfs.New(vfs.Config{StagingDir: filepath.Join(dir, "staging")}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}

	if err := srv.Close(ctx); err != nil {
		t.Fatalf("srv.Close 失败: %v", err)
	}

	var newSchedCalls atomic.Int32
	newSched := driver.NewProbeScheduler(driver.ProbeSchedulerConfig{
		Store:          st,
		Vault:          vl,
		InitialDelay:   5 * time.Millisecond,
		Interval:       5 * time.Millisecond,
		DisableStagger: true,
		ProbeFunc: func(_ context.Context, _ store.Account) (bool, error) {
			newSchedCalls.Add(1)
			return false, nil
		},
	})

	// 并发调用 activeProbeScheduler 与 SetProbeScheduler(newSched)，在 -race 下验证均返回已永久关闭实例。
	const workers = 8
	gotScheds := make([]*driver.ProbeScheduler, workers)
	var wg sync.WaitGroup
	startGate := make(chan struct{})
	for i := 0; i < workers; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startGate
			gotScheds[idx] = srv.activeProbeScheduler()
		}()
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-startGate
		srv.SetProbeScheduler(newSched)
	}()
	go func() {
		defer wg.Done()
		<-startGate
		srv.SetProbeScheduler(nil)
	}()
	close(startGate)
	wg.Wait()

	// 先在 Store 仍开启时调用 Start/RunNow/RunAccount，确认绝不启动循环且绝不触碰 Driver/ProbeFunc。
	baseSched := gotScheds[0]
	if baseSched == nil {
		t.Fatalf("Close 后 activeProbeScheduler 不应返回 nil")
	}
	for i, s := range gotScheds {
		if s != baseSched {
			t.Fatalf("worker #%d 拿到不同调度器实例，说明 SetProbeScheduler 发生了越权替换", i)
		}
		if s == newSched {
			t.Fatalf("Close 后 SetProbeScheduler 严禁替换 s.probeSched")
		}
	}

	baseSched.Start(ctx)
	newSched.Start(ctx)
	time.Sleep(25 * time.Millisecond)

	// 关闭 Store 后再次验证 RunNow / RunAccount 仍直接返回 vault.ErrVaultLocked（证明完全未触碰 Store）。
	_ = st.Close()
	for name, sched := range map[string]*driver.ProbeScheduler{
		"activeProbeScheduler": baseSched,
		"lateSetProbeScheduler": newSched,
	} {
		if _, err := sched.RunNow(ctx); !errors.Is(err, vault.ErrVaultLocked) {
			t.Fatalf("%s.RunNow 期望 ErrVaultLocked，实际=%v", name, err)
		}
		if _, err := sched.RunAccount(ctx, "acc-closed-probe"); !errors.Is(err, vault.ErrVaultLocked) {
			t.Fatalf("%s.RunAccount 期望 ErrVaultLocked，实际=%v", name, err)
		}
	}
	if cntDrv.listCalls.Load() != 0 || newSchedCalls.Load() != 0 {
		t.Fatalf("关停后的调度器绝不应触碰 Driver 或 ProbeFunc，实际 driverList=%d newSchedCalls=%d",
			cntDrv.listCalls.Load(), newSchedCalls.Load())
	}
}

func TestOpenAccountWithFallbackLockRaceNoResurrectionNoDoubleDrop(t *testing.T) {
	runScenario := func(t *testing.T, abortLock bool) {
		t.Helper()
		ctx := context.Background()
		dir := t.TempDir()

		st, err := store.Open(ctx, filepath.Join(dir, "rockpan.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()

		vl := vault.New(nil)
		env, err := vl.InitNew("Vault-Fallback-Race-2026!")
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

		suffix := "full"
		if abortLock {
			suffix = "abort"
			// 制造配对列表 JSON 损坏：handleVaultLock 会照常关闭 primary 并移除实例，但因清理出错返回 500 并回退保留解锁态。
			if err := st.SetPref(ctx, prefMobilePairedPeers, "{bad-json"); err != nil {
				t.Fatal(err)
			}
		}
		accID := "acc-fb-race-" + suffix
		primaryDrvName := "MockFBPrimary_" + suffix
		backupDrvName := "MockFBBackup_" + suffix

		primaryDrv := &countingProbeDriver{FakeDriver: fakedriver.New(accID, primaryDrvName, nil)}
		backupDrv := &countingProbeDriver{FakeDriver: fakedriver.New(accID+"#backup", backupDrvName, nil)}

		backupEntered := make(chan struct{}, 1)
		backupRelease := make(chan struct{})
		var releaseOnce sync.Once
		unblockBackup := func() { releaseOnce.Do(func() { close(backupRelease) }) }
		defer unblockBackup()

		driver.RegisterAdapter(driver.AdapterSpec{
			DriverName: primaryDrvName,
			InstantiateCustom: func(_ context.Context, _ driver.CustomDriverDeps) (driver.FSDriver, bool, error) {
				return primaryDrv, true, nil
			},
		})
		driver.RegisterAdapter(driver.AdapterSpec{
			DriverName: backupDrvName,
			InstantiateCustom: func(_ context.Context, _ driver.CustomDriverDeps) (driver.FSDriver, bool, error) {
				select {
				case backupEntered <- struct{}{}:
				default:
				}
				<-backupRelease
				return backupDrv, true, nil
			},
		})

		cipherBlob, nonce, err := vl.SealCredential(accID, []byte(`{"token":"mock"}`))
		if err != nil {
			t.Fatal(err)
		}
		acc := store.Account{
			ID:            accID,
			Driver:        primaryDrvName,
			Label:         "天翼竞态测试",
			PrimaryDriver: primaryDrvName,
			BackupDriver:  backupDrvName,
			Status:        "ok",
		}
		if err := st.SaveAccountWithCredential(ctx, acc, store.Credential{
			AccountID: accID,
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

		srv, err := NewServer(Config{
			ListenAddr:           "127.0.0.1:0",
			Store:                st,
			Vault:                vl,
			DriverMgr:            drvMgr,
			VFS:                  vfs.New(vfs.Config{StagingDir: filepath.Join(dir, "staging")}),
			VaultLockWaitTimeout: 200 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := srv.Start(); err != nil {
			t.Fatal(err)
		}
		defer srv.Close(ctx)

		type openRes struct {
			drv driver.FSDriver
			err error
		}
		openCh := make(chan openRes, 1)
		go func() {
			d, oErr := srv.openAccountWithFallback(ctx, acc)
			openCh <- openRes{drv: d, err: oErr}
		}()

		select {
		case <-backupEntered:
		case <-time.After(5 * time.Second):
			t.Fatalf("等待 openAccountWithFallback 进入备用驱动实例化超时")
		}

		// 触发锁箱流程：完成 CloseAccount(primary) + ActiveAccountIDs() 快照 + (Vault.Lock 或出错中止回退)。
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
		bodyBytes, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()

		if abortLock {
			if resp.StatusCode != http.StatusInternalServerError {
				t.Fatalf("中止场景期望 500，实际=%d body=%s", resp.StatusCode, string(bodyBytes))
			}
			if !vl.IsUnlocked() {
				t.Fatalf("中止场景下 Vault 应保持解锁态")
			}
		} else {
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("完整锁箱场景期望 200，实际=%d body=%s", resp.StatusCode, string(bodyBytes))
			}
			if vl.IsUnlocked() {
				t.Fatalf("完整锁箱场景下 Vault 应已锁定")
			}
		}
		if got := primaryDrv.closeCalls.Load(); got != 1 {
			t.Fatalf("锁箱清理阶段应恰好关闭 primary 1 次，实际=%d", got)
		}
		if ids := drvMgr.ActiveAccountIDs(); len(ids) != 0 {
			t.Fatalf("锁箱清理阶段结束后实例池应为空，实际=%v", ids)
		}

		// 放行延迟到来的备用驱动构造，验证 ReplaceCustomDriver 拒绝写回且绝不对 primary 二次 Drop。
		unblockBackup()
		res := <-openCh
		if res.drv != nil || !errors.Is(res.err, vault.ErrVaultLocked) {
			t.Fatalf("延迟回来的 openAccountWithFallback 期望 (nil, ErrVaultLocked)，实际 drv=%v err=%v", res.drv, res.err)
		}
		if got := backupDrv.closeCalls.Load(); got != 1 {
			t.Fatalf("被拒后必须恰好关闭本次新建 backupDrv 1 次，实际=%d", got)
		}
		if got := primaryDrv.closeCalls.Load(); got != 1 {
			t.Fatalf("严禁关闭 fb 或对 Manager 拥有的 primary 二次 Drop，期望 primary.Close=1 实际=%d", got)
		}
		if ids := drvMgr.ActiveAccountIDs(); len(ids) != 0 {
			t.Fatalf("拒绝发布后实例池必须零残留，实际=%v", ids)
		}
	}

	t.Run("full_lock", func(t *testing.T) {
		runScenario(t, false)
	})
	t.Run("aborted_lock_primary_evicted", func(t *testing.T) {
		runScenario(t, true)
	})
}

func TestMountPairedPeerLockBarrierAndVaultLockedRace(t *testing.T) {
	origSpec, hadOrig := driver.LookupAdapter(webdavdrv.DriverName)
	t.Cleanup(func() {
		if hadOrig {
			driver.RegisterAdapter(origSpec)
		} else {
			driver.RegisterAdapter(webdavdrv.Spec())
		}
	})

	runCase := func(t *testing.T, useVaultLock bool) {
		t.Helper()
		ctx := context.Background()
		dir := t.TempDir()

		st, err := store.Open(ctx, filepath.Join(dir, "rockpan.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()

		vl := vault.New(nil)
		if _, err := vl.InitNew("Vault-Pair-Race-2026!"); err != nil {
			t.Fatal(err)
		}

		peerID := "pair-race-barrier"
		if useVaultLock {
			peerID = "pair-race-locked"
		}
		peerDrv := &countingProbeDriver{FakeDriver: fakedriver.New(peerID, webdavdrv.DriverName, nil)}

		instEntered := make(chan struct{}, 1)
		instRelease := make(chan struct{})
		var releaseOnce sync.Once
		unblockInst := func() { releaseOnce.Do(func() { close(instRelease) }) }
		defer unblockInst()

		driver.RegisterAdapter(driver.AdapterSpec{
			DriverName: webdavdrv.DriverName,
			InstantiateCustom: func(_ context.Context, _ driver.CustomDriverDeps) (driver.FSDriver, bool, error) {
				select {
				case instEntered <- struct{}{}:
				default:
				}
				<-instRelease
				return peerDrv, true, nil
			},
		})

		cBlob, nonce, err := vl.SealCredential(pairCredAADPrefix+peerID, []byte("paired-secret-passphrase"))
		if err != nil {
			t.Fatal(err)
		}
		rec := PairedPeerRecord{
			ID:        peerID,
			Label:     "配对竞态节点",
			WebDAVURL: "http://192.168.1.50:8730/",
			Username:  "rockpan",
			VFSPath:   "/" + peerID,
			ReadOnly:  true,
			CipherB64: base64.StdEncoding.EncodeToString(cBlob),
			NonceB64:  base64.StdEncoding.EncodeToString(nonce),
			PairedAt:  time.Now().Unix(),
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
		vfsInst := vfs.New(vfs.Config{StagingDir: filepath.Join(dir, "staging")})
		srv, err := NewServer(Config{
			ListenAddr: "127.0.0.1:0",
			Store:      st,
			Vault:      vl,
			DriverMgr:  drvMgr,
			VFS:        vfsInst,
		})
		if err != nil {
			t.Fatal(err)
		}

		errCh := make(chan error, 1)
		go func() {
			errCh <- srv.mountPairedPeer(ctx, rec)
		}()

		select {
		case <-instEntered:
		case <-time.After(5 * time.Second):
			t.Fatalf("等待 mountPairedPeer 进入驱动实例化超时")
		}

		if useVaultLock {
			vl.Lock()
		} else {
			endCleanup := drvMgr.BeginLockCleanup()
			defer endCleanup()
		}

		unblockInst()
		if err := <-errCh; !errors.Is(err, vault.ErrVaultLocked) {
			t.Fatalf("配对节点延迟注册期望 ErrVaultLocked，实际=%v", err)
		}
		if got := peerDrv.closeCalls.Load(); got != 1 {
			t.Fatalf("被拒后必须恰好关闭本次自建 drv 1 次，实际=%d", got)
		}
		if ids := drvMgr.ActiveAccountIDs(); len(ids) != 0 {
			t.Fatalf("被拒后 DriverMgr 实例池必须零残留，实际=%v", ids)
		}
		if mounts := vfsInst.ListMounts(); len(mounts) != 0 {
			t.Fatalf("RegisterCustomDriver 失败后严禁继续执行 VFS.Mount，实际 mounts=%d", len(mounts))
		}
	}

	t.Run("begin_lock_cleanup_barrier", func(t *testing.T) {
		runCase(t, false)
	})
	t.Run("vault_locked", func(t *testing.T) {
		runCase(t, true)
	})
}

func TestOpenAccountWithFallbackConcurrentUnlockedReuse(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	st, err := store.Open(ctx, filepath.Join(dir, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	vl := vault.New(nil)
	if _, err := vl.InitNew("Vault-FB-Concurrent-2026!"); err != nil {
		t.Fatal(err)
	}

	accID := "acc-fb-concurrent"
	primaryDrvName := "MockFBConcPrimary"
	backupDrvName := "MockFBConcBackup"
	primaryDrv := &countingProbeDriver{FakeDriver: fakedriver.New(accID, primaryDrvName, nil)}
	backupDrv1 := &countingProbeDriver{FakeDriver: fakedriver.New(accID+"#backup", backupDrvName, nil)}
	backupDrv2 := &countingProbeDriver{FakeDriver: fakedriver.New(accID+"#backup", backupDrvName, nil)}

	var (
		backupIdx   atomic.Int32
		bothEntered = make(chan struct{})
		releaseGate = make(chan struct{})
	)

	driver.RegisterAdapter(driver.AdapterSpec{
		DriverName: primaryDrvName,
		InstantiateCustom: func(_ context.Context, _ driver.CustomDriverDeps) (driver.FSDriver, bool, error) {
			return primaryDrv, true, nil
		},
	})
	driver.RegisterAdapter(driver.AdapterSpec{
		DriverName: backupDrvName,
		InstantiateCustom: func(_ context.Context, _ driver.CustomDriverDeps) (driver.FSDriver, bool, error) {
			n := backupIdx.Add(1)
			if n == 2 {
				close(bothEntered)
			}
			<-releaseGate
			if n == 1 {
				return backupDrv1, true, nil
			}
			return backupDrv2, true, nil
		},
	})

	cipherBlob, nonce, err := vl.SealCredential(accID, []byte(`{"token":"mock"}`))
	if err != nil {
		t.Fatal(err)
	}
	acc := store.Account{
		ID:            accID,
		Driver:        primaryDrvName,
		Label:         "并发复用主备盘",
		PrimaryDriver: primaryDrvName,
		BackupDriver:  backupDrvName,
		Status:        "ok",
	}
	if err := st.SaveAccountWithCredential(ctx, acc, store.Credential{
		AccountID: accID,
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
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		DriverMgr:  drvMgr,
		VFS:        vfs.New(vfs.Config{StagingDir: filepath.Join(dir, "staging")}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	type openRes struct {
		drv driver.FSDriver
		err error
	}
	resCh := make(chan openRes, 2)
	for i := 0; i < 2; i++ {
		go func() {
			d, oErr := srv.openAccountWithFallback(ctx, acc)
			resCh <- openRes{drv: d, err: oErr}
		}()
	}

	select {
	case <-bothEntered:
	case <-time.After(5 * time.Second):
		close(releaseGate)
		t.Fatalf("等待两个协程同时进入备用驱动构造超时")
	}
	close(releaseGate)

	r1 := <-resCh
	r2 := <-resCh
	if r1.err != nil || r2.err != nil {
		t.Fatalf("解锁态并发 openAccountWithFallback 不应报错（尤其不应返回 ErrVaultLocked），实际 r1=%v r2=%v", r1.err, r2.err)
	}
	fb1, ok1 := r1.drv.(*cloud189.FallbackDriver)
	fb2, ok2 := r2.drv.(*cloud189.FallbackDriver)
	if !ok1 || !ok2 || fb1 == nil || fb1 != fb2 {
		t.Fatalf("并发双方必须返回完全相同的 *cloud189.FallbackDriver 实例，实际 r1=%T(%p) r2=%T(%p)", r1.drv, r1.drv, r2.drv, r2.drv)
	}
	if got := primaryDrv.closeCalls.Load(); got != 0 {
		t.Fatalf("并发复用路径严禁提前关闭 primary，实际=%d", got)
	}
	c1 := backupDrv1.closeCalls.Load()
	c2 := backupDrv2.closeCalls.Load()
	if c1+c2 != 1 || (c1 != 0 && c2 != 0) {
		t.Fatalf("落败协程必须恰好关闭其多余 backupDrv 且胜出者保持存活，实际 b1=%d b2=%d", c1, c2)
	}

	if err := drvMgr.CloseAccount(ctx, accID); err != nil {
		t.Fatalf("CloseAccount 失败: %v", err)
	}
	if got := primaryDrv.closeCalls.Load(); got != 1 {
		t.Fatalf("CloseAccount 后 primary 应恰好关闭 1 次，实际=%d", got)
	}
	if backupDrv1.closeCalls.Load() != 1 || backupDrv2.closeCalls.Load() != 1 {
		t.Fatalf("CloseAccount 后两个备用驱动均应恰好关闭 1 次，实际 b1=%d b2=%d",
			backupDrv1.closeCalls.Load(), backupDrv2.closeCalls.Load())
	}
}

func TestOpenAccountWithFallbackSequentialNoDoubleWrap(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	st, err := store.Open(ctx, filepath.Join(dir, "rockpan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	vl := vault.New(nil)
	if _, err := vl.InitNew("Vault-FB-Seq-2026!"); err != nil {
		t.Fatal(err)
	}

	accID := "acc-fb-seq"
	primaryDrvName := "MockFBSeqPrimary"
	backupDrvName := "MockFBSeqBackup"
	primaryDrv := &countingProbeDriver{FakeDriver: fakedriver.New(accID, primaryDrvName, nil)}
	backupDrv := &countingProbeDriver{FakeDriver: fakedriver.New(accID+"#backup", backupDrvName, nil)}

	var primaryInstCount, backupInstCount atomic.Int32
	driver.RegisterAdapter(driver.AdapterSpec{
		DriverName: primaryDrvName,
		InstantiateCustom: func(_ context.Context, _ driver.CustomDriverDeps) (driver.FSDriver, bool, error) {
			primaryInstCount.Add(1)
			return primaryDrv, true, nil
		},
	})
	driver.RegisterAdapter(driver.AdapterSpec{
		DriverName: backupDrvName,
		InstantiateCustom: func(_ context.Context, _ driver.CustomDriverDeps) (driver.FSDriver, bool, error) {
			backupInstCount.Add(1)
			return backupDrv, true, nil
		},
	})

	cipherBlob, nonce, err := vl.SealCredential(accID, []byte(`{"token":"mock"}`))
	if err != nil {
		t.Fatal(err)
	}
	acc := store.Account{
		ID:            accID,
		Driver:        primaryDrvName,
		Label:         "顺序防双层包装盘",
		PrimaryDriver: primaryDrvName,
		BackupDriver:  backupDrvName,
		Status:        "ok",
	}
	if err := st.SaveAccountWithCredential(ctx, acc, store.Credential{
		AccountID: accID,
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
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		DriverMgr:  drvMgr,
		VFS:        vfs.New(vfs.Config{StagingDir: filepath.Join(dir, "staging")}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	d1, err := srv.openAccountWithFallback(ctx, acc)
	if err != nil {
		t.Fatalf("首次 openAccountWithFallback 失败: %v", err)
	}
	d2, err := srv.openAccountWithFallback(ctx, acc)
	if err != nil {
		t.Fatalf("二次 openAccountWithFallback 失败: %v", err)
	}
	fb1, ok1 := d1.(*cloud189.FallbackDriver)
	fb2, ok2 := d2.(*cloud189.FallbackDriver)
	if !ok1 || !ok2 || fb1 == nil || fb1 != fb2 {
		t.Fatalf("两次顺序调用必须返回完全相同的 *cloud189.FallbackDriver 指针，实际 d1=%T(%p) d2=%T(%p)", d1, d1, d2, d2)
	}
	if primaryInstCount.Load() != 1 || backupInstCount.Load() != 1 {
		t.Fatalf("备用驱动仅应实例化 1 次且不发生双层包装，实际 primaryInst=%d backupInst=%d",
			primaryInstCount.Load(), backupInstCount.Load())
	}
}
