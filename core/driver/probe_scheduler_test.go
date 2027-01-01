package driver_test

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

func setupProbeTestStoreAndVault(t *testing.T) (*store.Store, *vault.Vault) {
	t.Helper()
	tmp := t.TempDir()
	ctx := context.Background()

	st, err := store.Open(ctx, filepath.Join(tmp, "probe.db"))
	if err != nil {
		t.Fatalf("store.Open 失败: %v", err)
	}
	t.Cleanup(func() {
		_ = st.Close()
	})

	sealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatalf("NewMemorySealer 失败: %v", err)
	}
	v := vault.New(sealer)
	if _, err := v.InitNew(""); err != nil {
		t.Fatalf("InitNew 失败: %v", err)
	}
	return st, v
}

func seedProbeAccount(t *testing.T, st *store.Store, v *vault.Vault, acc store.Account) {
	t.Helper()
	ctx := context.Background()
	cipherBlob, nonce, err := v.SealCredential(acc.ID, []byte(`{"token":"mock_secret"}`))
	if err != nil {
		t.Fatalf("SealCredential 失败: %v", err)
	}
	if err := st.SaveAccountWithCredential(ctx, acc, store.Credential{
		AccountID: acc.ID,
		Cipher:    cipherBlob,
		Nonce:     nonce,
	}); err != nil {
		t.Fatalf("SaveAccountWithCredential 失败: %v", err)
	}
}

func TestProbeSchedulerThresholdsAndRecovery(t *testing.T) {
	st, v := setupProbeTestStoreAndVault(t)
	ctx := context.Background()

	seedProbeAccount(t, st, v, store.Account{
		ID:            "acc-ok",
		Driver:        "BaiduNetdisk",
		Label:         "健康百度盘",
		PrimaryDriver: "BaiduNetdisk",
		Status:        "ok",
	})
	seedProbeAccount(t, st, v, store.Account{
		ID:            "acc-relogin",
		Driver:        "Quark",
		Label:         "掉线夸克盘",
		PrimaryDriver: "Quark",
		Status:        "ok",
	})
	seedProbeAccount(t, st, v, store.Account{
		ID:            "acc-net",
		Driver:        "GoogleDrive",
		Label:         "波动谷歌盘",
		PrimaryDriver: "GoogleDrive",
		Status:        "ok",
	})

	var mu sync.Mutex
	results := map[string]error{
		"acc-ok":      nil,
		"acc-relogin": errs.Wrap(errs.ErrNeedRelogin, "Quark", "list", nil),
		"acc-net":     errs.Wrap(errs.ErrNetwork, "GoogleDrive", "list", nil),
	}

	var events []driver.ProbeAccountSnapshot
	sched := driver.NewProbeScheduler(driver.ProbeSchedulerConfig{
		Store:          st,
		Vault:          v,
		DisableStagger: true,
		FailThreshold:  3,
		ProbeFunc: func(_ context.Context, acc store.Account) (bool, error) {
			mu.Lock()
			defer mu.Unlock()
			return false, results[acc.ID]
		},
		OnAccountEvent: func(snap driver.ProbeAccountSnapshot) {
			mu.Lock()
			events = append(events, snap)
			mu.Unlock()
		},
	})

	// 第 1、2 次失败不应立即触发告警，状态仍保持 ok。
	for round := 1; round <= 2; round++ {
		snaps, err := sched.RunNow(ctx)
		if err != nil {
			t.Fatalf("第 %d 轮 RunNow 失败: %v", round, err)
		}
		if len(snaps) != 3 {
			t.Fatalf("第 %d 轮快照数量期望 3，实际=%d", round, len(snaps))
		}
		for _, sn := range snaps {
			if sn.AlertActive {
				t.Fatalf("第 %d 轮不应提前触发告警: %+v", round, sn)
			}
			if sn.AccountID != "acc-ok" && sn.ConsecutiveErr != round {
				t.Fatalf("账号 %s 连续失败次数期望 %d，实际=%d", sn.AccountID, round, sn.ConsecutiveErr)
			}
		}
	}

	// 第 3 次失败触发告警，且按错误类更新账号状态及生成 3 条人话建议。
	snaps3, err := sched.RunNow(ctx)
	if err != nil {
		t.Fatalf("第 3 轮 RunNow 失败: %v", err)
	}
	byID := make(map[string]driver.ProbeAccountSnapshot, len(snaps3))
	for _, sn := range snaps3 {
		byID[sn.AccountID] = sn
	}

	if byID["acc-ok"].AlertActive || byID["acc-ok"].AccountStatus != "ok" {
		t.Fatalf("健康账号状态异常: %+v", byID["acc-ok"])
	}
	if !byID["acc-relogin"].AlertActive || byID["acc-relogin"].AccountStatus != "need_relogin" || len(byID["acc-relogin"].Advice.Reasons) != 3 {
		t.Fatalf("掉线账号未触发 need_relogin 或 3 条建议: %+v", byID["acc-relogin"])
	}
	if !byID["acc-net"].AlertActive || byID["acc-net"].AccountStatus != "degraded" || byID["acc-net"].Advice.Action != "check_proxy" || len(byID["acc-net"].Advice.Reasons) != 3 {
		t.Fatalf("GoogleDrive 网络故障未触发 degraded/check_proxy: %+v", byID["acc-net"])
	}

	logs, err := st.ListRecentProbes(ctx, "acc-relogin", 10)
	if err != nil || len(logs) != 3 || logs[0].OK || logs[0].ErrCode != "need_relogin" {
		t.Fatalf("probe_log 落库结果不符合预期: len=%d err=%v logs=%+v", len(logs), err, logs)
	}
	okLogs, err := st.ListRecentProbes(ctx, "acc-ok", 10)
	if err != nil || len(okLogs) != 3 || !okLogs[0].OK || okLogs[0].ErrCode != "" {
		t.Fatalf("健康账号 probe_log 不符预期: len=%d err=%v logs=%+v", len(okLogs), err, okLogs)
	}

	// 模拟第 4 轮探活恢复成功：连续失败清零、告警消除、账号状态自动回到 ok。
	mu.Lock()
	results["acc-relogin"] = nil
	results["acc-net"] = nil
	mu.Unlock()

	snaps4, err := sched.RunNow(ctx)
	if err != nil {
		t.Fatalf("第 4 轮 RunNow 失败: %v", err)
	}
	for _, sn := range snaps4 {
		if sn.AlertActive || sn.ConsecutiveErr != 0 || sn.AccountStatus != "ok" {
			t.Fatalf("恢复后账号 %s 应重置告警并回 ok: %+v", sn.AccountID, sn)
		}
	}
	accDB, err := st.GetAccount(ctx, "acc-relogin")
	if err != nil || accDB.Status != "ok" {
		t.Fatalf("数据库账号状态应已恢复 ok: acc=%+v err=%v", accDB, err)
	}
}

