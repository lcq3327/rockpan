package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/version"
)

const (
	winfspReleasePageURL = "https://github.com/winfsp/winfsp/releases/latest"
	winfspWingetCommand  = "winget install --id WinFsp.WinFsp -e --accept-source-agreements --accept-package-agreements"
	maxWinFspMSIBytes    = 64 * 1024 * 1024
)

// 单测可覆盖该地址指向本地 httptest.Server 桩。
var winfspReleaseAPIURL = "https://api.github.com/repos/winfsp/winfsp/releases/latest"

// WinFspOps 抽象 WinFsp 安装向导的宿主机交互操作，便于跨平台编译与单元测试注入。
type WinFspOps interface {
	OS() string
	Arch() string
	HasWinget() bool
	LaunchWingetInstall() error
	LaunchMSIInstaller(msiPath string) error
}

type winfspRuntimeState struct {
	InstallerState string // idle | running | launched | installed | error
	Method         string // winget | msi | open_release
	MSIName        string
	MSIVersion     string
	Message        string
	LastError      string
	UpdatedAt      int64
}

// WinFspWizardStatusDTO 描述 WinFsp 安装向导状态。
type WinFspWizardStatusDTO struct {
	OS                string `json:"os"`
	Arch              string `json:"arch"`
	Supported         bool   `json:"supported"`
	Installed         bool   `json:"installed"`
	DLLPresent        bool   `json:"dll_present"`
	CompiledIn        bool   `json:"compiled_in"`
	WingetAvailable   bool   `json:"winget_available"`
	ReleasePageURL    string `json:"release_page_url"`
	WingetCommand     string `json:"winget_command"`
	RecommendedMethod string `json:"recommended_method"` // already_ready | winget | msi | manual
	InstallerState    string `json:"installer_state"`    // idle | running | launched | installed | error
	Method            string `json:"method,omitempty"`
	MSIName           string `json:"msi_name,omitempty"`
	MSIVersion        string `json:"msi_version,omitempty"`
	Message           string `json:"message,omitempty"`
	LastError         string `json:"last_error,omitempty"`
	UpdatedAt         int64  `json:"updated_at,omitempty"`
}

// WinFspInstallResponseDTO 描述触发 WinFsp 安装或打开官方发布页的结果。
type WinFspInstallResponseDTO struct {
	OK     bool                  `json:"ok"`
	Status WinFspWizardStatusDTO `json:"status"`
}

