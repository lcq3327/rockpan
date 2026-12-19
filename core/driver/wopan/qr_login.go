package wopan

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/vault"
)

const (
	defaultQRGenerateURL = "https://panservice.mail.wo.cn/wohome/open/v1/QRCode/generate"
	defaultQRQueryURL    = "https://panservice.mail.wo.cn/wohome/open/v1/QRCode/query"
	// 1001000021 为 pan.wo.cn 官方 Web/PC 端 clientId（与 wopan-sdk-go.DefaultClientID 一致）；
	// 严禁误用移动端 App 自身的 1001000035，否则联通服务端将绑定移动端会话并导致手机 App 扫码确认冲突或闪退。
	woPanQRClientID = "1001000021"
	woPanOrigin          = "https://pan.wo.cn"
	woPanReferer         = "https://pan.wo.cn/"
	woPanWebUA           = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
	woPanQRMaxJSONBytes  = 512 * 1024
)

// QREndpoints 允许单测或自定义部署注入联通云盘二维码服务端点与 HTTP 客户端。
type QREndpoints struct {
	GenerateURL string
	QueryURL    string
	HTTPClient  *http.Client
	ProxyURL    string
}

// QRSession 维护单次中国联通云盘纯 Go 原生二维码登录会话。
type QRSession struct {
	mu        sync.Mutex
	UUID      string
	QRDataURL string
	ExpiresAt time.Time
	queryURL  string
	proxyURL  string
	client    *http.Client
	closed    bool
}

// QRPollResult 表示单次轮询联通云盘二维码状态的归一化结果。
type QRPollResult struct {
	State        string
	Message      string
	AccessToken  string
	RefreshToken string
}

