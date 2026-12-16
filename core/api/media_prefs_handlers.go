package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

const (
	mediaRateMin     = 0.5
	mediaRateMax     = 3.0
	mediaVolMin      = 0.0
	mediaVolMax      = 1.0
	mediaSubLangMax  = 24
	mediaPrefsMaxReq = 8 * 1024
)

// MediaPrefsDTO 描述播放器全局偏好（倍速记忆、自动连播、默认字幕语言与音量）。
type MediaPrefsDTO struct {
	PlaybackRate float64 `json:"playback_rate"`
	AutoPlayNext bool    `json:"auto_play_next"`
	SubtitleLang string  `json:"subtitle_lang"`
	Volume       float64 `json:"volume"`
}

var (
	mediaPrefsMuMap      sync.Map
	fallbackMediaPrefsMu sync.Mutex
)

func mediaPrefsMutexFor(s *Server) *sync.Mutex {
	if s == nil {
		return &fallbackMediaPrefsMu
	}
	v, _ := mediaPrefsMuMap.LoadOrStore(s, &sync.Mutex{})
	return v.(*sync.Mutex)
}

func defaultMediaPrefs() MediaPrefsDTO {
	return MediaPrefsDTO{
		PlaybackRate: 1.0,
		AutoPlayNext: true,
		SubtitleLang: "zh",
		Volume:       1.0,
	}
}

func clampMediaFloat(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return math.Round(v*1000) / 1000
}

func sanitizeMediaSubtitleLang(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(raw))
	runes := []rune(cleaned)
	if len(runes) > mediaSubLangMax {
		return string(runes[:mediaSubLangMax])
	}
	return cleaned
}

func normalizeStoredMediaPrefs(raw string) MediaPrefsDTO {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultMediaPrefs()
	}
	var parsed struct {
		PlaybackRate *float64 `json:"playback_rate"`
		AutoPlayNext *bool    `json:"auto_play_next"`
		SubtitleLang *string  `json:"subtitle_lang"`
		Volume       *float64 `json:"volume"`
	}
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return defaultMediaPrefs()
	}
	out := defaultMediaPrefs()
	if parsed.PlaybackRate != nil && !math.IsNaN(*parsed.PlaybackRate) && !math.IsInf(*parsed.PlaybackRate, 0) {
		out.PlaybackRate = clampMediaFloat(*parsed.PlaybackRate, mediaRateMin, mediaRateMax)
	}
	if parsed.AutoPlayNext != nil {
		out.AutoPlayNext = *parsed.AutoPlayNext
	}
	if parsed.SubtitleLang != nil {
		out.SubtitleLang = sanitizeMediaSubtitleLang(*parsed.SubtitleLang)
	}
	if parsed.Volume != nil && !math.IsNaN(*parsed.Volume) && !math.IsInf(*parsed.Volume, 0) {
		out.Volume = clampMediaFloat(*parsed.Volume, mediaVolMin, mediaVolMax)
	}
	return out
}

func (s *Server) handleGetMediaPrefs(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSON(w, http.StatusOK, defaultMediaPrefs())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	mu := mediaPrefsMutexFor(s)
	mu.Lock()
	raw, err := s.cfg.Store.GetPref(ctx, store.PrefMediaPrefs)
	mu.Unlock()

	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			writeJSON(w, http.StatusOK, defaultMediaPrefs())
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, normalizeStoredMediaPrefs(raw))
}

func (s *Server) handleSaveMediaPrefs(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, mediaPrefsMaxReq+1))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取媒体偏好请求体失败")
		return
	}
	if len(rawBody) > mediaPrefsMaxReq {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "媒体偏好配置体积超出限制")
		return
	}
	trimmedBody := strings.TrimSpace(string(rawBody))
	if trimmedBody == "" || trimmedBody == "null" {
		writeJSONError(w, http.StatusBadRequest, "媒体偏好 JSON 请求体不能为空")
		return
	}

	var req struct {
		PlaybackRate *float64 `json:"playback_rate"`
		AutoPlayNext *bool    `json:"auto_play_next"`
		SubtitleLang *string  `json:"subtitle_lang"`
		Volume       *float64 `json:"volume"`
	}
	if err := json.Unmarshal(rawBody, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "媒体偏好 JSON 参数格式非法")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	mu := mediaPrefsMutexFor(s)
	mu.Lock()
	defer mu.Unlock()

	prefs := defaultMediaPrefs()
	if existingRaw, gErr := s.cfg.Store.GetPref(ctx, store.PrefMediaPrefs); gErr == nil {
		prefs = normalizeStoredMediaPrefs(existingRaw)
	}

	if req.PlaybackRate != nil {
		if math.IsNaN(*req.PlaybackRate) || math.IsInf(*req.PlaybackRate, 0) {
			writeJSONError(w, http.StatusBadRequest, "playback_rate 必须为有限数值")
			return
		}
		prefs.PlaybackRate = clampMediaFloat(*req.PlaybackRate, mediaRateMin, mediaRateMax)
	}
	if req.AutoPlayNext != nil {
		prefs.AutoPlayNext = *req.AutoPlayNext
	}
	if req.SubtitleLang != nil {
		prefs.SubtitleLang = sanitizeMediaSubtitleLang(*req.SubtitleLang)
	}
	if req.Volume != nil {
		if math.IsNaN(*req.Volume) || math.IsInf(*req.Volume, 0) {
			writeJSONError(w, http.StatusBadRequest, "volume 必须为有限数值")
			return
		}
		prefs.Volume = clampMediaFloat(*req.Volume, mediaVolMin, mediaVolMax)
	}

	encoded, err := json.Marshal(prefs)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.cfg.Store.SetPref(ctx, store.PrefMediaPrefs, string(encoded)); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, prefs)
}
