package api

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/version"
)

const (
	maxPortableUpdateZipBytes = 128 * 1024 * 1024
	maxPortableExeBytes       = 128 * 1024 * 1024
	maxChecksumsFileBytes     = 256 * 1024
	maxComplianceFileBytes    = 8 * 1024 * 1024
)

var updateComplianceFiles = map[string]string{
	"license":                "LICENSE",
	"notice":                 "NOTICE",
	"third-party-notices.md": "THIRD-PARTY-NOTICES.md",
	"source.txt":             "SOURCE.txt",
	"readme.txt":             "README.txt",
	"sbom.json":              "sbom.json",
	"sha256sums.txt":         "SHA256SUMS.txt",
}

// StagedUpdateDTO 描述已下载并完成 SHA-256 校验、等待应用重启的便携版更新包。
type StagedUpdateDTO struct {
	TargetVersion  string `json:"target_version"`
	AssetName      string `json:"asset_name"`
	ZipSHA256      string `json:"zip_sha256"`
	ExeSHA256      string `json:"exe_sha256"`
	StagedAt       int64  `json:"staged_at"`
	Verified       bool   `json:"verified"`
	ChecksumSource string `json:"checksum_source"` // release_sha256sums | manifest_sha256
}

// SelfUpdateStateDTO 描述应用内下载与校验更新任务的实时进度。
type SelfUpdateStateDTO struct {
	Status          string `json:"status"` // idle | downloading | verifying | ready | applying | error
	TargetVersion   string `json:"target_version,omitempty"`
	AssetName       string `json:"asset_name,omitempty"`
	DownloadedBytes int64  `json:"downloaded_bytes"`
	TotalBytes      int64  `json:"total_bytes"`
	VerifiedSHA256  string `json:"verified_sha256,omitempty"`
	Message         string `json:"message,omitempty"`
	Error           string `json:"error,omitempty"`
	UpdatedAt       int64  `json:"updated_at,omitempty"`
}

// SelfUpdateApplyRequest 将已校验的可执行文件与合规随包文件交给桌面壳执行退出后替换。
type SelfUpdateApplyRequest struct {
	TargetVersion     string
	StagedExePath     string
	BundleDir         string
	ExpectedExeSHA256 string
	StagedDir         string
}

type stagedPortableUpdate struct {
	DTO           StagedUpdateDTO
	StagedDir     string
	StagedExePath string
	BundleDir     string
}

type cachedUpdateCandidate struct {
	TargetVersion string
	AssetName     string
	AssetURL      string
	AssetSize     int64
	AssetSHA256   string
	ChecksumsURL  string
	UseProxy      bool
	CheckedAt     int64
}

func (s *Server) storeCheckedUpdateCandidate(c *cachedUpdateCandidate) {
	s.selfUpdateMu.Lock()
	s.lastCheckedUpdate = c
	s.selfUpdateMu.Unlock()
}

func (s *Server) snapshotSelfUpdateForSettings() (*StagedUpdateDTO, *SelfUpdateStateDTO) {
	s.selfUpdateMu.Lock()
	defer s.selfUpdateMu.Unlock()

	var staged *StagedUpdateDTO
	if s.stagedUpdate != nil {
		cp := s.stagedUpdate.DTO
		staged = &cp
	}
	var task *SelfUpdateStateDTO
	if s.selfUpdateState.Status != "" {
		cp := s.selfUpdateState
		task = &cp
	}
	return staged, task
}

func (s *Server) cancelSelfUpdateTask() {
	s.selfUpdateMu.Lock()
	cancel := s.selfUpdateCancel
	s.selfUpdateCancel = nil
	s.selfUpdateMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func normalizeHexSHA256(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "sha256:")
	if len(s) != 64 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return ""
		}
	}
	return s
}

