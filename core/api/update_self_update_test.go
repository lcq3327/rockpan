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
	"sync"
	"sync/atomic"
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

func TestPortableSelfUpdateRejectsBundleSelfChecksumAndURLOverride(t *testing.T) {
	prevVer := version.Version
	version.Version = "v2.15.0"
	defer func() { version.Version = prevVer }()

	prevHTTP := updateCheckAllowTestHTTP
	updateCheckAllowTestHTTP = true
	defer func() { updateCheckAllowTestHTTP = prevHTTP }()

	exePayload := append([]byte("MZ"), []byte(strings.Repeat("PE-BODY-", 50))...)
	goodZip, goodZipSum := buildSyntheticUpdateZip(t, exePayload, "", false)
	assetName := "RockPan-v2.16.0-windows-amd64.zip"

	var mockSrv *httptest.Server
	mockSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/no-checksum":
			// 仅返回压缩包资产，不提供独立的 SHA256SUMS.txt 或 asset_sha256（即使压缩包内自带 SHA256SUMS.txt 也不得放行）。
			writeJSON(w, http.StatusOK, map[string]any{
				"tag_name": "v2.16.0",
				"html_url": "https://github.com/lcq3327/rockpan/releases/tag/v2.16.0",
				"assets": []map[string]any{
					{"name": assetName, "browser_download_url": mockSrv.URL + "/" + assetName, "size": len(goodZip)},
				},
			})
		case "/releases/with-checksum":
			writeJSON(w, http.StatusOK, map[string]any{
				"tag_name": "v2.16.0",
				"html_url": "https://github.com/lcq3327/rockpan/releases/tag/v2.16.0",
				"assets": []map[string]any{
					{"name": assetName, "browser_download_url": mockSrv.URL + "/" + assetName, "size": len(goodZip)},
					{"name": "SHA256SUMS.txt", "browser_download_url": mockSrv.URL + "/SHA256SUMS.txt", "size": 100},
				},
			})
		case "/" + assetName:
			_, _ = w.Write(goodZip)
		case "/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  %s\n", goodZipSum, assetName)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSrv.Close()

	srv := newSelfUpdateTestServer(t, nil, func(SelfUpdateApplyRequest) error { return nil })

	// 1. 未执行受控更新检查前，拒绝请求体传入任意下载地址。
	noCandResp, _ := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/download", map[string]any{
		"asset_url":     mockSrv.URL + "/" + assetName,
		"checksums_url": mockSrv.URL + "/SHA256SUMS.txt",
	})
	if noCandResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("未先检查更新时直接传 asset_url 期望 400，实际=%d", noCandResp.StatusCode)
	}

	// 2. 缺少独立外部摘要时，必须拒绝用压缩包内 SHA256SUMS.txt 自证放行。
	cfgResp, _ := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/config", map[string]any{
		"release_api_url": mockSrv.URL + "/releases/no-checksum",
	})
	if cfgResp.StatusCode != http.StatusOK {
		t.Fatalf("save config failed: %d", cfgResp.StatusCode)
	}
	chkResp, _ := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/check", map[string]any{})
	if chkResp.StatusCode != http.StatusOK {
		t.Fatalf("check failed: %d", chkResp.StatusCode)
	}
	dlResp, _ := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/download", map[string]any{})
	if dlResp.StatusCode != http.StatusAccepted {
		t.Fatalf("download start failed: %d", dlResp.StatusCode)
	}
	task, staged := waitForSelfUpdateTerminal(t, srv)
	if task.Status != "error" || staged != nil {
		t.Fatalf("缺少独立外部摘要时不得用包内 SHA256SUMS.txt 放行，实际 task=%+v staged=%+v", task, staged)
	}

	// 3. 已有受控更新检查候选结果时，拒绝请求体覆盖 asset_url / checksums_url / asset_sha256。
	cfgResp2, _ := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/config", map[string]any{
		"release_api_url": mockSrv.URL + "/releases/with-checksum",
	})
	if cfgResp2.StatusCode != http.StatusOK {
		t.Fatalf("save config 2 failed: %d", cfgResp2.StatusCode)
	}
	chkResp2, _ := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/check", map[string]any{})
	if chkResp2.StatusCode != http.StatusOK {
		t.Fatalf("check 2 failed: %d", chkResp2.StatusCode)
	}

	for name, body := range map[string]map[string]any{
		"override_asset_url":     {"asset_url": "https://evil.example.com/RockPan.zip"},
		"override_checksums_url": {"checksums_url": "https://evil.example.com/SHA256SUMS.txt"},
		"override_asset_sha256":  {"asset_sha256": goodZipSum},
	} {
		resp, raw := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/download", body)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("用例 %s 期望 400 拒绝覆盖，实际=%d body=%s", name, resp.StatusCode, string(raw))
		}
	}

	// 4. 传入与候选完全一致的参数（模拟现有前端调用契约）应正常放行并完成校验。
	okResp, okRaw := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/download", map[string]any{
		"target_version": "v2.16.0",
		"asset_name":     assetName,
		"asset_url":      mockSrv.URL + "/" + assetName,
		"checksums_url":  mockSrv.URL + "/SHA256SUMS.txt",
	})
	if okResp.StatusCode != http.StatusAccepted {
		t.Fatalf("传入与受控候选一致的参数期望 202，实际=%d body=%s", okResp.StatusCode, string(okRaw))
	}
	task2, staged2 := waitForSelfUpdateTerminal(t, srv)
	if task2.Status != "ready" || staged2 == nil || staged2.ChecksumSource != "release_sha256sums" {
		t.Fatalf("正常受控下载校验期望 ready + release_sha256sums，实际 task=%+v staged=%+v", task2, staged2)
	}
}

