package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/logx"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/version"
	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	diagLogRingCapacity   = 256
	diagSchemaVersion     = "1.1"
	diagRedactionPolicyID = "strict-zero-credential-vault-redact"
)

// diagLogRing 维护有界内存结构化脱敏日志环形缓冲，供一键导出诊断包读取最近事件。
type diagLogRing struct {
	mu    sync.Mutex
	lines []string
	next  int
	full  bool
}

func newDiagLogRing(capacity int) *diagLogRing {
	if capacity <= 0 {
		capacity = diagLogRingCapacity
	}
	return &diagLogRing{
		lines: make([]string, capacity),
	}
}

func (r *diagLogRing) Append(rawLine string) {
	if r == nil {
		return
	}
	clean := strings.TrimSpace(vault.Redact(rawLine))
	if clean == "" {
		return
	}
	r.mu.Lock()
	r.lines[r.next] = clean
	r.next = (r.next + 1) % len(r.lines)
	if r.next == 0 {
		r.full = true
	}
	r.mu.Unlock()
}

func (r *diagLogRing) Snapshot() []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.full {
		out := make([]string, r.next)
		copy(out, r.lines[:r.next])
		return out
	}
	out := make([]string, 0, len(r.lines))
	out = append(out, r.lines[r.next:]...)
	out = append(out, r.lines[:r.next]...)
	return out
}

// RecordAuditEvent 按 AGENTS.md §7 固定六字段写入一条已脱敏的结构化运行事件到内存诊断环。
func (s *Server) RecordAuditEvent(accountID, driverName, op, rawPath string, dur time.Duration, err error, detail string) {
	if s == nil || s.diagLogs == nil {
		return
	}
	var buf bytes.Buffer
	lg := logx.NewLogger(&buf, slog.LevelDebug)
	attrs := logx.OpAttrs(accountID, driverName, op, rawPath, dur, err)
	if strings.TrimSpace(detail) != "" {
		attrs = append(attrs, slog.String("detail", vault.Redact(detail)))
	}
	if err != nil {
		lg.Error("rockpan_event", attrs...)
	} else {
		lg.Info("rockpan_event", attrs...)
	}
	s.diagLogs.Append(buf.String())
}

// DiagnosticsSummaryDTO 描述可在界面预览与一键复制的脱敏诊断摘要。
type DiagnosticsSummaryDTO struct {
	GeneratedAt     string   `json:"generated_at"`
	SchemaVersion   string   `json:"schema_version"`
	SummaryText     string   `json:"summary_text"`
	IncludedFiles   []string `json:"included_files"`
	LogCount        int      `json:"log_count"`
	AlertCount      int      `json:"alert_count"`
	RedactionPolicy string   `json:"redaction_policy"`
}

type diagnosticsSnapshot struct {
	GeneratedAt     string
	SummaryText     string
	IncludedFiles   []string
	LogCount        int
	AlertCount      int
	LogLines        []string
	ManifestDoc     map[string]any
	PreflightDoc    map[string]any
	MountsDoc       map[string]any
	DriversHealth   map[string]any
	XferDoc         map[string]any
	PerfRuntimeDoc  map[string]any
}

func (s *Server) handleDiagnosticsSummary(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	snap := s.collectDiagnosticsSnapshot(ctx)
	writeJSON(w, http.StatusOK, DiagnosticsSummaryDTO{
		GeneratedAt:     snap.GeneratedAt,
		SchemaVersion:   diagSchemaVersion,
		SummaryText:     snap.SummaryText,
		IncludedFiles:   snap.IncludedFiles,
		LogCount:        snap.LogCount,
		AlertCount:      snap.AlertCount,
		RedactionPolicy: diagRedactionPolicyID,
	})
}

func (s *Server) handleExportDiagnostics(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	zipBytes, err := s.buildDiagnosticsZip(ctx)
	s.RecordAuditEvent("", "api", "diagnostics_export", "/", time.Since(start), err, "")
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "生成脱敏诊断包失败: "+vault.Redact(err.Error()))
		return
	}

	ts := time.Now().Format("20060102-150405")
	filename := fmt.Sprintf("rockpan-diagnostics-%s.zip", ts)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(zipBytes)
}