func TestProbeSchedulerCloud189BackupDegradedAndRecovery(t *testing.T) {
	st, v := setupProbeTestStoreAndVault(t)
	ctx := context.Background()

	seedProbeAccount(t, st, v, store.Account{
		ID:            "acc-189",
		Driver:        "189CloudPC",
		Label:         "天翼主备测试",
		PrimaryDriver: "189CloudPC",
		BackupDriver:  "189Cloud",
		Status:        "ok",
	})

	var backupFlag atomic.Bool
	backupFlag.Store(true)

	sched := driver.NewProbeScheduler(driver.ProbeSchedulerConfig{
		Store:          st,
		Vault:          v,
		DisableStagger: true,
		ProbeFunc: func(_ context.Context, _ store.Account) (bool, error) {
			return backupFlag.Load(), nil
		},
	})

	snap, err := sched.RunAccount(ctx, "acc-189")
	if err != nil {
		t.Fatalf("RunAccount 失败: %v", err)
	}
	if !snap.BackupActive || !snap.AlertActive || snap.AccountStatus != "degraded" || snap.LastErrCode != driver.ProbeErrBackupDegraded || len(snap.Advice.Reasons) != 3 {
		t.Fatalf("天翼切备状态异常: %+v", snap)
	}

	logs, err := st.ListRecentProbes(ctx, "acc-189", 5)
	if err != nil || len(logs) != 1 || !logs[0].OK || logs[0].ErrCode != driver.ProbeErrBackupDegraded {
		t.Fatalf("天翼切备 probe_log 记录异常: %+v err=%v", logs, err)
	}

	// 主驱动恢复后自动恢复为 ok。
	backupFlag.Store(false)
	snap2, err := sched.RunAccount(ctx, "acc-189")
	if err != nil {
		t.Fatalf("主驱动恢复后 RunAccount 失败: %v", err)
	}
	if snap2.BackupActive || snap2.AlertActive || snap2.AccountStatus != "ok" {
		t.Fatalf("主驱动恢复后状态应回 ok: %+v", snap2)
	}
}

