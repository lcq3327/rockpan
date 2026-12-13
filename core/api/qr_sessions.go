package api

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/auth"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/aliyundrive"
	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/cloud189"
	"github.com/lcq3327/rockpan/core/driver/gdrive"
	"github.com/lcq3327/rockpan/core/driver/quarkuc"
	"github.com/lcq3327/rockpan/core/driver/thunder"
	"github.com/lcq3327/rockpan/core/driver/wopan"
	"github.com/lcq3327/rockpan/core/driver/yun139"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

// LoginHelperSpec 通过子进程标准输入传递给 --login-helper，避免命令行参数暴露一次性通信密钥或代理参数。
type LoginHelperSpec struct {
	Provider       string   `json:"provider"`                  // 139Yun | WoPan | BaiduNetdisk | GoogleDrive | 189CloudPC | AliyundriveOpen | Quark | UC | Thunder
	Title          string   `json:"title"`                     // 窗口标题
	TargetURL      string   `json:"target_url"`                // 官方扫码或授权入口
	DeliverURL     string   `json:"deliver_url"`               // 主进程 127.0.0.1 回传地址
	IPCKey         string   `json:"ipc_key"`                   // 一次性随机回传校验码
	ProxyURL       string   `json:"proxy_url,omitempty"`       // 独立出站代理
	CaptureOrigins []string `json:"capture_origins,omitempty"` // 原生 CookieManager 巡检官方域列表
	UseWebFallback bool     `json:"use_web_fallback,omitempty"`
	HeadlessQR     bool     `json:"headless_qr,omitempty"` // 后台无可见窗口抓取官方二维码模式（S8-03）
}

type scanSession struct {
	mu             sync.Mutex
	id             string
	ipcKey         string
	driverName     string
	mode           string // native_qr | webview_scan
	label          string
	rootDir        string
	proxyURL       string
	useOnlineAPI   bool
	useWebFallback bool
	usedPrivate    bool
	enableBackup   bool
	autoMount      bool
	letter         string
	profile        string
	yun139Type     string
	clientID       string
	clientSecBuf   []byte
	expiresAt      time.Time

	authURL       string
	qrDataURL     string
	state         string // waiting | scanned | confirmed | expired | error
	message       string
	accountID     string
	mountedLetter string

	c189QR  *cloud189.QRSession
	quarkQR *quarkuc.QRSession
	baiduQR *baidu.DeviceQRSession
	helper  *exec.Cmd
}

type scanStartRequest struct {
	Driver         string `json:"driver"`
	Mode           string `json:"mode"` // native_qr | webview_scan | device_qr
	Label          string `json:"label"`
	RootDir        string `json:"root_dir"`
	Proxy          string `json:"proxy"`
	UseOnlineAPI   bool   `json:"use_online_api"`
	UseWebFallback bool   `json:"use_web_fallback"`
	EnableBackup   bool   `json:"enable_backup"`
	AutoMount      bool   `json:"auto_mount"`
	Letter         string `json:"letter"`
	Profile        string `json:"profile"`
	Yun139Type     string `json:"yun139_type"`
	ClientID       string `json:"client_id"`
	ClientSec      string `json:"client_secret"`
}

