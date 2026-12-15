package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	prefSearchAutoIndexCfg   = "search.auto_index.v1"
	prefSearchAutoIndexState = "search.auto_index_state.v1"

	defaultSearchIndexInitialDelay = 45 * time.Second
	defaultSearchIndexTickInterval = 2 * time.Minute
	defaultAutoIndexIntervalMin    = 30
	defaultAutoIndexMaxDepth       = 4
	defaultAutoIndexMaxEntries     = 2500
)

// SearchAutoIndexConfig 定义低占用后台空闲增量索引策略配置。
type SearchAutoIndexConfig struct {
	Enabled            bool `json:"enabled"`
	IntervalMinutes    int  `json:"interval_minutes"`
	MaxDepth           int  `json:"max_depth"`
	MaxEntriesPerDrive int  `json:"max_entries_per_drive"`
}

// SearchIndexDriveStatusDTO 描述单个网盘在本地明文全文索引中的覆盖统计与密区隔离状态。
type SearchIndexDriveStatusDTO struct {
	DriveID       string `json:"drive_id"`
	DriveName     string `json:"drive_name"`
	IndexedCount  int64  `json:"indexed_count"`
	LastIndexedAt int64  `json:"last_indexed_at"`
	EncryptedSkip bool   `json:"encrypted_skip"`
	Status        string `json:"status"` // ok | encrypted | disabled | need_relogin | pending
}

// SearchIndexStatusDTO 汇总全盘索引总量、自动后台索引策略及分盘状态。
type SearchIndexStatusDTO struct {
	Config       SearchAutoIndexConfig       `json:"config"`
	TotalIndexed int64                       `json:"total_indexed"`
	Running      bool                        `json:"running"`
	LastRunAt    int64                       `json:"last_run_at"`
	LastError    string                      `json:"last_error,omitempty"`
	Drives       []SearchIndexDriveStatusDTO `json:"drives"`
}

func defaultSearchAutoIndexConfig() SearchAutoIndexConfig {
	return SearchAutoIndexConfig{
		Enabled:            true,
		IntervalMinutes:    defaultAutoIndexIntervalMin,
		MaxDepth:           defaultAutoIndexMaxDepth,
		MaxEntriesPerDrive: defaultAutoIndexMaxEntries,
	}
}

func normalizeSearchAutoIndexConfig(cfg SearchAutoIndexConfig) SearchAutoIndexConfig {
	if cfg.IntervalMinutes < 10 {
		cfg.IntervalMinutes = 10
	} else if cfg.IntervalMinutes > 1440 {
		cfg.IntervalMinutes = 1440
	}
	if cfg.MaxDepth < 1 {
		cfg.MaxDepth = 1
	} else if cfg.MaxDepth > 10 {
		cfg.MaxDepth = 10
	}
	if cfg.MaxEntriesPerDrive < 100 {
		cfg.MaxEntriesPerDrive = 100
	} else if cfg.MaxEntriesPerDrive > 10000 {
		cfg.MaxEntriesPerDrive = 10000
	}
	return cfg
}

func (s *Server) loadSearchAutoIndexConfig(ctx context.Context) SearchAutoIndexConfig {
	def := defaultSearchAutoIndexConfig()
	if s.cfg.Store == nil {
		return def
	}
	raw, err := s.cfg.Store.GetPref(ctx, prefSearchAutoIndexCfg)
	if err != nil || strings.TrimSpace(raw) == "" {
		return def
	}
	var loaded SearchAutoIndexConfig
	if json.Unmarshal([]byte(raw), &loaded) != nil {
		return def
	}
	return normalizeSearchAutoIndexConfig(loaded)
}

func (s *Server) isAutoIndexEnabled(ctx context.Context) bool {
	return s.loadSearchAutoIndexConfig(ctx).Enabled
}