func TestProbeSchedulerSkipsLockedVaultAndStopsCleanly(t *testing.T) {
	st, v := setupProbeTestStoreAndVault(t)
	ctx := context.Background()

	seedProbeAccount(t, st, v, store.Account{
		ID:            "acc-lock",
		Driver:        "139Yun",
		Label:         "锁定跳过测试",
		PrimaryDriver: "139Yun",
		Status:        "ok",
	})

	var probeCalls atomic.Int32
	sched := driver.NewProbeScheduler(driver.ProbeSchedulerConfig{
		Store:          st,
		Vault:          v,
		InitialDelay:   15 * time.Millisecond,
		Interval:       25 * time.Millisecond,
		DisableStagger: true,
		ProbeFunc: func(_ context.Context, _ store.Account) (bool, error) {
			probeCalls.Add(1)
			return false, nil
		},
	})
	t.Cleanup(sched.Stop)

	v.Lock()
	if _, err := sched.RunNow(ctx); !errors.Is(err, vault.ErrVaultLocked) {
		t.Fatalf("锁定态调用 RunNow 期望返回 ErrVaultLocked，实际=%v", err)
	}
	if probeCalls.Load() != 0 {
		t.Fatalf("锁定态不应触发任何外部探活调用，实际=%d", probeCalls.Load())
	}

	// 后台循环在锁定态下持续跳过；解锁后立即在下一跳执行。
	sched.Start(ctx)
	time.Sleep(50 * time.Millisecond)
	if probeCalls.Load() != 0 {
		t.Fatalf("后台协程锁定态下不应执行探活，实际=%d", probeCalls.Load())
	}

	vm, err := st.GetVaultMeta(ctx)
	if err == nil {
		_ = v.Unlock(vault.Envelope{
			HasMasterPwd: vm.HasMasterPwd,
			WrappedDEK:   vm.WrappedDEK,
			Nonce:        vm.Nonce,
			Salt:         vm.Salt,
		}, "")
	} else {
		_, _ = v.InitNew("")
	}

	deadline := time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		if probeCalls.Load() >= 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if probeCalls.Load() < 1 {
		t.Fatalf("解锁后后台探针应在周期内执行，实际调用次数=%d", probeCalls.Load())
	}
	sched.Stop()
}