func (s *Server) handleScanLoginStart(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	rawReq, err := io.ReadAll(io.LimitReader(r.Body, 16*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(rawReq)

	var req scanStartRequest
	if err := json.Unmarshal(rawReq, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}

	sess, code, startErr := s.startScanSessionInternal(ctx, req)
	if startErr != nil {
		writeJSONError(w, code, startErr.Error())
		return
	}

	sess.mu.Lock()
	resp := map[string]any{
		"session_id":  sess.id,
		"mode":        sess.mode,
		"auth_url":    sess.authURL,
		"qr_data_url": sess.qrDataURL,
		"state":       sess.state,
		"message":     sess.message,
	}
	if sess.usedPrivate {
		resp["used_private_oauth"] = true
	}
	if sess.rootDir != "" && sess.rootDir != "/" {
		resp["root_dir"] = sess.rootDir
	}
	sess.mu.Unlock()
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) startScanSessionInternal(ctx context.Context, req scanStartRequest) (*scanSession, int, error) {
	drvName := strings.TrimSpace(req.Driver)
	if drvName == "" {
		return nil, http.StatusBadRequest, fmt.Errorf("未指定网盘类型")
	}
	normRootDir, rErr := normalizePresetRootDir(req.RootDir)
	if rErr != nil {
		return nil, http.StatusBadRequest, rErr
	}
	if req.Profile == "" {
		req.Profile = "stream"
	}
	if req.Yun139Type == "" || req.Yun139Type == "personal" {
		req.Yun139Type = "personal_new"
	}

	sidSuffix, _ := randomHex(8)
	ipcKey, _ := randomHex(20)
	sess := &scanSession{
		id:             "scan-" + sidSuffix,
		ipcKey:         ipcKey,
		driverName:     drvName,
		mode:           req.Mode,
		label:          strings.TrimSpace(req.Label),
		rootDir:        normRootDir,
		proxyURL:       strings.TrimSpace(req.Proxy),
		useOnlineAPI:   req.UseOnlineAPI,
		useWebFallback: req.UseWebFallback,
		enableBackup:   req.EnableBackup,
		autoMount:      req.AutoMount,
		letter:         strings.TrimSpace(req.Letter),
		profile:        req.Profile,
		yun139Type:     req.Yun139Type,
		clientID:       strings.TrimSpace(req.ClientID),
		expiresAt:      time.Now().Add(5 * time.Minute),
		state:          "waiting",
	}
	if sec := strings.TrimSpace(req.ClientSec); sec != "" {
		sess.clientSecBuf = append([]byte(nil), sec...)
	}

	switch {
	case drvName == cloud189.PrimaryDriverName && (req.Mode == "" || req.Mode == "native_qr"):
		sess.mode = "native_qr"
		qrSess, qrErr := cloud189.StartQRLogin(ctx, s.cfg.C189QREndpoints)
		if qrErr != nil {
			return nil, http.StatusBadGateway, qrErr
		}
		sess.c189QR = qrSess
		sess.qrDataURL = qrSess.QRDataURL
		sess.authURL = "https://cloud.189.cn/"
		sess.message = "请打开手机「天翼云盘 App」扫一扫上方二维码"

	case (drvName == quarkuc.QuarkDriverName || drvName == quarkuc.UCDriverName) && (req.Mode == "" || req.Mode == "native_qr"):
		sess.mode = "native_qr"
		qrSess, qrErr := quarkuc.StartQRLogin(ctx, drvName, s.cfg.QuarkUCQREndpoints)
		if qrErr != nil {
			return nil, http.StatusBadGateway, qrErr
		}
		sess.quarkQR = qrSess
		sess.qrDataURL = qrSess.QRDataURL
		sess.authURL, _ = resolveEmbeddedLoginTarget(drvName)
		if drvName == quarkuc.UCDriverName {
			sess.message = "请打开手机「UC 浏览器 App」扫一扫上方二维码"
		} else {
			sess.message = "请打开手机「夸克 App」扫一扫上方二维码"
		}

	case drvName == baidu.DriverName && (req.Mode == "device_qr" || ((req.Mode == "" || req.Mode == "native_qr") && ((strings.TrimSpace(req.ClientID) != "" && strings.TrimSpace(req.ClientSec) != "") || (!req.UseOnlineAPI && auth.CurrentOAuthDefaults().Baidu.HasDirectCredentials())))):
		cid := strings.TrimSpace(req.ClientID)
		csec := strings.TrimSpace(req.ClientSec)
		usedPrivate := false
		if cid == "" && csec == "" && !req.UseOnlineAPI {
			if bCfg := auth.CurrentOAuthDefaults().Baidu; bCfg.HasDirectCredentials() {
				cid = bCfg.ClientID
				csec = bCfg.ClientSecret
				usedPrivate = true
			}
		}
		sess.mode = "native_qr"
		sess.usedPrivate = usedPrivate
		devSess, devErr := baidu.StartDeviceQR(ctx, cid, csec, s.cfg.BaiduDeviceEndpoint, s.cfg.BaiduTokenEndpoint)
		if devErr != nil {
			return nil, http.StatusBadGateway, fmt.Errorf("%s", vault.Redact(devErr.Error()))
		}
		sess.baiduQR = devSess
		sess.qrDataURL = devSess.QRDataURL
		sess.authURL = devSess.VerificationURL
		sess.message = "请打开手机「百度网盘 App」扫描上方设备授权码"
		if devSess.UserCode != "" {
			sess.message = fmt.Sprintf("请打开手机「百度网盘 App」扫描上方设备授权码（确认码：%s）", devSess.UserCode)
		}

	case drvName == yun139.DriverName || drvName == wopan.DriverName || drvName == baidu.DriverName || drvName == gdrive.DriverName || drvName == cloud189.PrimaryDriverName || drvName == aliyundrive.DriverName || drvName == thunder.DriverName || drvName == thunder.ExpertDriverName || drvName == quarkuc.QuarkDriverName || drvName == quarkuc.UCDriverName:
		hasSelfOAuth := strings.TrimSpace(req.ClientID) != "" && strings.TrimSpace(req.ClientSec) != ""
		if (drvName == baidu.DriverName || drvName == gdrive.DriverName || drvName == aliyundrive.DriverName) && !req.UseOnlineAPI && !hasSelfOAuth {
			return nil, http.StatusBadRequest, fmt.Errorf("免填密钥一键扫码需勾选同意使用 OpenList 官方公共授权通道，或切换到「网页授权 / 开发者模式」填入自建应用凭据")
		}
		if drvName == gdrive.DriverName && sess.proxyURL == "" {
			if det := s.detectLocalProxies(ctx); det.Found && strings.TrimSpace(det.Recommended) != "" {
				sess.proxyURL = det.Recommended
			} else {
				return nil, http.StatusBadRequest, fmt.Errorf("Google Drive 请先填写本机 HTTP/SOCKS5 代理地址")
			}
		}
		sess.mode = "webview_scan"
		targetURL, title := resolveEmbeddedLoginTarget(drvName)
		if drvName == aliyundrive.DriverName && req.UseWebFallback {
			targetURL = "https://www.alipan.com/"
			title = "扫码登录 — 阿里云盘（官方网页原生捕获）"
		}
		sess.authURL = targetURL
		spec := LoginHelperSpec{
			Provider:       drvName,
			Title:          title,
			TargetURL:      targetURL,
			DeliverURL:     s.BaseURL() + "/__scan_ipc/" + sess.id,
			IPCKey:         sess.ipcKey,
			ProxyURL:       sess.proxyURL,
			CaptureOrigins: NativeCaptureOrigins(drvName),
			UseWebFallback: req.UseWebFallback,
		}
		cmd, cleanupFn, spawnErr := s.spawnHelperProcess(spec)
		if spawnErr != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("启动独立扫码窗口失败: %v", spawnErr)
		}
		sess.helper = cmd
		sess.message = "已弹出独立官方扫码窗口，请在弹窗内扫码或登录（完成后自动关窗并挂盘）"
		if cmd != nil {
			go func() {
				_ = cmd.Wait()
				if cleanupFn != nil {
					cleanupFn()
				}
				sess.mu.Lock()
				if sess.state == "waiting" || sess.state == "scanned" {
					sess.state = "expired"
					sess.message = "扫码登录窗口已关闭，如需继续可重新打开弹窗或切换其他登录方式"
					vault.WipeBytes(sess.clientSecBuf)
					sess.clientSecBuf = nil
				}
				sess.mu.Unlock()
			}()
		} else if cleanupFn != nil {
			cleanupFn()
		}

	default:
		return nil, http.StatusBadRequest, fmt.Errorf("不支持的扫码网盘类型: %s", drvName)
	}

	s.scanSessions.Store(sess.id, sess)
	return sess, http.StatusOK, nil
}

func (s *Server) handleScanLoginStatus(w http.ResponseWriter, r *http.Request, sessionID string) {
	ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
	defer cancel()

	sess, code, err := s.pollScanSession(ctx, sessionID)
	if err != nil {
		writeJSONError(w, code, err.Error())
		return
	}

	sess.mu.Lock()
	resp := map[string]any{
		"session_id":     sess.id,
		"mode":           sess.mode,
		"auth_url":       sess.authURL,
		"qr_data_url":    sess.qrDataURL,
		"state":          sess.state,
		"message":        sess.message,
		"account_id":     sess.accountID,
		"mounted_letter": sess.mountedLetter,
	}
	if sess.rootDir != "" && sess.rootDir != "/" {
		resp["root_dir"] = sess.rootDir
	}
	sess.mu.Unlock()
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) pollScanSession(ctx context.Context, sessionID string) (*scanSession, int, error) {
	val, ok := s.scanSessions.Load(sessionID)
	if !ok {
		return nil, http.StatusNotFound, fmt.Errorf("扫码会话不存在或已过期")
	}
	sess := val.(*scanSession)

	sess.mu.Lock()
	if time.Now().After(sess.expiresAt) && sess.state != "confirmed" {
		sess.state = "expired"
		sess.message = "扫码会话已超时，请重新发起"
		vault.WipeBytes(sess.clientSecBuf)
		sess.clientSecBuf = nil
	}
	curState := sess.state
	c189QR := sess.c189QR
	quarkQR := sess.quarkQR
	baiduQR := sess.baiduQR
	sess.mu.Unlock()

	if curState == "waiting" || curState == "scanned" {
		if c189QR != nil {
			res, err := c189QR.Poll(ctx)
			if err == nil {
				if res.State == "confirmed" {
					s.finalizeScanSession(ctx, sess, res.Addition, res.LoginName)
				} else {
					sess.mu.Lock()
					if sess.state != "confirmed" {
						sess.state = res.State
						sess.message = res.Message
					}
					sess.mu.Unlock()
				}
			}
		} else if quarkQR != nil {
			res, err := quarkQR.Poll(ctx)
			if err == nil {
				if res.State == "confirmed" {
					s.finalizeScanSession(ctx, sess, res.Addition, res.LoginName)
				} else {
					sess.mu.Lock()
					if sess.state != "confirmed" {
						sess.state = res.State
						sess.message = res.Message
					}
					sess.mu.Unlock()
				}
			}
		} else if baiduQR != nil {
			res, err := baiduQR.Poll(ctx)
			if err == nil {
				if res.State == "confirmed" {
					s.finalizeScanSession(ctx, sess, res.Addition, "")
				} else {
					sess.mu.Lock()
					if sess.state != "confirmed" {
						sess.state = res.State
						sess.message = vault.Redact(res.Message)
					}
					sess.mu.Unlock()
				}
			}
		}
	}
	return sess, http.StatusOK, nil
}

// handleScanIPCDeliver 接收来自 --login-helper 子进程捕获到的令牌并立即加密入库。
func (s *Server) handleScanIPCDeliver(w http.ResponseWriter, r *http.Request, sessionID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	val, ok := s.scanSessions.Load(sessionID)
	if !ok {
		http.Error(w, "Session Not Found", http.StatusNotFound)
		return
	}
	sess := val.(*scanSession)

	gotKey := strings.TrimSpace(r.Header.Get("X-RockPan-IPC"))
	if subtle.ConstantTimeCompare([]byte(gotKey), []byte(sess.ipcKey)) != 1 {
		http.Error(w, "Forbidden IPC", http.StatusForbidden)
		return
	}

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 128*1024))
	if err != nil {
		http.Error(w, "Bad Body", http.StatusBadRequest)
		return
	}
	defer vault.WipeBytes(rawBody)

	var captured map[string]any
	if err := json.Unmarshal(rawBody, &captured); err != nil || len(captured) == 0 {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	sess.mu.Lock()
	drvName := sess.driverName
	y139Type := sess.yun139Type
	useOnline := sess.useOnlineAPI
	cliID := sess.clientID
	cliSec := string(sess.clientSecBuf)
	sess.mu.Unlock()

	targetDriver, normalizedAdd, extractedHint, normErr := NormalizeScanCapturedPayload(
		drvName,
		captured,
		y139Type,
		useOnline,
		cliID,
		cliSec,
	)
	if normErr != nil {
		redMsg := vault.Redact(normErr.Error())
		sess.setError(redMsg)
		writeJSONError(w, http.StatusBadRequest, redMsg)
		return
	}
	if targetDriver != drvName {
		sess.mu.Lock()
		sess.driverName = targetDriver
		sess.mu.Unlock()
	}

	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	s.finalizeScanSession(ctx, sess, normalizedAdd, extractedHint)

	sess.mu.Lock()
	okDone := sess.state == "confirmed"
	msg := sess.message
	sess.mu.Unlock()
	if !okDone {
		writeJSONError(w, http.StatusBadRequest, msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) finalizeScanSession(ctx context.Context, sess *scanSession, addition map[string]any, loginHint string) {
	sess.mu.Lock()
	if sess.state == "confirmed" {
		sess.mu.Unlock()
		return
	}
	p := sealAccountParams{
		DriverName:   sess.driverName,
		Label:        sess.label,
		LoginHint:    loginHint,
		ProxyURL:     sess.proxyURL,
		UseOnlineAPI: sess.useOnlineAPI,
		EnableBackup: sess.enableBackup,
		AutoMount:    sess.autoMount,
		Letter:       sess.letter,
		Profile:      sess.profile,
		RootDir:      sess.rootDir,
		Addition:     addition,
	}
	vault.WipeBytes(sess.clientSecBuf)
	sess.clientSecBuf = nil
	sess.mu.Unlock()

	accID, mountedLetter, statusMsg, err := s.sealAndMountAccount(ctx, p)
	if err != nil {
		sess.setError(vault.Redact(err.Error()))
		return
	}

	sess.mu.Lock()
	sess.state = "confirmed"
	sess.accountID = accID
	sess.mountedLetter = mountedLetter
	sess.message = statusMsg
	sess.mu.Unlock()
}

func (sess *scanSession) setError(msg string) {
	sess.mu.Lock()
	sess.state = "error"
	sess.message = msg
	sess.mu.Unlock()
}

type sealAccountParams struct {
	DriverName   string
	Label        string
	LoginHint    string
	ProxyURL     string
	UseOnlineAPI bool
	EnableBackup bool
	AutoMount    bool
	Letter       string
	Profile      string
	RootDir      string
	Addition     map[string]any
}

func (s *Server) sealAndMountAccount(ctx context.Context, p sealAccountParams) (accID, mountedLetter, statusMsg string, err error) {
	if p.RootDir != "" && p.RootDir != "/" {
		applyRootDirToAddition(p.DriverName, p.RootDir, p.Addition)
	}
	rawAdd, err := json.Marshal(p.Addition)
	if err != nil {
		return "", "", "", fmt.Errorf("序列化凭据失败: %w", err)
	}
	defer vault.WipeBytes(rawAdd)

	cleanJSON := string(rawAdd)
	if spec, ok := driver.LookupAdapter(p.DriverName); ok && spec.SanitizeAddition != nil {
		cleanJSON, err = spec.SanitizeAddition(cleanJSON, p.UseOnlineAPI)
		if err != nil {
			return "", "", "", err
		}
	}
	cleanBytes := []byte(cleanJSON)
	defer vault.WipeBytes(cleanBytes)

	suf, _ := randomHex(6)
	accID = "acc-" + suf
	lbl := strings.TrimSpace(p.Label)
	if lbl == "" {
		baseTitle := friendlyDriverTitle(p.DriverName)
		if p.LoginHint != "" {
			lbl = fmt.Sprintf("%s (%s)", baseTitle, p.LoginHint)
		} else {
			lbl = fmt.Sprintf("%s-%s", baseTitle, suf[:4])
		}
	}
	var backupDrv string
	if p.DriverName == cloud189.PrimaryDriverName && p.EnableBackup {
		backupDrv = cloud189.BackupDriverName
	}

	cipherBlob, nonce, err := s.cfg.Vault.SealCredential(accID, cleanBytes)
	if err != nil {
		return "", "", "", fmt.Errorf("加密保存凭据失败: %w", err)
	}
	err = s.cfg.Store.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        p.DriverName,
		Label:         lbl,
		Proxy:         p.ProxyURL,
		UseOnlineAPI:  p.UseOnlineAPI,
		PrimaryDriver: p.DriverName,
		BackupDriver:  backupDrv,
		Status:        "ok",
	}, store.Credential{
		AccountID: accID,
		Cipher:    cipherBlob,
		Nonce:     nonce,
	})
	if err != nil {
		return "", "", "", fmt.Errorf("写入账号存储失败: %w", err)
	}

	statusMsg = fmt.Sprintf("已成功登录「%s」并加密入库", lbl)
	profile := p.Profile
	if profile == "" {
		profile = "stream"
	}

	if p.AutoMount {
		chosenLetter := strings.TrimSpace(p.Letter)
		if chosenLetter == "" && s.cfg.Platform != nil {
			if free, fErr := s.cfg.Platform.AvailableDriveLetters(); fErr == nil && len(free) > 0 {
				chosenLetter = free[0]
			}
		}
		if normL, lErr := platform.NormalizeDriveLetter(chosenLetter); lErr == nil {
			mSuf, _ := randomHex(4)
			mntID := "mnt-" + mSuf
			linkMode := "auto"
			if profile == "obsidian" {
				linkMode = "proxy"
			}
			m := store.Mount{
				ID:         mntID,
				AccountID:  accID,
				VFSPath:    "/" + strings.ToLower(strings.TrimSuffix(normL, ":")) + "-" + mSuf[:4],
				Letter:     normL,
				Profile:    profile,
				AutoMount:  true,
				LinkMode:   linkMode,
				VolumeName: DefaultMountVolumeName(p.DriverName),
			}
			if saveErr := s.cfg.Store.SaveMount(ctx, m); saveErr == nil {
				if actErr := s.ActivateMount(ctx, m); actErr == nil {
					mountedLetter = normL
					statusMsg = fmt.Sprintf("登录成功！已自动挂载至本地盘符 %s", normL)
				} else {
					statusMsg = fmt.Sprintf("账号已加密保存，但自动挂载盘符 %s 暂未完成：%v", normL, actErr)
				}
			}
		}
	}
	return accID, mountedLetter, statusMsg, nil
}

