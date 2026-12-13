package baidu

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vault"
)

const (
	defaultWebQRGetURL     = "https://passport.baidu.com/v2/api/getqrcode"
	defaultWebQRUnicastURL = "https://passport.baidu.com/channel/unicast"
	defaultWebQRLoginURL   = "https://passport.baidu.com/v3/login/main/qrbdusslogin"
	defaultWebPanMainURL   = "https://pan.baidu.com/disk/main"
	defaultWebTplVarURL    = "https://pan.baidu.com/api/gettemplatevariable"
	webQRBrowserUA         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
	webQRMaxJSONBytes      = 128 * 1024
	webQRMaxImgBytes       = 256 * 1024
)

var (
	reQRBdussJSON   = regexp.MustCompile(`["']bduss["']\s*[:=]\s*["']([^"']+)["']`)
	reJSONPWrapper  = regexp.MustCompile(`^[A-Za-z0-9_$.]+\(([\s\S]*)\);?$`)
)

// WebQREndpoints 允许单测替换百度 Passport 网页二维码接口端点与 HTTP 客户端。
type WebQREndpoints struct {
	GetQRCodeURL   string
	UnicastURL     string
	QRLoginURL     string
	PanMainURL     string
	TplVarURL      string
	AllowedImgHost string
	HTTPClient     *http.Client
	ProxyURL       string
}

type resolvedWebQREndpoints struct {
	getQRCodeURL   string
	unicastURL     string
	qrLoginURL     string
	panMainURL     string
	tplVarURL      string
	allowedImgHost string
	proxyURL       string
}

func resolveWebQREndpoints(ep *WebQREndpoints) resolvedWebQREndpoints {
	out := resolvedWebQREndpoints{
		getQRCodeURL:   defaultWebQRGetURL,
		unicastURL:     defaultWebQRUnicastURL,
		qrLoginURL:     defaultWebQRLoginURL,
		panMainURL:     defaultWebPanMainURL,
		tplVarURL:      defaultWebTplVarURL,
		allowedImgHost: "passport.baidu.com",
	}
	if ep != nil {
		if u := strings.TrimSpace(ep.GetQRCodeURL); u != "" {
			out.getQRCodeURL = u
		}
		if u := strings.TrimSpace(ep.UnicastURL); u != "" {
			out.unicastURL = u
		}
		if u := strings.TrimSpace(ep.QRLoginURL); u != "" {
			out.qrLoginURL = u
		}
		if u := strings.TrimSpace(ep.PanMainURL); u != "" {
			out.panMainURL = u
		}
		if u := strings.TrimSpace(ep.TplVarURL); u != "" {
			out.tplVarURL = u
		}
		if h := strings.TrimSpace(ep.AllowedImgHost); h != "" {
			out.allowedImgHost = h
		}
		out.proxyURL = strings.TrimSpace(ep.ProxyURL)
	}
	return out
}

// WebQRSession 维护百度 Passport 免开放平台配置的应用内二维码长轮询会话。
type WebQRSession struct {
	mu        sync.Mutex
	ep        resolvedWebQREndpoints
	httpCli   *http.Client
	jar       http.CookieJar
	sign      string
	QRDataURL string
	expiresAt time.Time

	ctx    context.Context
	cancel context.CancelFunc
	closed bool

	state     string
	message   string
	bdussBuf  []byte
	stokenBuf []byte
	bdsTokBuf []byte
	loginName string
}

// WebQRPollResult 描述单次查询百度 Passport 扫码会话的快照结果。
type WebQRPollResult struct {
	State     string
	Message   string
	BDUSS     string
	STOKEN    string
	BDSToken  string
	LoginName string
}

