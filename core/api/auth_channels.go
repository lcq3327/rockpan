package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
	"github.com/lcq3327/rockpan/core/auth"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/aliyundrive"
	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/cloud189"
	"github.com/lcq3327/rockpan/core/driver/gdrive"
	"github.com/lcq3327/rockpan/core/driver/onedrive"
	"github.com/lcq3327/rockpan/core/driver/quarkuc"
	"github.com/lcq3327/rockpan/core/driver/thunder"
	"github.com/lcq3327/rockpan/core/driver/wopan"
	"github.com/lcq3327/rockpan/core/driver/yun139"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vault"
	qrcode "github.com/skip2/go-qrcode"
)

type smsLoginSession struct {
	mu           sync.Mutex
	id           string
	driverName   string
	phone        string
	loginPwdBuf  []byte
	proxyURL     string
	label        string
	enableBackup bool
	autoMount    bool
	letter       string
	profile      string
	yun139Type   string
	expiresAt    time.Time

	yun139Sess *yun139.SMSLoginSession
	c189Drv    rockpanfacade.Driver
}

func (sess *smsLoginSession) cleanup(ctx context.Context) {
	sess.mu.Lock()
	vault.WipeBytes(sess.loginPwdBuf)
	sess.loginPwdBuf = nil
	y139 := sess.yun139Sess
	sess.yun139Sess = nil
	c189 := sess.c189Drv
	sess.c189Drv = nil
	sess.mu.Unlock()

	if y139 != nil {
		y139.Close(ctx)
	}
	if c189 != nil {
		_ = c189.Drop(ctx)
	}
}

type smsStartRequest struct {
	Driver       string `json:"driver"`
	Phone        string `json:"phone"`
	LoginPwd     string `json:"password"`
	Label        string `json:"label"`
	Proxy        string `json:"proxy"`
	EnableBackup bool   `json:"enable_backup"`
	AutoMount    bool   `json:"auto_mount"`
	Letter       string `json:"letter"`
	Profile      string `json:"profile"`
	Region       string `json:"region"`
	Yun139Type   string `json:"yun139_type"`
}

// handleSMSLoginStart 发起手机号 + 密码 + 短信验证码两阶段登录（支持中国移动云盘、中国联通云盘、天翼云盘）。
func (s *Server) handleSMSLoginStart(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()

	rawReq, err := io.ReadAll(io.LimitReader(r.Body, 16*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(rawReq)

	var req smsStartRequest
	if err := json.Unmarshal(rawReq, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "JSON 参数格式非法")
		return
	}

	drvName := strings.TrimSpace(req.Driver)
	phone := strings.TrimSpace(req.Phone)
	pwd := strings.TrimSpace(req.LoginPwd)
	if phone == "" || pwd == "" {
		writeJSONError(w, http.StatusBadRequest, "请输入手机号与登录密码（首次发送验证码需校验账号）")
		return
	}
	if req.Profile == "" {
		req.Profile = "stream"
	}
	if req.Yun139Type == "" || req.Yun139Type == "personal" {
		req.Yun139Type = "personal_new"
	}

	sidSuffix, _ := randomHex(8)
	sess := &smsLoginSession{
		id:           "sms-" + sidSuffix,
		driverName:   drvName,
		phone:        phone,
		proxyURL:     strings.TrimSpace(req.Proxy),
		label:        strings.TrimSpace(req.Label),
		enableBackup: req.EnableBackup,
		autoMount:    req.AutoMount,
		letter:       strings.TrimSpace(req.Letter),
		profile:      req.Profile,
		yun139Type:   req.Yun139Type,
		expiresAt:    time.Now().Add(5 * time.Minute),
	}

	switch drvName {
	case wopan.DriverName:
		out, err := wopan.SendLoginSMS(ctx, phone, pwd, sess.proxyURL, s.cfg.WoPanRoundTripper)
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, err.Error())
			return
		}
		sess.loginPwdBuf = append([]byte(nil), pwd...)
		s.smsSessions.Store(sess.id, sess)
		writeJSON(w, http.StatusOK, map[string]any{
			"session_id": sess.id,
			"state":      "need_sms",
			"message":    out.Message,
		})

	case yun139.DriverName:
		ySess, out, err := yun139.StartSMSLogin(ctx, phone, pwd, req.Yun139Type, sess.proxyURL)
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, err.Error())
			return
		}
		if !out.NeedSMS && len(out.Addition) > 0 {
			accID, mounted, msg, sealErr := s.sealAndMountAccount(ctx, sealAccountParams{
				DriverName: drvName,
				Label:      sess.label,
				LoginHint:  maskPhoneHint(phone),
				ProxyURL:   sess.proxyURL,
				AutoMount:  sess.autoMount,
				Letter:     sess.letter,
				Profile:    sess.profile,
				Addition:   out.Addition,
			})
			if sealErr != nil {
				writeJSONError(w, http.StatusBadRequest, sealErr.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"state":          "confirmed",
				"account_id":     accID,
				"mounted_letter": mounted,
				"message":        msg,
			})
			return
		}
		sess.yun139Sess = ySess
		s.smsSessions.Store(sess.id, sess)
		writeJSON(w, http.StatusOK, map[string]any{
			"session_id": sess.id,
			"state":      "need_sms",
			"message":    out.Message,
		})

	case cloud189.PrimaryDriverName:
		cDrv, addMap, needSMS, msg, err := start189PasswordOrSMS(ctx, phone, pwd, sess.proxyURL)
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, err.Error())
			return
		}
		if !needSMS {
			accID, mounted, doneMsg, sealErr := s.sealAndMountAccount(ctx, sealAccountParams{
				DriverName:   drvName,
				Label:        sess.label,
				LoginHint:    maskPhoneHint(phone),
				ProxyURL:     sess.proxyURL,
				EnableBackup: sess.enableBackup,
				AutoMount:    sess.autoMount,
				Letter:       sess.letter,
				Profile:      sess.profile,
				Addition:     addMap,
			})
			if sealErr != nil {
				writeJSONError(w, http.StatusBadRequest, sealErr.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"state":          "confirmed",
				"account_id":     accID,
				"mounted_letter": mounted,
				"message":        doneMsg,
			})
			return
		}
		sess.c189Drv = cDrv
		s.smsSessions.Store(sess.id, sess)
		writeJSON(w, http.StatusOK, map[string]any{
			"session_id": sess.id,
			"state":      "need_sms",
			"message":    msg,
		})

	default:
		writeJSONError(w, http.StatusBadRequest, "该网盘不支持手机号验证码登录，请使用扫码或复制认证链接")
	}
}

