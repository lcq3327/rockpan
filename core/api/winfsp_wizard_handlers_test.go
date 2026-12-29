package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

type fakeWinFspPlatform struct {
	rep platform.PreflightReport
}

func (f *fakeWinFspPlatform) PreflightCheck(_ context.Context) (platform.PreflightReport, error) {
	return f.rep, nil
}
func (f *fakeWinFspPlatform) AvailableDriveLetters() ([]string, error) { return []string{"Z:"}, nil }
func (f *fakeWinFspPlatform) Mount(_ context.Context, _ platform.MountRequest) (platform.ActiveMount, error) {
	return platform.ActiveMount{}, nil
}
func (f *fakeWinFspPlatform) Unmount(_ context.Context, _ string) error { return nil }
func (f *fakeWinFspPlatform) UnmountAll(_ context.Context) error        { return nil }
func (f *fakeWinFspPlatform) ListActiveMounts() []platform.ActiveMount  { return nil }

type fakeWinFspOps struct {
	osName       string
	arch         string
	hasWinget    bool
	wingetCalled int
	msiCalled    string
	wingetErr    error
	msiErr       error
}

func (o *fakeWinFspOps) OS() string      { return o.osName }
func (o *fakeWinFspOps) Arch() string    { return o.arch }
func (o *fakeWinFspOps) HasWinget() bool { return o.hasWinget }
func (o *fakeWinFspOps) LaunchWingetInstall() error {
	o.wingetCalled++
	return o.wingetErr
}
func (o *fakeWinFspOps) LaunchMSIInstaller(msiPath string) error {
	o.msiCalled = msiPath
	return o.msiErr
}

func newWinFspTestServer(t *testing.T, plat platform.Platform, ops WinFspOps, openURLFn func(string) error) *Server {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "wf.db"))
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
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v,
		Platform:   plat,
		StagingDir: filepath.Join(tmp, "staging"),
		WinFspOps:  ops,
		OpenURLFn:  openURLFn,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })
	return srv
}

func TestSelectWinFspMSIAssetAndTrustedURL(t *testing.T) {
	assets := []ghReleaseAsset{
		{Name: "winfsp-2.0.23075.msi", BrowserDownloadURL: "https://github.com/winfsp/winfsp/releases/download/v2.0/winfsp-2.0.23075.msi"},
		{Name: "winfsp-2.0.23075-arm64.msi", BrowserDownloadURL: "https://github.com/winfsp/winfsp/releases/download/v2.0/winfsp-2.0.23075-arm64.msi"},
		{Name: "checksums.txt", BrowserDownloadURL: "https://github.com/winfsp/winfsp/releases/download/v2.0/checksums.txt"},
	}

	aAmd, ok := selectWinFspMSIAsset(assets, "amd64")
	if !ok || aAmd.Name != "winfsp-2.0.23075.msi" {
		t.Fatalf("amd64 MSI mismatch: ok=%v asset=%+v", ok, aAmd)
	}
	aArm, ok := selectWinFspMSIAsset(assets, "arm64")
	if !ok || aArm.Name != "winfsp-2.0.23075-arm64.msi" {
		t.Fatalf("arm64 MSI mismatch: ok=%v asset=%+v", ok, aArm)
	}

	prev := updateCheckAllowTestHTTP
	updateCheckAllowTestHTTP = false
	defer func() { updateCheckAllowTestHTTP = prev }()

	if _, err := validateTrustedInstallerURL("https://github.com/winfsp/winfsp/releases/download/v2.0/winfsp.msi"); err != nil {
		t.Fatalf("expected github.com URL to pass: %v", err)
	}
	if _, err := validateTrustedInstallerURL("https://evil.example.com/winfsp.msi"); err == nil {
		t.Fatalf("expected untrusted host to be rejected")
	}
	if _, err := validateTrustedInstallerURL("http://127.0.0.1/winfsp.msi"); err == nil {
		t.Fatalf("expected loopback HTTP URL to be rejected")
	}
}

