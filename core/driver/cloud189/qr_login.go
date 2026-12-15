package cloud189

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	qrcode "github.com/skip2/go-qrcode"
)

const (
	c189AppID        = "9317140619"
	c189ClientType   = "10020"
	c189QRClientType = "1"
	c189PCVersion    = "7.2.4.0"
	c189ChannelID    = "web_cloud.189.cn"
	c189ReturnURL    = "https://m.cloud.189.cn/zhuanti/2020/loginErrorPc/index.html"
	c189DeviceCookie = "DEVICEID"
)

// QREndpoints 允许单测替换天翼登录网关地址（生产传 nil 默认走官方 HTTPS 端点）。
type QREndpoints struct {
	WebBaseURL  string
	AuthBaseURL string
	APIBaseURL  string
}

func resolveEndpoints(ep *QREndpoints) QREndpoints {
	out := QREndpoints{
		WebBaseURL:  "https://cloud.189.cn",
		AuthBaseURL: "https://open.e.189.cn",
		APIBaseURL:  "https://api.cloud.189.cn",
	}
	if ep != nil {
		if ep.WebBaseURL != "" {
			out.WebBaseURL = strings.TrimRight(ep.WebBaseURL, "/")
		}
		if ep.AuthBaseURL != "" {
			out.AuthBaseURL = strings.TrimRight(ep.AuthBaseURL, "/")
		}
		if ep.APIBaseURL != "" {
			out.APIBaseURL = strings.TrimRight(ep.APIBaseURL, "/")
		}
	}
	return out
}

// QRSession 维护单次天翼云盘客户端协议扫码会话上下文。
type QRSession struct {
	ep         QREndpoints
	httpCli    *http.Client
	jar        http.CookieJar
	lt         string
	reqID      string
	paramID    string
	referer    string
	userFinger string
	uuid       string
	encryUUID  string
	QRDataURL  string
}

// QRPollResult 表示单次轮询扫码状态结果。
type QRPollResult struct {
	State     string         `json:"state"` // waiting | scanned | confirmed | expired | error
	Message   string         `json:"message"`
	LoginName string         `json:"login_name,omitempty"`
	Addition  map[string]any `json:"-"`
}

// StartQRLogin 初始化天翼云盘客户端扫码参数并生成可直接内嵌展示的 PNG DataURL 二维码。
func StartQRLogin(ctx context.Context, ep *QREndpoints) (*QRSession, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	resolved := resolveEndpoints(ep)
	jar, _ := cookiejar.New(nil)
	cli := &http.Client{
		Transport: driver.NewPolicyTransport(nil),
		Jar:       jar,
		Timeout:   20 * time.Second,
	}

	fingerNum, _ := rand.Int(rand.Reader, big.NewInt(9_000_000_000))
	userFinger := fmt.Sprint(fingerNum.Int64() + 1_000_000_000)

	// 1. 请求 unifyLoginForPC 获取 lt / reqId 跳转参数。
	unifyQ := url.Values{}
	unifyQ.Set("appId", c189AppID)
	unifyQ.Set("clientType", c189ClientType)
	unifyQ.Set("returnURL", c189ReturnURL)
	unifyQ.Set("timeStamp", fmt.Sprint(time.Now().UTC().UnixMilli()))

	unifyReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, resolved.WebBaseURL+"/api/portal/unifyLoginForPC.action?"+unifyQ.Encode(), nil)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, PrimaryDriverName, "qr_init", err)
	}
	unifyReq.Header.Set("Referer", resolved.WebBaseURL)

	unifyResp, err := cli.Do(unifyReq)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, PrimaryDriverName, "qr_init", err)
	}
	pageBytes, _ := io.ReadAll(io.LimitReader(unifyResp.Body, 256*1024))
	_ = unifyResp.Body.Close()

	lt, reqID, paramID, referer, err := extract189LoginParams(unifyResp.Request.URL, string(pageBytes), resolved.AuthBaseURL)
	if err != nil {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, PrimaryDriverName, "qr_init", "parse_param_failed", "获取天翼扫码初始参数失败", err)
	}

	// 新版跳转链接不含 paramId，通过 appConf.do 补拉。
	if paramID == "" {
		confForm := url.Values{}
		confForm.Set("version", "2.0")
		confForm.Set("appKey", c189AppID)
		confReq, reqErr := http.NewRequestWithContext(reqCtx, http.MethodPost, resolved.AuthBaseURL+"/api/logbox/oauth2/appConf.do", strings.NewReader(confForm.Encode()))
		if reqErr != nil {
			return nil, errs.Wrap(errs.ErrNetwork, PrimaryDriverName, "qr_appconf", reqErr)
		}
		set189LogboxHeaders(confReq, lt, reqID, userFinger, referer)

		confResp, doErr := cli.Do(confReq)
		if doErr != nil {
			return nil, errs.Wrap(errs.ErrNetwork, PrimaryDriverName, "qr_appconf", doErr)
		}
		var parsedConf struct {
			Data struct {
				ParamID string `json:"paramId"`
			} `json:"data"`
			Msg string `json:"msg"`
		}
		_ = json.NewDecoder(confResp.Body).Decode(&parsedConf)
		_ = confResp.Body.Close()
		if parsedConf.Data.ParamID == "" {
			return nil, errs.WrapWithDetail(errs.ErrNetwork, PrimaryDriverName, "qr_appconf", "empty_param_id", "天翼登录配置未返回 paramId: "+parsedConf.Msg, nil)
		}
		paramID = parsedConf.Data.ParamID
	}

	// 2. 请求 getUUID.do 生成二维码会话 UUID。
	uuidForm := url.Values{}
	uuidForm.Set("appId", c189AppID)
	uuidReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, resolved.AuthBaseURL+"/api/logbox/oauth2/getUUID.do", strings.NewReader(uuidForm.Encode()))
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, PrimaryDriverName, "qr_uuid", err)
	}
	set189LogboxHeaders(uuidReq, lt, reqID, userFinger, referer)

	uuidResp, err := cli.Do(uuidReq)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, PrimaryDriverName, "qr_uuid", err)
	}
	var uuidPayload struct {
		UUID      string `json:"uuid"`
		EncryUUID string `json:"encryuuid"`
	}
	_ = json.NewDecoder(uuidResp.Body).Decode(&uuidPayload)
	_ = uuidResp.Body.Close()
	if uuidPayload.UUID == "" {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, PrimaryDriverName, "qr_uuid", "empty_uuid", "未获取到天翼扫码二维码标识", nil)
	}

	pngBytes, err := qrcode.Encode(uuidPayload.UUID, qrcode.Medium, 256)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, PrimaryDriverName, "qr_encode", err)
	}

	return &QRSession{
		ep:         resolved,
		httpCli:    cli,
		jar:        jar,
		lt:         lt,
		reqID:      reqID,
		paramID:    paramID,
		referer:    referer,
		userFinger: userFinger,
		uuid:       uuidPayload.UUID,
		encryUUID:  uuidPayload.EncryUUID,
		QRDataURL:  "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes),
	}, nil
}