func (s *Server) handleSMSLoginVerify(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()

	rawReq, err := io.ReadAll(io.LimitReader(r.Body, 8*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(rawReq)

	var req struct {
		SessionID string `json:"session_id"`
		SMSCode   string `json:"sms_code"`
	}
	if err := json.Unmarshal(rawReq, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}
	smsCode := strings.TrimSpace(req.SMSCode)
	if req.SessionID == "" || smsCode == "" {
		writeJSONError(w, http.StatusBadRequest, "请输入收到的短信验证码")
		return
	}

	val, ok := s.smsSessions.Load(req.SessionID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "短信验证会话不存在或已过期，请重新发送验证码")
		return
	}
	sess := val.(*smsLoginSession)
	if time.Now().After(sess.expiresAt) {
		s.smsSessions.Delete(req.SessionID)
		sess.cleanup(ctx)
		writeJSONError(w, http.StatusGone, "短信验证码已超时，请重新获取")
		return
	}

	var addition map[string]any
	switch sess.driverName {
	case wopan.DriverName:
		sess.mu.Lock()
		pwdStr := string(sess.loginPwdBuf)
		sess.mu.Unlock()
		addition, err = wopan.VerifyLoginSMS(ctx, sess.phone, pwdStr, smsCode, sess.proxyURL, s.cfg.WoPanRoundTripper)
	case yun139.DriverName:
		if sess.yun139Sess == nil {
			err = errors.New("移动云盘短信会话已关闭")
		} else {
			var out *yun139.SMSLoginResult
			out, err = sess.yun139Sess.VerifySMS(ctx, smsCode)
			if err == nil {
				addition = out.Addition
			}
		}
	case cloud189.PrimaryDriverName:
		addition, err = verify189SMS(ctx, sess.c189Drv, smsCode, sess.proxyURL)
	default:
		err = errors.New("不支持的短信会话类型")
	}

	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}

	s.smsSessions.Delete(req.SessionID)
	sess.cleanup(ctx)

	accID, mounted, msg, sealErr := s.sealAndMountAccount(ctx, sealAccountParams{
		DriverName:   sess.driverName,
		Label:        sess.label,
		LoginHint:    maskPhoneHint(sess.phone),
		ProxyURL:     sess.proxyURL,
		EnableBackup: sess.enableBackup,
		AutoMount:    sess.autoMount,
		Letter:       sess.letter,
		Profile:      sess.profile,
		Addition:     addition,
	})
	if sealErr != nil {
		writeJSONError(w, http.StatusBadRequest, sealErr.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"state":          "confirmed",
		"account_id":     accID,
		"mounted_letter": mounted,
		"message":        msg,
	})
}

func start189PasswordOrSMS(ctx context.Context, phone, loginPwd, proxyURL string) (rockpanfacade.Driver, map[string]any, bool, string, error) {
	initBytes, _ := json.Marshal(map[string]any{
		"login_type": "password",
		"username":   phone,
		"password":   loginPwd,
		"type":       "personal",
	})
	defer vault.WipeBytes(initBytes)

	d, err := rockpanfacade.NewUninitDriver(cloud189.PrimaryDriverName, "", string(initBytes))
	if err != nil {
		return nil, nil, false, "", err
	}
	rCtx := driver.WithAccountRoute(ctx, driver.AccountRoute{
		DriverName: cloud189.PrimaryDriverName,
		ProxyURL:   proxyURL,
	})
	initErr := d.Init(rCtx)
	if initErr == nil {
		addMap, extErr := extract189Addition(rCtx, d)
		return nil, addMap, false, "", extErr
	}
	if strings.Contains(initErr.Error(), "second device verification is required") {
		return d, nil, true, "已向天翼绑定手机发送设备验证短信码，请输入验证码完成登录", nil
	}
	_ = d.Drop(rCtx)
	if spec, ok := driver.LookupAdapter(cloud189.PrimaryDriverName); ok && spec.MapError != nil {
		return nil, nil, false, "", spec.MapError("sms_start", initErr)
	}
	return nil, nil, false, "", initErr
}

