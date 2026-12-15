package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/xfer"
)

// BackupSaveV2Request 冻结备份引擎 2.0/2.3 规则保存参数（支持 local→cloud 与 cloud→cloud 增量同步、Cron、mirror 二次确认、忽略规则、Hash、仅 Wi-Fi）。
type BackupSaveV2Request struct {
	ID              string `json:"id"`
	AccountID       string `json:"account_id"`
	Label           string `json:"label"`
	LocalDir        string `json:"local_dir"`
	RemoteVFSDir    string `json:"remote_vfs_dir"`
	SourceKind      string `json:"source_kind"`       // local | cloud（空值默认 local）
	SourceAccountID string `json:"source_account_id"` // cloud 模式源账号 ID（可选，自动从 VFS 解析）
	SourceVFSDir    string `json:"source_vfs_dir"`    // cloud 模式源云端目录
	Enabled         bool   `json:"enabled"`
	RunNow          bool   `json:"run_now"`
	ScheduleCron    string `json:"schedule_cron"`
	DeletePolicy    string `json:"delete_policy"` // keep | mirror
	ConfirmMirror   string `json:"confirm_mirror"`
	ConfirmLabel    string `json:"confirm_label,omitempty"`
	IgnoreRules     string `json:"ignore_rules"`
	VerifyHash      *bool  `json:"verify_hash"`
	WifiOnly        bool   `json:"wifi_only"`
}

// BackupFailureDTO 返回单次备份重试超限后的单文件失败明细条目。
type BackupFailureDTO struct {
	RelPath   string `json:"rel_path"`
	FailCount int    `json:"fail_count"`
	LastErr   string `json:"last_err"`
	SyncedAt  int64  `json:"synced_at"`
}

// BackupIgnorePreviewDTO 返回预设与自定义 .gitignore 忽略规则干跑预览结果。
type BackupIgnorePreviewDTO struct {
	IncludedCount int      `json:"included_count"`
	IgnoredCount  int      `json:"ignored_count"`
	IgnoredSample []string `json:"ignored_sample"`
}

