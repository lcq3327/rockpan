package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

const (
	// PrefPerfTuning 持久化自适应并发、观影带宽让渡与 VFS/HLS 缓存调优参数（零 DB 迁移）。
	PrefPerfTuning = "perf.tuning.v1"

	perfMinYieldBPS   int64 = 256 * 1024
	perfMaxYieldBPS   int64 = 50 * 1024 * 1024
	perfMinCacheMB          = 16
	perfMaxCacheMB          = 512
	perfMinPrefetch         = 0
	perfMaxPrefetch         = 8
	perfMaxReqBytes         = 8 * 1024
)

type perfTuningConfig struct {
	AdaptiveEnabled        bool   `json:"adaptive_enabled"`
	MediaYieldEnabled      bool   `json:"media_yield_enabled"`
	MediaYieldBPS          int64  `json:"media_yield_bps"`
	ReadCacheMaxMB         int    `json:"read_cache_max_mb"`
	ReadCachePrefetchAhead int    `json:"read_cache_prefetch_ahead"`
	MediaBufferProfile     string `json:"media_buffer_profile"`
}

type readCacheStatsDTO struct {
	vfs.ChunkCacheStats
	HitRate float64 `json:"hit_rate"`
}

type hlsCacheStatsDTO struct {
	gw.HLSCacheStats
	HitRate float64 `json:"hit_rate"`
}

type perfTuningResponseDTO struct {
	perfTuningConfig
	MediaStreamActive bool                         `json:"media_stream_active"`
	ReadCacheStats    readCacheStatsDTO            `json:"read_cache_stats"`
	HLSCacheStats     hlsCacheStatsDTO             `json:"hls_cache_stats"`
	AdaptiveMounts    []xfer.AdaptiveMountSnapshot `json:"adaptive_mounts"`
}

func defaultPerfTuningConfig() perfTuningConfig {
	return perfTuningConfig{
		AdaptiveEnabled:        true,
		MediaYieldEnabled:      true,
		MediaYieldBPS:          xfer.DefaultMediaYieldBPS,
		ReadCacheMaxMB:         64,
		ReadCachePrefetchAhead: 3,
		MediaBufferProfile:     "balanced",
	}
}

func applyBufferProfilePreset(cfg *perfTuningConfig, preset string) bool {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "low_mem":
		cfg.MediaBufferProfile = "low_mem"
		cfg.ReadCacheMaxMB = 32
		cfg.ReadCachePrefetchAhead = 1
		return true
	case "balanced":
		cfg.MediaBufferProfile = "balanced"
		cfg.ReadCacheMaxMB = 64
		cfg.ReadCachePrefetchAhead = 3
		return true
	case "cinema":
		cfg.MediaBufferProfile = "cinema"
		cfg.ReadCacheMaxMB = 192
		cfg.ReadCachePrefetchAhead = 6
		return true
	default:
		return false
	}
}

func hlsCacheBytesForProfile(profile string) int64 {
	switch strings.ToLower(strings.TrimSpace(profile)) {
	case "low_mem":
		return 16 * 1024 * 1024
	case "cinema":
		return 96 * 1024 * 1024
	default:
		return 32 * 1024 * 1024
	}
}

func normalizePerfTuningConfig(cfg perfTuningConfig) perfTuningConfig {
	if cfg.MediaYieldBPS <= 0 {
		cfg.MediaYieldBPS = xfer.DefaultMediaYieldBPS
	} else if cfg.MediaYieldBPS < perfMinYieldBPS {
		cfg.MediaYieldBPS = perfMinYieldBPS
	} else if cfg.MediaYieldBPS > perfMaxYieldBPS {
		cfg.MediaYieldBPS = perfMaxYieldBPS
	}
	if cfg.ReadCacheMaxMB <= 0 {
		cfg.ReadCacheMaxMB = 64
	} else if cfg.ReadCacheMaxMB < perfMinCacheMB {
		cfg.ReadCacheMaxMB = perfMinCacheMB
	} else if cfg.ReadCacheMaxMB > perfMaxCacheMB {
		cfg.ReadCacheMaxMB = perfMaxCacheMB
	}
	if cfg.ReadCachePrefetchAhead < perfMinPrefetch {
		cfg.ReadCachePrefetchAhead = perfMinPrefetch
	} else if cfg.ReadCachePrefetchAhead > perfMaxPrefetch {
		cfg.ReadCachePrefetchAhead = perfMaxPrefetch
	}
	switch strings.ToLower(strings.TrimSpace(cfg.MediaBufferProfile)) {
	case "low_mem", "balanced", "cinema":
		cfg.MediaBufferProfile = strings.ToLower(strings.TrimSpace(cfg.MediaBufferProfile))
	default:
		cfg.MediaBufferProfile = "balanced"
	}
	return cfg
}