var safeFileBaseRe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func sanitizeSafeFilename(raw, fallback string) string {
	base := filepath.Base(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"))
	base = safeFileBaseRe.ReplaceAllString(base, "_")
	base = strings.Trim(base, "._-")
	if base == "" || base == "." || base == ".." {
		return fallback
	}
	if len(base) > 120 {
		base = base[:120]
	}
	return base
}

func (s *Server) winfspOps() WinFspOps {
	if s != nil && s.cfg.WinFspOps != nil {
		return s.cfg.WinFspOps
	}
	return defaultWinFspOps()
}

func (s *Server) resolveInstallerStagingDir() string {
	if s != nil && strings.TrimSpace(s.cfg.StagingDir) != "" {
		return filepath.Join(s.cfg.StagingDir, "installers")
	}
	return filepath.Join(os.TempDir(), "rockpan-installers")
}

func detectDLLPresentFromPreflight(rep platform.PreflightReport) bool {
	if rep.WinFspInstalled {
		return true
	}
	for _, it := range rep.Items {
		if it.Key == "winfsp_optional" {
			cur := strings.ToLower(strings.TrimSpace(it.Current))
			if strings.Contains(cur, "dll") || strings.Contains(cur, "已就绪") {
				return true
			}
		}
	}
	return false
}

func selectWinFspMSIAsset(assets []ghReleaseAsset, arch string) (ghReleaseAsset, bool) {
	var msis []ghReleaseAsset
	for _, a := range assets {
		name := strings.ToLower(strings.TrimSpace(a.Name))
		if strings.HasPrefix(name, "winfsp-") && strings.HasSuffix(name, ".msi") && strings.TrimSpace(a.BrowserDownloadURL) != "" {
			msis = append(msis, a)
		}
	}
	if len(msis) == 0 {
		return ghReleaseAsset{}, false
	}

	targetArch := strings.ToLower(strings.TrimSpace(arch))
	if targetArch == "arm64" {
		for _, a := range msis {
			if strings.Contains(strings.ToLower(a.Name), "arm64") {
				return a, true
			}
		}
		for _, a := range msis {
			if !strings.Contains(strings.ToLower(a.Name), "x86") {
				return a, true
			}
		}
		return msis[0], true
	}

	// amd64 / 默认优先通用 MSI（不含 arm64 与 x86 后缀）
	for _, a := range msis {
		lower := strings.ToLower(a.Name)
		if !strings.Contains(lower, "arm64") && !strings.Contains(lower, "x86") {
			return a, true
		}
	}
	for _, a := range msis {
		if !strings.Contains(strings.ToLower(a.Name), "arm64") {
			return a, true
		}
	}
	return msis[0], true
}

func validateTrustedInstallerURL(raw string) (string, error) {
	clean, err := validateUpdateSourceURL(raw)
	if err != nil {
		return "", err
	}
	if clean == "" {
		return "", errors.New("安装包下载地址为空")
	}
	if updateCheckAllowTestHTTP {
		return clean, nil
	}
	u, err := url.Parse(clean)
	if err != nil {
		return "", errors.New("安装包地址格式非法")
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "github.com" ||
		host == "api.github.com" ||
		host == "objects.githubusercontent.com" ||
		host == "release-assets.githubusercontent.com" ||
		strings.HasSuffix(host, ".githubusercontent.com") {
		return clean, nil
	}
	return "", errors.New("安装包仅允许从 GitHub 官方发布源下载")
}

func (s *Server) buildWinFspStatusDTO(ctx context.Context) WinFspWizardStatusDTO {
	ops := s.winfspOps()
	osName := ops.OS()
	arch := ops.Arch()
	supported := strings.EqualFold(osName, "windows")
	wingetOK := supported && ops.HasWinget()

	var (
		installed  bool
		dllPresent bool
		compiledIn bool
	)
	if s.cfg.Platform != nil {
		if rep, err := s.cfg.Platform.PreflightCheck(ctx); err == nil {
			installed = rep.WinFspInstalled
			compiledIn = rep.WinFspCompiled
			dllPresent = detectDLLPresentFromPreflight(rep)
		}
	}

	recommended := "manual"
	switch {
	case installed:
		recommended = "already_ready"
	case supported && wingetOK:
		recommended = "winget"
	case supported:
		recommended = "msi"
	}

	s.winfspMu.Lock()
	st := s.winfspState
	s.winfspMu.Unlock()

	installerState := st.InstallerState
	if installerState == "" {
		installerState = "idle"
	}
	msg := st.Message
	if installed {
		installerState = "installed"
		if msg == "" {
			msg = "WinFsp 已安装且当前桌面版已启用原生支持，可直接使用 64 位盘符挂载与 >4GB 单文件读写。"
		}
	} else if !supported && msg == "" {
		msg = "当前运行环境非 Windows 桌面端，无需安装 WinFsp。"
	} else if dllPresent && !compiledIn && msg == "" {
		msg = "检测到本机已有 WinFsp DLL，但当前二进制未启用原生 WinFsp 编译支持，请升级正式发布包。"
	}

	return WinFspWizardStatusDTO{
		OS:                osName,
		Arch:              arch,
		Supported:         supported,
		Installed:         installed,
		DLLPresent:        dllPresent,
		CompiledIn:        compiledIn,
		WingetAvailable:   wingetOK,
		ReleasePageURL:    winfspReleasePageURL,
		WingetCommand:     winfspWingetCommand,
		RecommendedMethod: recommended,
		InstallerState:    installerState,
		Method:            st.Method,
		MSIName:           st.MSIName,
		MSIVersion:        st.MSIVersion,
		Message:           msg,
		LastError:         st.LastError,
		UpdatedAt:         st.UpdatedAt,
	}
}

func (s *Server) winfspStatusSnapshot(ctx context.Context) map[string]any {
	dto := s.buildWinFspStatusDTO(ctx)
	return map[string]any{
		"os":                 dto.OS,
		"arch":               dto.Arch,
		"supported":          dto.Supported,
		"installed":          dto.Installed,
		"dll_present":        dto.DLLPresent,
		"compiled_in":        dto.CompiledIn,
		"winget_available":   dto.WingetAvailable,
		"recommended_method": dto.RecommendedMethod,
		"installer_state":    dto.InstallerState,
	}
}

func (s *Server) handleGetWinFspStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, s.buildWinFspStatusDTO(ctx))
}

