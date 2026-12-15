package logx

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

func TestSafePath(t *testing.T) {
	cases := map[string]string{
		"":                         "d=0:/",
		"/":                        "d=0:/",
		"/movies/2026/avatar.mkv":  "d=3:avatar.mkv",
		`movies\secret_dir\doc.md`: "d=3:doc.md",
	}
	for in, want := range cases {
		if got := SafePath(in); got != want {
			t.Fatalf("SafePath(%q) = %q, want %q", in, got, want)
		}
		if strings.Contains(SafePath(in), "secret_dir") {
			t.Fatalf("SafePath 泄漏了父级目录名: %s", SafePath(in))
		}
	}
}

func TestRedactAndLogrusBridge(t *testing.T) {
	var out bytes.Buffer
	logger := NewLogger(&out, slog.LevelDebug)
	bridge := NewLogrusBridgeWriter(logger)

	oldTok := "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.oldSecretPayload99"
	newTok := "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.newSecretPayload88"
	_, err := bridge.Write([]byte(`time="2026-12-06" level=info msg="[ali_open] token exchange: ` + oldTok + ` -> ` + newTok + `"` + "\n"))
	if err != nil {
		t.Fatalf("bridge.Write 出错: %v", err)
	}

	logged := out.String()
	if strings.Contains(logged, oldTok) || strings.Contains(logged, newTok) {
		t.Fatalf("上游明文 RefreshToken 未被脱敏拦截: %s", logged)
	}
	if !strings.Contains(logged, "eyJh****99") || !strings.Contains(logged, "eyJh****88") {
		t.Fatalf("脱敏格式不符合前4后2约定: %s", logged)
	}
}

func TestOpAttrsFixedSchema(t *testing.T) {
	var out bytes.Buffer
	logger := NewLogger(&out, slog.LevelInfo)

	opErr := errs.Wrap(errs.ErrRateLimited, "BaiduNetdisk", "list", nil)
	logger.Info("driver_call", OpAttrs("acc-01", "BaiduNetdisk", "list", "/private/photos/pic.jpg", 125*time.Millisecond, opErr)...)

	var parsed map[string]any
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatalf("输出非合法 JSON: %v, raw=%s", err, out.String())
	}

	required := map[string]any{
		"account_id": "acc-01",
		"driver":     "BaiduNetdisk",
		"op":         "list",
		"path":       "d=3:pic.jpg",
		"dur_ms":     float64(125),
		"err_class":  "rate_limited",
	}
	for k, want := range required {
		if got := parsed[k]; got != want {
			t.Fatalf("字段 %s = %v, 期望 %v", k, got, want)
		}
	}
}