func selectWindowsPortableUpdateAsset(assets []ghReleaseAsset, winAssetURL, fallbackURL, fallbackName string, fallbackSize int64, fallbackSHA, fallbackSumsURL string) (name, assetURL string, size int64, shaHex, checksumsURL string) {
	for _, a := range assets {
		lower := strings.ToLower(strings.TrimSpace(a.Name))
		if lower == "sha256sums.txt" && strings.TrimSpace(a.BrowserDownloadURL) != "" {
			if clean, err := validateUpdateSourceURL(a.BrowserDownloadURL); err == nil {
				checksumsURL = clean
			}
			continue
		}
		if strings.HasSuffix(lower, "windows-amd64.zip") && strings.TrimSpace(a.BrowserDownloadURL) != "" {
			if clean, err := validateUpdateSourceURL(a.BrowserDownloadURL); err == nil {
				name = sanitizeSafeFilename(a.Name, "RockPan-windows-amd64.zip")
				assetURL = clean
				size = a.Size
			}
		}
	}

	if assetURL == "" {
		cand := strings.TrimSpace(winAssetURL)
		if cand == "" {
			cand = strings.TrimSpace(fallbackURL)
		}
		if cand != "" {
			if clean, err := validateUpdateSourceURL(cand); err == nil {
				assetURL = clean
				size = fallbackSize
				name = sanitizeSafeFilename(fallbackName, "")
				if name == "" {
					name = sanitizeSafeFilename(cand, "RockPan-windows-amd64.zip")
				}
			}
		}
	}
	if checksumsURL == "" && strings.TrimSpace(fallbackSumsURL) != "" {
		if clean, err := validateUpdateSourceURL(fallbackSumsURL); err == nil {
			checksumsURL = clean
		}
	}
	shaHex = normalizeHexSHA256(fallbackSHA)
	return name, assetURL, size, shaHex, checksumsURL
}

func selectAndroidTVApkURLs(assets []ghReleaseAsset) (arm64URL, armeabiURL string) {
	for _, a := range assets {
		rawURL := strings.TrimSpace(a.BrowserDownloadURL)
		if rawURL == "" {
			continue
		}
		lower := strings.ToLower(strings.TrimSpace(a.Name))
		switch {
		case strings.HasSuffix(lower, "android-tv-arm64-v8a.apk"):
			if clean, err := validateUpdateSourceURL(rawURL); err == nil {
				arm64URL = clean
			}
		case strings.HasSuffix(lower, "android-tv-armeabi-v7a.apk"):
			if clean, err := validateUpdateSourceURL(rawURL); err == nil {
				armeabiURL = clean
			}
		}
	}
	return arm64URL, armeabiURL
}

func parseSHA256Sums(text string) map[string]string {
	out := make(map[string]string)
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := normalizeHexSHA256(fields[0])
		if sum == "" {
			continue
		}
		filePart := strings.TrimPrefix(fields[1], "*")
		filePart = strings.TrimPrefix(filePart, "./")
		filePart = strings.ReplaceAll(filePart, "\\", "/")
		lowerFull := strings.ToLower(filePart)
		lowerBase := strings.ToLower(path.Base(filePart))
		out[lowerFull] = sum
		if lowerBase != "" && lowerBase != "." && lowerBase != "/" {
			out[lowerBase] = sum
		}
	}
	return out
}

func lookupSHA256Sum(sums map[string]string, target string) string {
	if len(sums) == 0 {
		return ""
	}
	clean := strings.ToLower(strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(target), "\\", "/"), "./"))
	if sum, ok := sums[clean]; ok {
		return sum
	}
	base := strings.ToLower(path.Base(clean))
	return sums[base]
}

