package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/version"
)

func buildSyntheticUpdateZip(t *testing.T, exeContent []byte, overrideExeSum string, includeSlip bool) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	if includeSlip {
		w, _ := zw.Create("../evil.txt")
		_, _ = w.Write([]byte("nope"))
	}

	exeSumBytes := sha256.Sum256(exeContent)
	exeSum := hex.EncodeToString(exeSumBytes[:])
	if overrideExeSum != "" {
		exeSum = overrideExeSum
	}

	ew, err := zw.Create("RockPan.exe")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = ew.Write(exeContent)

	lic, _ := zw.Create("LICENSE")
	_, _ = lic.Write([]byte("AGPL-3.0"))

	sums, _ := zw.Create("SHA256SUMS.txt")
	_, _ = fmt.Fprintf(sums, "%s  RockPan.exe\n", exeSum)

	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zipBytes := buf.Bytes()
	zSum := sha256.Sum256(zipBytes)
	return zipBytes, hex.EncodeToString(zSum[:])
}

func newSelfUpdateTestServer(t *testing.T, writableErr error, applyFn func(SelfUpdateApplyRequest) error) *Server {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "upd.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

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

	srv, err := NewServer(Config{
		ListenAddr:          "127.0.0.1:0",
		Store:               st,
		Vault:               v,
		StagingDir:          filepath.Join(tmp, "staging"),
		SelfUpdateSupported: true,
		CheckExeWritableFn: func() error {
			return writableErr
		},
		ApplySelfUpdateFn: applyFn,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })
	return srv
}

func waitForSelfUpdateTerminal(t *testing.T, srv *Server) (SelfUpdateStateDTO, *StagedUpdateDTO) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		staged, task := srv.snapshotSelfUpdateForSettings()
		if task != nil && (task.Status == "ready" || task.Status == "error") {
			return *task, staged
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for self update task")
	return SelfUpdateStateDTO{}, nil
}

