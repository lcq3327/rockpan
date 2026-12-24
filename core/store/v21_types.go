package store

// V2.1（切片 7）冻结的数据库领域枚举、保留天数默认常量及数据结构（D-020）。
const (
	BackupDeleteKeep   = "keep"
	BackupDeleteMirror = "mirror"

	BackupSourceLocal = "local"
	BackupSourceCloud = "cloud"

	OpLogStatusOK      = "ok"
	OpLogStatusFailed  = "failed"
	OpLogStatusSkipped = "skipped"

	DefaultProbeLogRetentionDays = 30
	DefaultOpLogRetentionDays    = 90
)

// BackupState 映射 backup_state 表，保存本地已扫描文件的基线元数据与单文件重试失败详情。
type BackupState struct {
	JobID     string `json:"job_id"`
	RelPath   string `json:"rel_path"`
	Size      int64  `json:"size"`
	MTime     int64  `json:"mtime"`
	Hash      string `json:"hash"`
	SyncedAt  int64  `json:"synced_at"`
	FailCount int    `json:"fail_count"`
	LastErr   string `json:"last_err"`
}

// OpLog 映射 op_log 表，保存跨盘批量操作与备份删除的持久化审计记录。
type OpLog struct {
	ID      int64  `json:"id"`
	BatchID string `json:"batch_id"`
	OpType  string `json:"op_type"` // copy | move | delete | rename | mkdir | backup
	SrcPath string `json:"src_path"`
	DstPath string `json:"dst_path"`
	Status  string `json:"status"` // ok | failed | skipped
	ErrMsg  string `json:"err_msg"`
	TS      int64  `json:"ts"`
}

// OpLogFilter 定义分页及条件查询 op_log 的过滤参数。
type OpLogFilter struct {
	BatchID string `json:"batch_id,omitempty"`
	Status  string `json:"status,omitempty"`
	OpType  string `json:"op_type,omitempty"`
	Limit   int    `json:"limit,omitempty"`
	Offset  int    `json:"offset,omitempty"`
}

// FileIndexEntry 映射 file_index_fts 全文索引表中的单个明文路径记录（严禁写入私密保险箱加密路径）。
type FileIndexEntry struct {
	AccountID string `json:"account_id"`
	VFSPath   string `json:"vfs_path"`
	Name      string `json:"name"`
	Ext       string `json:"ext"`
	Size      int64  `json:"size"`
	MTime     int64  `json:"mtime"`
	IsDir     bool   `json:"is_dir"`
}

// FileIndexQuery 定义对 file_index_fts 执行关键词检索的作用域、多维过滤与排序参数。
type FileIndexQuery struct {
	Keyword        string `json:"keyword"`
	AccountID      string `json:"account_id,omitempty"`
	Prefix         string `json:"prefix,omitempty"`
	Category       string `json:"category,omitempty"` // folder | video | audio | image | doc | archive | other
	MinSize        int64  `json:"min_size,omitempty"`
	MaxSize        int64  `json:"max_size,omitempty"`
	ModifiedAfter  int64  `json:"modified_after,omitempty"`
	ModifiedBefore int64  `json:"modified_before,omitempty"`
	SortBy         string `json:"sort_by,omitempty"` // mtime | size | name
	Limit          int    `json:"limit,omitempty"`
}

// HasFilters 返回检索条件是否包含文件类型、体积区间或时间范围等非关键词过滤项。
func (q FileIndexQuery) HasFilters() bool {
	return q.Category != "" || q.MinSize > 0 || q.MaxSize > 0 || q.ModifiedAfter > 0 || q.ModifiedBefore > 0
}

// PruneResult 汇总定时日志清理删除的记录数。
type PruneResult struct {
	ProbeLogsDeleted int64 `json:"probe_logs_deleted"`
	OpLogsDeleted    int64 `json:"op_logs_deleted"`
}
