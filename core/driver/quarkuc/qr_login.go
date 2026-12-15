package quarkuc

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	qrcode "github.com/skip2/go-qrcode"
)

const (
	qrClientQuark = "532"
	qrClientUC    = "381"
	quarkDesktopUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) quark-cloud-drive/2.5.20 Chrome/100.0.4896.160 Electron/18.3.5.4-b478491100 Safari/537.36 Channel/pckk_other_ch"
	ucDesktopUA    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) uc-cloud-drive/2.5.20 Chrome/100.0.4896.160 Electron/18.3.5.4-b478491100 Safari/537.36 Channel/pckk_other_ch"
)

// QREndpoints 允许单测替换夸克 / UC 登录网关地址（生产环境传 nil 走官方 HTTPS 端点）。
type QREndpoints struct {
	AuthBaseURL string
	PanBaseURL  string
	APIBaseURL  string
}

type providerProfile struct {
	drvName   string
	clientID  string
	pr        string
	ua        string
	authBase  string
	panBase   string
	apiBase   string
	buildQRFn func(qrCodeVal string) string
	appTitle  string
}

func resolveProfile(drvName string, ep *QREndpoints) (providerProfile, error) {
	var p providerProfile
	switch drvName {
	case QuarkDriverName:
		p = providerProfile{
			drvName:  QuarkDriverName,
			clientID: qrClientQuark,
			pr:       "ucpro",
			ua:       quarkDesktopUA,
			authBase: "https://uop.quark.cn",
			panBase:  "https://pan.quark.cn",
			apiBase:  "https://drive.quark.cn",
			appTitle: "夸克 App",
			buildQRFn: func(val string) string {
				q := url.Values{}
				q.Set("token", val)
				q.Set("client_id", qrClientQuark)
				q.Set("ssb", "weblogin")
				q.Set("uc_param_str", "")
				q.Set("uc_biz_str", "S:custom|C:titlebar_hover_2")
				return "https://su.quark.cn/4_eMHBJ?" + q.Encode()
			},
		}
	case UCDriverName:
		p = providerProfile{
			drvName:  UCDriverName,
			clientID: qrClientUC,
			pr:       "UCBrowser",
			ua:       ucDesktopUA,
			authBase: "https://api.open.uc.cn",
			panBase:  "https://drive.uc.cn",
			apiBase:  "https://pc-api.uc.cn",
			appTitle: "UC 浏览器 App",
			buildQRFn: func(val string) string {
				q := url.Values{}
				q.Set("uc_param_str", "dsdnfrpfbivesscpgimibtbmnijblauputogpintnwktprchmt")
				q.Set("token", val)
				q.Set("client_id", qrClientUC)
				q.Set("uc_biz_str", "S:custom|C:titlebar_fix")
				return "https://su.uc.cn/1_n0ZCv?" + q.Encode()
			},
		}
	default:
		return p, errs.WrapWithDetail(errs.ErrNotSupported, drvName, "qr_init", "unsupported_driver", "仅支持 Quark 或 UC 扫码登录", nil)
	}

	if ep != nil {
		if ep.AuthBaseURL != "" {
			p.authBase = strings.TrimRight(ep.AuthBaseURL, "/")
		}
		if ep.PanBaseURL != "" {
			p.panBase = strings.TrimRight(ep.PanBaseURL, "/")
		}
		if ep.APIBaseURL != "" {
			p.apiBase = strings.TrimRight(ep.APIBaseURL, "/")
		}
	}
	return p, nil
}

// QRSession 维护单次夸克或 UC 页内客户端二维码扫码会话（通过 Go 原生 CookieJar 完整捕获 HttpOnly __puus/__pus）。
type QRSession struct {
	prof      providerProfile
	httpCli   *http.Client
	jar       http.CookieJar
	qrCodeKey string
	QRURL     string
	QRDataURL string
}

// QRPollResult 表示单次扫码状态轮询结果。
type QRPollResult struct {
	State     string         `json:"state"` // waiting | scanned | confirmed | expired | error
	Message   string         `json:"message"`
	LoginName string         `json:"login_name,omitempty"`
	Addition  map[string]any `json:"-"`
}