func TestPortableSelfUpdateEndToEndAndTamperRejection(t *testing.T) {
	prevVer := version.Version
	version.Version = "v2.15.0"
	defer func() { version.Version = prevVer }()

	prevHTTP := updateCheckAllowTestHTTP
	updateCheckAllowTestHTTP = true
	defer func() { updateCheckAllowTestHTTP = prevHTTP }()

	exePayload := append([]byte("MZ"), []byte(strings.Repeat("PE-BODY-", 50))...)
	exeSumRaw := sha256.Sum256(exePayload)
	wantExeSum := hex.EncodeToString(exeSumRaw[:])

	goodZip, goodZipSum := buildSyntheticUpdateZip(t, exePayload, "", false)
	badInnerZip, badInnerZipSum := buildSyntheticUpdateZip(t, exePayload, strings.Repeat("a", 64), false)
	slipZip, slipZipSum := buildSyntheticUpdateZip(t, exePayload, "", true)

	curZip := goodZip
	curOuterSum := goodZipSum
	assetName := "RockPan-v2.16.0-windows-amd64.zip"

	var mockSrv *httptest.Server
	mockSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			writeJSON(w, http.StatusOK, map[string]any{
				"tag_name": "v2.16.0",
				"html_url": "https://github.com/lcq3327/rockpan/releases/tag/v2.16.0",
				"body":     "### 新增\n- 测试更新",
				"assets": []map[string]any{
					{"name": assetName, "browser_download_url": mockSrv.URL + "/" + assetName, "size": len(curZip)},
					{"name": "SHA256SUMS.txt", "browser_download_url": mockSrv.URL + "/SHA256SUMS.txt", "size": 100},
				},
			})
		case "/" + assetName:
			_, _ = w.Write(curZip)
		case "/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  %s\n", curOuterSum, assetName)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSrv.Close()

	var appliedReq SelfUpdateApplyRequest
	srv := newSelfUpdateTestServer(t, nil, func(req SelfUpdateApplyRequest) error {
		appliedReq = req
		return nil
	})

	// 1. Check updates selects portable zip + checksums
	cfgResp, _ := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/config", map[string]any{
		"release_api_url": mockSrv.URL + "/releases/latest",
	})
	if cfgResp.StatusCode != http.StatusOK {
		t.Fatalf("save config failed: %d", cfgResp.StatusCode)
	}
	chkResp, chkRaw := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/check", map[string]any{})
	if chkResp.StatusCode != http.StatusOK {
		t.Fatalf("check failed: %d %s", chkResp.StatusCode, string(chkRaw))
	}
	var chkDTO UpdateCheckResultDTO
	_ = json.Unmarshal(chkRaw, &chkDTO)
	if !chkDTO.CanSelfUpdate || chkDTO.AssetName != assetName || chkDTO.ChecksumsURL == "" {
		t.Fatalf("unexpected check result: %+v", chkDTO)
	}

	// 2. Tampered outer SHA-256 rejected
	curZip = goodZip
	curOuterSum = strings.Repeat("0", 64)
	dlResp, _ := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/download", map[string]any{})
	if dlResp.StatusCode != http.StatusAccepted {
		t.Fatalf("download outer-tamper start failed: %d", dlResp.StatusCode)
	}
	task, staged := waitForSelfUpdateTerminal(t, srv)
	if task.Status != "error" || staged != nil {
		t.Fatalf("expected outer checksum tamper rejection, got task=%+v staged=%+v", task, staged)
	}

	// 3. Tampered inner RockPan.exe SHA-256 rejected
	curZip = badInnerZip
	curOuterSum = badInnerZipSum
	dlResp, _ = doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/download", map[string]any{})
	if dlResp.StatusCode != http.StatusAccepted {
		t.Fatalf("download inner-tamper start failed: %d", dlResp.StatusCode)
	}
	task, staged = waitForSelfUpdateTerminal(t, srv)
	if task.Status != "error" || staged != nil {
		t.Fatalf("expected inner checksum tamper rejection, got task=%+v staged=%+v", task, staged)
	}

	// 4. Zip-Slip entry rejected
	curZip = slipZip
	curOuterSum = slipZipSum
	dlResp, _ = doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/download", map[string]any{})
	if dlResp.StatusCode != http.StatusAccepted {
		t.Fatalf("download zip-slip start failed: %d", dlResp.StatusCode)
	}
	task, staged = waitForSelfUpdateTerminal(t, srv)
	if task.Status != "error" || staged != nil {
		t.Fatalf("expected zip-slip rejection, got task=%+v staged=%+v", task, staged)
	}

	// 5. Download valid package, verify outer + inner SHA-256, stage, and apply
	curZip = goodZip
	curOuterSum = goodZipSum
	dlResp, dlRaw := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/download", map[string]any{})
	if dlResp.StatusCode != http.StatusAccepted {
		t.Fatalf("download expected 202, got %d %s", dlResp.StatusCode, string(dlRaw))
	}
	task, staged = waitForSelfUpdateTerminal(t, srv)
	if task.Status != "ready" || staged == nil || !staged.Verified || staged.ExeSHA256 != wantExeSum {
		t.Fatalf("expected verified staged update, got task=%+v staged=%+v", task, staged)
	}
	appResp, appRaw := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/apply", map[string]any{})
	if appResp.StatusCode != http.StatusOK {
		t.Fatalf("apply failed: %d %s", appResp.StatusCode, string(appRaw))
	}
	if appliedReq.ExpectedExeSHA256 != wantExeSum || appliedReq.TargetVersion != "v2.16.0" {
		t.Fatalf("unexpected apply request: %+v", appliedReq)
	}
	if _, err := os.Stat(filepath.Join(appliedReq.BundleDir, "LICENSE")); err != nil {
		t.Fatalf("expected compliance LICENSE extracted into bundle dir: %v", err)
	}

	// 6. Unwritable exe dir rejected cleanly with 400
	roSrv := newSelfUpdateTestServer(t, errors.New("access denied"), nil)
	roResp, roRaw := doUpdateJSONReq(t, roSrv, http.MethodPost, "/api/settings/update/download", map[string]any{
		"asset_url": mockSrv.URL + "/" + assetName,
	})
	if roResp.StatusCode != http.StatusBadRequest || !strings.Contains(string(roRaw), "不可写") {
		t.Fatalf("expected 400 unwritable message, got %d %s", roResp.StatusCode, string(roRaw))
	}
}
