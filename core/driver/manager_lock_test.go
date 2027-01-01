package driver

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

type stubAccountDriver struct {
	accountID  string
	driverName string
	closeFn    func(ctx context.Context) error
	closeCalls atomic.Int32
}

func (d *stubAccountDriver) AccountID() string  { return d.accountID }
func (d *stubAccountDriver) DriverName() string { return d.driverName }
func (d *stubAccountDriver) List(context.Context, string) ([]Entry, error) {
	return nil, nil
}
func (d *stubAccountDriver) Stat(context.Context, string) (Entry, error) {
	return Entry{}, nil
}
func (d *stubAccountDriver) ResolveLink(context.Context, string, http.Header) (*ResolvedLink, error) {
	return nil, nil
}
func (d *stubAccountDriver) MakeDir(context.Context, string, string) error { return nil }
func (d *stubAccountDriver) Rename(context.Context, string, string) error  { return nil }
func (d *stubAccountDriver) Move(context.Context, string, string) error    { return nil }
func (d *stubAccountDriver) Remove(context.Context, string) error          { return nil }
func (d *stubAccountDriver) Put(context.Context, string, string, io.Reader, int64, time.Time) error {
	return nil
}
func (d *stubAccountDriver) Quota(context.Context) (QuotaInfo, error) { return QuotaInfo{}, nil }
func (d *stubAccountDriver) Close(ctx context.Context) error {
	d.closeCalls.Add(1)
	if d.closeFn != nil {
		return d.closeFn(ctx)
	}
	return nil
}