// StartQRLogin 向联通云盘官方开放扫码接口请求二维码图像与会话 UUID，无需拉起浏览器窗口。
func StartQRLogin(ctx context.Context, ep *QREndpoints) (*QRSession, error) {
	genURL := defaultQRGenerateURL
	qryURL := defaultQRQueryURL
	var httpCli *http.Client
	var proxyURL string

	if ep != nil {
		if u := strings.TrimSpace(ep.GenerateURL); u != "" {
			genURL = u
		}
		if u := strings.TrimSpace(ep.QueryURL); u != "" {
			qryURL = u
		}
		if ep.HTTPClient != nil {
			httpCli = ep.HTTPClient
		}
		proxyURL = strings.TrimSpace(ep.ProxyURL)
	}
	if httpCli == nil {
		httpCli = &http.Client{
			Transport: driver.NewPolicyTransport(nil),
			Timeout:   15 * time.Second,
		}
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	reqCtx = driver.WithAccountRoute(reqCtx, driver.AccountRoute{
		DriverName: DriverName,
		ProxyURL:   proxyURL,
		Direct:     proxyURL == "",
	})

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, genURL, nil)
	if err != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "qr_init", err)
	}
	setWoPanQRHeaders(req)

	resp, err := httpCli.Do(req)
	if err != nil {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, DriverName, "qr_init", "qr_request_failed", "请求联通云盘二维码接口失败: "+vault.Redact(err.Error()), err)
	}
	rawBody, readErr := io.ReadAll(io.LimitReader(resp.Body, woPanQRMaxJSONBytes))
	_ = resp.Body.Close()
	if readErr != nil {
		return nil, errs.Wrap(errs.ErrNetwork, DriverName, "qr_init", readErr)
	}

	var parsed struct {
		Meta struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"meta"`
		Result struct {
			Image string `json:"image"`
			UUID  string `json:"uuid"`
		} `json:"result"`
	}
	if uErr := json.Unmarshal(rawBody, &parsed); uErr != nil {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, DriverName, "qr_init", "qr_decode_failed", "解析联通云盘二维码响应失败", uErr)
	}
	if resp.StatusCode >= 400 || strings.TrimSpace(parsed.Meta.Code) != "200" {
		msg := strings.TrimSpace(parsed.Meta.Message)
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d (code=%s)", resp.StatusCode, parsed.Meta.Code)
		}
		return nil, errs.WrapWithDetail(errs.ErrNetwork, DriverName, "qr_init", "qr_api_error", "获取联通云盘二维码失败: "+vault.Redact(msg), nil)
	}

	uuidVal := strings.TrimSpace(parsed.Result.UUID)
	imgRaw := strings.TrimSpace(parsed.Result.Image)
	if uuidVal == "" || imgRaw == "" {
		return nil, errs.WrapWithDetail(errs.ErrNetwork, DriverName, "qr_init", "empty_qr_payload", "联通云盘未返回有效的二维码或会话编号", nil)
	}

	var qrDataURL string
	if strings.HasPrefix(strings.ToLower(imgRaw), "data:image/") {
		qrDataURL = imgRaw
	} else {
		qrDataURL = "data:image/png;base64," + imgRaw
	}

	return &QRSession{
		UUID:      uuidVal,
		QRDataURL: qrDataURL,
		ExpiresAt: time.Now().Add(3 * time.Minute),
		queryURL:  qryURL,
		proxyURL:  proxyURL,
		client:    httpCli,
	}, nil
}

// Poll 查询联通云盘扫码确认状态；确认成功后返回访问凭据与刷新凭据。
func (s *QRSession) Poll(ctx context.Context) (QRPollResult, error) {
	if s == nil {
		return QRPollResult{State: "error", Message: "联通云盘扫码会话未初始化"}, nil
	}
	s.mu.Lock()
	closed := s.closed
	uuidVal := s.UUID
	expAt := s.ExpiresAt
	qryURL := s.queryURL
	proxyURL := s.proxyURL
	cli := s.client
	s.mu.Unlock()

	if closed || uuidVal == "" {
		return QRPollResult{State: "expired", Message: "联通云盘扫码会话已关闭，请点击刷新重试"}, nil
	}
	if !expAt.IsZero() && time.Now().After(expAt) {
		return QRPollResult{State: "expired", Message: "二维码已过期，请点击刷新重新生成"}, nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	reqCtx = driver.WithAccountRoute(reqCtx, driver.AccountRoute{
		DriverName: DriverName,
		ProxyURL:   proxyURL,
		Direct:     proxyURL == "",
	})

	u, parseErr := url.Parse(qryURL)
	if parseErr != nil {
		return QRPollResult{}, errs.Wrap(errs.ErrNetwork, DriverName, "qr_poll", parseErr)
	}
	q := u.Query()
	q.Set("uuid", uuidVal)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return QRPollResult{}, errs.Wrap(errs.ErrNetwork, DriverName, "qr_poll", err)
	}
	setWoPanQRHeaders(req)

	resp, err := cli.Do(req)
	if err != nil {
		return QRPollResult{}, errs.Wrap(errs.ErrNetwork, DriverName, "qr_poll", err)
	}
	rawBody, readErr := io.ReadAll(io.LimitReader(resp.Body, woPanQRMaxJSONBytes))
	_ = resp.Body.Close()
	defer vault.WipeBytes(rawBody)
	if readErr != nil {
		return QRPollResult{}, errs.Wrap(errs.ErrNetwork, DriverName, "qr_poll", readErr)
	}

	var parsed struct {
		Meta struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"meta"`
		Result struct {
			State        int    `json:"state"`
			Token        string `json:"token"`
			RefreshToken string `json:"refreshToken"`
		} `json:"result"`
	}
	if uErr := json.Unmarshal(rawBody, &parsed); uErr != nil {
		return QRPollResult{}, errs.Wrap(errs.ErrNetwork, DriverName, "qr_poll", uErr)
	}

	metaCode := strings.TrimSpace(parsed.Meta.Code)
	metaMsg := strings.TrimSpace(parsed.Meta.Message)
	if resp.StatusCode >= 400 || metaCode != "200" {
		lowMsg := strings.ToLower(metaMsg)
		if metaMsg == "" || strings.Contains(metaMsg, "过期") || strings.Contains(metaMsg, "失效") || strings.Contains(lowMsg, "expire") {
			return QRPollResult{
				State:   "expired",
				Message: "二维码已过期或失效，请点击刷新重试",
			}, nil
		}
		return QRPollResult{
			State:   "error",
			Message: "联通云盘扫码状态异常: " + vault.Redact(metaMsg),
		}, nil
	}

	switch parsed.Result.State {
	case 1:
		return QRPollResult{
			State:   "waiting",
			Message: "请打开手机最新版「联通云盘 App」→「我的」右上角扫一扫上方二维码",
		}, nil
	case 2:
		return QRPollResult{
			State:   "scanned",
			Message: "手机已扫码，请在「联通云盘 App」点击确认登录",
		}, nil
	case 3:
		at := strings.TrimSpace(parsed.Result.Token)
		rt := strings.TrimSpace(parsed.Result.RefreshToken)
		if at == "" && rt == "" {
			return QRPollResult{
				State:   "error",
				Message: "扫码确认成功但未返回有效访问凭据，请刷新二维码重试",
			}, nil
		}
		return QRPollResult{
			State:        "confirmed",
			Message:      "联通云盘扫码登录成功",
			AccessToken:  at,
			RefreshToken: rt,
		}, nil
	case 0, 4:
		return QRPollResult{
			State:   "expired",
			Message: "二维码已过期，请点击刷新重新生成",
		}, nil
	default:
		return QRPollResult{
			State:   "waiting",
			Message: "等待「联通云盘 App」扫码确认...",
		}, nil
	}
}

// Close 清理联通扫码会话状态。
func (s *QRSession) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	s.UUID = ""
	s.mu.Unlock()
}

func setWoPanQRHeaders(req *http.Request) {
	req.Header.Set("X-YP-Access-Token", "")
	req.Header.Set("X-YP-Client-Id", woPanQRClientID)
	req.Header.Set("client-id", woPanQRClientID)
	req.Header.Set("Origin", woPanOrigin)
	req.Header.Set("Referer", woPanReferer)
	req.Header.Set("User-Agent", woPanWebUA)
	req.Header.Set("Accept", "application/json, text/plain, */*")
}