func (s *Server) handleListBackupJobs(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	jobs, err := s.cfg.Store.ListBackupJobs(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if jobs == nil {
		jobs = []store.BackupJob{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (s *Server) handleSaveBackupJob(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	var req BackupSaveV2Request
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}

	srcKind := strings.ToLower(strings.TrimSpace(req.SourceKind))
	if srcKind == "" {
		srcKind = store.BackupSourceLocal
	}
	if srcKind != store.BackupSourceLocal && srcKind != store.BackupSourceCloud {
		writeJSONError(w, http.StatusBadRequest, "不支持的同步源类型（仅支持 local 或 cloud）")
		return
	}
	if strings.TrimSpace(req.AccountID) == "" || strings.TrimSpace(req.RemoteVFSDir) == "" {
		writeJSONError(w, http.StatusBadRequest, "请选择目标网盘账号与目标网盘目录")
		return
	}
	if hasDotDotSegment(req.RemoteVFSDir) {
		writeJSONError(w, http.StatusBadRequest, "目标云端路径包含非法越界段 (..)")
		return
	}

	localDir := strings.TrimSpace(req.LocalDir)
	remoteDir := strings.TrimSpace(req.RemoteVFSDir)
	srcAccID := strings.TrimSpace(req.SourceAccountID)
	srcVFSDir := ""
	if srcKind == store.BackupSourceLocal {
		if localDir == "" {
			writeJSONError(w, http.StatusBadRequest, "请选择目标网盘账号，并填写本地源文件夹与网盘挂载目录")
			return
		}
	} else {
		if strings.TrimSpace(req.SourceVFSDir) == "" {
			writeJSONError(w, http.StatusBadRequest, "请选择源网盘同步目录与目标网盘目录")
			return
		}
		if hasDotDotSegment(req.SourceVFSDir) {
			writeJSONError(w, http.StatusBadRequest, "源云端路径包含非法越界段 (..)")
			return
		}
		cleanSrc := normalizeBrowserVFSPath(req.SourceVFSDir)
		cleanDst := normalizeBrowserVFSPath(req.RemoteVFSDir)
		if cleanSrc == "/" || cleanDst == "/" {
			writeJSONError(w, http.StatusBadRequest, "源云端目录和目标云端目录均不能为虚拟根目录")
			return
		}
		if cleanDst == cleanSrc || strings.HasPrefix(cleanDst, cleanSrc+"/") || strings.HasPrefix(cleanSrc, cleanDst+"/") {
			writeJSONError(w, http.StatusBadRequest, "源云端目录与目标云端目录不能相同或互为父子目录")
			return
		}
		if srcAccID == "" && s.cfg.VFS != nil {
			if b, _, resErr := s.cfg.VFS.Resolve(cleanSrc); resErr == nil {
				srcAccID = b.Mount.AccountID
			}
		}
		srcVFSDir = cleanSrc
		remoteDir = cleanDst
		localDir = ""
	}

	cronExpr := strings.TrimSpace(req.ScheduleCron)
	if cronExpr != "" {
		if _, err := xfer.ParseCron(cronExpr); err != nil {
			writeJSONError(w, http.StatusBadRequest, "定时表达式非法: "+err.Error())
			return
		}
	}

	delPolicy := strings.ToLower(strings.TrimSpace(req.DeletePolicy))
	if delPolicy == "" {
		delPolicy = store.BackupDeleteKeep
	}
	if delPolicy != store.BackupDeleteKeep && delPolicy != store.BackupDeleteMirror {
		writeJSONError(w, http.StatusBadRequest, "不支持的删除策略（仅支持 keep 或 mirror）")
		return
	}

	rawLabel := strings.TrimSpace(req.Label)
	if delPolicy == store.BackupDeleteMirror {
		if rawLabel == "" {
			writeJSONError(w, http.StatusBadRequest, "启用镜像删除 (mirror) 必须填写明确的规则名称并二次输入确认")
			return
		}
		confirm := strings.TrimSpace(req.ConfirmMirror)
		if confirm == "" {
			confirm = strings.TrimSpace(req.ConfirmLabel)
		}
		if confirm != rawLabel {
			writeJSONError(w, http.StatusBadRequest, "启用镜像删除 (mirror) 必须准确输入规则名称进行二次确认")
			return
		}
	}

	jobID := strings.TrimSpace(req.ID)
	if jobID == "" {
		suf, _ := randomHex(5)
		jobID = "bk-" + suf
	}
	lbl := rawLabel
	if lbl == "" {
		if srcKind == store.BackupSourceCloud {
			lbl = "云盘增量同步-" + jobID[len(jobID)-4:]
		} else {
			lbl = "本地单向备份-" + jobID[len(jobID)-4:]
		}
	}

	verifyHash := true
	if req.VerifyHash != nil {
		verifyHash = *req.VerifyHash
	}
	job := store.BackupJob{
		ID:              jobID,
		AccountID:       strings.TrimSpace(req.AccountID),
		Label:           lbl,
		LocalDir:        localDir,
		RemoteVFSDir:    remoteDir,
		SourceKind:      srcKind,
		SourceAccountID: srcAccID,
		SourceVFSDir:    srcVFSDir,
		Enabled:         req.Enabled,
		ScheduleCron:    cronExpr,
		DeletePolicy:    delPolicy,
		IgnoreRules:     req.IgnoreRules,
		VerifyHash:      verifyHash,
		WifiOnly:        req.WifiOnly,
	}
	if err := s.cfg.Store.SaveBackupJob(ctx, job); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.cfg.Xfer != nil {
		s.cfg.Xfer.NotifyBackupChanged()
	}

	resp := map[string]any{"id": jobID}
	if req.RunNow && s.cfg.Xfer != nil {
		rep, runErr := s.cfg.Xfer.RunBackupJobV2(ctx, jobID)
		if runErr != nil {
			writeJSONError(w, errs.HTTPStatus(runErr), runErr.Error())
			return
		}
		resp["summary"] = rep
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRunBackupJob(w http.ResponseWriter, r *http.Request, jobID string) {
	if s.cfg.Xfer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "传输引擎未启用")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()

	rep, err := s.cfg.Xfer.RunBackupJobV2(ctx, jobID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleDeleteBackupJob(w http.ResponseWriter, r *http.Request, jobID string) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	if err := s.cfg.Store.DeleteBackupJob(ctx, jobID); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if s.cfg.Xfer != nil {
		s.cfg.Xfer.NotifyBackupChanged()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetBackupState(w http.ResponseWriter, r *http.Request, jobID string) {
	id := strings.TrimSpace(jobID)
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "备份规则 ID 不能为空")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	if _, err := s.cfg.Store.GetBackupJob(ctx, id); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if s.cfg.Xfer != nil {
		s.cfg.Xfer.SyncBackupTaskStates(ctx)
	}

	states, err := s.cfg.Store.ListBackupStatesByJob(ctx, id)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if states == nil {
		states = []store.BackupState{}
	}
	syncedCount := 0
	failedCount := 0
	for _, st := range states {
		if st.FailCount > 0 {
			failedCount++
		} else {
			syncedCount++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"job_id":       id,
		"total":        len(states),
		"synced_count": syncedCount,
		"failed_count": failedCount,
		"states":       states,
	})
}

func (s *Server) handleListBackupFailures(w http.ResponseWriter, r *http.Request, jobID string) {
	id := strings.TrimSpace(jobID)
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "备份规则 ID 不能为空")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	if _, err := s.cfg.Store.GetBackupJob(ctx, id); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if s.cfg.Xfer != nil {
		s.cfg.Xfer.SyncBackupTaskStates(ctx)
	}

	rows, err := s.cfg.Store.ListBackupFailures(ctx, id)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	failures := make([]BackupFailureDTO, 0, len(rows))
	for _, row := range rows {
		failures = append(failures, BackupFailureDTO{
			RelPath:   row.RelPath,
			FailCount: row.FailCount,
			LastErr:   row.LastErr,
			SyncedAt:  row.SyncedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"job_id":   id,
		"count":    len(failures),
		"failures": failures,
	})
}

func (s *Server) handlePreviewBackupIgnore(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	var req struct {
		LocalDir    string   `json:"local_dir"`
		IgnoreRules string   `json:"ignore_rules"`
		SampleLimit int      `json:"sample_limit"`
		Paths       []string `json:"paths"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}

	localDir := strings.TrimSpace(req.LocalDir)
	if localDir != "" {
		prev, err := xfer.PreviewBackupIgnore(ctx, localDir, req.IgnoreRules, req.SampleLimit)
		if err != nil {
			writeJSONError(w, errs.HTTPStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, BackupIgnorePreviewDTO{
			IncludedCount: prev.IncludedCount,
			IgnoredCount:  prev.IgnoredCount,
			IgnoredSample: prev.IgnoredSample,
		})
		return
	}

	if len(req.Paths) > 0 {
		prev := xfer.PreviewBackupIgnorePaths(req.IgnoreRules, req.Paths, req.SampleLimit)
		writeJSON(w, http.StatusOK, BackupIgnorePreviewDTO{
			IncludedCount: prev.IncludedCount,
			IgnoredCount:  prev.IgnoredCount,
			IgnoredSample: prev.IgnoredSample,
		})
		return
	}

	writeJSONError(w, http.StatusBadRequest, "请填写 local_dir 或提供待评估路径列表 paths")
}
