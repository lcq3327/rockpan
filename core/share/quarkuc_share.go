package share

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/vault"
)

const (
	defaultQuarkAPIBase = "https://drive.quark.cn/1/clouddrive"
	defaultUCAPIBase    = "https://pc-api.uc.cn/1/clouddrive"
	quarkShareUA        = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) quark-cloud-drive/2.5.20 Chrome/100.0.4896.160 Electron/18.3.5.4-b478491100 Safari/537.36 Channel/pckk_other_ch"
	ucShareUA           = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) uc-cloud-drive/2.5.20 Chrome/100.0.4896.160 Electron/18.3.5.4-b478491100 Safari/537.36 Channel/pckk_other_ch"
)

// Endpoints 支持单测注入本地 httptest 服务端，生产环境使用官方 HTTPS 端点。
type Endpoints struct {
	QuarkAPIBase string
	UCAPIBase    string
	HTTPClient   *http.Client
}

type providerProfile struct {
	name    string
	apiBase string
	referer string
	pr      string
	ua      string
}

// QuarkUCShareClient 封装夸克网盘与 UC 网盘分享口令校验、目录枚举、转存与知情同意免转存直链能力。
type QuarkUCShareClient struct {
	ep      Endpoints
	httpCli *http.Client
}

// NewQuarkUCShareClient 创建分享协议客户端。
func NewQuarkUCShareClient(ep Endpoints) *QuarkUCShareClient {
	if strings.TrimSpace(ep.QuarkAPIBase) == "" {
		ep.QuarkAPIBase = defaultQuarkAPIBase
	}
	if strings.TrimSpace(ep.UCAPIBase) == "" {
		ep.UCAPIBase = defaultUCAPIBase
	}
	cli := ep.HTTPClient
	if cli == nil {
		cli = &http.Client{
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				MaxIdleConns:          32,
				IdleConnTimeout:       60 * time.Second,
				TLSHandshakeTimeout:   15 * time.Second,
				ResponseHeaderTimeout: 30 * time.Second,
			},
		}
	}
	return &QuarkUCShareClient{
		ep:      ep,
		httpCli: cli,
	}
}

func (c *QuarkUCShareClient) profileFor(provider string) (providerProfile, error) {
	switch strings.TrimSpace(provider) {
	case "Quark":
		return providerProfile{
			name:    "Quark",
			apiBase: strings.TrimRight(c.ep.QuarkAPIBase, "/"),
			referer: "https://pan.quark.cn",
			pr:      "ucpro",
			ua:      quarkShareUA,
		}, nil
	case "UC":
		return providerProfile{
			name:    "UC",
			apiBase: strings.TrimRight(c.ep.UCAPIBase, "/"),
			referer: "https://drive.uc.cn",
			pr:      "UCBrowser",
			ua:      ucShareUA,
		}, nil
	default:
		return providerProfile{}, errs.WrapWithDetail(errs.ErrNotSupported, provider, "share_profile", "unsupported_provider", "仅夸克网盘与 UC 网盘支持直接解析分享文件树与免转存", nil)
	}
}