func isSafeZipEntryPath(name string) bool {
	if name == "" || strings.ContainsRune(name, '\x00') {
		return false
	}
	norm := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(norm, "/") {
		return false
	}
	if len(norm) >= 2 && norm[1] == ':' {
		return false
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

func extractPortableUpdateZip(zipPath, destDir string, requirePEMagic bool) (exePath, exeSHA256, bundleDir string, innerVerified bool, err error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", "", "", false, fmt.Errorf("打开更新压缩包失败: %w", err)
	}
	defer zr.Close()

	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return "", "", "", false, err
	}
	bundleDir = filepath.Join(destDir, "bundle")
	if err := os.MkdirAll(bundleDir, 0o700); err != nil {
		return "", "", "", false, err
	}

	var (
		exeFile     *zip.File
		innerSums   map[string]string
		exeEntryRel string
	)

	for _, f := range zr.File {
		if !isSafeZipEntryPath(f.Name) {
			return "", "", "", false, fmt.Errorf("更新包包含不安全路径条目: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			continue
		}
		norm := strings.TrimPrefix(strings.ReplaceAll(f.Name, "\\", "/"), "./")
		parts := strings.Split(norm, "/")
		if len(parts) > 2 {
			continue
		}
		baseLower := strings.ToLower(parts[len(parts)-1])

		if baseLower == "rockpan.exe" {
			if exeFile != nil {
				return "", "", "", false, errors.New("更新包中包含多个 RockPan.exe")
			}
			exeFile = f
			exeEntryRel = norm
			continue
		}

		if canonicalName, ok := updateComplianceFiles[baseLower]; ok {
			rc, openErr := f.Open()
			if openErr != nil {
				return "", "", "", false, fmt.Errorf("读取更新包随附文件 %s 失败: %w", canonicalName, openErr)
			}
			raw, rdErr := io.ReadAll(io.LimitReader(rc, maxComplianceFileBytes+1))
			_ = rc.Close()
			if rdErr != nil || len(raw) > maxComplianceFileBytes {
				return "", "", "", false, fmt.Errorf("更新包随附文件 %s 读取异常", canonicalName)
			}
			outPath := filepath.Join(bundleDir, canonicalName)
			if wErr := os.WriteFile(outPath, raw, 0o600); wErr != nil {
				return "", "", "", false, wErr
			}
			if canonicalName == "SHA256SUMS.txt" {
				innerSums = parseSHA256Sums(string(raw))
			}
		}
	}

	if exeFile == nil {
		return "", "", "", false, errors.New("更新包中未找到 RockPan.exe")
	}

	partExe := filepath.Join(destDir, "RockPan.new.exe.part")
	finalExe := filepath.Join(destDir, "RockPan.new.exe")
	_ = os.Remove(partExe)
	_ = os.Remove(finalExe)

	rc, err := exeFile.Open()
	if err != nil {
		return "", "", "", false, fmt.Errorf("解压 RockPan.exe 失败: %w", err)
	}
	outFile, err := os.OpenFile(partExe, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		_ = rc.Close()
		return "", "", "", false, err
	}

	hasher := sha256.New()
	limited := io.LimitReader(rc, maxPortableExeBytes+1)
	written, copyErr := io.Copy(io.MultiWriter(outFile, hasher), limited)
	closeOutErr := outFile.Close()
	_ = rc.Close()
	if copyErr != nil || closeOutErr != nil {
		_ = os.Remove(partExe)
		return "", "", "", false, errors.New("写入解压后的 RockPan.exe 失败")
	}
	if written > maxPortableExeBytes {
		_ = os.Remove(partExe)
		return "", "", "", false, errors.New("RockPan.exe 体积超出安全上限")
	}
	if written < 2 {
		_ = os.Remove(partExe)
		return "", "", "", false, errors.New("解压后的 RockPan.exe 文件过小或已损坏")
	}

	if requirePEMagic {
		hdr := make([]byte, 2)
		rf, rErr := os.Open(partExe)
		if rErr != nil {
			_ = os.Remove(partExe)
			return "", "", "", false, errors.New("无法读取 RockPan.exe 文件头")
		}
		_, nErr := io.ReadFull(rf, hdr)
		_ = rf.Close()
		if nErr != nil || hdr[0] != 'M' || hdr[1] != 'Z' {
			_ = os.Remove(partExe)
			return "", "", "", false, errors.New("更新包中的 RockPan.exe 不是有效的 Windows 可执行文件")
		}
	}

	exeSHA256 = hex.EncodeToString(hasher.Sum(nil))
	if len(innerSums) > 0 {
		expected := lookupSHA256Sum(innerSums, exeEntryRel)
		if expected == "" {
			expected = lookupSHA256Sum(innerSums, "RockPan.exe")
		}
		if expected != "" {
			if !strings.EqualFold(expected, exeSHA256) {
				_ = os.Remove(partExe)
				return "", "", "", false, fmt.Errorf("更新包内 RockPan.exe SHA-256 校验不匹配（期望 %s，实际 %s）", expected[:12], exeSHA256[:12])
			}
			innerVerified = true
		}
	}

	if err := os.Rename(partExe, finalExe); err != nil {
		_ = os.Remove(partExe)
		return "", "", "", false, err
	}
	return finalExe, exeSHA256, bundleDir, innerVerified, nil
}

func buildUpdateDownloadClient(useProxy bool, proxyURL string, restrictGitHubHost bool) *http.Client {
	dialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	baseDirect := &http.Transport{
		Proxy:                 nil,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	if !updateCheckAllowTestHTTP {
		baseDirect.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if isBlockedUpdateIP(ip) {
					return nil, errs.WrapWithDetail(errs.ErrOutboundBlocked, "update_download", "http", "ssrf_blocked", "下载地址解析到受禁的内网或回环地址", nil)
				}
			}
			for _, ip := range ips {
				conn, dErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if dErr == nil {
					return conn, nil
				}
				err = dErr
			}
			if err == nil {
				err = errors.New("未解析到可用目标 IP")
			}
			return nil, err
		}
	}
	_ = useProxy
	_ = proxyURL

	pt := driver.NewPolicyTransport(baseDirect)
	return &http.Client{
		Transport: pt,
		Timeout:   10 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 6 {
				return errors.New("更新下载重定向次数过多")
			}
			if restrictGitHubHost {
				_, err := validateTrustedInstallerURL(req.URL.String())
				return err
			}
			_, err := validateUpdateSourceURL(req.URL.String())
			return err
		},
	}
}

