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
	mgr.RegisterCustomDriver("acc-double-close", drv1)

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
	mgr.RegisterCustomDriver("acc-retry-close", drv2)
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