func TestProbeSchedulerInstantAuthAlertAndProactiveExpiry(t *testing.T) {
	st, v := setupProbeTestStoreAndVault(t)
	ctx := context.Background()

	// Seed auth-fail account & aged Baidu web_cookie account
	seedProbeAccount(t, st, v, store.Account{
		ID:            "acc-auth-fast",
		Driver:        "Quark",
		Label:         "快速重登预警",
		PrimaryDriver: "Quark",
		Status:        "ok",
	})
	seedProbeAccount(t, st, v, store.Account{
		ID:            "acc-net-wait",
		Driver:        "GoogleDrive",
		Label:         "网络抖动防误报",
		PrimaryDriver: "GoogleDrive",
		Status:        "ok",
	})
	bdCipher, bdNonce, err := v.SealCredential("acc-bd-aged", []byte(`{"auth_mode":"web_cookie","bduss":"sample_bd_value_99"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-bd-aged",
		Driver:        "BaiduNetdisk",
		Label:         "老化百度盘",
		PrimaryDriver: "BaiduNetdisk",
		Status:        "ok",
	}, store.Credential{
		AccountID: "acc-bd-aged",
		Cipher:    bdCipher,
		Nonce:     bdNonce,
	}); err != nil {
		t.Fatal(err)
	}

	futureNow := time.Now().Add(25 * 24 * time.Hour)
	sched := driver.NewProbeScheduler(driver.ProbeSchedulerConfig{
		Store:             st,
		Vault:             v,
		DisableStagger:    true,
		FailThreshold:     3,
		AuthFailThreshold: 1,
		NowFn:             func() time.Time { return futureNow },
		ProbeFunc: func(_ context.Context, acc store.Account) (bool, error) {
			switch acc.ID {
			case "acc-auth-fast":
				return false, errs.Wrap(errs.ErrNeedRelogin, "Quark", "list", nil)
			case "acc-net-wait":
				return false, errs.Wrap(errs.ErrNetwork, "GoogleDrive", "list", nil)
			default:
				return false, nil
			}
		},
	})

	snaps, err := sched.RunNow(ctx)
	if err != nil {
		t.Fatalf("RunNow 失败: %v", err)
	}
	byID := make(map[string]driver.ProbeAccountSnapshot, len(snaps))
	for _, s := range snaps {
		byID[s.AccountID] = s
	}
	if !byID["acc-auth-fast"].AlertActive || byID["acc-auth-fast"].AccountStatus != "need_relogin" || byID["acc-auth-fast"].CredentialHealth != driver.CredentialHealthExpired {
		t.Fatalf("AuthFailThreshold=1 应在首次 auth 失败即刻告警: %+v", byID["acc-auth-fast"])
	}
	if byID["acc-net-wait"].AlertActive || byID["acc-net-wait"].AccountStatus != "ok" {
		t.Fatalf("网络抖动仍应等待 FailThreshold=3: %+v", byID["acc-net-wait"])
	}
	if byID["acc-bd-aged"].AlertActive || byID["acc-bd-aged"].CredentialHealth != driver.CredentialHealthExpiringSoon || byID["acc-bd-aged"].Advice.Action != "relogin" {
		t.Fatalf("25 天百度网页会话应产出 proactive expiring_soon 建议且不误报 AlertActive: %+v", byID["acc-bd-aged"])
	}
}

func TestProbeSchedulerStopContextBoundedAndRetryable(t *testing.T) {
	st, v := setupProbeTestStoreAndVault(t)
	ctx := context.Background()

	seedProbeAccount(t, st, v, store.Account{
		ID:            "acc-block-1",
		Driver:        "Quark",
		Label:         "阻塞探活测试",
		PrimaryDriver: "Quark",
		Status:        "ok",
	})

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()

	var probeCanceled atomic.Bool
	sched := driver.NewProbeScheduler(driver.ProbeSchedulerConfig{
		Store:          st,
		Vault:          v,
		InitialDelay:   10 * time.Millisecond,
		Interval:       time.Hour,
		DisableStagger: true,
		ProbeFunc: func(callCtx context.Context, _ store.Account) (bool, error) {
			select {
			case entered <- struct{}{}:
			default:
			}
			// 刻意等待测试门闩，模拟驱动未即时响应 ctx 取消的场景。
			<-release
			if callCtx.Err() != nil {
				probeCanceled.Store(true)
				return false, callCtx.Err()
			}
			return false, nil
		},
	})

	// 1. 手动 RunNow 进入阻塞态；同时启动后台 loop 覆盖双路协同停止。
	runDone := make(chan error, 1)
	go func() {
		_, err := sched.RunNow(ctx)
		runDone <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待手动 RunNow 进入 ProbeFunc 超时")
	}
	sched.Start(ctx)

	// 2. 第二个等待 runSem 的 RunAccount 必须可被自身 ctx 取消唤醒，不得死等锁。
	waiterCtx, cancelWaiter := context.WithTimeout(ctx, 60*time.Millisecond)
	defer cancelWaiter()
	if _, err := sched.RunAccount(waiterCtx, "acc-block-1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("等待 runSem 的 RunAccount 期望 DeadlineExceeded，实际=%v", err)
	}

	// 3. StopContext 在阻塞未解除时应按有界超时返回 DeadlineExceeded，且不得提前清空运行态。
	shortCtx, shortCancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer shortCancel()
	if err := sched.StopContext(shortCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("阻塞期间 StopContext 期望 DeadlineExceeded，实际=%v", err)
	}

	// 4. 释放阻塞后，手动 RunNow 感知取消退出，二次 StopContext 正常归零返回 nil。
	unblock()
	select {
	case <-runDone:
	case <-time.After(5 * time.Second):
		t.Fatalf("释放门闩后 RunNow 应及时退出")
	}
	if !probeCanceled.Load() {
		t.Fatalf("StopContext 应已取消在途 RunNow 的上下文")
	}

	retryCtx, retryCancel := context.WithTimeout(ctx, 5*time.Second)
	defer retryCancel()
	if err := sched.StopContext(retryCtx); err != nil {
		t.Fatalf("释放阻塞后二次 StopContext 期望 nil，实际=%v", err)
	}
}

func TestProbeSchedulerPauseAndStopBarrierAndCloseContext(t *testing.T) {
	st, v := setupProbeTestStoreAndVault(t)
	ctx := context.Background()

	seedProbeAccount(t, st, v, store.Account{
		ID:            "acc-barrier-1",
		Driver:        "Quark",
		Label:         "屏障测试盘",
		PrimaryDriver: "Quark",
		Status:        "ok",
	})

	var blockNext atomic.Bool
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()

	var probeCalls atomic.Int32
	sched := driver.NewProbeScheduler(driver.ProbeSchedulerConfig{
		Store:          st,
		Vault:          v,
		InitialDelay:   10 * time.Millisecond,
		Interval:       20 * time.Millisecond,
		DisableStagger: true,
		ProbeFunc: func(callCtx context.Context, _ store.Account) (bool, error) {
			probeCalls.Add(1)
			if blockNext.Load() {
				select {
				case entered <- struct{}{}:
				default:
				}
				<-release
				return false, callCtx.Err()
			}
			return false, nil
		},
	})

	// 1. PauseAndStop 超时返回错误时必须自动释放屏障，不永久阻塞后续探活。
	blockNext.Store(true)
	runDone := make(chan error, 1)
	go func() {
		_, err := sched.RunNow(ctx)
		runDone <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待 RunNow 进入阻塞超时")
	}
	shortCtx, shortCancel := context.WithTimeout(ctx, 60*time.Millisecond)
	resumeNil, err := sched.PauseAndStop(shortCtx)
	shortCancel()
	if !errors.Is(err, context.DeadlineExceeded) || resumeNil != nil {
		t.Fatalf("阻塞期间 PauseAndStop 期望 (nil, DeadlineExceeded)，实际=(%v, %v)", resumeNil != nil, err)
	}
	unblock()
	<-runDone
	blockNext.Store(false)

	// 2. 排空成功后进入屏障期间（模拟锁箱清理中、Vault.Lock() 前）：RunNow / RunAccount / Start 全部被拒绝。
	resume, err := sched.PauseAndStop(ctx)
	if err != nil || resume == nil {
		t.Fatalf("空闲态 PauseAndStop 期望成功，实际 err=%v", err)
	}
	callsBefore := probeCalls.Load()
	if _, err := sched.RunNow(ctx); !errors.Is(err, vault.ErrVaultLocked) {
		t.Fatalf("屏障期间 RunNow 期望 ErrVaultLocked，实际=%v", err)
	}
	if _, err := sched.RunAccount(ctx, "acc-barrier-1"); !errors.Is(err, vault.ErrVaultLocked) {
		t.Fatalf("屏障期间 RunAccount 期望 ErrVaultLocked，实际=%v", err)
	}
	sched.Start(ctx)
	time.Sleep(40 * time.Millisecond)
	if probeCalls.Load() != callsBefore {
		t.Fatalf("屏障期间 Start 不得拉起后台探活，实际新增 calls=%d", probeCalls.Load()-callsBefore)
	}

	// 3. 解除屏障后（幂等调用多次 resume），RunNow / RunAccount 恢复可用。
	resume()
	resume()
	if snaps, err := sched.RunNow(ctx); err != nil || len(snaps) != 1 {
		t.Fatalf("解除屏障后 RunNow 应恢复可用，实际 len=%d err=%v", len(snaps), err)
	}
	if _, err := sched.RunAccount(ctx, "acc-barrier-1"); err != nil {
		t.Fatalf("解除屏障后 RunAccount 应恢复可用，实际 err=%v", err)
	}

	// 4. CloseContext 永久关停后，后续 RunNow / RunAccount / Start 均被拒绝。
	if err := sched.CloseContext(ctx); err != nil {
		t.Fatalf("CloseContext 失败: %v", err)
	}
	if _, err := sched.RunNow(ctx); !errors.Is(err, vault.ErrVaultLocked) {
		t.Fatalf("CloseContext 后 RunNow 期望 ErrVaultLocked，实际=%v", err)
	}
	if _, err := sched.RunAccount(ctx, "acc-barrier-1"); !errors.Is(err, vault.ErrVaultLocked) {
		t.Fatalf("CloseContext 后 RunAccount 期望 ErrVaultLocked，实际=%v", err)
	}
}
