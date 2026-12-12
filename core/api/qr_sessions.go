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
	Provider   string `json:"provider"`    // 139Yun | WoPan | BaiduNetdisk | GoogleDrive | 189CloudPC
	Title      string `json:"title"`       // 窗口标题
	TargetURL  string `json:"target_url"`  // 官方扫码或授权入口
	DeliverURL string `json:"deliver_url"` // 主进程 127.0.0.1 回传地址
	IPCKey     string `json:"ipc_key"`     // 一次性随机回传校验码
	ProxyURL   string `json:"proxy_url,omitempty"`
}

type scanSession struct {
	mu           sync.Mutex
	id           string
	ipcKey       string
	driverName   string
	mode         string // native_qr | webview_scan
	label        string
	proxyURL     string
	useOnlineAPI bool
	enableBackup bool
	autoMount    bool
	letter       string
	profile      string
	yun139Type   string
	expiresAt    time.Time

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
	Driver       string `json:"driver"`
	Mode         string `json:"mode"` // native_qr | webview_scan | device_qr
	Label        string `json:"label"`
	Proxy        string `json:"proxy"`
	UseOnlineAPI bool   `json:"use_online_api"`
	EnableBackup bool   `json:"enable_backup"`
	AutoMount    bool   `json:"auto_mount"`
	Letter       string `json:"letter"`
	Profile      string `json:"profile"`
	Yun139Type   string `json:"yun139_type"`
	ClientID     string `json:"client_id"`
	ClientSec    string `json:"client_secret"`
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

	drvName := strings.TrimSpace(req.Driver)
	if drvName == "" {
		writeJSONError(w, http.StatusBadRequest, "未指定网盘类型")
		return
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
		id:           "scan-" + sidSuffix,
		ipcKey:       ipcKey,
		driverName:   drvName,
		mode:         req.Mode,
		label:        strings.TrimSpace(req.Label),
		proxyURL:     strings.TrimSpace(req.Proxy),
		useOnlineAPI: req.UseOnlineAPI,
		enableBackup: req.EnableBackup,
		autoMount:    req.AutoMount,
		letter:       strings.TrimSpace(req.Letter),
		profile:      req.Profile,
		yun139Type:   req.Yun139Type,
		expiresAt:    time.Now().Add(5 * time.Minute),
		state:        "waiting",
	}

	switch {
	case drvName == cloud189.PrimaryDriverName && (req.Mode == "" || req.Mode == "native_qr"):
		sess.mode = "native_qr"
		qrSess, qrErr := cloud189.StartQRLogin(ctx, s.cfg.C189QREndpoints)
		if qrErr != nil {
			writeJSONError(w, http.StatusBadGateway, qrErr.Error())
			return
		}
		sess.c189QR = qrSess
		sess.qrDataURL = qrSess.QRDataURL
		sess.authURL = "https://cloud.189.cn/"
		sess.message = "请打开手机「天翼云盘 App」扫一扫上方二维码"

	case (drvName == quarkuc.QuarkDriverName || drvName == quarkuc.UCDriverName) && (req.Mode == "" || req.Mode == "native_qr"):
		sess.mode = "native_qr"
		qrSess, qrErr := quarkuc.StartQRLogin(ctx, drvName, s.cfg.QuarkUCQREndpoints)
		if qrErr != nil {
			writeJSONError(w, http.StatusBadGateway, qrErr.Error())
			return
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
		devSess, devErr := baidu.StartDeviceQR(ctx, cid, csec, s.cfg.BaiduDeviceEndpoint, s.cfg.BaiduTokenEndpoint)
		if devErr != nil {
			writeJSONError(w, http.StatusBadGateway, vault.Redact(devErr.Error()))
			return
		}
		sess.baiduQR = devSess
		sess.qrDataURL = devSess.QRDataURL
		sess.authURL = devSess.VerificationURL
		sess.message = "请打开手机「百度网盘 App」扫描上方设备授权码"
		if devSess.UserCode != "" {
			sess.message = fmt.Sprintf("请打开手机「百度网盘 App」扫描上方设备授权码（确认码：%s）", devSess.UserCode)
		}

		s.scanSessions.Store(sess.id, sess)
		resp := map[string]any{
			"session_id":  sess.id,
			"mode":        sess.mode,
			"auth_url":    sess.authURL,
			"qr_data_url": sess.qrDataURL,
			"state":       sess.state,
			"message":     sess.message,
		}
		if usedPrivate {
			resp["used_private_oauth"] = true
		}
		writeJSON(w, http.StatusOK, resp)
		return

	case drvName == yun139.DriverName || drvName == wopan.DriverName || drvName == baidu.DriverName || drvName == gdrive.DriverName || drvName == cloud189.PrimaryDriverName || drvName == aliyundrive.DriverName || drvName == thunder.DriverName || drvName == thunder.ExpertDriverName || drvName == quarkuc.QuarkDriverName || drvName == quarkuc.UCDriverName:
		if (drvName == baidu.DriverName || drvName == gdrive.DriverName || drvName == aliyundrive.DriverName) && !req.UseOnlineAPI {
			writeJSONError(w, http.StatusBadRequest, "免填密钥一键扫码需勾选同意使用 OpenList 官方公共授权通道，或切换到「复制认证链接 / 手动填凭据」填入自建应用密钥")
			return
		}
		if drvName == gdrive.DriverName && sess.proxyURL == "" {
			if det := s.detectLocalProxies(ctx); det.Found && strings.TrimSpace(det.Recommended) != "" {
				sess.proxyURL = det.Recommended
			} else {
				writeJSONError(w, http.StatusBadRequest, "Google Drive 请先填写本机 HTTP/SOCKS5 代理地址")
				return
			}
		}
		sess.mode = "webview_scan"
		targetURL, title := resolveEmbeddedLoginTarget(drvName)
		sess.authURL = targetURL
		spec := LoginHelperSpec{
			Provider:   drvName,
			Title:      title,
			TargetURL:  targetURL,
			DeliverURL: s.BaseURL() + "/__scan_ipc/" + sess.id,
			IPCKey:     sess.ipcKey,
			ProxyURL:   sess.proxyURL,
		}
		cmd, cleanupFn, spawnErr := s.spawnHelperProcess(spec)
		if spawnErr != nil {
			writeJSONError(w, http.StatusInternalServerError, "启动独立扫码窗口失败: "+spawnErr.Error())
			return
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
					sess.message = "扫码登录窗口已关闭，如需继续可重新打开弹窗或切换手机验证码 / 复制链接登录"
				}
				sess.mu.Unlock()
			}()
		} else if cleanupFn != nil {
			cleanupFn()
		}

	default:
		writeJSONError(w, http.StatusBadRequest, "不支持的扫码网盘类型: "+drvName)
		return
	}

	s.scanSessions.Store(sess.id, sess)
	writeJSON(w, http.StatusOK, map[string]any{
		"session_id":  sess.id,
		"mode":        sess.mode,
		"auth_url":    sess.authURL,
		"qr_data_url": sess.qrDataURL,
		"state":       sess.state,
		"message":     sess.message,
	})
}

