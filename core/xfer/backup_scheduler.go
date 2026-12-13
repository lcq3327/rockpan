package xfer

import "context"

// BackupFailureItem 描述单向备份 2.0 中经过最多 3 次重试仍失败的单个文件条目（S7-02 实现）。
type BackupFailureItem struct {
	RelPath   string `json:"rel_path"`
	FailCount int    `json:"fail_count"`
	LastErr   string `json:"last_err"`
	UpdatedAt int64  `json:"updated_at"`
}

// BackupRunReport 汇总备份 2.0 单次执扫描结果（含忽略、Hash 跳过、镜像删除与失败数）。
type BackupRunReport struct {
	BackupSummary
	DeletedCount int                 `json:"deleted_count"`
	FailedCount  int                 `json:"failed_count"`
	Failures     []BackupFailureItem `json:"failures,omitempty"`
}

// BackupScheduler 承担内置 Cron 定时备份轮询与 30/90 天历史日志自动清理（S7-00 冻结生命周期钩子，S7-02 填充实现）。
type BackupScheduler struct {
	eng *Engine
}

// NewBackupScheduler 构造绑定传输引擎的后台备份与日志清理调度器。
func NewBackupScheduler(eng *Engine) *BackupScheduler {
	return &BackupScheduler{eng: eng}
}

// Start 启动 Cron 定时扫描与日志生命周期清理循环（S7-00 空桩无副作用）。
func (s *BackupScheduler) Start(_ context.Context) {}

// Stop 优雅停止后台 Cron 与清理协程。
func (s *BackupScheduler) Stop() {}

// NotifyChanged 在备份规则增删改后通知调度器重新计算下次触发时间。
func (s *BackupScheduler) NotifyChanged() {}