func calcHitRate(hits, misses uint64) float64 {
	total := hits + misses
	if total == 0 {
		return 0
	}
	return math.Round((float64(hits)/float64(total))*1000) / 1000
}

func (s *Server) loadPerfTuningConfig(ctx context.Context) perfTuningConfig {
	cfg := defaultPerfTuningConfig()
	if s.cfg.Store == nil {
		return cfg
	}
	raw, err := s.cfg.Store.GetPref(ctx, PrefPerfTuning)
	if err != nil || strings.TrimSpace(raw) == "" {
		return cfg
	}
	var loaded perfTuningConfig
	if json.Unmarshal([]byte(raw), &loaded) != nil {
		return cfg
	}
	return normalizePerfTuningConfig(loaded)
}

func (s *Server) applyPerfTuning(cfg perfTuningConfig) {
	cfg = normalizePerfTuningConfig(cfg)
	if s.cfg.Xfer != nil {
		s.cfg.Xfer.SetAdaptiveEnabled(cfg.AdaptiveEnabled)
		s.cfg.Xfer.SetMediaYield(cfg.MediaYieldEnabled, cfg.MediaYieldBPS)
	}
	if s.cfg.VFS != nil && s.cfg.VFS.ReadCache() != nil {
		s.cfg.VFS.ReadCache().Reconfigure(int64(cfg.ReadCacheMaxMB)*1024*1024, cfg.ReadCachePrefetchAhead)
	}
	if s.cfg.Gateway != nil {
		s.cfg.Gateway.SetHLSCacheMaxBytes(hlsCacheBytesForProfile(cfg.MediaBufferProfile))
	}
}

func (s *Server) applyPersistedPerfTuning(ctx context.Context) {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
	}
	s.applyPerfTuning(s.loadPerfTuningConfig(ctx))
}

func (s *Server) buildPerfTuningResponse(cfg perfTuningConfig) perfTuningResponseDTO {
	cfg = normalizePerfTuningConfig(cfg)
	var (
		mediaActive    bool
		readStats      vfs.ChunkCacheStats
		hlsStats       gw.HLSCacheStats
		adaptiveMounts = []xfer.AdaptiveMountSnapshot{}
	)
	if s.cfg.Gateway != nil {
		mediaActive = s.cfg.Gateway.IsMediaStreamActive()
		hlsStats = s.cfg.Gateway.HLSCacheStats()
	}
	if s.cfg.VFS != nil && s.cfg.VFS.ReadCache() != nil {
		readStats = s.cfg.VFS.ReadCache().Stats()
	}
	if s.cfg.Xfer != nil {
		if snaps := s.cfg.Xfer.AdaptiveSnapshot(); snaps != nil {
			adaptiveMounts = snaps
		}
		if en, bps, act := s.cfg.Xfer.GetMediaYield(); act || en {
			if s.cfg.Gateway == nil && act {
				mediaActive = true
			}
			_ = bps
		}
	}
	return perfTuningResponseDTO{
		perfTuningConfig:  cfg,
		MediaStreamActive: mediaActive,
		ReadCacheStats: readCacheStatsDTO{
			ChunkCacheStats: readStats,
			HitRate:         calcHitRate(readStats.Hits, readStats.Misses),
		},
		HLSCacheStats: hlsCacheStatsDTO{
			HLSCacheStats: hlsStats,
			HitRate:       calcHitRate(hlsStats.Hits, hlsStats.Misses),
		},
		AdaptiveMounts: adaptiveMounts,
	}
}

func (s *Server) handleGetPerfTuning(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	cfg := s.loadPerfTuningConfig(ctx)
	writeJSON(w, http.StatusOK, s.buildPerfTuningResponse(cfg))
}