func setupManagerLockTestEnv(t *testing.T) (*Manager, *store.Store, *vault.Vault) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()

	st, err := store.Open(ctx, filepath.Join(dir, "mgr.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	vl := vault.New(sealer)
	if _, err := vl.InitNew(""); err != nil {
		t.Fatal(err)
	}
	mgr, err := NewManager(ManagerConfig{
		DataDir: dir,
		TempDir: filepath.Join(dir, "tmp"),
		Store:   st,
		Vault:   vl,
	})
	if err != nil {
		t.Fatal(err)
	}
	return mgr, st, vl
}

func seedManagerTestAccount(t *testing.T, st *store.Store, vl *vault.Vault, accID, driverName string) {
	t.Helper()
	ctx := context.Background()
	cipherBlob, nonce, err := vl.SealCredential(accID, []byte(`{"token":"mock"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        driverName,
		Label:         accID,
		PrimaryDriver: driverName,
		Status:        "ok",
	}, store.Credential{
		AccountID: accID,
		Cipher:    cipherBlob,
		Nonce:     nonce,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestManagerConcurrentCloseAccountSingleDropAndRetryOnFailure(t *testing.T) {
	mgr, _, _ := setupManagerLockTestEnv(t)
	ctx := context.Background()

	// 1. 并发双 CloseAccount 在成功路径下串行化，底层 Drop/Close 仅执行 1 次。
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()

	drv1 := &stubAccountDriver{
		accountID:  "acc-double-close",
		driverName: "MockSerial",
		closeFn: func(context.Context) error {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
			return nil
		},
	}
	if err := mgr.RegisterCustomDriver("acc-double-close", drv1); err != nil {
		t.Fatalf("RegisterCustomDriver 失败: %v", err)
	}

	errCh := make(chan error, 2)
	go func() { errCh <- mgr.CloseAccount(ctx, "acc-double-close") }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待首个 CloseAccount 进入 Close 超时")
	}
	go func() { errCh <- mgr.CloseAccount(ctx, "acc-double-close") }()
	time.Sleep(30 * time.Millisecond)
	unblock()

	for i := 0; i < 2; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("并发 CloseAccount #%d 期望 nil，实际=%v", i+1, err)
		}
	}
	if got := drv1.closeCalls.Load(); got != 1 {
		t.Fatalf("并发双 CloseAccount 成功路径必须仅执行 1 次 Drop，实际=%d", got)
	}
	if ids := mgr.ActiveAccountIDs(); len(ids) != 0 {
		t.Fatalf("关闭后 ActiveAccountIDs 应为空，实际=%v", ids)
	}

	// 2. 首次 Close 失败时句柄保留，后续重试 CloseAccount 再次触发并成功移除。
	var failFirst atomic.Bool
	failFirst.Store(true)
	drv2 := &stubAccountDriver{
		accountID:  "acc-retry-close",
		driverName: "MockSerial",
		closeFn: func(context.Context) error {
			if failFirst.Swap(false) {
				return errors.New("transient drop error")
			}
			return nil
		},
	}
	if err := mgr.RegisterCustomDriver("acc-retry-close", drv2); err != nil {
		t.Fatalf("RegisterCustomDriver 失败: %v", err)
	}
	if err := mgr.CloseAccount(ctx, "acc-retry-close"); err == nil {
		t.Fatalf("首次 CloseAccount 应返回错误")
	}
	if ids := mgr.ActiveAccountIDs(); len(ids) != 1 || ids[0] != "acc-retry-close" {
		t.Fatalf("Close 失败后句柄必须保留在实例池中，实际=%v", ids)
	}
	if err := mgr.CloseAccount(ctx, "acc-retry-close"); err != nil {
		t.Fatalf("二次重试 CloseAccount 应成功，实际=%v", err)
	}
	if got := drv2.closeCalls.Load(); got != 2 {
		t.Fatalf("重试路径期望 Close 调用 2 次，实际=%d", got)
	}
	if ids := mgr.ActiveAccountIDs(); len(ids) != 0 {
		t.Fatalf("重试成功后 ActiveAccountIDs 应为空，实际=%v", ids)
	}
}

func TestManagerOpenCloseSerializationAndLockCleanupBarrier(t *testing.T) {
	mgr, st, vl := setupManagerLockTestEnv(t)
	ctx := context.Background()

	const drvName = "MockLockBarrierDriver"
	var (
		instEntered   = make(chan struct{}, 2)
		instReleaseMu sync.Mutex
		instRelease   chan struct{}
		lastCreatedMu sync.Mutex
		lastCreated   *stubAccountDriver
	)
	setInstGate := func(ch chan struct{}) {
		instReleaseMu.Lock()
		instRelease = ch
		instReleaseMu.Unlock()
	}

	RegisterAdapter(AdapterSpec{
		DriverName: drvName,
		InstantiateCustom: func(_ context.Context, deps CustomDriverDeps) (FSDriver, bool, error) {
			instReleaseMu.Lock()
			gate := instRelease
			instReleaseMu.Unlock()
			if gate != nil {
				select {
				case instEntered <- struct{}{}:
				default:
				}
				<-gate
			}
			d := &stubAccountDriver{
				accountID:  deps.Account.ID,
				driverName: drvName,
			}
			lastCreatedMu.Lock()
			lastCreated = d
			lastCreatedMu.Unlock()
			return d, true, nil
		},
	})

	seedManagerTestAccount(t, st, vl, "acc-barrier-open", drvName)

	// 1. OpenAccount 正在 InstantiateRaw 阻塞时，进入 BeginLockCleanup 并发起 CloseAccount：
	//    OpenAccount 必须检测到屏障、关闭刚创建的驱动且不写入 m.instances、返回 ErrVaultLocked；
	//    CloseAccount 串行等待后见空实例正常返回，实例池零残留。
	gate1 := make(chan struct{})
	var gate1Once sync.Once
	unblockGate1 := func() { gate1Once.Do(func() { close(gate1) }) }
	defer unblockGate1()
	setInstGate(gate1)

	openErrCh := make(chan error, 1)
	go func() {
		_, err := mgr.OpenAccount(ctx, "acc-barrier-open")
		openErrCh <- err
	}()
	select {
	case <-instEntered:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待 OpenAccount 进入 InstantiateCustom 超时")
	}

	endCleanup := mgr.BeginLockCleanup()
	defer endCleanup()

	// 屏障期间新的 OpenAccount（不同账号）在查缓存前即直接被拒，不进入实例化。
	seedManagerTestAccount(t, st, vl, "acc-barrier-blocked", drvName)
	if _, err := mgr.OpenAccount(ctx, "acc-barrier-blocked"); !errors.Is(err, vault.ErrVaultLocked) {
		t.Fatalf("BeginLockCleanup 期间新 OpenAccount 期望 ErrVaultLocked，实际=%v", err)
	}

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- mgr.CloseAccount(ctx, "acc-barrier-open")
	}()
	// 放行在途 OpenAccount。
	unblockGate1()

	if err := <-openErrCh; !errors.Is(err, vault.ErrVaultLocked) {
		t.Fatalf("在途 OpenAccount 遇到 BeginLockCleanup 屏障期望返回 ErrVaultLocked，实际=%v", err)
	}
	if err := <-closeDone; err != nil {
		t.Fatalf("串行 CloseAccount 期望 nil，实际=%v", err)
	}

	lastCreatedMu.Lock()
	created := lastCreated
	lastCreatedMu.Unlock()
	if created == nil || created.closeCalls.Load() != 1 {
		t.Fatalf("屏障拒绝写入实例池时必须关闭刚实例化的临时驱动，实际 calls=%v", created)
	}
	if ids := mgr.ActiveAccountIDs(); len(ids) != 0 {
		t.Fatalf("清理屏障结束后实例池必须零残留，实际=%v", ids)
	}

	// 2. 解除屏障后（幂等 end），并发 OpenAccount + CloseAccount 均无竞态且可正常打开/关闭。
	endCleanup()
	endCleanup()
	setInstGate(nil)

	drv, err := mgr.OpenAccount(ctx, "acc-barrier-open")
	if err != nil || drv == nil {
		t.Fatalf("解除清理屏障后 OpenAccount 应恢复可用，实际 drv=%v err=%v", drv, err)
	}
	if ids := mgr.ActiveAccountIDs(); len(ids) != 1 || ids[0] != "acc-barrier-open" {
		t.Fatalf("打开后 ActiveAccountIDs 期望 [acc-barrier-open]，实际=%v", ids)
	}

	// 并发 OpenAccount 与 CloseAccount 交错压力验证无 -race 问题。
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = mgr.OpenAccount(ctx, "acc-barrier-open")
		}()
		go func() {
			defer wg.Done()
			_ = mgr.CloseAccount(ctx, "acc-barrier-open")
		}()
	}
	wg.Wait()
	if err := mgr.CloseAccount(ctx, "acc-barrier-open"); err != nil {
		t.Fatalf("收尾 CloseAccount 失败: %v", err)
	}
}

func TestManagerRegisterAndReplaceCustomDriverBarrierAndOwnership(t *testing.T) {
	mgr, st, vl := setupManagerLockTestEnv(t)
	ctx := context.Background()

	// 1. BeginLockCleanup 屏障期间（即使 Vault 仍解锁），RegisterCustomDriver 与 ReplaceCustomDriver 必须返回 ErrVaultLocked。
	primary := &stubAccountDriver{accountID: "acc-custom-1", driverName: "MockCustom"}
	if err := mgr.RegisterCustomDriver("acc-custom-1", primary); err != nil {
		t.Fatalf("正常态 RegisterCustomDriver 期望 nil，实际=%v", err)
	}

	endCleanup := mgr.BeginLockCleanup()
	blockedDrv := &stubAccountDriver{accountID: "acc-custom-blocked", driverName: "MockCustom"}
	if err := mgr.RegisterCustomDriver("acc-custom-blocked", blockedDrv); !errors.Is(err, vault.ErrVaultLocked) {
		t.Fatalf("BeginLockCleanup 期间 RegisterCustomDriver 期望 ErrVaultLocked，实际=%v", err)
	}
	replDuringBarrier := &stubAccountDriver{accountID: "acc-custom-1", driverName: "MockCustom"}
	if got, replaced, err := mgr.ReplaceCustomDriver("acc-custom-1", primary, replDuringBarrier); got != nil || replaced || !errors.Is(err, vault.ErrVaultLocked) {
		t.Fatalf("BeginLockCleanup 期间 ReplaceCustomDriver 期望 (nil, false, ErrVaultLocked)，实际=(%v, %v, %v)", got, replaced, err)
	}
	endCleanup()

	// 确认屏障期间未被污染，且原实例所有权仍在。
	if ids := mgr.ActiveAccountIDs(); len(ids) != 1 || ids[0] != "acc-custom-1" {
		t.Fatalf("屏障拒绝后实例池状态异常，实际=%v", ids)
	}

	// 2. 所有权与并发替换语义：
	//    a) expectedExisting 与池中当前实例一致时允许替换并返回 (fb1, true, nil)；
	//    b) 解锁态且无清理屏障下已被并发替换为 fb1 时返回 (fb1, false, nil)（不误报 ErrVaultLocked）；
	//    c) 原实例已被关闭移除（nil）时即使 Vault 解锁且无清理屏障也返回 (nil, false, ErrVaultLocked)。
	fb1 := &stubAccountDriver{accountID: "acc-custom-1", driverName: "MockFallback"}
	if got, replaced, err := mgr.ReplaceCustomDriver("acc-custom-1", primary, fb1); got != fb1 || !replaced || err != nil {
		t.Fatalf("expectedExisting 匹配时 ReplaceCustomDriver 期望 (fb1, true, nil)，实际=(%v, %v, %v)", got, replaced, err)
	}
	fbStale := &stubAccountDriver{accountID: "acc-custom-1", driverName: "MockFallbackStale"}
	if got, replaced, err := mgr.ReplaceCustomDriver("acc-custom-1", primary, fbStale); got != fb1 || replaced || err != nil {
		t.Fatalf("解锁态并发替换不一致时 ReplaceCustomDriver 期望 (fb1, false, nil)，实际=(%v, %v, %v)", got, replaced, err)
	}
	// 关闭账号移除实例后，确认 fbStale 未覆盖 fb1，且随后带非空 expectedExisting 替换必须返回 ErrVaultLocked。
	if err := mgr.CloseAccount(ctx, "acc-custom-1"); err != nil {
		t.Fatalf("CloseAccount 失败: %v", err)
	}
	if fb1.closeCalls.Load() != 1 || fbStale.closeCalls.Load() != 0 || primary.closeCalls.Load() != 0 {
		t.Fatalf("CloseAccount 仅应关闭当前池中实例 fb1，实际 fb1=%d fbStale=%d primary=%d",
			fb1.closeCalls.Load(), fbStale.closeCalls.Load(), primary.closeCalls.Load())
	}
	if got, replaced, err := mgr.ReplaceCustomDriver("acc-custom-1", fb1, fbStale); got != nil || replaced || !errors.Is(err, vault.ErrVaultLocked) {
		t.Fatalf("原实例已从池中移除后 ReplaceCustomDriver 期望 (nil, false, ErrVaultLocked)，实际=(%v, %v, %v)", got, replaced, err)
	}
	if ids := mgr.ActiveAccountIDs(); len(ids) != 0 {
		t.Fatalf("被拒后实例池必须保持为空，实际=%v", ids)
	}

	// 3. Vault.Lock() 后（lockCleanupDepth == 0），RegisterCustomDriver、ReplaceCustomDriver 与 OpenAccount 均必须返回 ErrVaultLocked。
	seedManagerTestAccount(t, st, vl, "acc-vault-locked", "MockVaultLockedDrv")
	cachedDrv := &stubAccountDriver{accountID: "acc-vault-locked", driverName: "MockVaultLockedDrv"}
	if err := mgr.RegisterCustomDriver("acc-vault-locked", cachedDrv); err != nil {
		t.Fatalf("锁箱前预注册驱动失败: %v", err)
	}

	vl.Lock()
	if err := mgr.RegisterCustomDriver("acc-after-lock", &stubAccountDriver{accountID: "acc-after-lock"}); !errors.Is(err, vault.ErrVaultLocked) {
		t.Fatalf("Vault 锁定后 RegisterCustomDriver 期望 ErrVaultLocked，实际=%v", err)
	}
	if got, replaced, err := mgr.ReplaceCustomDriver("acc-vault-locked", cachedDrv, &stubAccountDriver{accountID: "acc-vault-locked"}); got != nil || replaced || !errors.Is(err, vault.ErrVaultLocked) {
		t.Fatalf("Vault 锁定后 ReplaceCustomDriver 期望 (nil, false, ErrVaultLocked)，实际=(%v, %v, %v)", got, replaced, err)
	}
	if _, err := mgr.OpenAccount(ctx, "acc-vault-locked"); !errors.Is(err, vault.ErrVaultLocked) {
		t.Fatalf("Vault 锁定后 OpenAccount 命中缓存分支亦期望 ErrVaultLocked，实际=%v", err)
	}
	if _, err := mgr.OpenAccount(ctx, "acc-not-cached"); !errors.Is(err, vault.ErrVaultLocked) {
		t.Fatalf("Vault 锁定后 OpenAccount 未缓存分支期望 ErrVaultLocked，实际=%v", err)
	}
	if err := mgr.CloseAccount(ctx, "acc-vault-locked"); err != nil {
		t.Fatalf("锁箱后仍应允许 CloseAccount 清理残留句柄: %v", err)
	}
	if ids := mgr.ActiveAccountIDs(); len(ids) != 0 {
		t.Fatalf("清理后实例池应为空，实际=%v", ids)
	}
}