// StartWebQR 获取百度 Passport 二维码 PNG DataURL，并启动后台可取消长轮询等待手机确认登录。
func StartWebQR(ctx context.Context, ep *WebQREndpoints) (*WebQRSession, error) {
	resolved := resolveWebQREndpoints(ep)
	jar, _ := cookiejar.New(nil)

	var rt http.RoundTripper
	if ep != nil && ep.HTTPClient != nil && ep.HTTPClient.Transport != nil {
		rt = ep.HTTPClient.Transport
	} else {
		rt = driver.NewPolicyTransport(nil)
	}
	cli := &http.Client{
		Transport: rt,
		Jar:       jar,
		Timeout:   40 * time.Second,
	}

	initCtx, initCancel := context.WithTimeout(ctx, 15*time.Second)
	defer initCancel()
	initCtx = driver.WithAccountRoute(initCtx, driver.AccountRoute{
		DriverName: DriverName,
		ProxyURL:   resolved.proxyURL,
		Direct:     resolved.proxyURL == "",
	})

	u, err := url.Parse(resolved.getQRCodeURL)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "web_qr_init", err)
	}
	q := u.Query()
	q.Set("lp", "pc")
	q.Set("qrloginfrom", "pc")
	q.Set("apiver", "v3")
	q.Set("tt", fmt.Sprint(time.Now().UnixMilli()))
	q.Set("tpl", "netdisk")
	q.Set("subpro", "netdisk_web")
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(initCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "web_qr_init", err)
	}
	req.Header.Set("User-Agent", webQRBrowserUA)
	req.Header.Set("Referer", "https://pan.baidu.com/")
	req.Header.Set("Accept", "application/json, text/plain, */*")

	resp, err := cli.Do(req)
	if err != nil {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, DriverName, "web_qr_init", "qr_request_failed", "请求百度登录二维码失败: "+vault.Redact(err.Error()), err)
	}
	rawBody, readErr := io.ReadAll(io.LimitReader(resp.Body, webQRMaxJSONBytes))
	_ = resp.Body.Close()
	if readErr != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "web_qr_init", readErr)
	}

	var qrInitResp struct {
		ErrNo  int    `json:"errno"`
		Msg    string `json:"msg"`
		ImgURL string `json:"imgurl"`
		Sign   string `json:"sign"`
	}
	if uErr := json.Unmarshal(rawBody, &qrInitResp); uErr != nil {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, DriverName, "web_qr_init", "qr_decode_failed", "解析百度二维码响应失败", uErr)
	}
	sign := strings.TrimSpace(qrInitResp.Sign)
	imgURLRaw := strings.TrimSpace(qrInitResp.ImgURL)
	if resp.StatusCode >= 400 || qrInitResp.ErrNo != 0 || sign == "" || imgURLRaw == "" {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, DriverName, "web_qr_init", "qr_api_error", fmt.Sprintf("获取百度二维码失败 (errno=%d %s)", qrInitResp.ErrNo, vault.Redact(qrInitResp.Msg)), nil)
	}

	qrDataURL, err := fetchBaiduQRImage(initCtx, cli, u, resolved.allowedImgHost, imgURLRaw)
	if err != nil {
		return nil, err
	}

	// 启动后台单协程监听 unicast 长轮询，避免同步阻塞 UI 1.2s 状态轮询请求。
	sessCtx, sessCancel := context.WithCancel(context.Background())
	sess := &WebQRSession{
		ep:        resolved,
		httpCli:   cli,
		jar:       jar,
		sign:      sign,
		QRDataURL: qrDataURL,
		expiresAt: time.Now().Add(3 * time.Minute),
		ctx:       sessCtx,
		cancel:    sessCancel,
		state:     "waiting",
		message:   "请打开手机「百度网盘 App」扫一扫上方二维码",
	}
	go sess.pollLoop()
	return sess, nil
}