func verify189SMS(ctx context.Context, d rockpanfacade.Driver, smsCode, proxyURL string) (map[string]any, error) {
	if d == nil {
		return nil, errors.New("天翼短信验证会话已失效，请重新获取验证码")
	}
	patchBytes, _ := json.Marshal(map[string]any{"sms_code": smsCode})
	defer vault.WipeBytes(patchBytes)
	if err := json.Unmarshal(patchBytes, d.GetAddition()); err != nil {
		return nil, err
	}
	rCtx := driver.WithAccountRoute(ctx, driver.AccountRoute{
		DriverName: cloud189.PrimaryDriverName,
		ProxyURL:   proxyURL,
	})
	if err := d.Init(rCtx); err != nil {
		if spec, ok := driver.LookupAdapter(cloud189.PrimaryDriverName); ok && spec.MapError != nil {
			return nil, spec.MapError("sms_verify", err)
		}
		return nil, err
	}
	return extract189Addition(rCtx, d)
}

func extract189Addition(ctx context.Context, d rockpanfacade.Driver) (map[string]any, error) {
	defer func() { _ = d.Drop(ctx) }()
	raw, err := json.Marshal(d.GetAddition())
	if err != nil {
		return nil, err
	}
	defer vault.WipeBytes(raw)
	out := make(map[string]any)
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	delete(out, "sms_code")
	return out, nil
}

// --- 复制认证链接 / 本地非阻塞 OAuth 监听 / 粘贴回调或令牌直接挂盘 ---

type oauthLinkSession struct {
	mu           sync.Mutex
	id           string
	driverName   string
	mode         string // local_oauth | official_web
	authURL      string
	redirectURI  string
	qrDataURL    string
	stateNonce   string
	pkceVerifier string
	clientID     string
	clientSecBuf []byte
	workerURL    string

	label             string
	proxyURL          string
	proxyAutoDetected bool
	useOnlineAPI      bool
	usedPrivateOAuth  bool
	enableBackup      bool
	autoMount         bool
	letter            string
	profile           string
	region            string
	yun139Type        string
	expiresAt         time.Time

	state         string // waiting | confirmed | expired | error
	message       string
	accountID     string
	mountedLetter string

	cbSrv *http.Server
}

func (sess *oauthLinkSession) closeCallbackServer() {
	sess.mu.Lock()
	srv := sess.cbSrv
	sess.cbSrv = nil
	vault.WipeBytes(sess.clientSecBuf)
	sess.clientSecBuf = nil
	sess.mu.Unlock()
	if srv != nil {
		sc, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(sc)
	}
}

type oauthLinkStartRequest struct {
	Driver       string `json:"driver"`
	Label        string `json:"label"`
	Proxy        string `json:"proxy"`
	UseProxy     *bool  `json:"use_proxy"`
	UseOnlineAPI bool   `json:"use_online_api"`
	EnableBackup bool   `json:"enable_backup"`
	AutoMount    bool   `json:"auto_mount"`
	Letter       string `json:"letter"`
	Profile      string `json:"profile"`
	Region       string `json:"region"`
	Yun139Type   string `json:"yun139_type"`
	ClientID     string `json:"client_id"`
	ClientSec    string `json:"client_secret"`
	OpenBrowser  bool   `json:"open_browser"`
}