func TestWinFspWizardStatusAndFlows(t *testing.T) {
	// 1. 非 Windows 环境返回 supported=false，安装请求返回 400。
	nonWinOps := &fakeWinFspOps{osName: "linux", arch: "amd64", hasWinget: false}
	var openedURL string
	nonWinSrv := newWinFspTestServer(t, &fakeWinFspPlatform{}, nonWinOps, func(u string) error {
		openedURL = u
		return nil
	})
	resp, raw := doUpdateJSONReq(t, nonWinSrv, http.MethodGet, "/api/system/winfsp/status", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status failed: %d %s", resp.StatusCode, string(raw))
	}
	var stDTO WinFspWizardStatusDTO
	_ = json.Unmarshal(raw, &stDTO)
	if stDTO.Supported || stDTO.RecommendedMethod != "manual" {
		t.Fatalf("unexpected non-Windows status: %+v", stDTO)
	}
	badResp, _ := doUpdateJSONReq(t, nonWinSrv, http.MethodPost, "/api/system/winfsp/install", map[string]any{"method": "auto"})
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on non-Windows install, got %d", badResp.StatusCode)
	}
	// open_release 在任意平台均可打开官方发布页。
	openResp, _ := doUpdateJSONReq(t, nonWinSrv, http.MethodPost, "/api/system/winfsp/install", map[string]any{"method": "open_release"})
	if openResp.StatusCode != http.StatusOK || openedURL != winfspReleasePageURL {
		t.Fatalf("open_release failed: code=%d url=%q", openResp.StatusCode, openedURL)
	}

	// 2. Windows + WinGet 推荐与一键拉起
	winOps := &fakeWinFspOps{osName: "windows", arch: "amd64", hasWinget: true}
	plat := &fakeWinFspPlatform{
		rep: platform.PreflightReport{
			OS:              "windows",
			WinFspInstalled: false,
			WinFspCompiled:  true,
		},
	}
	winSrv := newWinFspTestServer(t, plat, winOps, nil)
	resp, raw = doUpdateJSONReq(t, winSrv, http.MethodGet, "/api/system/winfsp/status", nil)
	_ = json.Unmarshal(raw, &stDTO)
	if !stDTO.Supported || !stDTO.CompiledIn || stDTO.RecommendedMethod != "winget" {
		t.Fatalf("unexpected Windows winget status: %+v", stDTO)
	}
	wgResp, wgRaw := doUpdateJSONReq(t, winSrv, http.MethodPost, "/api/system/winfsp/install", map[string]any{"method": "auto"})
	if wgResp.StatusCode != http.StatusOK || winOps.wingetCalled != 1 {
		t.Fatalf("winget auto launch failed: code=%d called=%d body=%s", wgResp.StatusCode, winOps.wingetCalled, string(wgRaw))
	}

	// 3. Windows + MSI 下载原子落盘与拉起
	prevHTTP := updateCheckAllowTestHTTP
	prevAPI := winfspReleaseAPIURL
	updateCheckAllowTestHTTP = true
	defer func() {
		updateCheckAllowTestHTTP = prevHTTP
		winfspReleaseAPIURL = prevAPI
	}()

	payload := append([]byte("FAKE-MSI-HEADER-"), []byte(strings.Repeat("X", 2048))...)
	var mockSrv *httptest.Server
	mockSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			writeJSON(w, http.StatusOK, map[string]any{
				"tag_name": "v2.0.23075",
				"assets": []map[string]any{
					{"name": "winfsp-2.0.23075.msi", "browser_download_url": mockSrv.URL + "/winfsp-2.0.23075.msi"},
					{"name": "winfsp-2.0.23075-arm64.msi", "browser_download_url": mockSrv.URL + "/winfsp-arm64.msi"},
				},
			})
		case "/winfsp-2.0.23075.msi":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockSrv.Close()
	winfspReleaseAPIURL = mockSrv.URL + "/latest"

	msiResp, msiRaw := doUpdateJSONReq(t, winSrv, http.MethodPost, "/api/system/winfsp/install", map[string]any{"method": "msi"})
	if msiResp.StatusCode != http.StatusOK {
		t.Fatalf("msi install failed: code=%d body=%s", msiResp.StatusCode, string(msiRaw))
	}
	if winOps.msiCalled == "" || filepath.Base(winOps.msiCalled) != "winfsp-2.0.23075.msi" {
		t.Fatalf("unexpected msi path launched: %q", winOps.msiCalled)
	}
	if fi, err := os.Stat(winOps.msiCalled); err != nil || fi.Size() != int64(len(payload)) {
		t.Fatalf("staged msi invalid: err=%v fi=%v", err, fi)
	}

	// 4. 并发运行态返回 409
	winSrv.winfspMu.Lock()
	winSrv.winfspState.InstallerState = "running"
	winSrv.winfspMu.Unlock()
	cResp, _ := doUpdateJSONReq(t, winSrv, http.MethodPost, "/api/system/winfsp/install", map[string]any{"method": "winget"})
	if cResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 when installer already running, got %d", cResp.StatusCode)
	}
	winSrv.winfspMu.Lock()
	winSrv.winfspState.InstallerState = "idle"
	winSrv.winfspMu.Unlock()

	// 5. 模拟安装完成后的复检
	plat.rep.WinFspInstalled = true
	_, rawAfter := doUpdateJSONReq(t, winSrv, http.MethodGet, "/api/system/winfsp/status", nil)
	var afterDTO WinFspWizardStatusDTO
	_ = json.Unmarshal(rawAfter, &afterDTO)
	if !afterDTO.Installed || afterDTO.InstallerState != "installed" || afterDTO.RecommendedMethod != "already_ready" {
		t.Fatalf("unexpected post-install status: %+v", afterDTO)
	}
}