func fetchBaiduQRImage(ctx context.Context, cli *http.Client, initBase *url.URL, allowedHost, imgURLRaw string) (string, error) {
	normalized := imgURLRaw
	if !strings.HasPrefix(normalized, "http://") && !strings.HasPrefix(normalized, "https://") {
		scheme := "https"
		if initBase != nil && initBase.Scheme == "http" {
			scheme = "http"
		}
		normalized = scheme + "://" + strings.TrimLeft(normalized, "/")
	}

	imgU, err := url.Parse(normalized)
	if err != nil || (imgU.Scheme != "http" && imgU.Scheme != "https") {
		return "", errs.WrapWithDetail(errs.ErrNetwork, DriverName, "web_qr_img", "invalid_qr_url", "百度二维码图片地址非法", err)
	}

	host := strings.ToLower(imgU.Hostname())
	baseHost := ""
	if initBase != nil {
		baseHost = strings.ToLower(initBase.Hostname())
	}
	allowedLow := strings.ToLower(strings.TrimSpace(allowedHost))
	if host != "passport.baidu.com" && !strings.HasSuffix(host, ".baidu.com") &&
		(baseHost == "" || !strings.EqualFold(imgU.Host, initBase.Host)) &&
		(allowedLow == "" || host != allowedLow) {
		return "", errs.WrapWithDetail(errs.ErrPermission, DriverName, "web_qr_img", "untrusted_qr_host", "百度二维码图片域名不受信任", nil)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imgU.String(), nil)
	if err != nil {
		return "", errs.Wrap(errs.ErrNetwork, DriverName, "web_qr_img", err)
	}
	req.Header.Set("User-Agent", webQRBrowserUA)
	req.Header.Set("Referer", "https://pan.baidu.com/")

	resp, err := cli.Do(req)
	if err != nil {
		return "", errs.WrapWithDetail(errs.ErrNetwork, DriverName, "web_qr_img", "img_download_failed", "下载百度二维码图片失败: "+vault.Redact(err.Error()), err)
	}
	imgBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, webQRMaxImgBytes))
	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	_ = resp.Body.Close()
	if readErr != nil || resp.StatusCode != http.StatusOK || len(imgBytes) == 0 {
		return "", errs.WrapWithDetail(errs.ErrNetwork, DriverName, "web_qr_img", "img_http_error", fmt.Sprintf("获取百度二维码图片失败 (HTTP %d)", resp.StatusCode), readErr)
	}

	if semi := strings.IndexByte(ct, ';'); semi >= 0 {
		ct = strings.TrimSpace(ct[:semi])
	}
	if !strings.HasPrefix(ct, "image/") {
		ct = "image/png"
	}
	return fmt.Sprintf("data:%s;base64,%s", ct, base64.StdEncoding.EncodeToString(imgBytes)), nil
}

// Poll 非阻塞读取当前百度 Passport 扫码状态快照。
func (s *WebQRSession) Poll(_ context.Context) (WebQRPollResult, error) {
	if s == nil {
		return WebQRPollResult{State: "error", Message: "百度扫码会话未初始化"}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if (s.state == "waiting" || s.state == "scanned") && !s.expiresAt.IsZero() && time.Now().After(s.expiresAt) {
		s.state = "expired"
		s.message = "二维码已过期，请点击刷新重新生成"
		if s.cancel != nil {
			s.cancel()
		}
	}
	return WebQRPollResult{
		State:     s.state,
		Message:   s.message,
		BDUSS:     string(s.bdussBuf),
		STOKEN:    string(s.stokenBuf),
		BDSToken:  string(s.bdsTokBuf),
		LoginName: s.loginName,
	}, nil
}

// Close 取消后台长轮询协程并安全擦除内存中的临时会话凭据。
func (s *WebQRSession) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	cancel := s.cancel
	s.closed = true
	vault.WipeBytes(s.bdussBuf)
	vault.WipeBytes(s.stokenBuf)
	vault.WipeBytes(s.bdsTokBuf)
	s.bdussBuf = nil
	s.stokenBuf = nil
	s.bdsTokBuf = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
}

