package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

func TestDiagnosticsV11SummaryAndZeroSecretExport(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "diag.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	v := vault.New(sealer)
	env, err := v.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	proxyPass := "PROXY_TOP_SECRET_PASS_889900"
	passCipher, passNonce, err := v.SealCredential(VaultProxyGlobalAAD, []byte(proxyPass))
	if err != nil {
		t.Fatal(err)
	}
	pEnv := driver.NetworkProxyEnvelope{
		Enabled:           true,
		Type:              "socks5",
		Host:              "proxy.internal.test",
		Port:              1080,
		Username:          "alice_secret_user",
		AuthPassCipherB64: base64.RawStdEncoding.EncodeToString(passCipher),
		AuthPassNonceB64:  base64.RawStdEncoding.EncodeToString(passNonce),
	}
	rawProxy, _ := json.Marshal(pEnv)
	_ = st.SetPref(ctx, PrefNetworkProxy, string(rawProxy))

	srv, err := NewServer(Config{
		ListenAddr:          "127.0.0.1:0",
		Store:               st,
		Vault:               v,
		Platform:            &fakeWinFspPlatform{rep: platform.PreflightReport{OS: "windows", Ready: true, Backend: "winfsp", WinFspInstalled: true, WinFspCompiled: true}},
		WinFspOps:           &fakeWinFspOps{osName: "windows", arch: "amd64", hasWinget: true},
		SelfUpdateSupported: true,
		ExtraDiagInfoFn: func() map[string]any {
			return map[string]any{
				"autostart":             true,
				"explorer_context_menu": false,
				"note":                  "access_token=SUPER_LEAK_TOKEN_1234567890",
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close(context.Background())

	// 1. Verify /api/diagnostics/summary
	sumResp, sumRaw := doUpdateJSONReq(t, srv, http.MethodGet, "/api/diagnostics/summary", nil)
	if sumResp.StatusCode != http.StatusOK {
		t.Fatalf("summary failed: %d %s", sumResp.StatusCode, string(sumRaw))
	}
	var sumDTO DiagnosticsSummaryDTO
	if err := json.Unmarshal(sumRaw, &sumDTO); err != nil {
		t.Fatal(err)
	}
	if sumDTO.SchemaVersion != "1.1" || len(sumDTO.IncludedFiles) != 8 {
		t.Fatalf("unexpected summary metadata: %+v", sumDTO)
	}
	if !strings.Contains(sumDTO.SummaryText, "RockPan 脱敏诊断摘要 (schema 1.1)") || !strings.Contains(sumDTO.SummaryText, "socks5") {
		t.Fatalf("summary text missing expected fields: %s", sumDTO.SummaryText)
	}
	if strings.Contains(sumDTO.SummaryText, proxyPass) || strings.Contains(sumDTO.SummaryText, "alice_secret_user") {
		t.Fatalf("summary text leaked proxy secrets: %s", sumDTO.SummaryText)
	}

	// 2. Verify /api/diagnostics/export contains all 8 entries and zero leaked secrets
	expResp, zipBytes := doUpdateJSONReq(t, srv, http.MethodGet, "/api/diagnostics/export", nil)
	if expResp.StatusCode != http.StatusOK {
		t.Fatalf("export failed: %d", expResp.StatusCode)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		text := string(b)
		files[f.Name] = text
		for _, forbidden := range []string{proxyPass, "alice_secret_user", "proxy.internal.test", "SUPER_LEAK_TOKEN_1234567890"} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("diagnostic entry %s leaked %q", f.Name, forbidden)
			}
		}
	}
	for _, must := range []string{"summary.txt", "manifest.json", "preflight.json", "mounts.json", "drivers_health.json", "xfer_summary.json", "perf_runtime.json", "recent_logs.jsonl"} {
		if _, ok := files[must]; !ok {
			t.Fatalf("missing expected diagnostic file %s", must)
		}
	}
	if !strings.Contains(files["perf_runtime.json"], `"self_update_supported": true`) || !strings.Contains(files["perf_runtime.json"], `"global_proxy_scheme": "socks5"`) {
		t.Fatalf("perf_runtime.json missing expected runtime snapshot: %s", files["perf_runtime.json"])
	}
}
