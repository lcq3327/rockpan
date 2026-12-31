package main

import (
	"fmt"
	"strings"
	"sync"

	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/version"
)

type desktopShellState struct {
	MiniMode            bool `json:"mini_mode"`
	MinimizeToTray      bool `json:"minimize_to_tray"`
	AutoStart           bool `json:"auto_start"`
	AlwaysOnTop         bool `json:"always_on_top"`
	ExplorerContextMenu bool `json:"explorer_context_menu"`
	TrayReady           bool `json:"tray_ready"`
}

type trayMountItem struct {
	Letter  string
	Label   string
	Backend string
}

type trayTransferStats struct {
	ActiveCount int
	DownloadBPS int64
	UploadBPS   int64
}

type trayHealthStats struct {
	TotalAccounts     int
	AlertCount        int
	NeedReloginCount  int
	ExpiringSoonCount int
	VaultLocked       bool
}

type desktopHostDeps struct {
	Store            *store.Store
	DataDir          string
	ListActiveMounts func() []trayMountItem
	GetTransferStats func() trayTransferStats
	GetHealthStats   func() trayHealthStats
	HealAll          func() (alertsLeft int, err error)
	MountAll         func() (succeeded, failed int)
	UnmountAll       func() int
}

var (
	desktopHostMu sync.RWMutex
	desktopHost   desktopHostDeps
)

func configureDesktopHost(deps desktopHostDeps) {
	desktopHostMu.Lock()
	desktopHost = deps
	desktopHostMu.Unlock()
}

func currentDesktopHost() desktopHostDeps {
	desktopHostMu.RLock()
	deps := desktopHost
	desktopHostMu.RUnlock()
	return deps
}

func desktopWindowTitle() string {
	ver := strings.TrimSpace(version.Current().Version)
	if ver == "" || strings.EqualFold(ver, "dev") {
		return "RockPan"
	}
	return "RockPan " + ver
}

func formatCompactRate(bps int64) string {
	if bps <= 0 {
		return "0 B/s"
	}
	units := []string{"B/s", "KB/s", "MB/s", "GB/s"}
	idx := 0
	val := float64(bps)
	for val >= 1024 && idx < len(units)-1 {
		val /= 1024
		idx++
	}
	if idx <= 1 {
		return fmt.Sprintf("%.0f %s", val, units[idx])
	}
	return fmt.Sprintf("%.1f %s", val, units[idx])
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) > max {
		return string(runes[:max])
	}
	return s
}

func formatTrayHealthTag(health trayHealthStats) string {
	switch {
	case health.AlertCount > 0 && health.ExpiringSoonCount > 0:
		return fmt.Sprintf("异常 %d / 到期 %d", health.AlertCount, health.ExpiringSoonCount)
	case health.AlertCount > 0 && health.NeedReloginCount > 0 && health.NeedReloginCount == health.AlertCount:
		return fmt.Sprintf("%d 盘需重登", health.NeedReloginCount)
	case health.AlertCount > 0:
		return fmt.Sprintf("%d 盘异常", health.AlertCount)
	case health.ExpiringSoonCount > 0:
		return fmt.Sprintf("%d 盘快过期", health.ExpiringSoonCount)
	default:
		return ""
	}
}