func TestPortableSelfUpdateConcurrentDownloadTOCTOU(t *testing.T) {
	prevVer := version.Version
	version.Version = "v2.15.0"
	defer func() { version.Version = prevVer }()

	prevHTTP := updateCheckAllowTestHTTP
	updateCheckAllowTestHTTP = true
	defer func() { updateCheckAllowTestHTTP = prevHTTP }()

	exePayload := append([]byte("MZ"), []byte(strings.Repeat("PE-BODY-", 50))...)
	goodZip, goodZipSum := buildSyntheticUpdateZip(t, exePayload, "", false)
	assetName := "RockPan-v2.16.0-windows-amd64.zip"

	releaseDownload := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseDownload) }) }
	var downloadHits atomic.Int32
	var mockSrv *httptest.Server
	mockSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			writeJSON(w, http.StatusOK, map[string]any{
				"tag_name": "v2.16.0",
				"html_url": "https://github.com/lcq3327/rockpan/releases/tag/v2.16.0",
				"assets": []map[string]any{
					{"name": assetName, "browser_download_url": mockSrv.URL + "/" + assetName, "size": len(goodZip)},
					{"name": "SHA256SUMS.txt", "browser_download_url": mockSrv.URL + "/SHA256SUMS.txt", "size": 100},
				},
			})
		case "/" + assetName:
			downloadHits.Add(1)
			select {
			case <-releaseDownload:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write(goodZip)
		case "/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  %s\n", goodZipSum, assetName)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSrv.Close()
	defer release()

	srv := newSelfUpdateTestServer(t, nil, func(SelfUpdateApplyRequest) error { return nil })
	cfgResp, _ := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/config", map[string]any{
		"release_api_url": mockSrv.URL + "/releases/latest",
	})
	if cfgResp.StatusCode != http.StatusOK {
		t.Fatalf("save config failed: %d", cfgResp.StatusCode)
	}
	chkResp, _ := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/check", map[string]any{})
	if chkResp.StatusCode != http.StatusOK {
		t.Fatalf("check failed: %d", chkResp.StatusCode)
	}

	// 双并发 POST 同时跨越起跑门闩，断言严格 1 个 202、1 个 409 且仅启动 1 次下载。
	startGate := make(chan struct{})
	statuses := make([]int, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startGate
			resp, _ := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/download", map[string]any{})
			statuses[idx] = resp.StatusCode
		}(i)
	}
	close(startGate)
	wg.Wait()

	var accepted, conflict int
	for _, code := range statuses {
		switch code {
		case http.StatusAccepted:
			accepted++
		case http.StatusConflict:
			conflict++
		}
	}
	if accepted != 1 || conflict != 1 {
		t.Fatalf("并发双 POST 下载期望严格 1 个 202 与 1 个 409，实际 statuses=%v", statuses)
	}

	release()
	task, staged := waitForSelfUpdateTerminal(t, srv)
	if task.Status != "ready" || staged == nil || !staged.Verified {
		t.Fatalf("唯一获胜下载任务应正常完成校验，实际 task=%+v staged=%+v", task, staged)
	}
	if got := downloadHits.Load(); got != 1 {
		t.Fatalf("远端更新包应仅被拉取 1 次，实际 hits=%d", got)
	}
}