func (s *Server) handleScanLoginStatus(w http.ResponseWriter, r *http.Request, sessionID string) {
	val, ok := s.scanSessions.Load(sessionID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "扫码会话不存在或已过期")
		return
	}
	sess := val.(*scanSession)

	sess.mu.Lock()
	if time.Now().After(sess.expiresAt) && sess.state != "confirmed" {
		sess.state = "expired"
		sess.message = "扫码会话已超时，请重新发起"
	}
	curState := sess.state
	c189QR := sess.c189QR
	quarkQR := sess.quarkQR
	baiduQR := sess.baiduQR
	sess.mu.Unlock()

	if curState == "waiting" || curState == "scanned" {
		ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
		defer cancel()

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
	sess.mu.Unlock()
	writeJSON(w, http.StatusOK, resp)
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

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 32*1024))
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

	switch sess.driverName {
	case yun139.DriverName:
		captured["type"] = sess.yun139Type
	case baidu.DriverName, gdrive.DriverName, aliyundrive.DriverName:
		if sess.useOnlineAPI {
			captured["use_online_api"] = true
		}
	case thunder.DriverName, thunder.ExpertDriverName:
		if rt, _ := captured["refresh_token"].(string); strings.TrimSpace(rt) != "" {
			sess.mu.Lock()
			sess.driverName = thunder.ExpertDriverName
			sess.mu.Unlock()
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	s.finalizeScanSession(ctx, sess, captured, "")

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
		Addition:     addition,
	}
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
	Addition     map[string]any
}

func (s *Server) sealAndMountAccount(ctx context.Context, p sealAccountParams) (accID, mountedLetter, statusMsg string, err error) {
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
				ID:        mntID,
				AccountID: accID,
				VFSPath:   "/" + strings.ToLower(strings.TrimSuffix(normL, ":")) + "-" + mSuf[:4],
				Letter:    normL,
				Profile:   profile,
				AutoMount: true,
				LinkMode:  linkMode,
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