func (s *Server) resolveUpdateStagingRoot() string {
	if s != nil && strings.TrimSpace(s.cfg.StagingDir) != "" {
		return filepath.Join(s.cfg.StagingDir, "updates")
	}
	return filepath.Join(os.TempDir(), "rockpan-updates")
}

func (s *Server) handleGetSelfUpdateStatus(w http.ResponseWriter, _ *http.Request) {
	staged, task := s.snapshotSelfUpdateForSettings()
	if task == nil {
		task = &SelfUpdateStateDTO{Status: "idle"}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"self_update_supported": s.cfg.SelfUpdateSupported,
		"update_task":           task,
		"staged_update":         staged,
	})
}

func (s *Server) handleDownloadSelfUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.SelfUpdateSupported {
		writeJSONError(w, http.StatusBadRequest, "当前运行环境不支持便携版应用内自动更新，请手动前往发布页下载")
		return
	}
	if s.cfg.CheckExeWritableFn != nil {
		if err := s.cfg.CheckExeWritableFn(); err != nil {
			writeJSONError(w, http.StatusBadRequest, "当前程序所在目录不可写，无法执行应用内更新（请将便携版移至可写目录或手动覆盖）："+vault.Redact(err.Error()))
			return
		}
	}

	var req struct {
		TargetVersion string `json:"target_version"`
		AssetName     string `json:"asset_name"`
		AssetURL      string `json:"asset_url"`
		AssetSHA256   string `json:"asset_sha256"`
		ChecksumsURL  string `json:"checksums_url"`
		UseProxy      *bool  `json:"use_proxy"`
	}
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 8*1024))
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "读取更新下载参数失败")
			return
		}
		if len(strings.TrimSpace(string(raw))) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				writeJSONError(w, http.StatusBadRequest, "更新下载参数 JSON 格式非法")
				return
			}
		}
	}

	cfg := s.loadUpdateCheckConfig(r.Context())

	var (
		taskCtx           context.Context
		taskID            uint64
		taskCancel        context.CancelFunc
		targetVer         string
		assetName         string
		cleanAssetURL     string
		assetSHA          string
		cleanChecksumsURL string
		useProxy          bool
		initState         SelfUpdateStateDTO
		errStatus         int
		errMsg            string
	)

	// 将空闲态判定、受控候选校验与占位写入收拢进同一个临界区，消除并发 POST 的 TOCTOU 竞态。
	func() {
		s.selfUpdateMu.Lock()
		defer s.selfUpdateMu.Unlock()

		if s.selfUpdateState.Status == "downloading" || s.selfUpdateState.Status == "verifying" || s.selfUpdateState.Status == "applying" {
			errStatus = http.StatusConflict
			errMsg = "已有正在进行的更新任务，请稍候"
			return
		}
		cand := s.lastCheckedUpdate
		if cand == nil {
			errStatus = http.StatusBadRequest
			errMsg = "尚未检测到可下载的更新包候选，请先点击「检查更新」"
			return
		}

		// 安全校验：下载与校验源必须严格取自最近一次受控更新检查候选结果，拒绝请求体传入未匹配或任意外部覆盖。
		if v := strings.TrimSpace(req.AssetURL); v != "" && v != cand.AssetURL {
			errStatus = http.StatusBadRequest
			errMsg = "安全拦截：禁止覆盖更新包下载地址，请重新点击「检查更新」"
			return
		}
		if v := strings.TrimSpace(req.ChecksumsURL); v != "" && v != cand.ChecksumsURL {
			errStatus = http.StatusBadRequest
			errMsg = "安全拦截：禁止覆盖校验文件地址，请重新点击「检查更新」"
			return
		}
		if v := strings.TrimSpace(req.AssetSHA256); v != "" {
			norm := normalizeHexSHA256(v)
			if norm == "" || norm != cand.AssetSHA256 {
				errStatus = http.StatusBadRequest
				errMsg = "安全拦截：禁止覆盖更新包校验摘要，请重新点击「检查更新」"
				return
			}
		}
		if v := strings.TrimSpace(req.TargetVersion); v != "" && v != cand.TargetVersion {
			errStatus = http.StatusBadRequest
			errMsg = "更新版本号与最近一次检查结果不匹配，请重新点击「检查更新」"
			return
		}
		if v := strings.TrimSpace(req.AssetName); v != "" && v != cand.AssetName {
			errStatus = http.StatusBadRequest
			errMsg = "更新包文件名与最近一次检查结果不匹配，请重新点击「检查更新」"
			return
		}

		targetVer = cand.TargetVersion
		assetName = cand.AssetName
		assetSHA = cand.AssetSHA256
		useProxy = cand.UseProxy
		if req.UseProxy != nil {
			useProxy = *req.UseProxy
		} else if !useProxy {
			useProxy = cfg.UseProxy
		}

		var vErr error
		cleanAssetURL, vErr = validateUpdateSourceURL(cand.AssetURL)
		if vErr != nil || cleanAssetURL == "" {
			errStatus = http.StatusBadRequest
			if vErr != nil {
				errMsg = vErr.Error()
			} else {
				errMsg = "尚未检测到可下载的更新包地址，请先点击「检查更新」"
			}
			return
		}
		if cand.ChecksumsURL != "" {
			cleanChecksumsURL, vErr = validateUpdateSourceURL(cand.ChecksumsURL)
			if vErr != nil {
				errStatus = http.StatusBadRequest
				errMsg = vErr.Error()
				return
			}
		}
		if targetVer == "" {
			targetVer = "latest"
		}
		assetName = sanitizeSafeFilename(assetName, "")
		if assetName == "" || !strings.HasSuffix(strings.ToLower(assetName), ".zip") {
			assetName = sanitizeSafeFilename(cleanAssetURL, "RockPan-windows-amd64.zip")
			if !strings.HasSuffix(strings.ToLower(assetName), ".zip") {
				assetName += ".zip"
			}
		}

		taskCtx, taskCancel = context.WithTimeout(context.Background(), 10*time.Minute)
		s.selfUpdateTaskID++
		taskID = s.selfUpdateTaskID
		initState = SelfUpdateStateDTO{
			Status:        "downloading",
			TargetVersion: targetVer,
			AssetName:     assetName,
			Message:       fmt.Sprintf("正在下载 %s 更新包…", targetVer),
			UpdatedAt:     time.Now().Unix(),
		}
		s.selfUpdateCancel = taskCancel
		s.stagedUpdate = nil
		s.selfUpdateState = initState
	}()

	if errStatus != 0 {
		writeJSONError(w, errStatus, errMsg)
		return
	}

	go s.runSelfUpdateDownloadAndStage(taskCtx, taskID, taskCancel, targetVer, assetName, cleanAssetURL, assetSHA, cleanChecksumsURL, useProxy)
	writeJSON(w, http.StatusAccepted, initState)
}

