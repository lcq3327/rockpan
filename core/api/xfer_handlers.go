package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	stdpath "path"
	"path/filepath"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/xfer"
)

// XferTaskDTO 聚合持久化任务状态与内存实时遥测（零数据库 schema 变更）。
type XferTaskDTO struct {
	store.XferTask
	SpeedBPS        int64  `json:"speed_bps"`
	ETASec          int64  `json:"eta_sec"`
	Reconnects      int    `json:"reconnects"`
	SequentialPlay  bool   `json:"sequential_play"`
	Playable        bool   `json:"playable"`
	PlayableBytes   int64  `json:"playable_bytes"`
	TailPrefetched  bool   `json:"tail_prefetched"`
	ActiveChunks    int    `json:"active_chunks"`
	DoneChunks      int    `json:"done_chunks"`
	TotalChunks     int    `json:"total_chunks"`
	LimitBPS        int64  `json:"limit_bps,omitempty"`
	PausedByNetwork bool   `json:"paused_by_network,omitempty"`
	Stage           string `json:"stage,omitempty"`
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
		var limitBPS int64
		var pausedByNet bool
		if s.cfg.Xfer != nil {
			totC, doneC, actC = s.cfg.Xfer.TaskChunkStats(t.ID)
			limitBPS = s.cfg.Xfer.GetTaskRateLimit(t.ID)
			pausedByNet = t.Status == "paused" && s.cfg.Xfer.IsTaskPausedByNetwork(t.ID)
		}
		dtos[i] = XferTaskDTO{
			XferTask:        t,
			SpeedBPS:        tel.SpeedBPS,
			ETASec:          tel.ETASec,
			Reconnects:      tel.Reconnects,
			SequentialPlay:  tel.SequentialPlay,
			Playable:        tel.Playable,
			PlayableBytes:   tel.PlayableBytes,
			TailPrefetched:  tel.TailPrefetched,
			ActiveChunks:    actC,
			DoneChunks:      doneC,
			TotalChunks:     totC,
			LimitBPS:        limitBPS,
			PausedByNetwork: pausedByNet,
			Stage:           tel.Stage,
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

	direction := strings.TrimSpace(req.Direction)
	localPath := strings.TrimSpace(req.LocalPath)
	vfsPath := strings.TrimSpace(req.VFSPath)
	if direction == "download" && localPath == "" && vfsPath != "" {
		if effDir := s.resolveEffectiveDownloadDir(ctx); effDir != "" {
			leaf := sanitizeLocalLeafName(stdpath.Base(normalizeBrowserVFSPath(vfsPath)))
			if leaf != "" && leaf != "." && leaf != "/" {
				localPath = filepath.Join(effDir, leaf)
			}
		}
	}

	task, err := s.cfg.Xfer.EnqueueWithOptions(ctx, xfer.EnqueueOptions{
		AccountID:      strings.TrimSpace(req.AccountID),
		Direction:      direction,
		LocalPath:      localPath,
		VFSPath:        vfsPath,
		SequentialPlay: req.SequentialPlay,
	})
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if direction == "download" && strings.TrimSpace(task.LocalPath) != "" {
		s.recordLastDownloadDir(ctx, filepath.Dir(task.LocalPath))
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
		Stage:          tel.Stage,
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

func (s *Server) handleCreateCloudXferBatch(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Xfer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "传输引擎未启用")
		return
	}
	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统尚未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	var req struct {
		SrcPaths   []string `json:"src_paths"`
		DstDir     string   `json:"dst_dir"`
		Mode       string   `json:"mode"`
		OnConflict string   `json:"on_conflict"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "跨盘迁移请求参数格式非法")
		return
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode != "copy" && mode != "move" {
		writeJSONError(w, http.StatusBadRequest, "跨盘迁移模式必须为 copy 或 move")
		return
	}
	if len(req.SrcPaths) == 0 {
		writeJSONError(w, http.StatusBadRequest, "请至少选择一个源云端文件或文件夹")
		return
	}
	if hasDotDotSegment(req.DstDir) {
		writeJSONError(w, http.StatusBadRequest, "目标云端路径包含非法越界段 (..)")
		return
	}
	cleanDst := normalizeBrowserVFSPath(req.DstDir)
	if cleanDst == "/" {
		writeJSONError(w, http.StatusBadRequest, "不能直接写入虚拟根目录，请选择具体目标网盘")
		return
	}
	for _, src := range req.SrcPaths {
		if hasDotDotSegment(src) {
			writeJSONError(w, http.StatusBadRequest, "源云端路径包含非法越界段 (..)")
			return
		}
	}

	allowDelete := s.isVFSDeleteAllowed(ctx)
	if mode == "move" && !allowDelete {
		writeJSONErrorWithCode(w, http.StatusForbidden, "delete_gate_disabled", "跨盘移动需要删除源文件，请先开启「云端删除保护开关」")
		return
	}

	res, err := s.cfg.Xfer.EnqueueCloudBatch(ctx, xfer.CloudBatchOptions{
		SrcPaths:       req.SrcPaths,
		DstDir:         cleanDst,
		Move:           mode == "move",
		ConflictPolicy: strings.TrimSpace(req.OnConflict),
		AllowDelete:    allowDelete,
	})
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	s.RecordAuditEvent("", "xfer", "cloud_batch_"+mode, cleanDst, 0, nil, fmt.Sprintf("batch=%s count=%d", res.BatchID, res.EnqueuedCount))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"batch_id":        res.BatchID,
		"mode":            res.Mode,
		"conflict_policy": res.ConflictPolicy,
		"enqueued_count":  res.EnqueuedCount,
		"created_dirs":    res.CreatedDirs,
		"skipped_count":   res.SkippedCount,
		"tasks":           res.Tasks,
	})
}

func (s *Server) handleGetCloudXferSettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	policy := "rename"
	threshold := xfer.DefaultCloudStageThreshold
	if s.cfg.Xfer != nil {
		policy = s.cfg.Xfer.GetCloudConflictPolicy(ctx)
		threshold = s.cfg.Xfer.CloudStageThreshold()
	} else if s.cfg.Store != nil {
		if saved, err := s.cfg.Store.GetPref(ctx, xfer.PrefXferCloudConflictPolicy); err == nil {
			if norm, ok := xfer.NormalizeCloudConflictPolicy(saved); ok {
				policy = norm
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"default_conflict_policy": policy,
		"stage_threshold_bytes":   threshold,
	})
}

func (s *Server) handleSetCloudXferSettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var req struct {
		DefaultConflictPolicy string `json:"default_conflict_policy"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "跨盘设置参数格式非法")
		return
	}
	rawPolicy := strings.TrimSpace(req.DefaultConflictPolicy)
	norm, ok := xfer.NormalizeCloudConflictPolicy(rawPolicy)
	if rawPolicy == "" || !ok {
		writeJSONError(w, http.StatusBadRequest, "不支持的冲突策略（仅允许 rename / skip / overwrite）")
		return
	}

	threshold := xfer.DefaultCloudStageThreshold
	if s.cfg.Xfer != nil {
		var err error
		norm, err = s.cfg.Xfer.SetCloudConflictPolicy(ctx, norm)
		if err != nil {
			writeJSONError(w, errs.HTTPStatus(err), err.Error())
			return
		}
		threshold = s.cfg.Xfer.CloudStageThreshold()
	} else if s.cfg.Store != nil {
		if err := s.cfg.Store.SetPref(ctx, xfer.PrefXferCloudConflictPolicy, norm); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	s.RecordAuditEvent("", "xfer", "set_cloud_conflict_policy", "/", 0, nil, "policy="+norm)
	writeJSON(w, http.StatusOK, map[string]any{
		"default_conflict_policy": norm,
		"stage_threshold_bytes":   threshold,
	})
}