func (s *Server) loadAutoIndexStateMap(ctx context.Context) map[string]int64 {
	out := make(map[string]int64)
	if s.cfg.Store == nil {
		return out
	}
	raw, err := s.cfg.Store.GetPref(ctx, prefSearchAutoIndexState)
	if err != nil || strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func (s *Server) saveAutoIndexStateMap(ctx context.Context, state map[string]int64) {
	if s.cfg.Store == nil {
		return
	}
	b, err := json.Marshal(state)
	if err != nil {
		return
	}
	_ = s.cfg.Store.SetPref(ctx, prefSearchAutoIndexState, string(b))
}

func (s *Server) recordDriveIndexedAt(ctx context.Context, accountID string, ts int64) {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" || s.cfg.Store == nil {
		return
	}
	s.searchIdxMu.Lock()
	defer s.searchIdxMu.Unlock()
	stMap := s.loadAutoIndexStateMap(ctx)
	stMap[accountID] = ts
	s.saveAutoIndexStateMap(ctx, stMap)
}

func (s *Server) recordReindexCompletion(ctx context.Context, targetVFS string) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		return
	}
	nowUnix := time.Now().Unix()
	s.searchIdxLastRun.Store(nowUnix)
	cleanTarget := normalizeBrowserVFSPath(targetVFS)
	s.searchIdxMu.Lock()
	defer s.searchIdxMu.Unlock()
	stMap := s.loadAutoIndexStateMap(ctx)
	for _, b := range s.cfg.VFS.ListMounts() {
		if cleanTarget == "/" || cleanTarget == b.Mount.VFSPath {
			if b.Mount.AccountID != "" {
				stMap[b.Mount.AccountID] = nowUnix
			}
		}
	}
	s.saveAutoIndexStateMap(ctx, stMap)
}

func (s *Server) startSearchIndexer() {
	if s == nil || s.cfg.VFS == nil || s.cfg.Store == nil {
		return
	}
	s.searchIdxMu.Lock()
	defer s.searchIdxMu.Unlock()
	if s.searchIdxCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.searchIdxCancel = cancel
	s.searchIdxWG.Add(1)
	go s.runSearchIndexerLoop(ctx)
}

func (s *Server) stopSearchIndexer() {
	if s == nil {
		return
	}
	s.searchIdxMu.Lock()
	cancel := s.searchIdxCancel
	s.searchIdxCancel = nil
	s.searchIdxMu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.searchIdxWG.Wait()
}

func (s *Server) runSearchIndexerLoop(ctx context.Context) {
	defer s.searchIdxWG.Done()

	initDelay := s.cfg.SearchIndexInitialDelay
	if initDelay <= 0 {
		initDelay = defaultSearchIndexInitialDelay
	}
	tickInterval := s.cfg.SearchIndexTickInterval
	if tickInterval <= 0 {
		tickInterval = defaultSearchIndexTickInterval
	}

	initTimer := time.NewTimer(initDelay)
	select {
	case <-ctx.Done():
		initTimer.Stop()
		return
	case <-initTimer.C:
	}

	passCtx, passCancel := context.WithTimeout(ctx, 45*time.Second)
	_, _ = s.RunIdleIndexPass(passCtx)
	passCancel()

	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c, cancel := context.WithTimeout(ctx, 45*time.Second)
			_, _ = s.RunIdleIndexPass(c)
			cancel()
		}
	}
}

func (s *Server) hasActiveTransfersNow() bool {
	if s.cfg.Xfer == nil {
		return false
	}
	_, sum := s.cfg.Xfer.SnapshotTelemetry(nil)
	return sum.ActiveDownloads+sum.ActiveUploads > 0
}