func (s *Server) handleStartWinFspInstall(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	var req struct {
		Method   string `json:"method"`
		UseProxy bool   `json:"use_proxy"`
	}
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4*1024))
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "读取安装请求参数失败")
			return
		}
		if len(strings.TrimSpace(string(raw))) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				writeJSONError(w, http.StatusBadRequest, "安装请求 JSON 格式非法")
				return
			}
		}
	}

	method := strings.ToLower(strings.TrimSpace(req.Method))
	if method == "" {
		method = "auto"
	}

	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()

	if method == "open_release" {
		if s.cfg.OpenURLFn == nil {
			writeJSONError(w, http.StatusInternalServerError, "当前环境无法打开外部浏览器")
			return
		}
		if err := s.cfg.OpenURLFn(winfspReleasePageURL); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "打开 WinFsp 官方发布页失败："+vault.Redact(err.Error()))
			return
		}
		s.winfspMu.Lock()
		s.winfspState = winfspRuntimeState{
			InstallerState: "launched",
			Method:         "open_release",
			Message:        "已在系统浏览器打开 WinFsp 官方发布页，下载并安装完成后请点击「重新检测」。",
			UpdatedAt:      time.Now().Unix(),
		}
		s.winfspMu.Unlock()
		s.RecordAuditEvent("", "system", "winfsp_install", "open_release", time.Since(start), nil, "open_release")
		writeJSON(w, http.StatusOK, WinFspInstallResponseDTO{
			OK:     true,
			Status: s.buildWinFspStatusDTO(ctx),
		})
		return
	}

	ops := s.winfspOps()
	if !strings.EqualFold(ops.OS(), "windows") {
		writeJSONError(w, http.StatusBadRequest, "WinFsp 一键安装仅支持 Windows 桌面端")
		return
	}

	if method == "auto" {
		if ops.HasWinget() {
			method = "winget"
		} else {
			method = "msi"
		}
	}
	if method != "winget" && method != "msi" {
		writeJSONError(w, http.StatusBadRequest, "不支持的安装方式，可选：auto / winget / msi / open_release")
		return
	}

	s.winfspMu.Lock()
	if s.winfspState.InstallerState == "running" {
		s.winfspMu.Unlock()
		writeJSONError(w, http.StatusConflict, "正在准备或启动 WinFsp 安装程序，请稍候")
		return
	}
	s.winfspState = winfspRuntimeState{
		InstallerState: "running",
		Method:         method,
		Message:        "正在准备 WinFsp 安装流程…",
		UpdatedAt:      time.Now().Unix(),
	}
	s.winfspMu.Unlock()

	setErr := func(httpCode int, errMsg string, rawErr error) {
		safe := vault.Redact(errMsg)
		s.winfspMu.Lock()
		s.winfspState = winfspRuntimeState{
			InstallerState: "error",
			Method:         method,
			Message:        safe,
			LastError:      safe,
			UpdatedAt:      time.Now().Unix(),
		}
		s.winfspMu.Unlock()
		s.RecordAuditEvent("", "system", "winfsp_install", method, time.Since(start), rawErr, "error")
		writeJSONError(w, httpCode, safe)
	}

	if method == "winget" {
		if !ops.HasWinget() {
			setErr(http.StatusBadRequest, "当前系统未检测到 WinGet，请改用「下载官方 MSI 安装」", errors.New("winget missing"))
			return
		}
		if err := ops.LaunchWingetInstall(); err != nil {
			setErr(http.StatusInternalServerError, "启动 WinGet 安装失败："+err.Error(), err)
			return
		}
		s.winfspMu.Lock()
		s.winfspState = winfspRuntimeState{
			InstallerState: "launched",
			Method:         "winget",
			Message:        "已打开 PowerShell 安装窗口执行 WinGet 安装，请在弹出确认后点击「我已完成安装，重新检测」。",
			UpdatedAt:      time.Now().Unix(),
		}
		s.winfspMu.Unlock()
		s.RecordAuditEvent("", "system", "winfsp_install", "winget", time.Since(start), nil, "launched")
		writeJSON(w, http.StatusOK, WinFspInstallResponseDTO{
			OK:     true,
			Status: s.buildWinFspStatusDTO(ctx),
		})
		return
	}

	// method == "msi"
	msiPath, msiName, msiVer, dlErr := s.downloadWinFspMSI(ctx, ops.Arch(), req.UseProxy)
	if dlErr != nil {
		setErr(http.StatusBadGateway, dlErr.Error(), dlErr)
		return
	}
	if err := ops.LaunchMSIInstaller(msiPath); err != nil {
		setErr(http.StatusInternalServerError, "启动 WinFsp 官方 MSI 向导失败："+err.Error(), err)
		return
	}
	s.winfspMu.Lock()
	s.winfspState = winfspRuntimeState{
		InstallerState: "launched",
		Method:         "msi",
		MSIName:        msiName,
		MSIVersion:     msiVer,
		Message:        fmt.Sprintf("已下载并启动 %s 官方安装向导，完成安装后请点击「我已完成安装，重新检测」。", msiName),
		UpdatedAt:      time.Now().Unix(),
	}
	s.winfspMu.Unlock()
	s.RecordAuditEvent("", "system", "winfsp_install", "msi", time.Since(start), nil, "launched")
	writeJSON(w, http.StatusOK, WinFspInstallResponseDTO{
		OK:     true,
		Status: s.buildWinFspStatusDTO(ctx),
	})
}