func (s *Server) setSelfUpdateError(taskID uint64, targetVer, assetName, msg string, rawErr error, start time.Time) {
	safe := vault.Redact(msg)
	s.selfUpdateMu.Lock()
	if s.selfUpdateTaskID != taskID {
		s.selfUpdateMu.Unlock()
		return
	}
	s.selfUpdateState = SelfUpdateStateDTO{
		Status:        "error",
		TargetVersion: targetVer,
		AssetName:     assetName,
		Message:       safe,
		Error:         safe,
		UpdatedAt:     time.Now().Unix(),
	}
	s.stagedUpdate = nil
	s.selfUpdateCancel = nil
	hook := s.selfUpdateOnTerminalHook
	s.selfUpdateMu.Unlock()
	if hook != nil {
		hook(taskID)
	}
	s.RecordAuditEvent("", "settings", "self_update_staged", targetVer, time.Since(start), rawErr, "error")
}

func (s *Server) runSelfUpdateDownloadAndStage(ctx context.Context, taskID uint64, taskCancel context.CancelFunc, targetVer, assetName, assetURL, manifestSHA, checksumsURL string, useProxy bool) {
	start := time.Now()
	defer func() {
		// 仅取消旧任务自身上下文，并按 taskID 校验后才清空全局取消句柄，防止误杀随后启动的新任务。
		if taskCancel != nil {
			taskCancel()
		}
		s.selfUpdateMu.Lock()
		if s.selfUpdateTaskID == taskID {
			s.selfUpdateCancel = nil
		}
		deferDoneHook := s.selfUpdateOnDeferDoneHook
		s.selfUpdateMu.Unlock()
		if deferDoneHook != nil {
			deferDoneHook(taskID)
		}
	}()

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
		DriverName: "update_download",
		ProxyURL:   proxyURL,
		Direct:     direct,
	})
	cli := buildUpdateDownloadClient(useProxy, proxyURL, false)

	safeVerDir := sanitizeSafeFilename(targetVer, "latest")
	stageDir := filepath.Join(s.resolveUpdateStagingRoot(), safeVerDir)
	_ = os.RemoveAll(stageDir)
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		s.setSelfUpdateError(taskID, targetVer, assetName, "创建更新暂存目录失败："+err.Error(), err, start)
		return
	}
	cleanupDir := func() {
		_ = os.RemoveAll(stageDir)
	}

	req, err := http.NewRequestWithContext(rCtx, http.MethodGet, assetURL, nil)
	if err != nil {
		cleanupDir()
		s.setSelfUpdateError(taskID, targetVer, assetName, "构造更新包下载请求失败", err, start)
		return
	}
	req.Header.Set("User-Agent", "RockPan/"+strings.TrimSpace(version.Current().Version))

	resp, err := cli.Do(req)
	if err != nil {
		cleanupDir()
		s.setSelfUpdateError(taskID, targetVer, assetName, "下载更新包失败："+sanitizeProxyErrorMessage(err.Error(), proxyURL, ""), err, start)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		cleanupDir()
		s.setSelfUpdateError(taskID, targetVer, assetName, fmt.Sprintf("下载更新包返回异常状态码 HTTP %d", resp.StatusCode), fmt.Errorf("http %d", resp.StatusCode), start)
		return
	}

	totalBytes := resp.ContentLength
	zipPath := filepath.Join(stageDir, assetName)
	partPath := zipPath + ".part"
	outFile, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		cleanupDir()
		s.setSelfUpdateError(taskID, targetVer, assetName, "创建更新包临时文件失败", err, start)
		return
	}

	s.selfUpdateMu.Lock()
	if s.selfUpdateTaskID == taskID {
		s.selfUpdateState.TotalBytes = totalBytes
		s.selfUpdateState.UpdatedAt = time.Now().Unix()
	}
	s.selfUpdateMu.Unlock()

	hasher := sha256.New()
	buf := make([]byte, 64*1024)
	var downloaded int64
	lastUpdateAt := time.Now()
	for {
		nr, rdErr := resp.Body.Read(buf)
		if nr > 0 {
			downloaded += int64(nr)
			if downloaded > maxPortableUpdateZipBytes {
				_ = outFile.Close()
				cleanupDir()
				s.setSelfUpdateError(taskID, targetVer, assetName, "更新压缩包体积超出安全上限", errors.New("zip too large"), start)
				return
			}
			if _, wrErr := outFile.Write(buf[:nr]); wrErr != nil {
				_ = outFile.Close()
				cleanupDir()
				s.setSelfUpdateError(taskID, targetVer, assetName, "写入更新包失败："+wrErr.Error(), wrErr, start)
				return
			}
			_, _ = hasher.Write(buf[:nr])
			if time.Since(lastUpdateAt) >= 120*time.Millisecond {
				lastUpdateAt = time.Now()
				s.selfUpdateMu.Lock()
				if s.selfUpdateTaskID == taskID {
					s.selfUpdateState.DownloadedBytes = downloaded
					s.selfUpdateState.UpdatedAt = time.Now().Unix()
				}
				s.selfUpdateMu.Unlock()
			}
		}
		if rdErr == io.EOF {
			break
		}
		if rdErr != nil {
			_ = outFile.Close()
			cleanupDir()
			s.setSelfUpdateError(taskID, targetVer, assetName, "下载更新包中断："+sanitizeProxyErrorMessage(rdErr.Error(), proxyURL, ""), rdErr, start)
			return
		}
	}
	if err := outFile.Close(); err != nil {
		cleanupDir()
		s.setSelfUpdateError(taskID, targetVer, assetName, "落盘更新包失败", err, start)
		return
	}
	if err := os.Rename(partPath, zipPath); err != nil {
		cleanupDir()
		s.setSelfUpdateError(taskID, targetVer, assetName, "重命名更新包失败", err, start)
		return
	}

	zipSHA := hex.EncodeToString(hasher.Sum(nil))
	s.selfUpdateMu.Lock()
	if s.selfUpdateTaskID == taskID {
		s.selfUpdateState = SelfUpdateStateDTO{
			Status:          "verifying",
			TargetVersion:   targetVer,
			AssetName:       assetName,
			DownloadedBytes: downloaded,
			TotalBytes:      totalBytes,
			Message:         "下载完成，正在校验 SHA-256 签名并解包验证…",
			UpdatedAt:       time.Now().Unix(),
		}
	}
	s.selfUpdateMu.Unlock()

	checksumSource := ""
	if manifestSHA != "" {
		if !strings.EqualFold(manifestSHA, zipSHA) {
			cleanupDir()
			s.setSelfUpdateError(taskID, targetVer, assetName, fmt.Sprintf("更新包 SHA-256 校验失败（期望 %s，实际 %s）", manifestSHA[:12], zipSHA[:12]), errors.New("manifest sha256 mismatch"), start)
			return
		}
		checksumSource = "manifest_sha256"
	} else if checksumsURL != "" {
		sumReq, sErr := http.NewRequestWithContext(rCtx, http.MethodGet, checksumsURL, nil)
		if sErr == nil {
			sumReq.Header.Set("User-Agent", "RockPan/"+strings.TrimSpace(version.Current().Version))
			sumResp, doErr := cli.Do(sumReq)
			if doErr == nil {
				rawSums, rdErr := io.ReadAll(io.LimitReader(sumResp.Body, maxChecksumsFileBytes))
				_ = sumResp.Body.Close()
				if sumResp.StatusCode >= 200 && sumResp.StatusCode < 300 && rdErr == nil {
					sumsMap := parseSHA256Sums(string(rawSums))
					expectedZip := lookupSHA256Sum(sumsMap, assetName)
					if expectedZip != "" {
						if !strings.EqualFold(expectedZip, zipSHA) {
							cleanupDir()
							s.setSelfUpdateError(taskID, targetVer, assetName, fmt.Sprintf("更新包 SHA-256 与官方 SHA256SUMS.txt 不匹配（期望 %s，实际 %s）", expectedZip[:12], zipSHA[:12]), errors.New("release sha256 mismatch"), start)
							return
						}
						checksumSource = "release_sha256sums"
					}
				}
			}
		}
	}

	if checksumSource == "" {
		cleanupDir()
		s.setSelfUpdateError(taskID, targetVer, assetName, "更新源缺少独立的官方 SHA-256 摘要，已中止自动升级以保障安全", errors.New("missing external checksum"), start)
		return
	}

	exePath, exeSHA, bundleDir, _, exErr := extractPortableUpdateZip(zipPath, stageDir, !updateCheckAllowTestHTTP)
	if exErr != nil {
		cleanupDir()
		s.setSelfUpdateError(taskID, targetVer, assetName, exErr.Error(), exErr, start)
		return
	}
	_ = os.Remove(zipPath)

	stagedDTO := StagedUpdateDTO{
		TargetVersion:  targetVer,
		AssetName:      assetName,
		ZipSHA256:      zipSHA,
		ExeSHA256:      exeSHA,
		StagedAt:       time.Now().Unix(),
		Verified:       true,
		ChecksumSource: checksumSource,
	}

	s.selfUpdateMu.Lock()
	if s.selfUpdateTaskID != taskID {
		s.selfUpdateMu.Unlock()
		return
	}
	s.stagedUpdate = &stagedPortableUpdate{
		DTO:           stagedDTO,
		StagedDir:     stageDir,
		StagedExePath: exePath,
		BundleDir:     bundleDir,
	}
	s.selfUpdateState = SelfUpdateStateDTO{
		Status:          "ready",
		TargetVersion:   targetVer,
		AssetName:       assetName,
		DownloadedBytes: downloaded,
		TotalBytes:      downloaded,
		VerifiedSHA256:  exeSHA,
		Message:         fmt.Sprintf("已校验 %s 更新包（SHA-256: %s…），可立即重启并应用更新。", targetVer, exeSHA[:12]),
		UpdatedAt:       time.Now().Unix(),
	}
	hook := s.selfUpdateOnTerminalHook
	s.selfUpdateMu.Unlock()
	if hook != nil {
		hook(taskID)
	}
	s.RecordAuditEvent("", "settings", "self_update_staged", targetVer, time.Since(start), nil, checksumSource)
}