// RunIdleIndexPass 执行单轮低占用空闲增量索引扫描：每次仅挑选 1 个过期的非密区网盘节流重建索引，严禁写入密区。
func (s *Server) RunIdleIndexPass(ctx context.Context) (int, error) {
	if s == nil || s.cfg.Store == nil || s.cfg.VFS == nil {
		return 0, nil
	}
	cfg := s.loadSearchAutoIndexConfig(ctx)
	if !cfg.Enabled || s.isVaultLocked() || s.hasActiveTransfersNow() {
		return 0, nil
	}
	if !s.searchIdxRunning.CompareAndSwap(false, true) {
		return 0, nil
	}
	defer s.searchIdxRunning.Store(false)

	_, _ = s.cfg.VFS.PurgeEncryptedIndex(ctx, s.cfg.Store)

	accs, err := s.cfg.Store.ListAccounts(ctx)
	if err != nil {
		return 0, err
	}
	mounts, _ := s.cfg.Store.ListMounts(ctx)
	mountByAcc := make(map[string]string, len(mounts))
	mountIDByAcc := make(map[string]string, len(mounts))
	for _, m := range mounts {
		if _, ok := mountByAcc[m.AccountID]; !ok {
			mountByAcc[m.AccountID] = m.VFSPath
			mountIDByAcc[m.AccountID] = m.ID
		}
	}

	s.searchIdxMu.Lock()
	stateMap := s.loadAutoIndexStateMap(ctx)
	s.searchIdxMu.Unlock()

	nowUnix := time.Now().Unix()
	intervalSec := int64(cfg.IntervalMinutes) * 60

	type candidate struct {
		accID         string
		lastIndexedAt int64
	}
	var stale []candidate
	for _, acc := range accs {
		status := strings.ToLower(strings.TrimSpace(acc.Status))
		if status == "disabled" || status == "need_relogin" {
			continue
		}
		if strings.HasPrefix(acc.ID, "shmnt-") {
			continue
		}
		if mid := mountIDByAcc[acc.ID]; mid != "" {
			if cryptEnv, ok := s.loadCryptMountEnvelope(ctx, mid); ok && cryptEnv.Enabled && cryptEnv.ScopePrefix == "" {
				_, _ = s.cfg.Store.DeleteAccountFileIndex(ctx, acc.ID)
				continue
			}
		}
		lastAt := stateMap[acc.ID]
		if lastAt == 0 || nowUnix-lastAt >= intervalSec {
			stale = append(stale, candidate{accID: acc.ID, lastIndexedAt: lastAt})
		}
	}
	if len(stale) == 0 {
		return 0, nil
	}
	sort.Slice(stale, func(i, j int) bool {
		if stale[i].lastIndexedAt != stale[j].lastIndexedAt {
			return stale[i].lastIndexedAt < stale[j].lastIndexedAt
		}
		return stale[i].accID < stale[j].accID
	})

	targetAccID := stale[0].accID
	binding, _, _, bindErr := s.ensureDriveVFSBinding(ctx, targetAccID)
	if bindErr != nil {
		s.searchIdxMu.Lock()
		s.searchIdxLastErr = bindErr.Error()
		s.searchIdxMu.Unlock()
		return 0, bindErr
	}
	if s.cfg.VFS.IsEncryptedPath(binding.Mount.VFSPath) {
		_, _ = s.cfg.Store.DeleteAccountFileIndex(ctx, targetAccID)
		return 0, nil
	}

	res, rErr := s.cfg.VFS.ReindexWithOptions(ctx, s.cfg.Store, binding.Mount.VFSPath, vfs.ReindexOptions{
		MaxDepth:    cfg.MaxDepth,
		MaxEntries:  cfg.MaxEntriesPerDrive,
		PerDirDelay: 50 * time.Millisecond,
	})
	s.searchIdxLastRun.Store(nowUnix)
	if rErr != nil {
		s.searchIdxMu.Lock()
		s.searchIdxLastErr = rErr.Error()
		s.searchIdxMu.Unlock()
		return 0, rErr
	}
	s.searchIdxMu.Lock()
	s.searchIdxLastErr = ""
	s.searchIdxMu.Unlock()
	s.recordDriveIndexedAt(ctx, targetAccID, nowUnix)
	return res.IndexedCount, nil
}

