package store

// P6 阶段（V2.6 方向 B 双向同步 + 方向 D 深度移动化与 NAS 无头控制台）持久化偏好键、AAD 与枚举常量（对应 008_p6_sync_mobile_nas.sql）。
const (
	PrefConsoleConfig      = "console.web.v1"
	PrefOfflineCacheConfig = "offline.cache.v1"
	VaultConsoleAdminAAD   = "console:admin"

	SyncConflictPolicyKeepBoth   = "keep_both"
	SyncConflictPolicyLocalWins  = "local_wins"
	SyncConflictPolicyRemoteWins = "remote_wins"

	SyncDeletePolicyTrashOnly       = "trash_only"
	SyncDeletePolicyPropagateDelete = "propagate_delete"
	SyncDeletePolicyNeverDelete     = "never_delete"

	SyncConflictSideLocal  = "local"
	SyncConflictSideRemote = "remote"
	SyncConflictSideBoth   = "both"

	OfflineCacheStatusPending = "pending"
	OfflineCacheStatusCached  = "cached"
	OfflineCacheStatusStale   = "stale"
	OfflineCacheStatusError   = "error"

	DefaultOfflineCacheCapBytes int64 = 512 * 1024 * 1024
)

// SyncPair 对应 sync_pair 表中的受控双向同步配置。
type SyncPair struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	LocalDir       string `json:"local_dir"`
	AccountID      string `json:"account_id"`
	RemoteDir      string `json:"remote_dir"`
	DeviceID       string `json:"device_id"`
	ConflictPolicy string `json:"conflict_policy"`
	DeletePolicy   string `json:"delete_policy"`
	IgnoreRules    string `json:"ignore_rules"`
	ScheduleCron   string `json:"schedule_cron"`
	WifiOnly       bool   `json:"wifi_only"`
	Enabled        bool   `json:"enabled"`
	LastRunAt      int64  `json:"last_run_at"`
	LastStatus     string `json:"last_status"`
	LastSummary    string `json:"last_summary"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

// SyncStateEntry 对应 sync_state 表中的单条三方基线快照。
type SyncStateEntry struct {
	PairID          string `json:"pair_id"`
	RelPath         string `json:"rel_path"`
	IsDir           bool   `json:"is_dir"`
	BaseSize        int64  `json:"base_size"`
	BaseLocalMTime  int64  `json:"base_local_mtime"`
	BaseRemoteMTime int64  `json:"base_remote_mtime"`
	BaseHash        string `json:"base_hash"`
	LastAction      string `json:"last_action"`
	UpdatedAt       int64  `json:"updated_at"`
}

// SyncConflict 对应 sync_conflict 表中的冲突保留副本与待裁决项。
type SyncConflict struct {
	ID           string `json:"id"`
	PairID       string `json:"pair_id"`
	RelPath      string `json:"rel_path"`
	ConflictPath string `json:"conflict_path"`
	Side         string `json:"side"`
	Reason       string `json:"reason"`
	Resolved     bool   `json:"resolved"`
	CreatedAt    int64  `json:"created_at"`
}

// OfflineCacheItem 对应 offline_cache_item 表中的星标离线缓存文件状态。
type OfflineCacheItem struct {
	ID             string `json:"id"`
	AccountID      string `json:"account_id"`
	VFSPath        string `json:"vfs_path"`
	LocalCachePath string `json:"local_cache_path"`
	SizeBytes      int64  `json:"size_bytes"`
	RemoteMTime    int64  `json:"remote_mtime"`
	RemoteHash     string `json:"remote_hash"`
	Status         string `json:"status"`
	Pinned         bool   `json:"pinned"`
	LastAccessedAt int64  `json:"last_accessed_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

// MobilePhotoBackupConfig 对应 mobile_photo_backup 表中的 Android 自动相册备份配置与统计。
type MobilePhotoBackupConfig struct {
	ID             string `json:"id"`
	AccountID      string `json:"account_id"`
	TargetDir      string `json:"target_dir"`
	SourceDirsJSON string `json:"source_dirs_json"`
	WifiOnly       bool   `json:"wifi_only"`
	ChargingOnly   bool   `json:"charging_only"`
	BatteryMinPct  int    `json:"battery_min_pct"`
	IntervalMin    int    `json:"interval_min"`
	Enabled        bool   `json:"enabled"`
	LastScanAt     int64  `json:"last_scan_at"`
	UploadedCount  int    `json:"uploaded_count"`
	SkippedCount   int    `json:"skipped_count"`
	LastErr        string `json:"last_err"`
	UpdatedAt      int64  `json:"updated_at"`
}

// ConsoleShareLink 对应 console_share_link 表中的无头只读分享元数据（绝不回传 Key/口令哈希）。
type ConsoleShareLink struct {
	ID            string `json:"id"`
	ShareKeyHash  string `json:"-"`
	AccountID     string `json:"account_id"`
	VFSPath       string `json:"vfs_path"`
	Title         string `json:"title"`
	IsDir         bool   `json:"is_dir"`
	HasPass       bool   `json:"has_pass"`
	PassHash      string `json:"-"`
	ExpiresAt     int64  `json:"expires_at"`
	MaxDownloads  int    `json:"max_downloads"`
	DownloadCount int    `json:"download_count"`
	Enabled       bool   `json:"enabled"`
	CreatedAt     int64  `json:"created_at"`
}