// handleOAuthLinkStart 生成可一键复制、系统浏览器打开或手机扫码的认证链接会话（非阻塞，支持本地回环自动接码 + 手动粘贴兜底）。
func (s *Server) handleOAuthLinkStart(w http.ResponseWriter, r *http.Request) {
	rawReq, err := io.ReadAll(io.LimitReader(r.Body, 16*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(rawReq)

	var req oauthLinkStartRequest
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
	effectiveProxy, forceDirect := s.resolveEffectiveLoginProxy(r.Context(), drvName, req.Proxy, req.UseProxy)
	proxyAutoDetected := false
	if drvName == gdrive.DriverName && effectiveProxy == "" && !forceDirect {
		if det := s.detectLocalProxies(r.Context()); det.Found && strings.TrimSpace(det.Recommended) != "" {
			effectiveProxy = det.Recommended
			proxyAutoDetected = true
		}
	}

	region := strings.ToLower(strings.TrimSpace(req.Region))
	switch region {
	case "global", "cn", "us", "de":
	default:
		region = "global"
	}

	sidSuffix, _ := randomHex(8)
	sess := &oauthLinkSession{
		id:                "olink-" + sidSuffix,
		driverName:        drvName,
		label:             strings.TrimSpace(req.Label),
		proxyURL:          effectiveProxy,
		proxyAutoDetected: proxyAutoDetected,
		useOnlineAPI:      req.UseOnlineAPI,
		enableBackup:      req.EnableBackup,
		autoMount:         req.AutoMount,
		letter:            strings.TrimSpace(req.Letter),
		profile:           req.Profile,
		region:            region,
		yun139Type:        req.Yun139Type,
		expiresAt:         time.Now().Add(8 * time.Minute),
		state:             "waiting",
	}

	var cid, csec, workerURL string
	var usedPrivate bool
	if drvName == baidu.DriverName || drvName == gdrive.DriverName || drvName == aliyundrive.DriverName || drvName == onedrive.DriverName {
		resolved := s.resolveOAuthAppCredentials(r.Context(), drvName, req.ClientID, req.ClientSec)
		defer resolved.Wipe()
		cid = resolved.ClientID
		csec = string(resolved.ClientSecBuf)
		workerURL = resolved.WorkerURL
		usedPrivate = resolved.Source == "builtin" || resolved.Source == "vault"
	}

	switch {
	case (drvName == baidu.DriverName || drvName == gdrive.DriverName || drvName == onedrive.DriverName) && cid != "" && (csec != "" || workerURL != ""):
		ln, lErr := net.Listen("tcp", "127.0.0.1:0")
		if lErr != nil {
			writeJSONError(w, http.StatusInternalServerError, "启动本地 OAuth 回调监听失败: "+lErr.Error())
			return
		}
		port := ln.Addr().(*net.TCPAddr).Port
		redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)
		stateNonce, _ := randomHex(12)

		sess.mode = "local_oauth"
		sess.redirectURI = redirectURI
		sess.stateNonce = stateNonce
		sess.clientID = cid
		if csec != "" {
			sess.clientSecBuf = append([]byte(nil), csec...)
		}
		sess.workerURL = workerURL
		sess.usedPrivateOAuth = usedPrivate

		switch drvName {
		case baidu.DriverName:
			sess.authURL = baidu.BuildAuthorizeURL(cid, redirectURI, stateNonce)
		case onedrive.DriverName:
			verifier, challenge, pkceErr := onedrive.GeneratePKCE()
			if pkceErr != nil {
				_ = ln.Close()
				writeJSONError(w, http.StatusInternalServerError, pkceErr.Error())
				return
			}
			sess.pkceVerifier = verifier
			sess.authURL = onedrive.BuildAuthorizeURL(region, cid, redirectURI, stateNonce, challenge)
		default:
			verifier, challenge, pkceErr := gdrive.GeneratePKCE()
			if pkceErr != nil {
				_ = ln.Close()
				writeJSONError(w, http.StatusInternalServerError, pkceErr.Error())
				return
			}
			sess.pkceVerifier = verifier
			sess.authURL = gdrive.BuildAuthorizeURL(cid, redirectURI, stateNonce, challenge)
		}
		sess.qrDataURL = encodeQRDataURL(sess.authURL)
		sess.message = "请点击「在浏览器中打开」完成官方登录授权（授权后自动回环挂盘）；也可扫码或复制链接在其他浏览器中打开"

		cbMux := http.NewServeMux()
		cbMux.HandleFunc("/callback", func(cw http.ResponseWriter, cr *http.Request) {
			writeCBHTML := func(status int, success bool, title, detail string) {
				cw.Header().Set("Content-Type", "text/html; charset=utf-8")
				cw.Header().Set("Cache-Control", "no-store")
				cw.WriteHeader(status)
				_, _ = cw.Write([]byte(renderOAuthCallbackHTML(success, title, detail)))
			}

			if cr.URL.Query().Get("state") != stateNonce {
				writeCBHTML(http.StatusBadRequest, false, "授权状态校验失败", "回调 state 参数与当前授权会话不匹配，请返回 RockPan 重新发起登录授权。")
				return
			}
			if errParam := strings.TrimSpace(cr.URL.Query().Get("error")); errParam != "" {
				errDesc := strings.TrimSpace(cr.URL.Query().Get("error_description"))
				detail := "官方授权已取消或未完成：" + vault.Redact(errParam)
				if errDesc != "" {
					detail += " (" + vault.Redact(errDesc) + ")"
				}
				sess.mu.Lock()
				if sess.state != "confirmed" {
					sess.state = "error"
					sess.message = fmt.Sprintf("官方授权未完成（%s），请重新发起授权", vault.Redact(errParam))
				}
				sess.mu.Unlock()
				go sess.closeCallbackServer()
				writeCBHTML(http.StatusOK, false, "授权已取消或未完成", detail)
				return
			}
			code := strings.TrimSpace(cr.URL.Query().Get("code"))
			if code == "" {
				writeCBHTML(http.StatusBadRequest, false, "未收到授权码", "官方回调未携带授权码 code，请返回 RockPan 重新发起登录授权。")
				return
			}
			exCtx, exCancel := context.WithTimeout(context.Background(), 35*time.Second)
			defer exCancel()
			if exErr := s.completeOAuthCodeExchange(exCtx, sess, code); exErr != nil {
				writeCBHTML(http.StatusBadGateway, false, "换取授权令牌失败", "RockPan 换取令牌失败："+vault.Redact(exErr.Error()))
				return
			}
			writeCBHTML(http.StatusOK, true, "RockPan 授权成功并已完成加密挂盘", "即将自动返回 RockPan 客户端；如页面未自动关闭，可点击下方按钮或手动关闭标签页。")
		})
		cbSrv := &http.Server{Handler: cbMux, ReadHeaderTimeout: 10 * time.Second}
		sess.cbSrv = cbSrv
		go func() { _ = cbSrv.Serve(ln) }()
		time.AfterFunc(8*time.Minute, sess.closeCallbackServer)

	case drvName == baidu.DriverName || drvName == gdrive.DriverName || drvName == aliyundrive.DriverName || drvName == onedrive.DriverName:
		writeJSONError(w, http.StatusBadRequest, "请先在面板中配置该网盘的自建 OAuth 应用 Client ID 与 Client Secret")
		return

	default:
		targetURL, _ := resolveEmbeddedLoginTarget(drvName)
		if targetURL == "" {
			writeJSONError(w, http.StatusBadRequest, "不支持的认证链接网盘类型")
			return
		}
		sess.mode = "official_web"
		sess.authURL = targetURL
		sess.qrDataURL = encodeQRDataURL(targetURL)
		sess.message = "请扫描上方二维码或复制官方链接登录，将获取到的令牌粘贴到下方直接挂盘"
	}

	s.oauthSessions.Store(sess.id, sess)
	if req.OpenBrowser && sess.authURL != "" {
		_ = s.cfg.OpenURLFn(sess.authURL)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"session_id":          sess.id,
		"mode":                sess.mode,
		"auth_url":            sess.authURL,
		"redirect_uri":        sess.redirectURI,
		"qr_data_url":         sess.qrDataURL,
		"state":               sess.state,
		"message":             sess.message,
		"proxy_url":           sess.proxyURL,
		"proxy_auto_detected": sess.proxyAutoDetected,
		"used_private_oauth":  sess.usedPrivateOAuth,
	})
}