func TestPortableSelfUpdateOldTaskDeferDoesNotCancelNewTask(t *testing.T) {
	prevVer := version.Version
	version.Version = "v2.15.0"
	defer func() { version.Version = prevVer }()

	prevHTTP := updateCheckAllowTestHTTP
	updateCheckAllowTestHTTP = true
	defer func() { updateCheckAllowTestHTTP = prevHTTP }()

	exePayload := append([]byte("MZ"), []byte(strings.Repeat("PE-GEN-", 50))...)
	goodZip, goodZipSum := buildSyntheticUpdateZip(t, exePayload, "", false)
	assetName := "RockPan-v2.16.0-windows-amd64.zip"

	var attempt atomic.Int32
	task2Entered := make(chan struct{}, 1)
	releaseTask2 := make(chan struct{})
	var releaseTask2Once sync.Once
	unblockTask2 := func() { releaseTask2Once.Do(func() { close(releaseTask2) }) }

	var task2Canceled atomic.Bool
	var mockSrv *httptest.Server
	mockSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			writeJSON(w, http.StatusOK, map[string]any{
				"tag_name": "v2.16.0",
				"html_url": "https://github.com/lcq3327/rockpan/releases/tag/v2.16.0",
				"assets": []map[string]any{
					{"name": assetName, "browser_download_url": mockSrv.URL + "/" + assetName, "size": len(goodZip)},
					{"name": "SHA256SUMS.txt", "browser_download_url": mockSrv.URL + "/SHA256SUMS.txt", "size": 100},
				},
			})
		case "/" + assetName:
			if attempt.Add(1) == 1 {
				// 第 1 次下载快速失败进入终态 error，验证其 defer 在第 2 次任务启动后执行时不误杀新任务。
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			select {
			case task2Entered <- struct{}{}:
			default:
			}
			select {
			case <-releaseTask2:
				_, _ = w.Write(goodZip)
			case <-r.Context().Done():
				task2Canceled.Store(true)
			}
		case "/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  %s\n", goodZipSum, assetName)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSrv.Close()
	defer unblockTask2()

	srv := newSelfUpdateTestServer(t, nil, func(SelfUpdateApplyRequest) error { return nil })
	task1AtTerminal := make(chan struct{})
	allowTask1Defer := make(chan struct{})
	task1DeferDone := make(chan struct{})
	var releaseTask1Once sync.Once
	unblockTask1 := func() { releaseTask1Once.Do(func() { close(allowTask1Defer) }) }
	defer unblockTask1()
	var task1DeferDoneOnce sync.Once

	srv.selfUpdateMu.Lock()
	srv.selfUpdateOnTerminalHook = func(taskID uint64) {
		if taskID == 1 {
			close(task1AtTerminal)
			<-allowTask1Defer
		}
	}
	srv.selfUpdateOnDeferDoneHook = func(taskID uint64) {
		if taskID == 1 {
			task1DeferDoneOnce.Do(func() { close(task1DeferDone) })
		}
	}
	srv.selfUpdateMu.Unlock()

	if resp, _ := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/config", map[string]any{
		"release_api_url": mockSrv.URL + "/releases/latest",
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("save config failed: %d", resp.StatusCode)
	}
	if resp, _ := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/check", map[string]any{}); resp.StatusCode != http.StatusOK {
		t.Fatalf("check failed: %d", resp.StatusCode)
	}

	// 1. 启动任务 1，等待其写入终态 error 但尚未执行 defer。
	if resp, _ := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/download", map[string]any{}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("task 1 start failed: %d", resp.StatusCode)
	}
	select {
	case <-task1AtTerminal:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待任务 1 到达终态钩子超时")
	}

	// 2. 立即启动任务 2，等待任务 2 进入下载请求阻塞态。
	if resp, raw := doUpdateJSONReq(t, srv, http.MethodPost, "/api/settings/update/download", map[string]any{}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("task 2 start failed: %d %s", resp.StatusCode, string(raw))
	}
	select {
	case <-task2Entered:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待任务 2 进入下载阻塞超时")
	}

	// 3. 放行任务 1 执行 defer，等待确定性钩子确认其 defer 执行完毕，且既不取消任务 2 也不清空全局 selfUpdateCancel。
	unblockTask1()
	select {
	case <-task1DeferDone:
	case <-time.After(5 * time.Second):
		t.Fatalf("等待任务 1 defer 完成超时")
	}

	srv.selfUpdateMu.Lock()
	cancelStillSet := srv.selfUpdateCancel != nil
	curTaskID := srv.selfUpdateTaskID
	srv.selfUpdateMu.Unlock()
	if !cancelStillSet || curTaskID != 2 || task2Canceled.Load() {
		t.Fatalf("任务 1 的 defer 不得误取消任务 2: cancelStillSet=%v taskID=%d canceled=%v", cancelStillSet, curTaskID, task2Canceled.Load())
	}

	// 4. 放行任务 2 下载并验证成功校验就绪。
	unblockTask2()
	task, staged := waitForSelfUpdateTerminal(t, srv)
	if task.Status != "ready" || staged == nil || !staged.Verified {
		t.Fatalf("任务 2 应不受任务 1 defer 干扰并顺利就绪，实际 task=%+v staged=%+v", task, staged)
	}
}