// StartQRLogin 请求夸克或 UC 官方统一认证接口获取二维码，并编码为可直接内嵌渲染的 PNG DataURL。
func StartQRLogin(ctx context.Context, drvName string, ep *QREndpoints) (*QRSession, error) {
	prof, err := resolveProfile(drvName, ep)
	if err != nil {
		return nil, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	jar, _ := cookiejar.New(nil)
	cli := &http.Client{
		Transport: driver.NewPolicyTransport(nil),
		Jar:       jar,
		Timeout:   18 * time.Second,
	}

	q := url.Values{}
	q.Set("client_id", prof.clientID)
	q.Set("v", "1.2")
	q.Set("request_id", newUUIDLike())

	initURL := prof.authBase + "/cas/ajax/getTokenForQrcodeLogin?" + q.Encode()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, initURL, nil)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, drvName, "qr_init", err)
	}
	req.Header.Set("User-Agent", prof.ua)
	req.Header.Set("Referer", prof.panBase+"/")

	resp, err := cli.Do(req)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, drvName, "qr_init", err)
	}
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	_ = resp.Body.Close()

	var parsed struct {
		Status  int    `json:"status"`
		Message string `json:"message"`
		Data    struct {
			Members struct {
				CodeVal string `json:"token"`
			} `json:"members"`
		} `json:"data"`
	}
	if err := json.Unmarshal(bodyBytes, &parsed); err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, drvName, "qr_init", err)
	}
	codeVal := strings.TrimSpace(parsed.Data.Members.CodeVal)
	if codeVal == "" {
		return nil, errs.WrapWithDetail(
			errs.ErrNetwork,
			drvName,
			"qr_init",
			"empty_qr_code",
			fmt.Sprintf("获取%s二维码失败 (status=%d %s)", drvDisplayName(drvName), parsed.Status, parsed.Message),
			nil,
		)
	}

	scanURL := prof.buildQRFn(codeVal)
	pngBytes, err := qrcode.Encode(scanURL, qrcode.Medium, 256)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, drvName, "qr_encode", err)
	}

	return &QRSession{
		prof:      prof,
		httpCli:   cli,
		jar:       jar,
		qrCodeKey: codeVal,
		QRURL:     scanURL,
		QRDataURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes),
	}, nil
}

