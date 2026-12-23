package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

// PrefDownloadPathSettings 持久化「默认下载路径」与「下载到上一次路径」偏好的 SQLite pref 键名。
const PrefDownloadPathSettings = "xfer.download_path.v1"

type downloadPathSettingsEnvelope struct {
	DefaultDownloadDir string `json:"default_download_dir"`
	UseLastDownloadDir bool   `json:"use_last_download_dir"`
	LastDownloadDir    string `json:"last_download_dir"`
	UpdatedAt          int64  `json:"updated_at"`
}

// DownloadPathSettingsDTO 为返回给前端的本地下载路径配置及当前生效目录。
type DownloadPathSettingsDTO struct {
	DefaultDownloadDir string `json:"default_download_dir"`
	UseLastDownloadDir bool   `json:"use_last_download_dir"`
	LastDownloadDir    string `json:"last_download_dir"`
	EffectiveDir       string `json:"effective_dir"`
	UpdatedAt          int64  `json:"updated_at"`
}

func computeEffectiveDownloadDir(defaultDir string, useLast bool, lastDir string) string {
	cleanLast := strings.TrimSpace(lastDir)
	cleanDef := strings.TrimSpace(defaultDir)
	if useLast && cleanLast != "" {
		return cleanLast
	}
	return cleanDef
}

func validateOptionalLocalDir(raw, fieldLabel string) (clean string, status int, errMsg string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", 0, ""
	}
	cleanPath, code, msg := validateAndCleanLocalPath(trimmed)
	if msg != "" {
		return "", code, msg
	}
	if isForbiddenRockPanLocalPath(cleanPath) {
		return "", http.StatusForbidden, "禁止将文件下载至 RockPan 内部数据目录"
	}
	if fi, err := os.Stat(cleanPath); err == nil && !fi.IsDir() {
		return "", http.StatusBadRequest, fieldLabel + "不能是文件，请选择文件夹"
	}
	return cleanPath, 0, ""
}

func toDownloadPathSettingsDTO(env downloadPathSettingsEnvelope) DownloadPathSettingsDTO {
	defDir := strings.TrimSpace(env.DefaultDownloadDir)
	lastDir := strings.TrimSpace(env.LastDownloadDir)
	return DownloadPathSettingsDTO{
		DefaultDownloadDir: defDir,
		UseLastDownloadDir: env.UseLastDownloadDir,
		LastDownloadDir:    lastDir,
		EffectiveDir:       computeEffectiveDownloadDir(defDir, env.UseLastDownloadDir, lastDir),
		UpdatedAt:          env.UpdatedAt,
	}
}

func (s *Server) loadDownloadPathSettings(ctx context.Context) (downloadPathSettingsEnvelope, error) {
	var env downloadPathSettingsEnvelope
	if s.cfg.Store == nil {
		return env, nil
	}
	raw, err := s.cfg.Store.GetPref(ctx, PrefDownloadPathSettings)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return env, nil
		}
		return env, err
	}
	if strings.TrimSpace(raw) == "" {
		return env, nil
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return downloadPathSettingsEnvelope{}, nil
	}
	env.DefaultDownloadDir = strings.TrimSpace(env.DefaultDownloadDir)
	env.LastDownloadDir = strings.TrimSpace(env.LastDownloadDir)
	return env, nil
}

func (s *Server) saveDownloadPathEnvelope(ctx context.Context, env downloadPathSettingsEnvelope) error {
	if s.cfg.Store == nil {
		return errors.New("存储服务未启用")
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	return s.cfg.Store.SetPref(ctx, PrefDownloadPathSettings, string(raw))
}

func (s *Server) resolveEffectiveDownloadDir(ctx context.Context) string {
	env, err := s.loadDownloadPathSettings(ctx)
	if err != nil {
		return ""
	}
	return computeEffectiveDownloadDir(env.DefaultDownloadDir, env.UseLastDownloadDir, env.LastDownloadDir)
}

func (s *Server) recordLastDownloadDir(ctx context.Context, rawDir string) {
	if s.cfg.Store == nil {
		return
	}
	clean, _, msg := validateOptionalLocalDir(rawDir, "下载目录")
	if msg != "" || clean == "" {
		return
	}
	env, err := s.loadDownloadPathSettings(ctx)
	if err != nil {
		return
	}
	if env.LastDownloadDir == clean {
		return
	}
	env.LastDownloadDir = clean
	env.UpdatedAt = time.Now().Unix()
	_ = s.saveDownloadPathEnvelope(ctx, env)
}

func (s *Server) handleGetDownloadPathSettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	env, err := s.loadDownloadPathSettings(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toDownloadPathSettingsDTO(env))
}

func (s *Server) handleSaveDownloadPathSettings(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未启用")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var req struct {
		DefaultDownloadDir   *string `json:"default_download_dir"`
		UseLastDownloadDir   *bool   `json:"use_last_download_dir"`
		LastDownloadDir      *string `json:"last_download_dir"`
		ClearLastDownloadDir bool    `json:"clear_last_download_dir"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}

	env, err := s.loadDownloadPathSettings(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if req.DefaultDownloadDir != nil {
		clean, code, msg := validateOptionalLocalDir(*req.DefaultDownloadDir, "默认下载路径")
		if msg != "" {
			writeJSONError(w, code, msg)
			return
		}
		env.DefaultDownloadDir = clean
	}
	if req.UseLastDownloadDir != nil {
		env.UseLastDownloadDir = *req.UseLastDownloadDir
	}
	if req.ClearLastDownloadDir {
		env.LastDownloadDir = ""
	} else if req.LastDownloadDir != nil {
		clean, code, msg := validateOptionalLocalDir(*req.LastDownloadDir, "上一次下载路径")
		if msg != "" {
			writeJSONError(w, code, msg)
			return
		}
		env.LastDownloadDir = clean
	}

	env.UpdatedAt = time.Now().Unix()
	if err := s.saveDownloadPathEnvelope(ctx, env); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toDownloadPathSettingsDTO(env))
}