func (s *Server) collectDiagnosticsSnapshot(ctx context.Context) diagnosticsSnapshot {
	nowUTC := time.Now().UTC()
	genAt := nowUTC.Format(time.RFC3339)
	verInfo := version.Current()

	// 1. 环境预检与本机网关状态（绝不读取 Gateway.Credentials 或 Vault 密文信封）。
	var preflightRep platform.PreflightReport
	var activeMounts []platform.ActiveMount
	if s.cfg.Platform != nil {
		preflightRep, _ = s.cfg.Platform.PreflightCheck(ctx)
		for i := range preflightRep.Items {
			preflightRep.Items[i].Message = vault.Redact(preflightRep.Items[i].Message)
			preflightRep.Items[i].Current = vault.Redact(preflightRep.Items[i].Current)
		}
		activeMounts = s.cfg.Platform.ListActiveMounts()
	}
	gwAddr := gw.DefaultListenAddr
	if s.cfg.Gateway != nil {
		gwAddr = s.cfg.Gateway.Addr()
	}
	vaultUnlocked := s.cfg.Vault != nil && s.cfg.Vault.IsUnlocked()

	preflightDoc := map[string]any{
		"generated_at":        genAt,
		"os":                  preflightRep.OS,
		"ready":               preflightRep.Ready,
		"backend":             preflightRep.Backend,
		"winfsp_installed":    preflightRep.WinFspInstalled,
		"winfsp_compiled":     preflightRep.WinFspCompiled,
		"is_elevated":         preflightRep.IsElevated,
		"items":               preflightRep.Items,
		"gateway_addr":        gwAddr,
		"vault_unlocked":      vaultUnlocked,
		"active_mounts_count": len(activeMounts),
	}

	// 2. 账号状态机、熔断/降级摘要与健康探针记录（严禁访问 credential 与 vault_meta 表）。
	var accounts []store.Account
	if s.cfg.Store != nil {
		accounts, _ = s.cfg.Store.ListAccounts(ctx)
	}
	accDriverMap := make(map[string]string, len(accounts))
	healthItems := make([]map[string]any, 0, len(accounts))
	unhealthyLines := make([]string, 0)
	alertCount := 0
	for _, a := range accounts {
		accDriverMap[a.ID] = a.Driver
		primary := a.PrimaryDriver
		if primary == "" {
			primary = a.Driver
		}
		var note string
		if v, ok := s.statusNotes.Load(a.ID); ok {
			note, _ = v.(string)
		}
		var lastErrCode string
		var probes []map[string]any
		if s.cfg.Store != nil {
			if rows, pErr := s.cfg.Store.ListRecentProbes(ctx, a.ID, 15); pErr == nil {
				probes = make([]map[string]any, 0, len(rows))
				for i, p := range rows {
					redCode := vault.Redact(p.ErrCode)
					if i == 0 && !p.OK {
						lastErrCode = redCode
					}
					probes = append(probes, map[string]any{
						"ts":         p.TS,
						"ok":         p.OK,
						"latency_ms": p.LatencyMs,
						"err_code":   redCode,
					})
				}
			}
		}
		if a.Status != "ok" && a.Status != "" {
			alertCount++
			unhealthyLines = append(unhealthyLines, fmt.Sprintf("  - %s (%s): status=%s err=%s", a.Driver, a.ID, a.Status, lastErrCode))
		}
		healthItems = append(healthItems, map[string]any{
			"account_id":       a.ID,
			"driver":           a.Driver,
			"label":            vault.Redact(a.Label),
			"primary_driver":   primary,
			"backup_driver":    a.BackupDriver,
			"use_online_api":   a.UseOnlineAPI,
			"proxy_configured": strings.TrimSpace(a.Proxy) != "",
			"proxy_scheme":     extractSafeScheme(a.Proxy),
			"status":           a.Status,
			"status_note":      vault.Redact(note),
			"updated_at":       a.UpdatedAt,
			"recent_probes":    probes,
		})
	}
	for _, it := range preflightRep.Items {
		if it.Status == platform.StatusErr {
			alertCount++
		}
	}
	driversHealthDoc := map[string]any{
		"generated_at": genAt,
		"accounts":     healthItems,
	}

	// 3. 挂载配置与五档场景引擎生效参数快照（路径仅保留 SafePath 层级摘要）。
	actByLetter := make(map[string]bool, len(activeMounts))
	for _, am := range activeMounts {
		actByLetter[strings.ToUpper(am.Letter)] = true
	}
	vfsBindings := make(map[string]vfs.MountBinding)
	if s.cfg.VFS != nil {
		for _, b := range s.cfg.VFS.ListMounts() {
			vfsBindings[b.Mount.VFSPath] = b
		}
	}

	var storedMounts []store.Mount
	if s.cfg.Store != nil {
		storedMounts, _ = s.cfg.Store.ListMounts(ctx)
	}
	mountItems := make([]map[string]any, 0, len(storedMounts))
	for _, m := range storedMounts {
		prof := m.Profile
		lm := m.LinkMode
		inVFS := false
		if live, ok := vfsBindings[m.VFSPath]; ok {
			prof = live.Mount.Profile
			lm = live.Mount.LinkMode
			inVFS = true
		}
		cryptEnv, _ := s.loadCryptMountEnvelope(ctx, m.ID)
		spec := vfs.LookupProfile(prof)
		mountItems = append(mountItems, map[string]any{
			"id":                  m.ID,
			"account_id":          m.AccountID,
			"driver":              accDriverMap[m.AccountID],
			"vfs_path":            m.VFSPath,
			"root_safe_path":      logx.SafePath(m.RootID),
			"letter":              m.Letter,
			"profile":             spec.Name,
			"link_mode":           lm,
			"effective_link_mode": vfs.EffectiveLinkMode(spec.Name, lm),
			"profile_spec":        spec,
			"read_only":           m.ReadOnly,
			"auto_mount":          m.AutoMount,
			"vfs_mounted":         inVFS,
			"os_active":           actByLetter[strings.ToUpper(m.Letter)],
			"crypt_enabled":       cryptEnv.Enabled,
			"crypt_encrypt_names": cryptEnv.EncryptNames,
		})
	}
	mountsDoc := map[string]any{
		"generated_at":     genAt,
		"mounts":           mountItems,
		"profiles_catalog": vfs.AllProfiles(),
	}

	// 4. 断点传输与单向备份任务摘要（完整路径脱敏为 d=<depth>:<basename>）。
	var taskItems []map[string]any
	var backupItems []map[string]any
	if s.cfg.Store != nil {
		if tasks, err := s.cfg.Store.ListXferTasks(ctx, 30); err == nil {
			taskItems = make([]map[string]any, 0, len(tasks))
			for _, t := range tasks {
				taskItems = append(taskItems, map[string]any{
					"id":              t.ID,
					"account_id":      t.AccountID,
					"direction":       t.Direction,
					"local_safe_path": logx.SafePath(t.LocalPath),
					"vfs_safe_path":   logx.SafePath(t.VFSPath),
					"total_bytes":     t.TotalBytes,
					"done_bytes":      t.DoneBytes,
					"status":          t.Status,
					"err_msg":         vault.Redact(t.ErrMsg),
					"updated_at":      t.UpdatedAt,
				})
			}
		}
		if jobs, err := s.cfg.Store.ListBackupJobs(ctx); err == nil {
			backupItems = make([]map[string]any, 0, len(jobs))
			for _, j := range jobs {
				backupItems = append(backupItems, map[string]any{
					"id":              j.ID,
					"account_id":      j.AccountID,
					"label":           vault.Redact(j.Label),
					"local_safe_dir":  logx.SafePath(j.LocalDir),
					"remote_safe_dir": logx.SafePath(j.RemoteVFSDir),
					"enabled":         j.Enabled,
					"last_run_at":     j.LastRunAt,
					"last_status":     vault.Redact(j.LastStatus),
				})
			}
		}
	}
	xferDoc := map[string]any{
		"generated_at": genAt,
		"tasks":        taskItems,
		"backup_jobs":  backupItems,
	}

	// 5. 运行态性能、代理策略（仅方案与开关，零凭据）、更新状态与 WinFsp 摘要。
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)
	uptimeSec := int64(0)
	if !s.startedAt.IsZero() {
		uptimeSec = int64(time.Since(s.startedAt).Seconds())
		if uptimeSec < 0 {
			uptimeSec = 0
		}
	}
	perfResp := s.buildPerfTuningResponse(s.loadPerfTuningConfig(ctx))
	healStats := s.collectStreamHealStats()

	globalProxyEnabled := false
	globalProxyScheme := ""
	if env, pErr := s.loadProxyEnvelope(ctx); pErr == nil {
		globalProxyEnabled = env.Enabled
		if env.Enabled {
			globalProxyScheme = strings.ToLower(strings.TrimSpace(env.Type))
		}
	}
	updCfg := s.loadUpdateCheckConfig(ctx)
	winfspSnap := s.winfspStatusSnapshot(ctx)

	shellInfo := map[string]any{}
	if s.cfg.ExtraDiagInfoFn != nil {
		for k, v := range s.cfg.ExtraDiagInfoFn() {
			if str, ok := v.(string); ok {
				shellInfo[k] = vault.Redact(str)
			} else {
				shellInfo[k] = v
			}
		}
	}

	perfRuntimeDoc := map[string]any{
		"generated_at": genAt,
		"runtime": map[string]any{
			"goroutines":       runtime.NumGoroutine(),
			"heap_alloc_bytes": memStats.HeapAlloc,
			"heap_sys_bytes":   memStats.HeapSys,
			"num_gc":           memStats.NumGC,
			"uptime_sec":       uptimeSec,
		},
		"perf_tuning": perfResp,
		"stream_heal": healStats,
		"network": map[string]any{
			"global_proxy_enabled": globalProxyEnabled,
			"global_proxy_scheme":  globalProxyScheme,
		},
		"external": map[string]any{
			"ffmpeg_detected": strings.TrimSpace(s.currentFFmpegPath()) != "",
		},
		"update": map[string]any{
			"last_status":              updCfg.LastStatus,
			"last_latest_version":      updCfg.LastLatestVersion,
			"use_proxy":                updCfg.UseProxy,
			"custom_source_configured": strings.TrimSpace(updCfg.ReleaseAPIURL) != "",
			"self_update_supported":    s.cfg.SelfUpdateSupported,
		},
		"winfsp":        winfspSnap,
		"desktop_shell": shellInfo,
	}

	// 6. 最近结构化日志（全部逐行强制经过 vault.Redact 清洗兜底）。
	var logLines []string
	if s.diagLogs != nil {
		logLines = append(logLines, s.diagLogs.Snapshot()...)
	}
	if s.cfg.ExtraDiagLogsFn != nil {
		for _, extra := range s.cfg.ExtraDiagLogsFn() {
			clean := strings.TrimSpace(vault.Redact(extra))
			if clean != "" {
				logLines = append(logLines, clean)
			}
		}
	}

	recentErrors := make([]string, 0, 10)
	for i := len(logLines) - 1; i >= 0 && len(recentErrors) < 10; i-- {
		line := logLines[i]
		lower := strings.ToLower(line)
		if strings.Contains(lower, `"level":"error"`) || strings.Contains(lower, "level=error") {
			recentErrors = append(recentErrors, line)
		}
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "RockPan 脱敏诊断摘要 (schema %s)\n", diagSchemaVersion)
	fmt.Fprintf(&sb, "时间: %s\n", genAt)
	fmt.Fprintf(&sb, "版本: %s (%s) | Go: %s | 平台: %s/%s | 运行时长: %ds\n",
		verInfo.Version, verInfo.Commit, verInfo.GoVersion, verInfo.OS, verInfo.Arch, uptimeSec)
	fmt.Fprintf(&sb, "挂载状态: ready=%v | backend=%s | winfsp_installed=%v | winfsp_compiled=%v | 活动盘符=%d\n",
		preflightRep.Ready, preflightRep.Backend, preflightRep.WinFspInstalled, preflightRep.WinFspCompiled, len(activeMounts))
	fmt.Fprintf(&sb, "账号与告警: 网盘数=%d | 告警项=%d | 保险箱已解锁=%v\n",
		len(accounts), alertCount, vaultUnlocked)
	if len(unhealthyLines) > 0 {
		sb.WriteString("异常账号:\n")
		for _, l := range unhealthyLines {
			sb.WriteString(l + "\n")
		}
	}
	fmt.Fprintf(&sb, "性能缓存: VFS=%.1f%% (%d/%d B) | HLS=%.1f%% (%d/%d B) | 观影活跃=%v | 预设=%s\n",
		perfResp.ReadCacheStats.HitRate*100, perfResp.ReadCacheStats.UsedBytes, perfResp.ReadCacheStats.MaxBytes,
		perfResp.HLSCacheStats.HitRate*100, perfResp.HLSCacheStats.UsedBytes, perfResp.HLSCacheStats.MaxBytes,
		perfResp.MediaStreamActive, perfResp.MediaBufferProfile)
	fmt.Fprintf(&sb, "断线自愈: 传输重试=%d | 连接重置=%d | 直链刷新=%d | 分块续传=%d | HLS重试=%d\n",
		healStats.TransportRetries, healStats.IdleConnResets, healStats.LinkRefreshes, healStats.PartialResumes, healStats.HLSRetries)
	fmt.Fprintf(&sb, "网络与组件: 全局代理=%v (%s) | FFmpeg已探测=%v | 自更新支持=%v | 日志条数=%d\n",
		globalProxyEnabled, globalProxyScheme, strings.TrimSpace(s.currentFFmpegPath()) != "", s.cfg.SelfUpdateSupported, len(logLines))
	if len(recentErrors) > 0 {
		sb.WriteString("最近错误事件（最多 10 条）:\n")
		for _, e := range recentErrors {
			sb.WriteString("  " + e + "\n")
		}
	}
	summaryText := vault.Redact(strings.TrimSpace(sb.String()))

	includedFiles := []string{
		"summary.txt",
		"manifest.json",
		"preflight.json",
		"mounts.json",
		"drivers_health.json",
		"xfer_summary.json",
		"perf_runtime.json",
		"recent_logs.jsonl",
	}
	manifestDoc := map[string]any{
		"schema_version":   diagSchemaVersion,
		"app":              "RockPan",
		"app_version":      verInfo.Version,
		"git_commit":       verInfo.Commit,
		"build_time":       verInfo.BuildTime,
		"go_version":       verInfo.GoVersion,
		"os":               verInfo.OS,
		"arch":             verInfo.Arch,
		"generated_at":     genAt,
		"redaction_policy": diagRedactionPolicyID,
		"excluded_tables":  []string{"credential", "vault_meta", "pref(crypt)"},
		"included_files":   includedFiles,
	}

	return diagnosticsSnapshot{
		GeneratedAt:    genAt,
		SummaryText:    summaryText,
		IncludedFiles:  includedFiles,
		LogCount:       len(logLines),
		AlertCount:     alertCount,
		LogLines:       logLines,
		ManifestDoc:    manifestDoc,
		PreflightDoc:   preflightDoc,
		MountsDoc:      mountsDoc,
		DriversHealth:  driversHealthDoc,
		XferDoc:        xferDoc,
		PerfRuntimeDoc: perfRuntimeDoc,
	}
}