// Poll 轮询扫码确认状态；手机端确认后自动以 service_ticket 换取包含 HttpOnly __puus 的完整会话 Cookie。
func (s *QRSession) Poll(ctx context.Context) (*QRPollResult, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()

	q := url.Values{}
	q.Set("client_id", s.prof.clientID)
	q.Set("v", "1.2")
	q.Set("token", s.qrCodeKey)
	q.Set("request_id", newUUIDLike())

	pollURL := s.prof.authBase + "/cas/ajax/getServiceTicketByQrcodeToken?" + q.Encode()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, pollURL, nil)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, s.prof.drvName, "qr_poll", err)
	}
	req.Header.Set("User-Agent", s.prof.ua)
	req.Header.Set("Referer", s.prof.panBase+"/")

	resp, err := s.httpCli.Do(req)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, s.prof.drvName, "qr_poll", err)
	}
	rawBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	_ = resp.Body.Close()

	var parsed struct {
		Status  int    `json:"status"`
		Message string `json:"message"`
		Data    struct {
			Members struct {
				ServiceTicket string `json:"service_ticket"`
			} `json:"members"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawBytes, &parsed); err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, s.prof.drvName, "qr_poll", err)
	}

	switch parsed.Status {
	case 50004001:
		return &QRPollResult{
			State:   "waiting",
			Message: fmt.Sprintf("请打开手机「%s」扫一扫上方二维码", s.prof.appTitle),
		}, nil
	case 50004003, 50004004:
		return &QRPollResult{
			State:   "scanned",
			Message: "手机已扫码，请在手机屏幕点击「确认登录」",
		}, nil
	case 50004002:
		return &QRPollResult{
			State:   "expired",
			Message: "二维码已过期，请点击刷新重新生成",
		}, nil
	case 2000000:
		ticket := strings.TrimSpace(parsed.Data.Members.ServiceTicket)
		if ticket == "" {
			return &QRPollResult{
				State:   "error",
				Message: "扫码确认后未返回有效票据，请刷新重试",
			}, nil
		}
		return s.exchangeTicketForSession(reqCtx, ticket)
	default:
		msg := strings.TrimSpace(parsed.Message)
		if strings.Contains(strings.ToLower(msg), "expire") || strings.Contains(msg, "过期") {
			return &QRPollResult{State: "expired", Message: "二维码已过期，请点击刷新"}, nil
		}
		return &QRPollResult{
			State:   "waiting",
			Message: fmt.Sprintf("等待「%s」扫码确认...", s.prof.appTitle),
		}, nil
	}
}

func (s *QRSession) exchangeTicketForSession(ctx context.Context, serviceTicket string) (*QRPollResult, error) {
	infoQ := url.Values{}
	infoQ.Set("st", serviceTicket)
	if s.prof.drvName == UCDriverName {
		infoQ.Set("fr", "pc")
		infoQ.Set("platform", "pc")
	} else {
		infoQ.Set("lw", "scan")
	}

	infoURL := s.prof.panBase + "/account/info?" + infoQ.Encode()
	infoReq, err := http.NewRequestWithContext(ctx, http.MethodGet, infoURL, nil)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, s.prof.drvName, "qr_ticket", err)
	}
	infoReq.Header.Set("User-Agent", s.prof.ua)
	infoReq.Header.Set("Referer", s.prof.panBase+"/")

	infoResp, err := s.httpCli.Do(infoReq)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, s.prof.drvName, "qr_ticket", err)
	}
	infoBytes, _ := io.ReadAll(io.LimitReader(infoResp.Body, 64*1024))
	_ = infoResp.Body.Close()

	var nickname string
	var accInfo struct {
		Data struct {
			Nickname string `json:"nickname"`
		} `json:"data"`
	}
	if json.Unmarshal(infoBytes, &accInfo) == nil {
		nickname = strings.TrimSpace(accInfo.Data.Nickname)
	}

	// 再访问一次 /1/clouddrive/config 以触发服务端下发 HttpOnly __puus 会话项。
	cfgQ := url.Values{}
	cfgQ.Set("pr", s.prof.pr)
	cfgQ.Set("fr", "pc")
	cfgURL := s.prof.apiBase + "/1/clouddrive/config?" + cfgQ.Encode()
	if cfgReq, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, cfgURL, nil); reqErr == nil {
		cfgReq.Header.Set("User-Agent", s.prof.ua)
		cfgReq.Header.Set("Referer", s.prof.panBase)
		if cfgResp, doErr := s.httpCli.Do(cfgReq); doErr == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(cfgResp.Body, 32*1024))
			_ = cfgResp.Body.Close()
		}
	}

	collected := collectJarPairs(s.jar, s.prof.panBase, s.prof.apiBase, s.prof.authBase)
	if collected == "" {
		return &QRPollResult{
			State:   "error",
			Message: "票据交换后未能捕获有效网盘会话，请刷新二维码重试或改用复制链接",
		}, nil
	}

	return &QRPollResult{
		State:     "confirmed",
		Message:   drvDisplayName(s.prof.drvName) + "扫码登录成功",
		LoginName: nickname,
		Addition: map[string]any{
			"cookie":                  collected,
			"root_folder_id":          "0",
			"order_by":                "none",
			"order_direction":         "asc",
			"use_transcoding_address": false,
			"only_list_video_file":    false,
		},
	}, nil
}

func collectJarPairs(jar http.CookieJar, rawURLs ...string) string {
	if jar == nil {
		return ""
	}
	seenOrder := make([]string, 0, 8)
	values := make(map[string]string, 8)
	for _, raw := range rawURLs {
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		for _, c := range jar.Cookies(u) {
			if c.Name == "" || c.Value == "" {
				continue
			}
			if _, exists := values[c.Name]; !exists {
				seenOrder = append(seenOrder, c.Name)
			}
			values[c.Name] = c.Value
		}
	}
	parts := make([]string, 0, len(seenOrder))
	for _, k := range seenOrder {
		parts = append(parts, k+"="+values[k])
	}
	return strings.Join(parts, "; ")
}

func newUUIDLike() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	h := hex.EncodeToString(b[:])
	return fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32])
}