func (c *QuarkUCShareClient) doJSON(
	ctx context.Context,
	prof providerProfile,
	method string,
	subPath string,
	query url.Values,
	cookieStr string,
	reqBody any,
	respOut any,
) error {
	if ctx == nil {
		return errs.WrapWithDetail(errs.ErrCanceled, prof.name, "share_req", "nil_ctx", "禁止传入 nil context", nil)
	}
	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	q := url.Values{}
	for k, vals := range query {
		for _, v := range vals {
			q.Add(k, v)
		}
	}
	q.Set("pr", prof.pr)
	q.Set("fr", "pc")

	fullURL := prof.apiBase + subPath + "?" + q.Encode()
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(reqCtx, method, fullURL, bodyReader)
	if err != nil {
		return errs.Wrap(errs.ErrNetwork, prof.name, "share_req", err)
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Referer", prof.referer)
	req.Header.Set("User-Agent", prof.ua)
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if strings.TrimSpace(cookieStr) != "" {
		req.Header.Set("Cookie", strings.TrimSpace(cookieStr))
	}

	resp, err := c.httpCli.Do(req)
	if err != nil {
		return toShareErr(prof.name, "share_http", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return errs.Wrap(errs.ErrNetwork, prof.name, "share_read", err)
	}

	var baseEnv struct {
		Status  int    `json:"status"`
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(respBytes, &baseEnv)
	if resp.StatusCode >= 400 || baseEnv.Code != 0 {
		msg := strings.TrimSpace(baseEnv.Message)
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d (code=%d)", resp.StatusCode, baseEnv.Code)
		}
		return toShareErr(prof.name, "share_api", fmt.Errorf("%s", vault.Redact(msg)))
	}

	if respOut != nil {
		if err := json.Unmarshal(respBytes, respOut); err != nil {
			return errs.Wrap(errs.ErrNetwork, prof.name, "share_decode", err)
		}
	}
	return nil
}

// ExchangeSToken 使用分享 ID 与提取码换取访问令牌 stoken 及分享标题信息。
func (c *QuarkUCShareClient) ExchangeSToken(ctx context.Context, provider, shareID, passcode string) (stoken, title, author string, err error) {
	prof, err := c.profileFor(provider)
	if err != nil {
		return "", "", "", err
	}
	payload := map[string]any{
		"pwd_id":   strings.TrimSpace(shareID),
		"passcode": strings.TrimSpace(passcode),
	}
	var out struct {
		Data struct {
			SToken string `json:"stoken"`
			Title  string `json:"title"`
			Author struct {
				NickName string `json:"nick_name"`
			} `json:"author"`
		} `json:"data"`
	}
	if err := c.doJSON(ctx, prof, http.MethodPost, "/share/sharepage/token", nil, "", payload, &out); err != nil {
		return "", "", "", err
	}
	if strings.TrimSpace(out.Data.SToken) == "" {
		return "", "", "", errs.WrapWithDetail(errs.ErrPermission, prof.name, "share_token", "empty_stoken", "分享口令校验未返回有效 stoken，请核对提取码或确认分享未失效", nil)
	}
	return out.Data.SToken, out.Data.Title, out.Data.Author.NickName, nil
}

// ListDir 分页枚举分享链接指定目录（根传 "0"）下的全部文件与子文件夹。
func (c *QuarkUCShareClient) ListDir(ctx context.Context, provider, cookieStr, shareID, stoken, parentFID string) ([]ShareNode, error) {
	prof, err := c.profileFor(provider)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(parentFID) == "" {
		parentFID = "0"
	}

	var all []ShareNode
	page := 1
	const pageSize = 100
	for page <= 20 {
		q := url.Values{}
		q.Set("pwd_id", strings.TrimSpace(shareID))
		q.Set("stoken", strings.TrimSpace(stoken))
		q.Set("pdir_fid", parentFID)
		q.Set("force", "0")
		q.Set("_page", strconv.Itoa(page))
		q.Set("_size", strconv.Itoa(pageSize))
		q.Set("_fetch_banner", "0")
		q.Set("_fetch_share", "0")
		q.Set("_fetch_total", "1")
		q.Set("_sort", "file_type:asc,file_name:asc")

		var resp struct {
			Data struct {
				List []struct {
					FID           string `json:"fid"`
					FileName      string `json:"file_name"`
					Size          int64  `json:"size"`
					File          bool   `json:"file"`
					UpdatedAt     int64  `json:"updated_at"`
					ShareFIDToken string `json:"share_fid_token"`
				} `json:"list"`
			} `json:"data"`
			Metadata struct {
				Total int `json:"_total"`
			} `json:"metadata"`
		}
		if err := c.doJSON(ctx, prof, http.MethodGet, "/share/sharepage/detail", q, cookieStr, nil, &resp); err != nil {
			return nil, err
		}
		for _, it := range resp.Data.List {
			mt := time.Now()
			if it.UpdatedAt > 0 {
				mt = time.UnixMilli(it.UpdatedAt)
			}
			all = append(all, ShareNode{
				FID:           it.FID,
				ShareFIDToken: it.ShareFIDToken,
				Name:          html.UnescapeString(it.FileName),
				Size:          it.Size,
				IsDir:         !it.File,
				ModTime:       mt,
			})
		}
		if len(resp.Data.List) == 0 || page*pageSize >= resp.Metadata.Total {
			break
		}
		page++
	}
	return all, nil
}

// ParseRoot 一步完成口令校验并列出分享根目录对象树。
func (c *QuarkUCShareClient) ParseRoot(ctx context.Context, provider, cookieStr, cleanURL, shareID, passcode string) (*ShareSession, error) {
	stok, title, author, err := c.ExchangeSToken(ctx, provider, shareID, passcode)
	if err != nil {
		return nil, err
	}
	entries, err := c.ListDir(ctx, provider, cookieStr, shareID, stok, "0")
	if err != nil {
		return nil, err
	}
	return &ShareSession{
		Provider: provider,
		ShareID:  shareID,
		CleanURL: cleanURL,
		Passcode: passcode,
		SToken:   stok,
		Title:    title,
		Author:   author,
		Entries:  entries,
	}, nil
}

// SaveToCloud 将分享中的选中节点转存到用户自有夸克/UC 网盘指定目录（默认根目录 "0"）。
func (c *QuarkUCShareClient) SaveToCloud(
	ctx context.Context,
	provider string,
	cookieStr string,
	shareID string,
	stoken string,
	toPdirFID string,
	nodes []ShareNode,
) (string, error) {
	prof, err := c.profileFor(provider)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(cookieStr) == "" {
		return "", errs.WrapWithDetail(errs.ErrNeedRelogin, prof.name, "share_save", "missing_cookie", "转存分享需要先在本机登录一个"+prof.name+"账号", nil)
	}
	if len(nodes) == 0 {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, prof.name, "share_save", "empty_selection", "请至少选择一个待转存的文件或目录", nil)
	}
	if strings.TrimSpace(toPdirFID) == "" {
		toPdirFID = "0"
	}

	fids := make([]string, len(nodes))
	tokens := make([]string, len(nodes))
	for i, n := range nodes {
		fids[i] = n.FID
		tokens[i] = n.ShareFIDToken
	}

	payload := map[string]any{
		"fid_list":       fids,
		"fid_token_list": tokens,
		"to_pdir_fid":    toPdirFID,
		"pwd_id":         strings.TrimSpace(shareID),
		"stoken":         strings.TrimSpace(stoken),
		"pdir_fid":       "0",
		"scene":          "link",
	}
	var out struct {
		Data struct {
			TaskID string `json:"task_id"`
		} `json:"data"`
	}
	if err := c.doJSON(ctx, prof, http.MethodPost, "/share/sharepage/save", nil, cookieStr, payload, &out); err != nil {
		return "", err
	}
	return out.Data.TaskID, nil
}

// ResolveDirectLink 获取免转存下载流与带鉴权头的下载源信息。
// 严格执行 §21.8 红线：directLinkOptIn 为 false 时直接拒绝，且必须提供用户本机已登录的自有账号 Cookie。
func (c *QuarkUCShareClient) ResolveDirectLink(
	ctx context.Context,
	provider string,
	cookieStr string,
	shareID string,
	stoken string,
	node ShareNode,
	directLinkOptIn bool,
) (*driver.ResolvedLink, error) {
	prof, err := c.profileFor(provider)
	if err != nil {
		return nil, err
	}
	if !directLinkOptIn {
		return nil, errs.WrapWithDetail(
			errs.ErrPermission,
			prof.name,
			"share_direct_link",
			"direct_link_opt_in_required",
			"免转存直链默认关闭：请先在面板中阅读并勾选服务条款风险知情同意后再使用，或改用“转存至我的网盘”",
			nil,
		)
	}
	cleanCookie := strings.TrimSpace(cookieStr)
	if cleanCookie == "" {
		return nil, errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			prof.name,
			"share_direct_link",
			"missing_own_account",
			"免转存仅限在您本人已登录的自有账号下执行，请先添加并登录对应网盘账号",
			nil,
		)
	}
	if node.IsDir {
		return nil, errs.Wrap(errs.ErrIsDir, prof.name, "share_direct_link", nil)
	}

	payload := map[string]any{
		"fids":            []string{node.FID},
		"pwd_id":          strings.TrimSpace(shareID),
		"stoken":          strings.TrimSpace(stoken),
		"share_fid_token": node.ShareFIDToken,
	}
	var downResp struct {
		Data []struct {
			FID         string `json:"fid"`
			DownloadURL string `json:"download_url"`
			Size        int64  `json:"size"`
		} `json:"data"`
	}
	if err := c.doJSON(ctx, prof, http.MethodPost, "/file/download", nil, cleanCookie, payload, &downResp); err != nil {
		return nil, err
	}
	if len(downResp.Data) == 0 || strings.TrimSpace(downResp.Data[0].DownloadURL) == "" {
		return nil, errs.WrapWithDetail(errs.ErrNotSupported, prof.name, "share_direct_link", "empty_download_url", "服务端未返回免转存直链，建议先转存到个人网盘后再下载", nil)
	}

	dlURL := strings.TrimSpace(downResp.Data[0].DownloadURL)
	contentLen := node.Size
	if downResp.Data[0].Size > 0 {
		contentLen = downResp.Data[0].Size
	}

	hdr := make(http.Header)
	hdr.Set("Cookie", cleanCookie)
	hdr.Set("Referer", prof.referer)
	hdr.Set("User-Agent", prof.ua)

	return &driver.ResolvedLink{
		URL:           dlURL,
		Header:        hdr,
		Policy:        driver.LinkMustProxy,
		ContentLength: contentLen,
		OpenRange: func(streamCtx context.Context, start, length int64) (io.ReadCloser, error) {
			return c.openAuthenticatedStream(streamCtx, prof.name, dlURL, hdr, start, length)
		},
	}, nil
}