// spawnHelperProcess 使用独立进程名硬链接派生 --login-helper 子进程：
// 1. webview_go 在 Windows 上硬编码使用 `%APPDATA%\<当前exe文件名>` 作为 WebView2 userDataFolder，
//    若子进程仍叫 RockPan.exe 且携带不同的浏览器启动参数，WebView2 会报 ERROR_INVALID_STATE 导致子窗口空指针退出；
//    通过同卷零拷贝硬链接 `.rockpan-scan-<随机ID>.exe` 运行并在退出后清理硬链接与临时缓存目录，彻底消除实例冲突。
// 2. 主进程编译为 `-H=windowsgui` 时默认无有效控制台句柄，显式将 Stdout/Stderr 绑定至 io.Discard 避免句柄继承失败。
func (s *Server) spawnHelperProcess(spec LoginHelperSpec) (*exec.Cmd, func(), error) {
	if s.cfg.SpawnHelperFn != nil {
		return nil, nil, s.cfg.SpawnHelperFn(spec)
	}
	exePath, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	helperBin, cleanupFn, err := prepareIsolatedHelperBinary(exePath)
	if err != nil {
		return nil, nil, err
	}

	specBytes, err := json.Marshal(spec)
	if err != nil {
		cleanupFn()
		return nil, nil, err
	}
	cmd := exec.Command(helperBin, "--login-helper")
	cmd.Stdin = bytes.NewReader(specBytes)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		vault.WipeBytes(specBytes)
		cleanupFn()
		return nil, nil, err
	}
	return cmd, cleanupFn, nil
}