func (s *Server) handleSavePerfTuning(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	var req struct {
		Preset                 *string `json:"preset"`
		AdaptiveEnabled        *bool   `json:"adaptive_enabled"`
		MediaYieldEnabled      *bool   `json:"media_yield_enabled"`
		MediaYieldBPS          *int64  `json:"media_yield_bps"`
		ReadCacheMaxMB         *int    `json:"read_cache_max_mb"`
		ReadCachePrefetchAhead *int    `json:"read_cache_prefetch_ahead"`
		MediaBufferProfile     *string `json:"media_buffer_profile"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, perfMaxReqBytes)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSONError(w, http.StatusBadRequest, "性能调优参数 JSON 格式非法")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	cfg := s.loadPerfTuningConfig(ctx)
	if req.Preset != nil && strings.TrimSpace(*req.Preset) != "" {
		if !applyBufferProfilePreset(&cfg, *req.Preset) {
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("不支持的缓存预设档位 %q（仅允许 low_mem / balanced / cinema）", *req.Preset))
			return
		}
	}
	if req.MediaBufferProfile != nil && strings.TrimSpace(*req.MediaBufferProfile) != "" {
		prof := strings.ToLower(strings.TrimSpace(*req.MediaBufferProfile))
		if prof != "low_mem" && prof != "balanced" && prof != "cinema" {
			writeJSONError(w, http.StatusBadRequest, "media_buffer_profile 仅允许 low_mem / balanced / cinema")
			return
		}
		cfg.MediaBufferProfile = prof
	}
	if req.AdaptiveEnabled != nil {
		cfg.AdaptiveEnabled = *req.AdaptiveEnabled
	}
	if req.MediaYieldEnabled != nil {
		cfg.MediaYieldEnabled = *req.MediaYieldEnabled
	}
	if req.MediaYieldBPS != nil {
		if *req.MediaYieldBPS < 0 {
			writeJSONError(w, http.StatusBadRequest, "media_yield_bps 不能为负数")
			return
		}
		cfg.MediaYieldBPS = *req.MediaYieldBPS
	}
	if req.ReadCacheMaxMB != nil {
		if *req.ReadCacheMaxMB < perfMinCacheMB || *req.ReadCacheMaxMB > perfMaxCacheMB {
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("read_cache_max_mb 需在 %d～%d MB 范围内", perfMinCacheMB, perfMaxCacheMB))
			return
		}
		cfg.ReadCacheMaxMB = *req.ReadCacheMaxMB
	}
	if req.ReadCachePrefetchAhead != nil {
		if *req.ReadCachePrefetchAhead < perfMinPrefetch || *req.ReadCachePrefetchAhead > perfMaxPrefetch {
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("read_cache_prefetch_ahead 需在 %d～%d 块范围内", perfMinPrefetch, perfMaxPrefetch))
			return
		}
		cfg.ReadCachePrefetchAhead = *req.ReadCachePrefetchAhead
	}
	cfg = normalizePerfTuningConfig(cfg)

	raw, err := json.Marshal(cfg)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if err := s.cfg.Store.SetPref(ctx, PrefPerfTuning, string(raw)); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.applyPerfTuning(cfg)
	s.RecordAuditEvent("", "perf", "update_tuning", "/", 0, nil,
		fmt.Sprintf("profile=%s adaptive=%t yield=%t cache_mb=%d pf=%d", cfg.MediaBufferProfile, cfg.AdaptiveEnabled, cfg.MediaYieldEnabled, cfg.ReadCacheMaxMB, cfg.ReadCachePrefetchAhead))
	writeJSON(w, http.StatusOK, s.buildPerfTuningResponse(cfg))
}

func (s *Server) handleClearPerfCache(w http.ResponseWriter, r *http.Request) {
	var cleared int64
	if s.cfg.VFS != nil && s.cfg.VFS.ReadCache() != nil {
		cleared += s.cfg.VFS.ReadCache().Clear()
	}
	if s.cfg.Gateway != nil {
		cleared += s.cfg.Gateway.ClearHLSCache()
	}
	s.RecordAuditEvent("", "perf", "clear_cache", "/", 0, nil, fmt.Sprintf("cleared_bytes=%d", cleared))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"cleared_bytes": cleared,
	})
}