func (c *QuarkUCShareClient) openAuthenticatedStream(
	ctx context.Context,
	drvName string,
	dlURL string,
	hdr http.Header,
	start int64,
	length int64,
) (io.ReadCloser, error) {
	streamCtx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, dlURL, nil)
	if err != nil {
		cancel()
		return nil, errs.Wrap(errs.ErrNetwork, drvName, "share_stream", err)
	}
	for k, vals := range hdr {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	if start > 0 || length >= 0 {
		if length > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, start+length-1))
		} else if start > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", start))
		}
	}

	resp, err := c.httpCli.Do(req)
	if err != nil {
		cancel()
		return nil, toShareErr(drvName, "share_stream", err)
	}
	if resp.StatusCode >= 400 {
		_ = resp.Body.Close()
		cancel()
		return nil, toShareErr(drvName, "share_stream", fmt.Errorf("HTTP %d", resp.StatusCode))
	}
	// D-013：数据流统一套 30s 空闲超时，不设短总超时误杀大文件下载。
	return guard.NewIdleTimeoutReadCloser(resp.Body, cancel, drvName, 30*time.Second), nil
}

func toShareErr(drvName, op string, err error) error {
	if err == nil {
		return nil
	}
	raw := err.Error()
	lower := strings.ToLower(raw)

	switch {
	case strings.Contains(lower, "401") ||
		strings.Contains(lower, "require login") ||
		strings.Contains(lower, "not login") ||
		strings.Contains(raw, "未登录") ||
		strings.Contains(raw, "登录已过期"):
		return errs.WrapWithDetail(errs.ErrNeedRelogin, drvName, op, "session_invalid", drvName+"账号登录态已失效，请重新扫码登录", err)

	case strings.Contains(raw, "提取码") ||
		strings.Contains(raw, "口令") ||
		strings.Contains(lower, "passcode"):
		return errs.WrapWithDetail(errs.ErrPermission, drvName, op, "bad_passcode", "分享提取码错误或需要填写提取码", err)

	case strings.Contains(raw, "取消") ||
		strings.Contains(raw, "不存在") ||
		strings.Contains(raw, "失效") ||
		strings.Contains(lower, "404"):
		return errs.WrapWithDetail(errs.ErrNotFound, drvName, op, "share_not_found", "该分享链接不存在、已过期或已被分享者取消", err)

	case strings.Contains(lower, "429") ||
		strings.Contains(raw, "频繁") ||
		strings.Contains(raw, "限流"):
		return errs.WrapWithDetail(errs.ErrRateLimited, drvName, op, "rate_limited", drvName+"分享接口请求过于频繁，请稍后重试", err)

	case strings.Contains(lower, "403") || strings.Contains(lower, "expired"):
		return errs.WrapWithDetail(errs.ErrTokenExpired, drvName, op, "stoken_expired", "分享访问凭证已过期，请重新解析", err)
	}

	return errs.Wrap(errs.ErrNetwork, drvName, op, err)
}