func (s *Server) buildSearchIndexStatusDTO(ctx context.Context) SearchIndexStatusDTO {
	cfg := s.loadSearchAutoIndexConfig(ctx)
	var grouped map[string]int64
	if s.cfg.Store != nil {
		grouped, _ = s.cfg.Store.CountFileIndexGroupedByAccount(ctx)
	}
	s.searchIdxMu.Lock()
	stateMap := s.loadAutoIndexStateMap(ctx)
	lastErr := s.searchIdxLastErr
	s.searchIdxMu.Unlock()

	var total int64
	for _, c := range grouped {
		total += c
	}

	var drives []SearchIndexDriveStatusDTO
	if s.cfg.Store != nil {
		accs, _ := s.cfg.Store.ListAccounts(ctx)
		mounts, _ := s.cfg.Store.ListMounts(ctx)
		mountIDByAcc := make(map[string]string, len(mounts))
		for _, m := range mounts {
			if _, ok := mountIDByAcc[m.AccountID]; !ok {
				mountIDByAcc[m.AccountID] = m.ID
			}
		}
		for _, acc := range accs {
			name := strings.TrimSpace(acc.Label)
			if name == "" {
				name = friendlyDriverTitle(acc.Driver)
			}
			isWholeCrypt := false
			if mid := mountIDByAcc[acc.ID]; mid != "" {
				if cEnv, ok := s.loadCryptMountEnvelope(ctx, mid); ok && cEnv.Enabled && cEnv.ScopePrefix == "" {
					isWholeCrypt = true
				}
			}
			st := "pending"
			cnt := grouped[acc.ID]
			lastAt := stateMap[acc.ID]
			accLow := strings.ToLower(strings.TrimSpace(acc.Status))
			switch {
			case isWholeCrypt:
				st = "encrypted"
			case accLow == "disabled" || accLow == "need_relogin":
				st = accLow
			case lastAt > 0 || cnt > 0:
				st = "ok"
			}
			drives = append(drives, SearchIndexDriveStatusDTO{
				DriveID:       acc.ID,
				DriveName:     name,
				IndexedCount:  cnt,
				LastIndexedAt: lastAt,
				EncryptedSkip: isWholeCrypt,
				Status:        st,
			})
		}
	}

	return SearchIndexStatusDTO{
		Config:       cfg,
		TotalIndexed: total,
		Running:      s.searchIdxRunning.Load(),
		LastRunAt:    s.searchIdxLastRun.Load(),
		LastError:    lastErr,
		Drives:       drives,
	}
}

func (s *Server) handleGetSearchIndexStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, s.buildSearchIndexStatusDTO(ctx))
}

func (s *Server) handleUpdateSearchIndexConfig(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var req struct {
		Enabled            *bool `json:"enabled"`
		IntervalMinutes    *int  `json:"interval_minutes"`
		MaxDepth           *int  `json:"max_depth"`
		MaxEntriesPerDrive *int  `json:"max_entries_per_drive"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSONError(w, http.StatusBadRequest, "索引配置参数格式非法")
		return
	}

	cur := s.loadSearchAutoIndexConfig(ctx)
	if req.Enabled != nil {
		cur.Enabled = *req.Enabled
	}
	if req.IntervalMinutes != nil {
		cur.IntervalMinutes = *req.IntervalMinutes
	}
	if req.MaxDepth != nil {
		cur.MaxDepth = *req.MaxDepth
	}
	if req.MaxEntriesPerDrive != nil {
		cur.MaxEntriesPerDrive = *req.MaxEntriesPerDrive
	}
	cur = normalizeSearchAutoIndexConfig(cur)

	b, err := json.Marshal(cur)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.cfg.Store.SetPref(ctx, prefSearchAutoIndexCfg, string(b)); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.buildSearchIndexStatusDTO(ctx))
}