func (s *Server) buildDiagnosticsZip(ctx context.Context) ([]byte, error) {
	nowUTC := time.Now().UTC()
	snap := s.collectDiagnosticsSnapshot(ctx)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	if err := writeZipTextEntry(zw, "summary.txt", nowUTC, snap.SummaryText+"\n"); err != nil {
		_ = zw.Close()
		return nil, err
	}

	jsonEntries := []struct {
		name string
		data any
	}{
		{"manifest.json", snap.ManifestDoc},
		{"preflight.json", snap.PreflightDoc},
		{"mounts.json", snap.MountsDoc},
		{"drivers_health.json", snap.DriversHealth},
		{"xfer_summary.json", snap.XferDoc},
		{"perf_runtime.json", snap.PerfRuntimeDoc},
	}
	for _, item := range jsonEntries {
		rawJSON, err := json.MarshalIndent(item.data, "", "  ")
		if err != nil {
			_ = zw.Close()
			return nil, err
		}
		// 对每个归档 JSON 全文再过一遍 vault.Redact() 双保险兜底。
		safeStr := vault.Redact(string(rawJSON)) + "\n"
		if err := writeZipTextEntry(zw, item.name, nowUTC, safeStr); err != nil {
			_ = zw.Close()
			return nil, err
		}
	}

	logsPayload := ""
	if len(snap.LogLines) > 0 {
		logsPayload = strings.Join(snap.LogLines, "\n") + "\n"
	}
	if err := writeZipTextEntry(zw, "recent_logs.jsonl", nowUTC, vault.Redact(logsPayload)); err != nil {
		_ = zw.Close()
		return nil, err
	}

	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeZipTextEntry(zw *zip.Writer, name string, modTime time.Time, content string) error {
	hdr := &zip.FileHeader{
		Name:     name,
		Method:   zip.Deflate,
		Modified: modTime,
	}
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	_, err = w.Write([]byte(content))
	return err
}

func extractSafeScheme(rawProxy string) string {
	trimmed := strings.TrimSpace(rawProxy)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "invalid"
	}
	return strings.ToLower(u.Scheme)
}
