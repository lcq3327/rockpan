package store

// P5 阶段（V2.5）持久化偏好键与枚举常量定义（对应迁移脚本 007_p5_collab_auto.sql）。
const (
	// PrefMediaPrefs 保存播放倍速、自动连播与字幕语言等媒体偏好（JSON）。
	PrefMediaPrefs = "media.prefs.v1"
	// PrefTrashConfig 保存双轨回收站开关与保留天数策略（JSON）。
	PrefTrashConfig = "trash.config.v1"

	UnionWriteMostFree   = "most_free"
	UnionWriteFirstFit   = "first_fit"
	UnionWriteRoundRobin = "round_robin"

	UnionReadAllMerge   = "all_merge"
	UnionReadFirstFound = "first_found"

	AutoRuleSourceLocal = "local"
	AutoRuleSourceCloud = "cloud"

	AutoRuleActionCopy      = "copy_to"
	AutoRuleActionMove      = "move_to"
	AutoRuleActionEncryptIn = "encrypt_in"

	AutoRuleRunRunning        = "running"
	AutoRuleRunOK             = "ok"
	AutoRuleRunPartial        = "partial"
	AutoRuleRunFailed         = "failed"
	AutoRuleRunSkippedNetwork = "skipped_network"

	TrashTrackVFSSoft      = "vfs_soft"
	TrashTrackDriverNative = "driver_native"

	OfflineModeNativeCloud = "native_cloud"
	OfflineModeAria2Relay  = "aria2_relay"

	OfflineStatusQueued    = "queued"
	OfflineStatusRunning   = "running"
	OfflineStatusUploading = "uploading"
	OfflineStatusDone      = "done"
	OfflineStatusFailed    = "failed"
	OfflineStatusCanceled  = "canceled"
)

// UnionMember 描述合并池中的单个成员网盘及作用域路径。
type UnionMember struct {
	AccountID string `json:"account_id"`
	RootPath  string `json:"root_path"`
	Priority  int    `json:"priority"`
	ReadOnly  bool   `json:"read_only"`
}

// UnionPool 对应 union_pool 表中的多盘合并视图配置。
type UnionPool struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	MembersJSON string `json:"members_json"`
	WritePolicy string `json:"write_policy"`
	ReadPolicy  string `json:"read_policy"`
	Enabled     bool   `json:"enabled"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

// AutoRule 对应 auto_rule 表中的本地/云端自动化整理规则。
type AutoRule struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	SourceKind      string `json:"source_kind"`
	SourceAccountID string `json:"source_account_id"`
	SourceDir       string `json:"source_dir"`
	TargetAccountID string `json:"target_account_id"`
	TargetDir       string `json:"target_dir"`
	Action          string `json:"action"`
	MatchExtJSON    string `json:"match_ext_json"`
	MatchRegex      string `json:"match_regex"`
	MinBytes        int64  `json:"min_bytes"`
	MaxBytes        int64  `json:"max_bytes"`
	MinAgeSec       int64  `json:"min_age_sec"`
	ScheduleCron    string `json:"schedule_cron"`
	WifiOnly        bool   `json:"wifi_only"`
	Enabled         bool   `json:"enabled"`
	LastRunAt       int64  `json:"last_run_at"`
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
}

// AutoRuleRun 对应 auto_rule_run 表中的自动化规则执行记录。
type AutoRuleRun struct {
	ID           string `json:"id"`
	RuleID       string `json:"rule_id"`
	StartedAt    int64  `json:"started_at"`
	FinishedAt   int64  `json:"finished_at"`
	MatchedCount int    `json:"matched_count"`
	QueuedCount  int    `json:"queued_count"`
	SkippedCount int    `json:"skipped_count"`
	Status       string `json:"status"`
	SummaryMsg   string `json:"summary_msg"`
}

// TrashItem 对应 trash_item 表中的双轨防误删回收站条目。
// 当 IsEncrypted 为 true 时，DisplayName 与 OrigVFSPath 不落明文，改经 SealedMetaB64 封装。
type TrashItem struct {
	ID            string `json:"id"`
	AccountID     string `json:"account_id"`
	Track         string `json:"track"`
	IsEncrypted   bool   `json:"is_encrypted"`
	DisplayName   string `json:"display_name"`
	OrigVFSPath   string `json:"orig_vfs_path"`
	TrashVFSPath  string `json:"trash_vfs_path"`
	SealedMetaB64 string `json:"sealed_meta_b64"`
	SizeBytes     int64  `json:"size_bytes"`
	IsDir         bool   `json:"is_dir"`
	DeletedAt     int64  `json:"deleted_at"`
	ExpiresAt     int64  `json:"expires_at"`
}

// OfflineTask 对应 offline_task 表中的统一离线下载任务。
type OfflineTask struct {
	ID           string `json:"id"`
	AccountID    string `json:"account_id"`
	Mode         string `json:"mode"`
	SourceURL    string `json:"source_url"`
	TargetVFSDir string `json:"target_vfs_dir"`
	TaskName     string `json:"task_name"`
	RemoteTaskID string `json:"remote_task_id"`
	XferTaskID   string `json:"xfer_task_id"`
	Status       string `json:"status"`
	ProgressPct  int    `json:"progress_pct"`
	TotalBytes   int64  `json:"total_bytes"`
	ErrMsg       string `json:"err_msg"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
}
