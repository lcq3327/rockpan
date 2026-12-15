package android

import "strings"

// ROMKeepAliveGuide 描述国产定制 Android 系统（小米/华为/荣耀/OPPO/vivo/三星）的后台保活分步引导（设计方案 §11.3）。
type ROMKeepAliveGuide struct {
	VendorKey       string   `json:"vendor_key"`
	DisplayName     string   `json:"display_name"`
	Summary         string   `json:"summary"`
	PrimaryIntent   string   `json:"primary_intent"`
	VendorComponent string   `json:"vendor_component,omitempty"`
	Steps           []string `json:"steps"`
}

const stdIgnoreBatteryIntent = "android.settings.REQUEST_IGNORE_BATTERY_OPTIMIZATIONS"

var romGuidesCatalog = []ROMKeepAliveGuide{
	{
		VendorKey:       "xiaomi",
		DisplayName:     "小米 / Redmi（MIUI · 澎湃 HyperOS）",
		Summary:         "需将省电策略设为「无限制」并开启后台自启动，防止息屏 5 分钟后断流",
		PrimaryIntent:   stdIgnoreBatteryIntent,
		VendorComponent: "com.miui.securitycenter/com.miui.permcenter.autostart.AutoStartManagementActivity",
		Steps: []string{
			"长按桌面 RockPan 图标 → 点击「应用信息」",
			"进入「省电策略」，由智能限制改为「无限制」",
			"返回应用信息页，打开「自启动」开关（澎湃 OS 位于「后台启动」权限内）",
			"在最近任务界面下拉锁定 RockPan 卡片，确保大文件传输期间不被一键清理",
		},
	},
	{
		VendorKey:       "huawei",
		DisplayName:     "华为（HarmonyOS · EMUI）",
		Summary:         "需关闭「自动管理」并勾选允许后台活动，避免系统管家冻结挂载进程",
		PrimaryIntent:   stdIgnoreBatteryIntent,
		VendorComponent: "com.huawei.systemmanager/.startupmgr.ui.StartupNormalAppListActivity",
		Steps: []string{
			"打开「系统设置 → 应用和服务 → 应用启动管理」",
			"搜索找到 RockPan，关闭右侧「自动管理」开关",
			"在弹出的手动管理面板中，同时开启「允许自启动」「允许关联启动」「允许后台活动」",
		},
	},
	{
		VendorKey:       "honor",
		DisplayName:     "荣耀（MagicOS）",
		Summary:         "需在应用启动管理中改为手动管理并允许后台持续运行",
		PrimaryIntent:   stdIgnoreBatteryIntent,
		VendorComponent: "com.hihonor.systemmanager/.startupmgr.ui.StartupNormalAppListActivity",
		Steps: []string{
			"进入「设置 → 应用 → 应用启动管理」",
			"找到 RockPan 并关闭「自动管理」",
			"勾选「允许自启动」与「允许后台活动」后点确定保存",
		},
	},
	{
		VendorKey:       "oppo",
		DisplayName:     "OPPO / 一加 / realme（ColorOS）",
		Summary:         "需开启「允许完全后台行为」，防止微信或 WPS 选文件回切时连接中断",
		PrimaryIntent:   stdIgnoreBatteryIntent,
		VendorComponent: "com.coloros.safecenter/com.coloros.safecenter.permission.startup.StartupAppListActivity",
		Steps: []string{
			"长按 RockPan 图标 → 点击「应用详情 → 耗电管理」",
			"开启「允许完全后台行为」与「允许应用自启动」",
			"在多任务视图点击卡片右上角菜单选择「锁定」",
		},
	},
	{
		VendorKey:       "vivo",
		DisplayName:     "vivo / iQOO（OriginOS）",
		Summary:         "需在后台耗电管理中设为「允许后台高耗电」，避免息屏断网",
		PrimaryIntent:   stdIgnoreBatteryIntent,
		VendorComponent: "com.vivo.permissionmanager/.activity.BgStartUpManagerActivity",
		Steps: []string{
			"进入「设置 → 电池 → 后台耗电管理」",
			"找到 RockPan，切换为「允许后台高耗电」",
			"在「应用与权限 → 权限管理 → 自启动」中允许 RockPan 自启动",
		},
	},
	{
		VendorKey:     "samsung",
		DisplayName:   "三星（One UI）",
		Summary:       "需在应用电池选项中切换为「不受限制」，避免进入深度休眠",
		PrimaryIntent: stdIgnoreBatteryIntent,
		Steps: []string{
			"长按 RockPan 图标 → 进入「应用信息 → 电池」",
			"选择「不受限制（Unrestricted）」",
			"确认 RockPan 未被列入「设置 → 电池 → 后台使用限制 → 深度休眠应用」",
		},
	},
	{
		VendorKey:     "generic",
		DisplayName:   "原生 Android / 其他机型",
		Summary:       "建议授予「忽略电池优化」权限并保持通知栏常驻服务开启",
		PrimaryIntent: stdIgnoreBatteryIntent,
		Steps: []string{
			"点击下方按钮在系统弹窗中选择「允许」忽略电池优化",
			"进入「设置 → 应用 → RockPan → 电池」，选择「无限制」",
			"保持通知栏「RockPan 挂载运行中」常驻通知处于开启状态",
		},
	},
}

// AllROMGuides 返回全部支持的机型后台保活分步向导副本。
func AllROMGuides() []ROMKeepAliveGuide {
	out := make([]ROMKeepAliveGuide, len(romGuidesCatalog))
	copy(out, romGuidesCatalog)
	return out
}

// LookupROMGuide 根据 Android Build.MANUFACTURER 与 Build.BRAND 自动匹配对应厂商的分步保活指引。
func LookupROMGuide(manufacturer, brand string) ROMKeepAliveGuide {
	combined := strings.ToLower(strings.TrimSpace(manufacturer) + " " + strings.TrimSpace(brand))
	var key string
	switch {
	case strings.Contains(combined, "xiaomi") || strings.Contains(combined, "redmi") || strings.Contains(combined, "poco") || strings.Contains(combined, "blackshark"):
		key = "xiaomi"
	case strings.Contains(combined, "hihonor") || strings.Contains(combined, "honor"):
		key = "honor"
	case strings.Contains(combined, "huawei"):
		key = "huawei"
	case strings.Contains(combined, "oppo") || strings.Contains(combined, "oneplus") || strings.Contains(combined, "realme"):
		key = "oppo"
	case strings.Contains(combined, "vivo") || strings.Contains(combined, "iqoo"):
		key = "vivo"
	case strings.Contains(combined, "samsung"):
		key = "samsung"
	default:
		key = "generic"
	}
	for _, g := range romGuidesCatalog {
		if g.VendorKey == key {
			cp := g
			cp.Steps = append([]string(nil), g.Steps...)
			return cp
		}
	}
	last := romGuidesCatalog[len(romGuidesCatalog)-1]
	last.Steps = append([]string(nil), last.Steps...)
	return last
}