// Poll 查询当前二维码扫描状态；一旦确认登录（status==0）立即换取持久 AccessToken 与 RefreshToken。
func (s *QRSession) Poll(ctx context.Context) (QRPollResult, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	now := time.Now()
	form := url.Values{}
	form.Set("appId", c189AppID)
	form.Set("clientType", c189QRClientType)
	form.Set("returnUrl", c189ReturnURL)
	form.Set("paramId", s.paramID)
	form.Set("uuid", s.uuid)
	form.Set("encryuuid", s.encryUUID)
	form.Set("cb_SaveName", "3")
	form.Set("isOauth2", "false")
	form.Set("state", "")
	form.Set("date", now.Format("2006-01-0215:04:05.000"))
	form.Set("timeStamp", fmt.Sprint(now.UTC().UnixMilli()))

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, s.ep.AuthBaseURL+"/api/logbox/oauth2/qrcodeLoginState.do", strings.NewReader(form.Encode()))
	if err != nil {
		return QRPollResult{}, errs.Wrap(errs.ErrNetwork, PrimaryDriverName, "qr_poll", err)
	}
	set189LogboxHeaders(req, s.lt, s.reqID, s.userFinger, s.referer)

	resp, err := s.httpCli.Do(req)
	if err != nil {
		return QRPollResult{}, errs.Wrap(errs.ErrNetwork, PrimaryDriverName, "qr_poll", err)
	}
	var st struct {
		Status      int    `json:"status"`
		RedirectURL string `json:"redirectUrl"`
		Msg         string `json:"msg"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&st)
	_ = resp.Body.Close()

	switch st.Status {
	case -106:
		return QRPollResult{State: "waiting", Message: "请打开手机「天翼云盘 App」扫描二维码"}, nil
	case -11002:
		return QRPollResult{State: "scanned", Message: "已扫描成功，请在手机端点击「确认登录」"}, nil
	case -11001:
		return QRPollResult{State: "expired", Message: "二维码已过期，请点击重新生成"}, nil
	case 0:
		return s.exchangeRedirectSession(reqCtx, st.RedirectURL)
	default:
		return QRPollResult{
			State:   "error",
			Message: fmt.Sprintf("扫码状态异常 (%d): %s", st.Status, st.Msg),
		}, nil
	}
}

func (s *QRSession) exchangeRedirectSession(ctx context.Context, redirectURL string) (QRPollResult, error) {
	if strings.TrimSpace(redirectURL) == "" {
		return QRPollResult{}, errs.WrapWithDetail(errs.ErrNeedRelogin, PrimaryDriverName, "qr_session", "empty_redirect", "扫码确认后未返回跳转凭据", nil)
	}
	r1, _ := rand.Int(rand.Reader, big.NewInt(100_000))
	r2, _ := rand.Int(rand.Reader, big.NewInt(10_000_000_000))

	q := url.Values{}
	q.Set("clientType", "TELEPC")
	q.Set("version", c189PCVersion)
	q.Set("channelId", c189ChannelID)
	q.Set("rand", fmt.Sprintf("%d_%d", r1.Int64(), r2.Int64()))
	q.Set("returnType", "JSON")
	q.Set("redirectURL", redirectURL)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.ep.APIBaseURL+"/getSessionForPC.action?"+q.Encode(), nil)
	if err != nil {
		return QRPollResult{}, errs.Wrap(errs.ErrNetwork, PrimaryDriverName, "qr_session", err)
	}
	reqIDBytes := make([]byte, 16)
	_, _ = rand.Read(reqIDBytes)
	req.Header.Set("Accept", "application/json;charset=UTF-8")
	req.Header.Set("Referer", s.ep.WebBaseURL)
	req.Header.Set("X-Request-ID", hex.EncodeToString(reqIDBytes))

	resp, err := s.httpCli.Do(req)
	if err != nil {
		return QRPollResult{}, errs.Wrap(errs.ErrNetwork, PrimaryDriverName, "qr_session", err)
	}
	var sess struct {
		ResCode      int    `json:"res_code"`
		ResMessage   string `json:"res_message"`
		LoginName    string `json:"loginName"`
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&sess)
	_ = resp.Body.Close()

	if sess.ResCode != 0 || sess.AccessToken == "" {
		return QRPollResult{}, errs.WrapWithDetail(errs.ErrNeedRelogin, PrimaryDriverName, "qr_session", "session_failed", "换取天翼 PC 会话失败: "+sess.ResMessage, nil)
	}

	var deviceID string
	if authU, uErr := url.Parse(s.ep.AuthBaseURL); uErr == nil && s.jar != nil {
		for _, ck := range s.jar.Cookies(authU) {
			if ck.Name == c189DeviceCookie && ck.Value != "" {
				deviceID = ck.Value
				break
			}
		}
	}

	addition := map[string]any{
		"login_type":    "qrcode",
		"no_use_ocr":    true,
		"type":          "personal",
		"upload_method": "stream",
		"access_token":  sess.AccessToken,
		"refresh_token": sess.RefreshToken,
		"user_finger":   s.userFinger,
	}
	if deviceID != "" {
		addition["device_id"] = deviceID
	}

	return QRPollResult{
		State:     "confirmed",
		Message:   "天翼云盘扫码授权成功",
		LoginName: sess.LoginName,
		Addition:  addition,
	}, nil
}

func set189LogboxHeaders(req *http.Request, lt, reqID, userFinger, referer string) {
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json;charset=UTF-8")
	req.Header.Set("REQID", reqID)
	req.Header.Set("lt", lt)
	req.Header.Set("user-finger", userFinger)
	req.Header.Set("Referer", referer)
}

var (
	re189Lt      = regexp.MustCompile(`lt\s*=\s*"([^"]+)"`)
	re189ReqID   = regexp.MustCompile(`reqId\s*=\s*"([^"]+)"`)
	re189ParamID = regexp.MustCompile(`paramId\s*=\s*"([^"]+)"`)
)

func extract189LoginParams(finalURL *url.URL, body, authBase string) (lt, reqID, paramID, referer string, err error) {
	if finalURL != nil {
		q := finalURL.Query()
		lt = q.Get("lt")
		reqID = q.Get("reqId")
		if lt != "" && reqID != "" {
			return lt, reqID, "", finalURL.String(), nil
		}
	}
	mLt := re189Lt.FindStringSubmatch(body)
	mReq := re189ReqID.FindStringSubmatch(body)
	mParam := re189ParamID.FindStringSubmatch(body)
	if len(mLt) < 2 || len(mReq) < 2 || len(mParam) < 2 {
		return "", "", "", "", errors.New("missing lt/reqId/paramId in 189 login page")
	}
	ref := authBase + "/api/logbox/separate/web/index.html?appId=" + c189AppID + "&lt=" + url.QueryEscape(mLt[1]) + "&reqId=" + url.QueryEscape(mReq[1])
	return mLt[1], mReq[1], mParam[1], ref, nil
}