func formatTrayTooltipWithHealth(ver string, mountedCount int, stats trayTransferStats, health trayHealthStats) string {
	trimmedVer := strings.TrimSpace(ver)
	prefix := "RockPan"
	if trimmedVer != "" && !strings.EqualFold(trimmedVer, "dev") {
		prefix = "RockPan " + trimmedVer
	}
	if health.VaultLocked {
		return truncateRunes(prefix+" — 保险箱已锁定", 120)
	}

	healthTag := formatTrayHealthTag(health)
	hasXfer := stats.ActiveCount > 0 || stats.DownloadBPS > 0 || stats.UploadBPS > 0

	var tip string
	if healthTag == "" && health.TotalAccounts == 0 {
		if hasXfer {
			tip = fmt.Sprintf(
				"%s — %d 盘 · 传输(%d) ↓%s ↑%s",
				prefix,
				mountedCount,
				stats.ActiveCount,
				formatCompactRate(stats.DownloadBPS),
				formatCompactRate(stats.UploadBPS),
			)
		} else if mountedCount > 0 {
			tip = fmt.Sprintf("%s — 已挂载 %d 个盘符", prefix, mountedCount)
		} else {
			tip = prefix + " — 统一网盘挂载客户端"
		}
		return truncateRunes(tip, 120)
	}

	if hasXfer || healthTag != "" {
		parts := make([]string, 0, 3)
		if health.TotalAccounts > 0 && !hasXfer {
			total := health.TotalAccounts
			if mountedCount > total {
				total = mountedCount
			}
			parts = append(parts, fmt.Sprintf("挂载 %d/%d", mountedCount, total))
		} else {
			parts = append(parts, fmt.Sprintf("%d 盘", mountedCount))
		}
		if hasXfer {
			parts = append(parts, fmt.Sprintf(
				"传输(%d) ↓%s ↑%s",
				stats.ActiveCount,
				formatCompactRate(stats.DownloadBPS),
				formatCompactRate(stats.UploadBPS),
			))
		}
		if healthTag != "" {
			parts = append(parts, healthTag)
		}
		tip = prefix + " — " + strings.Join(parts, " · ")
	} else if mountedCount > 0 {
		tip = fmt.Sprintf("%s — 已挂载 %d 个盘符", prefix, mountedCount)
	} else {
		tip = fmt.Sprintf("%s — %d 个网盘在线（未挂载盘符）", prefix, health.TotalAccounts)
	}
	return truncateRunes(tip, 120)
}

func formatTrayTooltipWithStats(ver string, mountedCount int, stats trayTransferStats) string {
	return formatTrayTooltipWithHealth(ver, mountedCount, stats, trayHealthStats{})
}

func formatTrayStatusMenuSummary(mountedCount int, stats trayTransferStats, health trayHealthStats) string {
	if health.VaultLocked {
		return "状态：保险箱已锁定（打开主窗解锁）"
	}
	if health.TotalAccounts == 0 && mountedCount == 0 {
		return "状态：暂未添加网盘"
	}
	var head string
	if health.TotalAccounts > 0 {
		total := health.TotalAccounts
		if mountedCount > total {
			total = mountedCount
		}
		head = fmt.Sprintf("状态：已挂载 %d/%d 盘", mountedCount, total)
	} else {
		head = fmt.Sprintf("状态：已挂载 %d 盘", mountedCount)
	}

	parts := []string{head}
	hasXfer := stats.ActiveCount > 0 || stats.DownloadBPS > 0 || stats.UploadBPS > 0
	if health.AlertCount > 0 {
		alertPart := fmt.Sprintf("%d 异常", health.AlertCount)
		if health.NeedReloginCount > 0 {
			alertPart += fmt.Sprintf("(%d 需重登)", health.NeedReloginCount)
		}
		parts = append(parts, alertPart)
	}
	if health.ExpiringSoonCount > 0 {
		parts = append(parts, fmt.Sprintf("%d 快过期", health.ExpiringSoonCount))
	}
	if health.AlertCount == 0 && health.ExpiringSoonCount == 0 && !hasXfer {
		parts = append(parts, "全部正常")
	}
	if hasXfer {
		parts = append(parts, fmt.Sprintf("传输(%d) ↓%s", stats.ActiveCount, formatCompactRate(stats.DownloadBPS)))
	}
	return strings.Join(parts, " · ")
}

func formatTrayHealMenuLabel(health trayHealthStats) string {
	if health.AlertCount > 0 {
		return fmt.Sprintf("一键全盘断线自愈 (%d 异常)", health.AlertCount)
	}
	return "全盘连接自愈与巡检"
}

func formatTrayTooltip(ver string, mountedCount int) string {
	return formatTrayTooltipWithStats(ver, mountedCount, trayTransferStats{})
}

func formatTrayDriveMenuLabel(item trayMountItem) string {
	letter := strings.TrimSpace(strings.TrimSuffix(item.Letter, `\`))
	if letter != "" && !strings.HasSuffix(letter, ":") {
		letter += ":"
	}
	label := strings.TrimSpace(item.Label)
	if label != "" {
		return fmt.Sprintf("打开盘符 %s (%s)", letter, label)
	}
	return fmt.Sprintf("打开盘符 %s", letter)
}