func (s *WebQRSession) setStatus(state, msg string) {
	s.mu.Lock()
	if s.state != "confirmed" && !s.closed {
		s.state = state
		s.message = msg
	}
	s.mu.Unlock()
}

func (s *WebQRSession) pollLoop() {
	transientFailures := 0
	for {
		if s.ctx.Err() != nil {
			return
		}
		if time.Now().After(s.expiresAt) {
			s.setStatus("expired", "二维码已过期，请点击刷新重新生成")
			return
		}

		done, retryImmediate := s.pollUnicastOnce(&transientFailures)
		if done {
			return
		}
		waitDur := 120 * time.Millisecond
		if !retryImmediate {
			waitDur = 500 * time.Millisecond
		}
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(waitDur):
		}
	}
}

func (s *WebQRSession) pollUnicastOnce(transientFailures *int) (done bool, retryImmediate bool) {
	pollCtx, cancel := context.WithTimeout(s.ctx, 35*time.Second)
	defer cancel()
	pollCtx = driver.WithAccountRoute(pollCtx, driver.AccountRoute{
		DriverName: DriverName,
		ProxyURL:   s.ep.proxyURL,
		Direct:     s.ep.proxyURL == "",
	})

	u, err := url.Parse(s.ep.unicastURL)
	if err != nil {
		s.setStatus("error", "百度长轮询地址非法")
		return true, false
	}
	q := u.Query()
	q.Set("channel_id", s.sign)
	q.Set("tpl", "netdisk")
	q.Set("apiver", "v3")
	q.Set("tt", fmt.Sprint(time.Now().UnixMilli()))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(pollCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		s.setStatus("error", "构造百度长轮询请求失败")
		return true, false
	}
	req.Header.Set("User-Agent", webQRBrowserUA)
	req.Header.Set("Referer", "https://pan.baidu.com/")

	resp, err := s.httpCli.Do(req)
	if err != nil {
		if s.ctx.Err() != nil {
			return true, false
		}
		if pollCtx.Err() == context.DeadlineExceeded {
			return false, true
		}
		*transientFailures++
		if *transientFailures >= 5 {
			s.setStatus("error", "连接百度扫码通道失败: "+vault.Redact(err.Error()))
			return true, false
		}
		return false, false
	}
	rawBody, readErr := io.ReadAll(io.LimitReader(resp.Body, webQRMaxJSONBytes))
	_ = resp.Body.Close()
	if readErr != nil {
		*transientFailures++
		if *transientFailures >= 5 {
			s.setStatus("error", "读取百度扫码状态失败")
			return true, false
		}
		return false, false
	}

	jsonBytes := unwrapJSONPBytes(rawBody)
	var unicastResp struct {
		ErrNo    int             `json:"errno"`
		ChannelV json.RawMessage `json:"channel_v"`
	}
	if uErr := json.Unmarshal(jsonBytes, &unicastResp); uErr != nil {
		*transientFailures++
		if *transientFailures >= 5 {
			s.setStatus("error", "解析百度扫码通道响应失败")
			return true, false
		}
		return false, false
	}
	*transientFailures = 0

	switch unicastResp.ErrNo {
	case 1:
		// 长轮询单次超时，属正常等待，继续下一轮。
		return false, true
	case 2:
		s.setStatus("expired", "二维码已过期，请点击刷新重新生成")
		return true, false
	case 0:
		var chanPayload struct {
			Status int    `json:"status"`
			Ticket string `json:"v"`
			Msg    string `json:"msg"`
		}
		rawCh := strings.TrimSpace(string(unicastResp.ChannelV))
		if strings.HasPrefix(rawCh, `"`) {
			var innerStr string
			if err := json.Unmarshal(unicastResp.ChannelV, &innerStr); err == nil {
				rawCh = innerStr
			}
		}
		if rawCh == "" {
			return false, true
		}
		if err := json.Unmarshal([]byte(rawCh), &chanPayload); err != nil {
			return false, false
		}
		switch chanPayload.Status {
		case 1:
			s.setStatus("scanned", "手机已扫码，请在「百度网盘 App」点击确认登录")
			return false, true
		case 0:
			ticket := strings.TrimSpace(chanPayload.Ticket)
			if ticket == "" {
				s.setStatus("error", "扫码确认成功但未返回登录票据，请刷新重试")
				return true, false
			}
			if exErr := s.exchangeTicket(ticket); exErr != nil {
				s.setStatus("error", vault.Redact(exErr.Error()))
				return true, false
			}
			return true, false
		case 2:
			s.setStatus("expired", "二维码已过期，请点击刷新重新生成")
			return true, false
		default:
			return false, true
		}
	default:
		if unicastResp.ErrNo < 0 {
			s.setStatus("expired", fmt.Sprintf("百度扫码通道状态失效 (%d)，请刷新重试", unicastResp.ErrNo))
			return true, false
		}
		return false, false
	}
}