func (s *Server) downloadWinFspMSI(ctx context.Context, arch string, useProxy bool) (msiPath, msiName, msiVer string, err error) {
	if _, vErr := validateTrustedInstallerURL(winfspReleaseAPIURL); vErr != nil {
		return "", "", "", fmt.Errorf("WinFsp 发布源校验未通过：%w", vErr)
	}
	var proxyURL string
	direct := true
	if useProxy {
		proxyURL, direct = s.resolveEffectiveLoginProxy(ctx, "", "", &useProxy)
		if proxyURL != "" {
			direct = false
		} else {
			direct = true
		}
	}

	rCtx := driver.WithAccountRoute(ctx, driver.AccountRoute{
		DriverName: "winfsp_installer",
		ProxyURL:   proxyURL,
		Direct:     direct,
	})
	metaReq, err := http.NewRequestWithContext(rCtx, http.MethodGet, winfspReleaseAPIURL, nil)
	if err != nil {
		return "", "", "", errors.New("构造 WinFsp 版本查询请求失败")
	}
	metaReq.Header.Set("Accept", "application/vnd.github+json, application/json")
	metaReq.Header.Set("User-Agent", "RockPan/"+strings.TrimSpace(version.Current().Version))

	metaCli := buildUpdateHTTPClient(useProxy, proxyURL)
	metaResp, err := metaCli.Do(metaReq)
	if err != nil {
		return "", "", "", fmt.Errorf("查询 WinFsp 最新版本失败：%s", sanitizeProxyErrorMessage(err.Error(), proxyURL, ""))
	}
	body, rdErr := io.ReadAll(io.LimitReader(metaResp.Body, updateCheckMaxBodyBytes))
	_ = metaResp.Body.Close()
	if metaResp.StatusCode < 200 || metaResp.StatusCode >= 300 || rdErr != nil {
		return "", "", "", fmt.Errorf("读取 WinFsp 发布信息失败（HTTP %d）", metaResp.StatusCode)
	}

	var rel struct {
		TagName string           `json:"tag_name"`
		Assets  []ghReleaseAsset `json:"assets"`
	}
	if err := json.Unmarshal(body, &rel); err != nil {
		return "", "", "", errors.New("解析 WinFsp 发布清单 JSON 失败")
	}
	asset, ok := selectWinFspMSIAsset(rel.Assets, arch)
	if !ok {
		return "", "", "", errors.New("未在 WinFsp 最新发布中找到匹配的 MSI 安装包")
	}
	dlURL, err := validateTrustedInstallerURL(asset.BrowserDownloadURL)
	if err != nil {
		return "", "", "", err
	}

	dlReq, err := http.NewRequestWithContext(rCtx, http.MethodGet, dlURL, nil)
	if err != nil {
		return "", "", "", errors.New("构造 MSI 下载请求失败")
	}
	dlReq.Header.Set("User-Agent", "RockPan/"+strings.TrimSpace(version.Current().Version))
	dlCli := buildUpdateDownloadClient(useProxy, proxyURL, true)
	dlResp, err := dlCli.Do(dlReq)
	if err != nil {
		return "", "", "", fmt.Errorf("下载 WinFsp MSI 失败：%s", sanitizeProxyErrorMessage(err.Error(), proxyURL, ""))
	}
	defer dlResp.Body.Close()
	if dlResp.StatusCode < 200 || dlResp.StatusCode >= 300 {
		return "", "", "", fmt.Errorf("下载 WinFsp MSI 返回 HTTP %d", dlResp.StatusCode)
	}

	installDir := s.resolveInstallerStagingDir()
	if err := os.MkdirAll(installDir, 0o700); err != nil {
		return "", "", "", fmt.Errorf("创建安装包临时目录失败：%w", err)
	}
	safeName := sanitizeSafeFilename(asset.Name, "winfsp-setup.msi")
	if !strings.HasSuffix(strings.ToLower(safeName), ".msi") {
		safeName += ".msi"
	}
	finalPath := filepath.Join(installDir, safeName)
	partPath := finalPath + ".part"
	_ = os.Remove(partPath)

	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", "", "", fmt.Errorf("创建 MSI 临时文件失败：%w", err)
	}
	n, cpErr := io.Copy(f, io.LimitReader(dlResp.Body, maxWinFspMSIBytes+1))
	closeErr := f.Close()
	if cpErr != nil || closeErr != nil {
		_ = os.Remove(partPath)
		return "", "", "", errors.New("写入 WinFsp MSI 安装包失败")
	}
	if n > maxWinFspMSIBytes {
		_ = os.Remove(partPath)
		return "", "", "", errors.New("WinFsp MSI 安装包体积超出安全上限")
	}
	if n < 1024 {
		_ = os.Remove(partPath)
		return "", "", "", errors.New("下载的 WinFsp MSI 文件不完整")
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		return "", "", "", fmt.Errorf("落盘 WinFsp MSI 文件失败：%w", err)
	}
	return finalPath, safeName, strings.TrimSpace(rel.TagName), nil
}