func (s *Server) handleOAuthLinkStatus(w http.ResponseWriter, _ *http.Request, sessionID string) {
	val, ok := s.oauthSessions.Load(sessionID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "认证链接会话不存在或已过期")
		return
	}
	sess := val.(*oauthLinkSession)

	sess.mu.Lock()
	if time.Now().After(sess.expiresAt) && sess.state == "waiting" {
		sess.state = "expired"
		sess.message = "认证链接会话已超时，请重新生成"
	}
	resp := map[string]any{
		"session_id":          sess.id,
		"mode":                sess.mode,
		"auth_url":            sess.authURL,
		"redirect_uri":        sess.redirectURI,
		"qr_data_url":         sess.qrDataURL,
		"state":               sess.state,
		"message":             sess.message,
		"account_id":          sess.accountID,
		"mounted_letter":      sess.mountedLetter,
		"proxy_url":           sess.proxyURL,
		"proxy_auto_detected": sess.proxyAutoDetected,
		"used_private_oauth":  sess.usedPrivateOAuth,
	}
	sess.mu.Unlock()
	writeJSON(w, http.StatusOK, resp)
}

// handleOAuthLinkExchange 接收用户粘贴的回调完整 URL（含 ?code=...）、授权码或 refresh_token / JSON 凭据并完成换码与挂盘。
func (s *Server) handleOAuthLinkExchange(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()

	rawReq, err := io.ReadAll(io.LimitReader(r.Body, 32*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(rawReq)

	var req struct {
		SessionID   string `json:"session_id"`
		PastedInput string `json:"pasted_input"`
	}
	if err := json.Unmarshal(rawReq, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "参数格式非法")
		return
	}
	pasted := strings.TrimSpace(req.PastedInput)
	if req.SessionID == "" || pasted == "" {
		writeJSONError(w, http.StatusBadRequest, "请粘贴浏览器回调链接、授权码或获取到的令牌内容")
		return
	}

	val, ok := s.oauthSessions.Load(req.SessionID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "认证会话已过期，请重新点击生成认证链接")
		return
	}
	sess := val.(*oauthLinkSession)

	// 情况 1：本地自建 OAuth 会话且粘贴的是回调链接或授权码
	if sess.mode == "local_oauth" && !strings.HasPrefix(pasted, "{") {
		code, stateParam := extractCodeFromCallbackInput(pasted)
		if stateParam != "" && sess.stateNonce != "" && stateParam != sess.stateNonce {
			writeJSONError(w, http.StatusBadRequest, "粘贴的回调链接 state 与当前会话不匹配，请使用最新生成的认证链接")
			return
		}
		if code != "" {
			if err := s.completeOAuthCodeExchange(ctx, sess, code); err != nil {
				writeJSONError(w, http.StatusBadGateway, err.Error())
				return
			}
			sess.mu.Lock()
			resp := map[string]any{
				"state":          sess.state,
				"account_id":     sess.accountID,
				"mounted_letter": sess.mountedLetter,
				"message":        sess.message,
			}
			sess.mu.Unlock()
			writeJSON(w, http.StatusOK, resp)
			return
		}
	}

	// 情况 2：粘贴了 refresh_token、Authorization 或整段 JSON 凭据
	targetDrv := sess.driverName
	addition, parseErr := parsePastedCredentialForDriver(targetDrv, pasted, sess.yun139Type, sess.useOnlineAPI)
	if parseErr != nil {
		writeJSONError(w, http.StatusBadRequest, parseErr.Error())
		return
	}
	if targetDrv == thunder.DriverName {
		if rt, _ := addition["refresh_token"].(string); strings.TrimSpace(rt) != "" {
			targetDrv = thunder.ExpertDriverName
		}
	}

	accID, mounted, msg, sealErr := s.sealAndMountAccount(ctx, sealAccountParams{
		DriverName:   targetDrv,
		Label:        sess.label,
		ProxyURL:     sess.proxyURL,
		UseOnlineAPI: sess.useOnlineAPI,
		EnableBackup: sess.enableBackup,
		AutoMount:    sess.autoMount,
		Letter:       sess.letter,
		Profile:      sess.profile,
		Addition:     addition,
	})
	if sealErr != nil {
		writeJSONError(w, http.StatusBadRequest, sealErr.Error())
		return
	}

	sess.mu.Lock()
	sess.state = "confirmed"
	sess.accountID = accID
	sess.mountedLetter = mounted
	sess.message = msg
	sess.mu.Unlock()
	sess.closeCallbackServer()

	writeJSON(w, http.StatusOK, map[string]any{
		"state":          "confirmed",
		"account_id":     accID,
		"mounted_letter": mounted,
		"message":        msg,
	})
}

