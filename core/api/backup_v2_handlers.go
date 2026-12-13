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
)

// BackupSaveV2Request 冻结备份引擎 2.0 规则保存参数（S7-02 激活 Cron/mirror 二次确认/忽略规则/Hash/仅 Wi-Fi）。
type BackupSaveV2Request struct {
	ID            string `json:"id"`
	AccountID     string `json:"account_id"`
	Label         string `json:"label"`
	LocalDir      string `json:"local_dir"`
	RemoteVFSDir  string `json:"remote_vfs_dir"`
	Enabled       bool   `json:"enabled"`
	RunNow        bool   `json:"run_now"`
	ScheduleCron  string `json:"schedule_cron"`
	DeletePolicy  string `json:"delete_policy"` // keep | mirror
	ConfirmMirror string `json:"confirm_mirror"`
	IgnoreRules   string `json:"ignore_rules"`
	VerifyHash    *bool  `json:"verify_hash"`
	WifiOnly      bool   `json:"wifi_only"`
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
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}
	if strings.TrimSpace(req.AccountID) == "" || strings.TrimSpace(req.LocalDir) == "" || strings.TrimSpace(req.RemoteVFSDir) == "" {
		writeJSONError(w, http.StatusBadRequest, "请选择目标网盘账号，并填写本地源文件夹与网盘挂载目录")
		return
	}

	jobID := strings.TrimSpace(req.ID)
	if jobID == "" {
		suf, _ := randomHex(5)
		jobID = "bk-" + suf
	}
	lbl := strings.TrimSpace(req.Label)
	if lbl == "" {
		lbl = "本地单向备份-" + jobID[len(jobID)-4:]
	}

	verifyHash := true
	if req.VerifyHash != nil {
		verifyHash = *req.VerifyHash
	}
	job := store.BackupJob{
		ID:           jobID,
		AccountID:    strings.TrimSpace(req.AccountID),
		Label:        lbl,
		LocalDir:     strings.TrimSpace(req.LocalDir),
		RemoteVFSDir: strings.TrimSpace(req.RemoteVFSDir),
		Enabled:      req.Enabled,
		ScheduleCron: strings.TrimSpace(req.ScheduleCron),
		DeletePolicy: strings.TrimSpace(req.DeletePolicy),
		IgnoreRules:  req.IgnoreRules,
		VerifyHash:   verifyHash,
		WifiOnly:     req.WifiOnly,
	}
	if err := s.cfg.Store.SaveBackupJob(ctx, job); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	resp := map[string]any{"id": jobID}
	if req.RunNow && s.cfg.Xfer != nil {
		sum, runErr := s.cfg.Xfer.RunBackupJob(ctx, jobID)
		if runErr != nil {
			writeJSONError(w, errs.HTTPStatus(runErr), runErr.Error())
			return
		}
		resp["summary"] = sum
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

	sum, err := s.cfg.Xfer.RunBackupJob(ctx, jobID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleDeleteBackupJob(w http.ResponseWriter, r *http.Request, jobID string) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	if err := s.cfg.Store.DeleteBackupJob(ctx, jobID); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetBackupState(w http.ResponseWriter, _ *http.Request, _ string) {
	writeJSONError(w, http.StatusNotImplemented, "备份增量状态查询将在 S7-02 实现")
}

func (s *Server) handleListBackupFailures(w http.ResponseWriter, _ *http.Request, _ string) {
	writeJSONError(w, http.StatusNotImplemented, "备份失败明细查询将在 S7-02 实现")
}

func (s *Server) handlePreviewBackupIgnore(w http.ResponseWriter, _ *http.Request) {
	writeJSONError(w, http.StatusNotImplemented, "忽略规则干跑预览将在 S7-02 实现")
}