func (s *WebQRSession) exchangeTicket(ticket string) error {
	exCtx, cancel := context.WithTimeout(s.ctx, 20*time.Second)
	defer cancel()
	exCtx = driver.WithAccountRoute(exCtx, driver.AccountRoute{
		DriverName: DriverName,
		ProxyURL:   s.ep.proxyURL,
		Direct:     s.ep.proxyURL == "",
	})

	loginU, err := url.Parse(s.ep.qrLoginURL)
	if err != nil {
		return errs.Wrap(errs.ErrNetwork, DriverName, "web_qr_exchange", err)
	}
	now := time.Now()
	q := loginU.Query()
	q.Set("v", fmt.Sprint(now.UnixMilli()))
	q.Set("bduss", ticket)
	q.Set("u", s.ep.panMainURL)
	q.Set("loginVersion", "v4")
	q.Set("qrcode", "1")
	q.Set("tpl", "netdisk")
	q.Set("apiver", "v3")
	q.Set("tt", fmt.Sprint(now.UnixMilli()))
	q.Set("alg", "v3")
	q.Set("time", fmt.Sprint(now.Unix()))
	loginU.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(exCtx, http.MethodGet, loginU.String(), nil)
	if err != nil {
		return errs.Wrap(errs.ErrNetwork, DriverName, "web_qr_exchange", err)
	}
	req.Header.Set("User-Agent", webQRBrowserUA)
	req.Header.Set("Referer", "https://pan.baidu.com/")

	resp, err := s.httpCli.Do(req)
	if err != nil {
		return errs.WrapWithDetail(errs.ErrNetwork, DriverName, "web_qr_exchange", "qrbdusslogin_failed", "换取百度登录态失败: "+vault.Redact(err.Error()), err)
	}
	loginBody, _ := io.ReadAll(io.LimitReader(resp.Body, webQRMaxJSONBytes))
	_ = resp.Body.Close()
	defer vault.WipeBytes(loginBody)

	panMainU, err := url.Parse(s.ep.panMainURL)
	if err != nil {
		return errs.Wrap(errs.ErrNetwork, DriverName, "web_qr_exchange", err)
	}

	bdussVal := readCookieValueFromJar(s.jar, "BDUSS", panMainU, loginU)
	if bdussVal == "" {
		if m := reQRBdussJSON.FindSubmatch(loginBody); len(m) >= 2 {
			bdussVal = strings.TrimSpace(string(m[1]))
		}
	}
	if bdussVal != "" && readCookieValueFromJar(s.jar, "BDUSS", panMainU) == "" {
		s.jar.SetCookies(panMainU, []*http.Cookie{{
			Name:  "BDUSS",
			Value: bdussVal,
			Path:  "/",
		}})
	}

	// 访问网盘主页以触发 STOKEN 会话写入。
	mainReq, err := http.NewRequestWithContext(exCtx, http.MethodGet, s.ep.panMainURL, nil)
	if err == nil {
		mainReq.Header.Set("User-Agent", webQRBrowserUA)
		if mainResp, mErr := s.httpCli.Do(mainReq); mErr == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(mainResp.Body, webQRMaxJSONBytes))
			_ = mainResp.Body.Close()
		}
	}

	var bdsTokVal, loginName string
	if tplU, tErr := url.Parse(s.ep.tplVarURL); tErr == nil {
		tq := tplU.Query()
		tq.Set("fields", `["bdstoken","username","uk"]`)
		tplU.RawQuery = tq.Encode()
		if tplReq, reqErr := http.NewRequestWithContext(exCtx, http.MethodGet, tplU.String(), nil); reqErr == nil {
			tplReq.Header.Set("User-Agent", webQRBrowserUA)
			tplReq.Header.Set("Referer", s.ep.panMainURL)
			if tplResp, doErr := s.httpCli.Do(tplReq); doErr == nil {
				tplBody, rErr := io.ReadAll(io.LimitReader(tplResp.Body, webQRMaxJSONBytes))
				_ = tplResp.Body.Close()
				defer vault.WipeBytes(tplBody)
				if rErr == nil {
					bdsTokVal, loginName = parseBaiduTemplateVar(tplBody)
				}
			}
		}
	}

	if bdussVal == "" {
		bdussVal = readCookieValueFromJar(s.jar, "BDUSS", panMainU, loginU)
	}
	stokenVal := readCookieValueFromJar(s.jar, "STOKEN", panMainU, loginU)
	if bdussVal == "" {
		return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "web_qr_exchange", "empty_bduss", "扫码后未获取到有效百度账号凭证，请刷新二维码重试", nil)
	}

	s.mu.Lock()
	if !s.closed {
		vault.WipeBytes(s.bdussBuf)
		vault.WipeBytes(s.stokenBuf)
		vault.WipeBytes(s.bdsTokBuf)
		s.bdussBuf = append([]byte(nil), bdussVal...)
		s.stokenBuf = append([]byte(nil), stokenVal...)
		s.bdsTokBuf = append([]byte(nil), bdsTokVal...)
		s.loginName = loginName
		s.state = "confirmed"
		s.message = "百度网盘扫码登录成功"
	}
	s.mu.Unlock()
	return nil
}