func (s *Server) completeOAuthCodeExchange(ctx context.Context, sess *oauthLinkSession, code string) error {
	sess.mu.Lock()
	if sess.state == "confirmed" {
		sess.mu.Unlock()
		return nil
	}
	drvName := sess.driverName
	cid := sess.clientID
	csec := string(sess.clientSecBuf)
	workerURL := sess.workerURL
	redirectURI := sess.redirectURI
	verifier := sess.pkceVerifier
	proxyURL := sess.proxyURL
	region := sess.region
	sess.mu.Unlock()

	addMap := make(map[string]any)
	useOnline := false

	if workerURL != "" {
		providerKey := "gdrive"
		switch drvName {
		case baidu.DriverName:
			providerKey = "baidu"
		case onedrive.DriverName:
			if region != "" && region != "global" {
				providerKey = "onedrive:" + region
			} else {
				providerKey = "onedrive"
			}
		}
		tok, err := auth.ExchangeCodeViaWorker(ctx, s.cfg.OAuthHTTPClient, workerURL, providerKey, code, redirectURI, verifier, proxyURL)
		if err != nil {
			redErr := vault.Redact(err.Error())
			sess.mu.Lock()
			sess.state = "error"
			sess.message = redErr
			sess.mu.Unlock()
			return errors.New(redErr)
		}
		renewURL, rErr := auth.WorkerRenewEndpoint(workerURL)
		if rErr != nil {
			redErr := vault.Redact(rErr.Error())
			sess.mu.Lock()
			sess.state = "error"
			sess.message = redErr
			sess.mu.Unlock()
			return errors.New(redErr)
		}
		useOnline = true
		addMap["use_online_api"] = true
		addMap["api_url_address"] = renewURL
		addMap["access_token"] = tok.AccessToken
		addMap["refresh_token"] = tok.RefreshToken
		if drvName == onedrive.DriverName && region != "" {
			addMap["region"] = region
		}
	} else {
		addMap["client_id"] = cid
		addMap["client_secret"] = csec
		switch drvName {
		case baidu.DriverName:
			tok, err := baidu.ExchangeAuthCode(ctx, s.cfg.OAuthHTTPClient, cid, csec, code, redirectURI)
			if err != nil {
				redErr := vault.Redact(err.Error())
				sess.mu.Lock()
				sess.state = "error"
				sess.message = redErr
				sess.mu.Unlock()
				return errors.New(redErr)
			}
			addMap["access_token"] = tok.AccessToken
			addMap["refresh_token"] = tok.RefreshToken
		case onedrive.DriverName:
			tok, err := onedrive.ExchangeAuthCode(ctx, s.cfg.OAuthHTTPClient, "", proxyURL, region, cid, csec, code, redirectURI, verifier)
			if err != nil {
				redErr := vault.Redact(err.Error())
				sess.mu.Lock()
				sess.state = "error"
				sess.message = redErr
				sess.mu.Unlock()
				return errors.New(redErr)
			}
			addMap["region"] = region
			addMap["redirect_uri"] = redirectURI
			addMap["access_token"] = tok.AccessToken
			addMap["refresh_token"] = tok.RefreshToken
		default:
			tok, err := s.exchangeGoogleAuthCode(ctx, proxyURL, cid, csec, code, redirectURI, verifier)
			if err != nil {
				redErr := vault.Redact(err.Error())
				sess.mu.Lock()
				sess.state = "error"
				sess.message = redErr
				sess.mu.Unlock()
				return errors.New(redErr)
			}
			addMap["access_token"] = tok.AccessToken
			addMap["refresh_token"] = tok.RefreshToken
		}
	}

	accID, mounted, msg, err := s.sealAndMountAccount(ctx, sealAccountParams{
		DriverName:   sess.driverName,
		Label:        sess.label,
		ProxyURL:     sess.proxyURL,
		UseOnlineAPI: useOnline,
		EnableBackup: sess.enableBackup,
		AutoMount:    sess.autoMount,
		Letter:       sess.letter,
		Profile:      sess.profile,
		Addition:     addMap,
	})
	if err != nil {
		redErr := vault.Redact(err.Error())
		sess.mu.Lock()
		sess.state = "error"
		sess.message = redErr
		sess.mu.Unlock()
		return errors.New(redErr)
	}

	sess.mu.Lock()
	sess.state = "confirmed"
	sess.accountID = accID
	sess.mountedLetter = mounted
	sess.message = msg
	sess.mu.Unlock()
	go sess.closeCallbackServer()
	return nil
}

