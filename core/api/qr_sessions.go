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
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/cloud189"
	"github.com/lcq3327/rockpan/core/driver/gdrive"
	"github.com/lcq3327/rockpan/core/driver/wopan"
	"github.com/lcq3327/rockpan/core/driver/yun139"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

// LoginHelperSpec 通过子进程标准输入传递给 --login-helper，避免命令行参数暴露一次性通信密钥或代理参数。
type LoginHelperSpec struct {
	Provider   string `json:"provider"`    // 139Yun | WoPan | BaiduNetdisk | GoogleDrive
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

	qrDataURL     string
	state         string // waiting | scanned | confirmed | expired | error
	message       string
	accountID     string
	mountedLetter string

	c189QR  *cloud189.QRSession
	baiduQR *baidu.DeviceQRSession
	helper  *exec.Cmd
}

type scanStartRequest struct {
	Driver       string `json:"driver"`
	Mode         string `json:"mode"` // native_qr | webview_scan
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
	if req.Yun139Type == "" {
		req.Yun139Type = "personal"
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
		sess.message = "请打开手机「天翼云盘 App」扫一扫上方二维码"

	case drvName == baidu.DriverName && req.Mode == "device_qr":
		sess.mode = "native_qr"
		devSess, devErr := baidu.StartDeviceQR(ctx, req.ClientID, req.ClientSec, "", "")
		if devErr != nil {
			writeJSONError(w, http.StatusBadGateway, devErr.Error())
			return
		}
		sess.baiduQR = devSess
		sess.qrDataURL = devSess.QRDataURL
		sess.message = "请打开手机「百度网盘 App」扫描上方设备授权码"

	case drvName == yun139.DriverName || drvName == wopan.DriverName || drvName == baidu.DriverName || drvName == gdrive.DriverName:
		if (drvName == baidu.DriverName || drvName == gdrive.DriverName) && !req.UseOnlineAPI {
			writeJSONError(w, http.StatusBadRequest, "免填密钥一键扫码需勾选同意使用 OpenList 官方公共授权通道，或填入自建应用密钥")
			return
		}
		if drvName == gdrive.DriverName && sess.proxyURL == "" {
			writeJSONError(w, http.StatusBadRequest, "Google Drive 请先填写本机 HTTP/SOCKS5 代理地址")
			return
		}
		sess.mode = "webview_scan"
		targetURL, title := resolveEmbeddedLoginTarget(drvName)
		spec := LoginHelperSpec{
			Provider:   drvName,
			Title:      title,
			TargetURL:  targetURL,
			DeliverURL: s.BaseURL() + "/__scan_ipc/" + sess.id,
			IPCKey:     sess.ipcKey,
			ProxyURL:   sess.proxyURL,
		}
		cmd, spawnErr := s.spawnHelperProcess(spec)
		if spawnErr != nil {
			writeJSONError(w, http.StatusInternalServerError, "启动内嵌扫码窗口失败: "+spawnErr.Error())
			return
		}
		sess.helper = cmd
		sess.message = "已弹出官方扫码登录窗口，请在窗口中用手机 App 扫码（成功后自动关窗并挂载）"
		if cmd != nil {
			go func() {
				_ = cmd.Wait()
				sess.mu.Lock()
				if sess.state == "waiting" || sess.state == "scanned" {
					sess.state = "expired"
					sess.message = "扫码登录窗口已关闭，如需继续请重新点击扫码登录"
				}
				sess.mu.Unlock()
			}()
		}

	default:
		writeJSONError(w, http.StatusBadRequest, "不支持的扫码网盘类型: "+drvName)
		return
	}

	s.scanSessions.Store(sess.id, sess)
	writeJSON(w, http.StatusOK, map[string]any{
		"session_id":  sess.id,
		"mode":        sess.mode,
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
	baiduQR := sess.baiduQR
	sess.mu.Unlock()

	// 若是页内二维码且尚在等待中，触发一次后端轮询。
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
		} else if baiduQR != nil {
			res, err := baiduQR.Poll(ctx)
			if err == nil {
				if res.State == "confirmed" {
					s.finalizeScanSession(ctx, sess, res.Addition, "")
				} else {
					sess.mu.Lock()
					if sess.state != "confirmed" {
						sess.state = res.State
						sess.message = res.Message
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

	// 按各驱动补充模式字段。
	switch sess.driverName {
	case yun139.DriverName:
		captured["type"] = sess.yun139Type
	case baidu.DriverName, gdrive.DriverName:
		if sess.useOnlineAPI {
			captured["use_online_api"] = true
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
	drvName := sess.driverName
	useOnline := sess.useOnlineAPI
	lbl := sess.label
	proxyURL := sess.proxyURL
	enableBackup := sess.enableBackup
	autoMount := sess.autoMount
	letter := sess.letter
	profile := sess.profile
	sess.mu.Unlock()

	rawAdd, err := json.Marshal(addition)
	if err != nil {
		sess.setError("序列化凭据失败: " + err.Error())
		return
	}
	defer vault.WipeBytes(rawAdd)

	cleanJSON := string(rawAdd)
	if spec, ok := driver.LookupAdapter(drvName); ok && spec.SanitizeAddition != nil {
		cleanJSON, err = spec.SanitizeAddition(cleanJSON, useOnline)
		if err != nil {
			sess.setError(err.Error())
			return
		}
	}
	cleanBytes := []byte(cleanJSON)
	defer vault.WipeBytes(cleanBytes)

	suf, _ := randomHex(6)
	accID := "acc-" + suf
	if lbl == "" {
		baseTitle := friendlyDriverTitle(drvName)
		if loginHint != "" {
			lbl = fmt.Sprintf("%s (%s)", baseTitle, loginHint)
		} else {
			lbl = fmt.Sprintf("%s-%s", baseTitle, suf[:4])
		}
	}
	var backupDrv string
	if drvName == cloud189.PrimaryDriverName && enableBackup {
		backupDrv = cloud189.BackupDriverName
	}

	cipherBlob, nonce, err := s.cfg.Vault.SealCredential(accID, cleanBytes)
	if err != nil {
		sess.setError("加密保存凭据失败: " + err.Error())
		return
	}
	err = s.cfg.Store.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        drvName,
		Label:         lbl,
		Proxy:         proxyURL,
		UseOnlineAPI:  useOnline,
		PrimaryDriver: drvName,
		BackupDriver:  backupDrv,
		Status:        "ok",
	}, store.Credential{
		AccountID: accID,
		Cipher:    cipherBlob,
		Nonce:     nonce,
	})
	if err != nil {
		sess.setError("写入账号存储失败: " + err.Error())
		return
	}

	var mountedLetter string
	statusMsg := fmt.Sprintf("已成功登录「%s」并加密入库", lbl)

	if autoMount {
		chosenLetter := letter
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
					statusMsg = fmt.Sprintf("扫码登录成功！已自动挂载至本地盘符 %s", normL)
				} else {
					statusMsg = fmt.Sprintf("账号已保存，但自动挂载盘符 %s 暂未完成：%v", normL, actErr)
				}
			}
		}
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

func (s *Server) spawnHelperProcess(spec LoginHelperSpec) (*exec.Cmd, error) {
	if s.cfg.SpawnHelperFn != nil {
		return nil, s.cfg.SpawnHelperFn(spec)
	}
	exePath, err := os.Executable()
	if err != nil {
		return nil, err
	}
	specBytes, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exePath, "--login-helper")
	cmd.Stdin = bytes.NewReader(specBytes)
	if err := cmd.Start(); err != nil {
		vault.WipeBytes(specBytes)
		return nil, err
	}
	return cmd, nil
}

func resolveEmbeddedLoginTarget(drvName string) (targetURL, title string) {
	switch drvName {
	case yun139.DriverName:
		return "https://yun.139.com/w/", "扫码登录 — 中国移动云盘（扫完自动关窗）"
	case wopan.DriverName:
		return "https://pan.wo.cn/", "扫码登录 — 中国联通云盘（扫完自动关窗）"
	case baidu.DriverName:
		return "https://api.oplist.org/", "扫码授权 — 百度网盘（选择百度云盘扫码后自动导入）"
	case gdrive.DriverName:
		return "https://api.oplist.org/", "一键授权 — 谷歌云盘（选择 Google Drive 授权后自动导入）"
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
	default:
		return drvName
	}
}