func parseBaiduTemplateVar(raw []byte) (bdsTok, username string) {
	var parsed struct {
		ErrNo    int    `json:"errno"`
		BDSToken string `json:"bdstoken"`
		Username string `json:"username"`
		Result   struct {
			BDSToken string `json:"bdstoken"`
			Username string `json:"username"`
		} `json:"result"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return "", ""
	}
	bdsTok = strings.TrimSpace(parsed.Result.BDSToken)
	if bdsTok == "" {
		bdsTok = strings.TrimSpace(parsed.BDSToken)
	}
	username = strings.TrimSpace(parsed.Result.Username)
	if username == "" {
		username = strings.TrimSpace(parsed.Username)
	}
	return bdsTok, username
}

func readCookieValueFromJar(jar http.CookieJar, targetName string, urls ...*url.URL) string {
	if jar == nil {
		return ""
	}
	for _, u := range urls {
		if u == nil {
			continue
		}
		for _, ck := range jar.Cookies(u) {
			if strings.EqualFold(ck.Name, targetName) && strings.TrimSpace(ck.Value) != "" {
				return strings.TrimSpace(ck.Value)
			}
		}
	}
	return ""
}

func unwrapJSONPBytes(raw []byte) []byte {
	s := strings.TrimSpace(string(raw))
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		return []byte(strings.TrimSpace(s[1 : len(s)-1]))
	}
	if m := reJSONPWrapper.FindStringSubmatch(s); len(m) >= 2 {
		return []byte(strings.TrimSpace(m[1]))
	}
	return []byte(s)
}