const defaultGoogleExchangeURL = "https://oauth2.googleapis.com/token"

func (s *Server) exchangeGoogleAuthCode(ctx context.Context, proxyURL, clientID, clientSecret, code, redirectURI, codeVerifier string) (*gdrive.OAuthTokens, error) {
	endpoint := strings.TrimSpace(s.cfg.GoogleTokenEndpoint)
	if endpoint == "" && s.cfg.OAuthHTTPClient == nil {
		return gdrive.ExchangeAuthCode(ctx, proxyURL, clientID, clientSecret, code, redirectURI, codeVerifier)
	}
	if endpoint == "" {
		endpoint = defaultGoogleExchangeURL
	}

	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	rCtx := driver.WithAccountRoute(reqCtx, driver.AccountRoute{
		DriverName: gdrive.DriverName,
		ProxyURL:   strings.TrimSpace(proxyURL),
	})

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", strings.TrimSpace(code))
	form.Set("client_id", strings.TrimSpace(clientID))
	form.Set("client_secret", strings.TrimSpace(clientSecret))
	form.Set("redirect_uri", strings.TrimSpace(redirectURI))
	if codeVerifier != "" {
		form.Set("code_verifier", codeVerifier)
	}

	cli := s.cfg.OAuthHTTPClient
	if cli == nil {
		cli = &http.Client{Transport: driver.NewPolicyTransport(nil)}
	}
	req, err := http.NewRequestWithContext(rCtx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, gdrive.DriverName, "oauth_exchange", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := cli.Do(req)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, gdrive.DriverName, "oauth_exchange", err)
	}
	defer resp.Body.Close()

	var payload struct {
		AccessToken      string `json:"access_token"`
		RefreshToken     string `json:"refresh_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&payload); err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, gdrive.DriverName, "oauth_exchange", err)
	}
	if payload.Error != "" || payload.RefreshToken == "" {
		return nil, errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			gdrive.DriverName,
			"oauth_exchange",
			"oauth_exchange_failed",
			vault.Redact(fmt.Sprintf("Google OAuth 换取令牌失败: %s (%s)", payload.Error, payload.ErrorDescription)),
			nil,
		)
	}
	return &gdrive.OAuthTokens{
		AccessToken:  payload.AccessToken,
		RefreshToken: payload.RefreshToken,
	}, nil
}

func (s *Server) detectLocalProxies(ctx context.Context) auth.ProxyDetectResult {
	if s.cfg.ProxyDetectFn != nil {
		return s.cfg.ProxyDetectFn(ctx)
	}
	dCtx, cancel := context.WithTimeout(ctx, 1*time.Second)
	defer cancel()
	return auth.DetectLocalProxies(dCtx)
}

func (s *Server) handleProxyDetect(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 1*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, s.detectLocalProxies(ctx))
}

func (s *Server) handleAuthCapabilities(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, auth.CurrentCapabilities())
}

// handleOpenURL 在用户默认系统浏览器打开受校验的 HTTPS 认证链接。
func (s *Server) handleOpenURL(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求参数非法")
		return
	}
	u, err := url.Parse(strings.TrimSpace(req.URL))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		writeJSONError(w, http.StatusBadRequest, "仅允许在系统浏览器打开合法的 https:// 认证链接")
		return
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "oplist.org" || strings.HasSuffix(host, ".oplist.org") ||
		host == "extscreen.com" || strings.HasSuffix(host, ".extscreen.com") {
		writeJSONError(w, http.StatusBadRequest, "已禁用第三方公共授权站点跳转，请使用应用内官方授权通道")
		return
	}
	if err := s.cfg.OpenURLFn(u.String()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "调用系统浏览器失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func extractCodeFromCallbackInput(input string) (code, state string) {
	s := strings.TrimSpace(input)
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		if u, err := url.Parse(s); err == nil {
			return strings.TrimSpace(u.Query().Get("code")), strings.TrimSpace(u.Query().Get("state"))
		}
	}
	if strings.Contains(s, "code=") {
		qStr := s
		if idx := strings.Index(qStr, "?"); idx >= 0 {
			qStr = qStr[idx+1:]
		}
		if vals, err := url.ParseQuery(qStr); err == nil {
			if c := strings.TrimSpace(vals.Get("code")); c != "" {
				return c, strings.TrimSpace(vals.Get("state"))
			}
		}
	}
	return s, ""
}

func parsePastedCredentialForDriver(drvName, pasted, yun139Type string, useOnlineAPI bool) (map[string]any, error) {
	out := make(map[string]any)
	if strings.HasPrefix(pasted, "{") {
		if err := json.Unmarshal([]byte(pasted), &out); err != nil {
			return nil, errors.New("粘贴的 JSON 格式无法解析，请检查是否完整复制")
		}
	} else {
		switch drvName {
		case baidu.DriverName, gdrive.DriverName, aliyundrive.DriverName, onedrive.DriverName:
			out["refresh_token"] = pasted
		case thunder.DriverName, thunder.ExpertDriverName:
			out["login_type"] = "refresh_token"
			out["refresh_token"] = pasted
		case yun139.DriverName:
			out["authorization"] = pasted
		case quarkuc.QuarkDriverName, quarkuc.UCDriverName:
			out["cookie"] = pasted
		case wopan.DriverName:
			// 支持 `access_token,refresh_token` 或单独粘贴 refresh_token
			if parts := strings.SplitN(pasted, ",", 2); len(parts) == 2 {
				out["access_token"] = strings.TrimSpace(parts[0])
				out["refresh_token"] = strings.TrimSpace(parts[1])
			} else {
				out["refresh_token"] = pasted
			}
		default:
			return nil, errors.New("请粘贴完整的 JSON 凭据对象")
		}
	}

	switch drvName {
	case yun139.DriverName:
		if _, ok := out["type"]; !ok {
			out["type"] = yun139Type
		}
	case baidu.DriverName, gdrive.DriverName, aliyundrive.DriverName:
		if useOnlineAPI {
			out["use_online_api"] = true
		}
	}
	return out, nil
}

func encodeQRDataURL(content string) string {
	if strings.TrimSpace(content) == "" {
		return ""
	}
	pngBytes, err := qrcode.Encode(content, qrcode.Medium, 256)
	if err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
}

func renderOAuthCallbackHTML(success bool, title, detail string) string {
	escTitle := html.EscapeString(strings.TrimSpace(title))
	escDetail := html.EscapeString(strings.TrimSpace(detail))
	badgeText := "授权成功"
	badgeColor := "#1B7A34"
	autoCloseJS := "true"
	if !success {
		badgeText = "未完成"
		badgeColor = "#C81E1E"
		autoCloseJS = "false"
	}
	return fmt.Sprintf(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>%s</title>
<style>
body{margin:0;padding:24px;font-family:system-ui,-apple-system,sans-serif;background:#f5f5f7;color:#111;display:flex;align-items:center;justify-content:center;min-height:100vh;box-sizing:border-box}
.card{max-width:440px;width:100%%;background:#fff;border-radius:14px;padding:24px;box-shadow:0 6px 24px rgba(0,0,0,.08)}
.badge{display:inline-block;padding:4px 10px;border-radius:999px;font-size:12px;font-weight:700;color:#fff;background:%s;margin-bottom:12px}
h1{margin:0 0 10px;font-size:20px;line-height:1.35}
p{margin:0 0 18px;font-size:14px;line-height:1.6;color:#444;word-break:break-word}
.btn{display:inline-block;padding:10px 18px;border-radius:10px;background:#0064d2;color:#fff;text-decoration:none;font-size:14px;font-weight:600}
</style>
</head>
<body>
<div class="card">
<span class="badge">%s</span>
<h1>%s</h1>
<p>%s</p>
<a class="btn" href="rockpan://oauth-done">返回 RockPan 应用</a>
</div>
<script>
(function(){
  if (/Android/i.test(navigator.userAgent || '')) {
    setTimeout(function(){ window.location.href = 'rockpan://oauth-done'; }, 150);
    return;
  }
  if (%s) {
    setTimeout(function(){ window.close(); }, 400);
  }
})();
</script>
</body>
</html>`, escTitle, badgeColor, badgeText, escTitle, escDetail, autoCloseJS)
}

func maskPhoneHint(phone string) string {
	p := strings.TrimSpace(phone)
	if len(p) >= 7 {
		return p[:3] + "****" + p[len(p)-4:]
	}
	return p
}
