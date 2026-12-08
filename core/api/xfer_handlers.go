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

// XferTaskDTO 聚合持久化任务状态与内存实时遥测（零数据库 schema 变更）。
type XferTaskDTO struct {
	store.XferTask
	SpeedBPS       int64 `json:"speed_bps"`
	ETASec         int64 `json:"eta_sec"`
	Reconnects     int   `json:"reconnects"`
	SequentialPlay bool  `json:"sequential_play"`
	Playable       bool  `json:"playable"`
	PlayableBytes  int64 `json:"playable_bytes"`
	TailPrefetched bool  `json:"tail_prefetched"`
	ActiveChunks   int   `json:"active_chunks"`
	DoneChunks     int   `json:"done_chunks"`
	TotalChunks    int   `json:"total_chunks"`
}

func (s *Server) handleListXferTasks(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	tasks, err := s.cfg.Store.ListXferTasks(ctx, 200)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if tasks == nil {
		tasks = []store.XferTask{}
	}

	var telMap map[string]xfer.TaskTelemetry
	var summary xfer.EngineSummary
	if s.cfg.Xfer != nil {
		telMap, summary = s.cfg.Xfer.SnapshotTelemetry(tasks)
	}

	dtos := make([]XferTaskDTO, len(tasks))
	for i, t := range tasks {
		tel := telMap[t.ID]
		var totC, doneC, actC int
		if s.cfg.Xfer != nil {
			totC, doneC, actC = s.cfg.Xfer.TaskChunkStats(t.ID)
		}
		dtos[i] = XferTaskDTO{
			XferTask:       t,
			SpeedBPS:       tel.SpeedBPS,
			ETASec:         tel.ETASec,
			Reconnects:     tel.Reconnects,
			SequentialPlay: tel.SequentialPlay,
			Playable:       tel.Playable,
			PlayableBytes:  tel.PlayableBytes,
			TailPrefetched: tel.TailPrefetched,
			ActiveChunks:   actC,
			DoneChunks:     doneC,
			TotalChunks:    totC,
		}
	}
	speedTier := xfer.SpeedTierNormal
	activeChunkWorkers := 0
	if s.cfg.Xfer != nil {
		speedTier = s.cfg.Xfer.GetSpeedTier()
		activeChunkWorkers = s.cfg.Xfer.TotalActiveChunkWorkers()
	} else if s.cfg.Store != nil {
		if saved, pErr := s.cfg.Store.GetPref(ctx, xfer.PrefXferSpeedTier); pErr == nil {
			if norm, ok := xfer.NormalizeSpeedTier(saved); ok {
				speedTier = norm
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tasks":                dtos,
		"summary":              summary,
		"speed_tier":           speedTier,
		"active_chunk_workers": activeChunkWorkers,
	})
}

func (s *Server) handleCreateXferTask(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Xfer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "传输引擎未启用")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()

	var req struct {
		AccountID      string `json:"account_id"`
		Direction      string `json:"direction"`
		LocalPath      string `json:"local_path"`
		VFSPath        string `json:"vfs_path"`
		SequentialPlay bool   `json:"sequential_play"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}

	task, err := s.cfg.Xfer.EnqueueWithOptions(ctx, xfer.EnqueueOptions{
		AccountID:      strings.TrimSpace(req.AccountID),
		Direction:      strings.TrimSpace(req.Direction),
		LocalPath:      strings.TrimSpace(req.LocalPath),
		VFSPath:        strings.TrimSpace(req.VFSPath),
		SequentialPlay: req.SequentialPlay,
	})
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	tel := s.cfg.Xfer.TaskTelemetry(task.ID, task.DoneBytes, task.TotalBytes)
	writeJSON(w, http.StatusOK, XferTaskDTO{
		XferTask:       task,
		SpeedBPS:       tel.SpeedBPS,
		ETASec:         tel.ETASec,
		Reconnects:     tel.Reconnects,
		SequentialPlay: tel.SequentialPlay,
		Playable:       tel.Playable,
		PlayableBytes:  tel.PlayableBytes,
		TailPrefetched: tel.TailPrefetched,
	})
}

func (s *Server) handlePauseXferTask(w http.ResponseWriter, r *http.Request, taskID string) {
	if s.cfg.Xfer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "传输引擎未启用")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	if err := s.cfg.Xfer.Pause(ctx, taskID); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleResumeXferTask(w http.ResponseWriter, r *http.Request, taskID string) {
	if s.cfg.Xfer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "传输引擎未启用")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	if err := s.cfg.Xfer.Resume(ctx, taskID); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteXferTask(w http.ResponseWriter, r *http.Request, taskID string) {
	deleteTemp := true
	if rawDT := strings.TrimSpace(r.URL.Query().Get("delete_temp")); rawDT != "" {
		switch strings.ToLower(rawDT) {
		case "0", "false":
			deleteTemp = false
		case "1", "true":
			deleteTemp = true
		default:
			writeJSONError(w, http.StatusBadRequest, "delete_temp 参数必须为 0 或 1")
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var err error
	if s.cfg.Xfer != nil {
		err = s.cfg.Xfer.DeleteTask(ctx, taskID, deleteTemp)
	} else {
		err = s.cfg.Store.DeleteXferTask(ctx, taskID)
	}
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"delete_temp": deleteTemp,
	})
}

func (s *Server) handleClearDoneXferTasks(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	if err := s.cfg.Store.ClearFinishedXferTasks(ctx); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetXferSpeedTier(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	tier := xfer.SpeedTierNormal
	activeWorkers := 0
	if s.cfg.Xfer != nil {
		tier = s.cfg.Xfer.GetSpeedTier()
		activeWorkers = s.cfg.Xfer.TotalActiveChunkWorkers()
	} else if s.cfg.Store != nil {
		if saved, err := s.cfg.Store.GetPref(ctx, xfer.PrefXferSpeedTier); err == nil {
			if norm, ok := xfer.NormalizeSpeedTier(saved); ok {
				tier = norm
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tier":                 tier,
		"multiplier":           xfer.SpeedTierMultiplier(tier),
		"active_chunk_workers": activeWorkers,
		"options":              xfer.AllSpeedTierOptions(),
	})
}

func (s *Server) handleSetXferSpeedTier(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var req struct {
		Tier string `json:"tier"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "速度倍率参数格式非法")
		return
	}
	norm, ok := xfer.NormalizeSpeedTier(req.Tier)
	if !ok || strings.TrimSpace(req.Tier) == "" {
		writeJSONError(w, http.StatusBadRequest, "不支持的速度倍率档位（仅允许 eco / normal / turbo）")
		return
	}

	activeWorkers := 0
	if s.cfg.Xfer != nil {
		var err error
		norm, err = s.cfg.Xfer.SetSpeedTier(ctx, norm)
		if err != nil {
			writeJSONError(w, errs.HTTPStatus(err), err.Error())
			return
		}
		activeWorkers = s.cfg.Xfer.TotalActiveChunkWorkers()
	} else if s.cfg.Store != nil {
		if err := s.cfg.Store.SetPref(ctx, xfer.PrefXferSpeedTier, norm); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	s.RecordAuditEvent("", "xfer", "set_speed_tier", "/", 0, nil, "tier="+norm)
	writeJSON(w, http.StatusOK, map[string]any{
		"tier":                 norm,
		"multiplier":           xfer.SpeedTierMultiplier(norm),
		"active_chunk_workers": activeWorkers,
		"options":              xfer.AllSpeedTierOptions(),
	})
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

	var req struct {
		ID           string `json:"id"`
		AccountID    string `json:"account_id"`
		Label        string `json:"label"`
		LocalDir     string `json:"local_dir"`
		RemoteVFSDir string `json:"remote_vfs_dir"`
		Enabled      bool   `json:"enabled"`
		RunNow       bool   `json:"run_now"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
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

	job := store.BackupJob{
		ID:           jobID,
		AccountID:    strings.TrimSpace(req.AccountID),
		Label:        lbl,
		LocalDir:     strings.TrimSpace(req.LocalDir),
		RemoteVFSDir: strings.TrimSpace(req.RemoteVFSDir),
		Enabled:      req.Enabled,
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
