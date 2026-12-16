package android

import (
	"context"
	"errors"
	"time"

	"github.com/lcq3327/rockpan/core/api"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

const photoBackupTickTimeout = 5 * time.Minute

// PowerStateSnapshot 描述由 Android 宿主 BatteryManager 同步到内存中的电量与充电状态。
type PowerStateSnapshot struct {
	Known      bool `json:"known"`
	Charging   bool `json:"charging"`
	BatteryPct int  `json:"battery_pct"`
}

func clampBatteryPct(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// SetPowerState 更新运行期内存电量与充电状态快照。
func (rt *Runtime) SetPowerState(charging *bool, batteryPct *int) PowerStateSnapshot {
	if rt == nil {
		return PowerStateSnapshot{}
	}
	rt.powerMu.Lock()
	defer rt.powerMu.Unlock()

	if charging != nil {
		rt.charging = *charging
		rt.powerKnown = true
	}
	if batteryPct != nil {
		rt.batteryPct = clampBatteryPct(*batteryPct)
		rt.powerKnown = true
	}
	if charging == nil && batteryPct == nil {
		rt.powerKnown = true
	}
	return PowerStateSnapshot{
		Known:      rt.powerKnown,
		Charging:   rt.charging,
		BatteryPct: rt.batteryPct,
	}
}

// PowerState 返回当前内存电量与充电状态快照。
func (rt *Runtime) PowerState() PowerStateSnapshot {
	if rt == nil {
		return PowerStateSnapshot{}
	}
	rt.powerMu.RLock()
	defer rt.powerMu.RUnlock()
	return PowerStateSnapshot{
		Known:      rt.powerKnown,
		Charging:   rt.charging,
		BatteryPct: rt.batteryPct,
	}
}

// RunPhotoBackupTick 根据当前电量/充电/仅 Wi-Fi 门控状态执行一次增量相册扫描与上传。
func (rt *Runtime) RunPhotoBackupTick(ctx context.Context, sourceDirs ...string) (api.MobilePhotoBackupRunResult, error) {
	if rt == nil {
		return api.MobilePhotoBackupRunResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "android", "photo_backup_tick", "nil_runtime", "Runtime 不能为空", nil)
	}
	rt.mu.RLock()
	started := rt.started
	st := rt.st
	vfsInst := rt.vfsInst
	xferEng := rt.xferEng
	rt.mu.RUnlock()

	if !started || st == nil || vfsInst == nil {
		return api.MobilePhotoBackupRunResult{}, errs.WrapWithDetail(errs.ErrNotSupported, "android", "photo_backup_tick", "core_not_started", "RockPan 核心尚未启动", nil)
	}

	pwr := rt.PowerState()
	return api.RunMobilePhotoBackup(ctx, st, vfsInst, xferEng, api.MobilePhotoBackupRunOptions{
		SourceDirs:             sourceDirs,
		IgnoreDisabled:         false,
		SkipPowerGateIfUnknown: false,
		PowerKnown:             pwr.Known,
		Charging:               pwr.Charging,
		BatteryPct:             pwr.BatteryPct,
	})
}

func handleSetPowerBridge(rt *Runtime, req BridgeRequest) string {
	snap := rt.SetPowerState(req.Charging, req.BatteryPct)
	return marshalOK(snap)
}

func handlePhotoBackupTickBridge(rt *Runtime, req BridgeRequest) string {
	ctx, cancel := context.WithTimeout(context.Background(), photoBackupTickTimeout)
	defer cancel()

	res, err := rt.RunPhotoBackupTick(ctx, req.SourceDirs...)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return marshalOK(api.MobilePhotoBackupRunResult{
				Enabled:       false,
				BlockedReason: "not_configured",
			})
		}
		return marshalErr(err)
	}
	return marshalOK(res)
}

func handlePhotoBackupConfigBridge(st *store.Store) string {
	if st == nil {
		return marshalErr(errs.WrapWithDetail(errs.ErrNotSupported, "android", "photo_backup_config", "nil_store", "存储尚未初始化", nil))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cfg, err := st.GetMobilePhotoBackup(ctx)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return marshalOK(map[string]any{
				"configured":      false,
				"enabled":         false,
				"wifi_only":       true,
				"charging_only":   false,
				"battery_min_pct": 20,
				"interval_min":    30,
			})
		}
		return marshalErr(err)
	}
	return marshalOK(map[string]any{
		"configured":      true,
		"id":              cfg.ID,
		"account_id":      cfg.AccountID,
		"target_dir":      cfg.TargetDir,
		"wifi_only":       cfg.WifiOnly,
		"charging_only":   cfg.ChargingOnly,
		"battery_min_pct": cfg.BatteryMinPct,
		"interval_min":    cfg.IntervalMin,
		"enabled":         cfg.Enabled,
	})
}