func prepareIsolatedHelperBinary(exePath string) (string, func(), error) {
	rnd, _ := randomHex(6)
	baseName := fmt.Sprintf(".rockpan-scan-%s.exe", rnd)
	sameVolTarget := filepath.Join(filepath.Dir(exePath), baseName)

	chosenPath := sameVolTarget
	if linkErr := os.Link(exePath, sameVolTarget); linkErr != nil {
		// 若安装目录只读或跨文件系统不支持硬链接，退化为拷贝到系统临时目录。
		tmpTarget := filepath.Join(os.TempDir(), fmt.Sprintf("rockpan-scan-%s.exe", rnd))
		if copyErr := copyExecutableFile(exePath, tmpTarget); copyErr != nil {
			return "", nil, fmt.Errorf("创建独立扫码进程副本失败: %w", copyErr)
		}
		chosenPath = tmpTarget
	}

	cleanup := func() {
		_ = os.Remove(chosenPath)
		if appData := os.Getenv("APPDATA"); appData != "" {
			_ = os.RemoveAll(filepath.Join(appData, filepath.Base(chosenPath)))
		}
	}
	return chosenPath, cleanup, nil
}

func copyExecutableFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

func resolveEmbeddedLoginTarget(drvName string) (targetURL, title string) {
	switch drvName {
	case yun139.DriverName:
		return "https://yun.139.com/w/", "扫码登录 — 中国移动云盘（扫完自动关窗）"
	case wopan.DriverName:
		return "https://pan.wo.cn/", "扫码登录 — 中国联通云盘（扫完自动关窗）"
	case cloud189.PrimaryDriverName:
		return "https://cloud.189.cn/", "网页登录 — 天翼云盘"
	case quarkuc.QuarkDriverName:
		return "https://pan.quark.cn/", "网页登录 — 夸克网盘"
	case quarkuc.UCDriverName:
		return "https://drive.uc.cn/", "网页登录 — UC 网盘"
	case baidu.DriverName:
		return "https://api.oplist.org/", "扫码授权 — 百度网盘（选择 baiduyun 扫码后自动导入）"
	case gdrive.DriverName:
		return "https://api.oplist.org/", "一键授权 — 谷歌云盘（选择 google 授权后自动导入）"
	case aliyundrive.DriverName:
		return "https://api.oplist.org/", "扫码授权 — 阿里云盘（选择 aliyundrive 扫码后自动导入）"
	case thunder.DriverName, thunder.ExpertDriverName:
		return "https://pan.xunlei.com/", "扫码登录 — 迅雷云盘（手机迅雷扫完自动关窗）"
	default:
		return "https://api.oplist.org/", "RockPan 扫码授权"
	}
}

func friendlyDriverTitle(drvName string) string {
	switch drvName {
	case yun139.DriverName:
		return "移动云盘"
	case wopan.DriverName:
		return "联通云盘"
	case cloud189.PrimaryDriverName:
		return "天翼云盘"
	case baidu.DriverName:
		return "百度网盘"
	case gdrive.DriverName:
		return "谷歌云盘"
	case quarkuc.QuarkDriverName:
		return "夸克网盘"
	case quarkuc.UCDriverName:
		return "UC 网盘"
	case aliyundrive.DriverName:
		return "阿里云盘"
	case thunder.DriverName, thunder.ExpertDriverName:
		return "迅雷云盘"
	default:
		return drvName
	}
}