func computeFileSHA256(filePath string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Server) handleApplySelfUpdate(w http.ResponseWriter, _ *http.Request) {
	if !s.cfg.SelfUpdateSupported || s.cfg.ApplySelfUpdateFn == nil {
		writeJSONError(w, http.StatusBadRequest, "当前运行环境不支持应用内一键替换重启")
		return
	}

	s.selfUpdateMu.Lock()
	staged := s.stagedUpdate
	state := s.selfUpdateState.Status
	taskID := s.selfUpdateTaskID
	if staged == nil || state != "ready" {
		s.selfUpdateMu.Unlock()
		writeJSONError(w, http.StatusBadRequest, "尚无已通过校验的待应用更新包")
		return
	}
	stagedCopy := *staged
	s.selfUpdateState.Status = "applying"
	s.selfUpdateState.Message = "正在退出并替换新版本可执行文件…"
	s.selfUpdateState.UpdatedAt = time.Now().Unix()
	s.selfUpdateMu.Unlock()

	actualSHA, err := computeFileSHA256(stagedCopy.StagedExePath)
	if err != nil || !strings.EqualFold(actualSHA, stagedCopy.DTO.ExeSHA256) {
		s.setSelfUpdateError(taskID, stagedCopy.DTO.TargetVersion, stagedCopy.DTO.AssetName, "待应用文件完整性复核失败，请重新下载更新包", err, time.Now())
		writeJSONError(w, http.StatusConflict, "待应用文件完整性复核失败，请重新下载更新包")
		return
	}

	applyErr := s.cfg.ApplySelfUpdateFn(SelfUpdateApplyRequest{
		TargetVersion:     stagedCopy.DTO.TargetVersion,
		StagedExePath:     stagedCopy.StagedExePath,
		BundleDir:         stagedCopy.BundleDir,
		ExpectedExeSHA256: stagedCopy.DTO.ExeSHA256,
		StagedDir:         stagedCopy.StagedDir,
	})
	if applyErr != nil {
		s.setSelfUpdateError(taskID, stagedCopy.DTO.TargetVersion, stagedCopy.DTO.AssetName, "启动更新替换助手失败："+applyErr.Error(), applyErr, time.Now())
		writeJSONError(w, http.StatusInternalServerError, "启动更新替换助手失败："+vault.Redact(applyErr.Error()))
		return
	}

	s.RecordAuditEvent("", "settings", "self_update_apply", stagedCopy.DTO.TargetVersion, 0, nil, "applying")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"status":         "applying",
		"target_version": stagedCopy.DTO.TargetVersion,
		"message":        "即将自动卸载已挂载盘符、替换程序并重新启动（若替换异常将自动回滚旧版）",
	})
}
