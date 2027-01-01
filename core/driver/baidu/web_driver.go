package baidu

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	stdpath "path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/vault"
)

const (
	defaultWebPanBase         = "https://pan.baidu.com"
	defaultWebPCSDownloadBase = "https://d.pcs.baidu.com"
	defaultWebPCSUploadBase   = "https://c.pcs.baidu.com"
	baiduPCSStreamUA          = "netdisk;P2SP;3.0.10.22"
	baiduWebAppID             = "250528"
	baiduSliceBytes           = 4 * 1024 * 1024
	baiduWebMaxJSONBytes      = 1024 * 1024
)

type webSessionConfig struct {
	AuthMode           string `json:"auth_mode"`
	BDUSS              string `json:"bduss"`
	STOKEN             string `json:"stoken"`
	BDSToken           string `json:"bdstoken"`
	RawCookie          string `json:"cookie"`
	RootFolderPath     string `json:"root_folder_path"`
	PanBaseURL         string `json:"pan_base_url"`
	PCSDownloadBaseURL string `json:"pcs_download_base_url"`
	PCSUploadBaseURL   string `json:"pcs_upload_base_url"`
}

func isWebSessionAddition(m map[string]any) bool {
	if m == nil {
		return false
	}
	if mode, _ := m["auth_mode"].(string); strings.EqualFold(strings.TrimSpace(mode), "web_cookie") {
		return true
	}
	rt, _ := m["refresh_token"].(string)
	bduss, _ := m["bduss"].(string)
	rawCk, _ := m["cookie"].(string)
	return strings.TrimSpace(rt) == "" && (strings.TrimSpace(bduss) != "" || extractCookiePair(rawCk, "BDUSS") != "")
}

func extractCookiePair(rawHeader, key string) string {
	for _, part := range strings.Split(rawHeader, ";") {
		nv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(nv) == 2 && strings.EqualFold(strings.TrimSpace(nv[0]), key) {
			return strings.TrimSpace(nv[1])
		}
	}
	return ""
}

// webSessionDriver 为基于百度网盘官方 Web/PCS 会话的原生受控 FSDriver。
// 所有操作均经过 guard.Runner、PolicyTransport 账号代理路由及明确超时/空闲超时流控。
type webSessionDriver struct {
	accountID          string
	httpCli            *http.Client
	runner             *guard.Runner
	idleTimeout        time.Duration
	panBaseURL         string
	pcsDownloadBaseURL string
	pcsUploadBaseURL   string
	rootFolder         string

	routeMu sync.RWMutex
	route   driver.AccountRoute

	credMu    sync.RWMutex
	bduss     string
	stoken    string
	bdsTok    string
	extraCk   string
}

var (
	_ driver.FSDriver                   = (*webSessionDriver)(nil)
	_ driver.Copier                     = (*webSessionDriver)(nil)
	_ driver.Searcher                   = (*webSessionDriver)(nil)
	_ driver.CapabilityReporter         = (*webSessionDriver)(nil)
	_ driver.RouteUpdater               = (*webSessionDriver)(nil)
	_ driver.VideoStreamProvider        = (*webSessionDriver)(nil)
	_ driver.VideoStreamSupportReporter = (*webSessionDriver)(nil)
)

func instantiateCustomBaiduDriver(ctx context.Context, deps driver.CustomDriverDeps) (driver.FSDriver, bool, error) {
	var cfgMap map[string]any
	if err := json.Unmarshal([]byte(deps.SanitizedAdditionJSON), &cfgMap); err != nil {
		return nil, false, nil
	}
	if !isWebSessionAddition(cfgMap) {
		return nil, false, nil
	}

	var cfg webSessionConfig
	if err := json.Unmarshal([]byte(deps.SanitizedAdditionJSON), &cfg); err != nil {
		return nil, true, errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "init", "invalid_web_config", "百度网页会话配置解析失败", err)
	}
	drv, err := newWebSessionDriver(deps, cfg)
	if err != nil {
		return nil, true, err
	}
	if err := drv.Init(ctx); err != nil {
		return nil, true, err
	}
	return drv, true, nil
}

func newWebSessionDriver(deps driver.CustomDriverDeps, cfg webSessionConfig) (*webSessionDriver, error) {
	bduss := strings.TrimSpace(cfg.BDUSS)
	stoken := strings.TrimSpace(cfg.STOKEN)
	if bduss == "" {
		bduss = extractCookiePair(cfg.RawCookie, "BDUSS")
	}
	if stoken == "" {
		stoken = extractCookiePair(cfg.RawCookie, "STOKEN")
	}
	if bduss == "" {
		return nil, errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "init", "missing_bduss", "缺少百度网盘会话凭据 BDUSS，请重新扫码登录", nil)
	}

	cli := deps.HTTPClient
	if cli == nil {
		cli = &http.Client{Transport: driver.NewPolicyTransport(nil)}
	}
	runner := deps.Runner
	if runner == nil {
		runner = guard.NewRunner(guard.Config{
			AccountID:  deps.Account.ID,
			DriverName: DriverName,
		})
	}
	idleTO := deps.IdleTimeout
	if idleTO <= 0 {
		idleTO = runner.IdleTimeout()
	}
	panBase := defaultWebPanBase
	if u := strings.TrimRight(strings.TrimSpace(cfg.PanBaseURL), "/"); u != "" {
		panBase = u
	}
	pcsDLBase := defaultWebPCSDownloadBase
	if u := strings.TrimRight(strings.TrimSpace(cfg.PCSDownloadBaseURL), "/"); u != "" {
		pcsDLBase = u
	}
	pcsULBase := defaultWebPCSUploadBase
	if u := strings.TrimRight(strings.TrimSpace(cfg.PCSUploadBaseURL), "/"); u != "" {
		pcsULBase = u
	}
	rootFolder := cleanBaiduRelPath(cfg.RootFolderPath)

	return &webSessionDriver{
		accountID:          deps.Account.ID,
		httpCli:            cli,
		runner:             runner,
		idleTimeout:        idleTO,
		panBaseURL:         panBase,
		pcsDownloadBaseURL: pcsDLBase,
		pcsUploadBaseURL:   pcsULBase,
		rootFolder:         rootFolder,
		route:              deps.Route,
		bduss:              bduss,
		stoken:             stoken,
		bdsTok:             strings.TrimSpace(cfg.BDSToken),
		extraCk:            sanitizeExtraCookies(cfg.RawCookie),
	}, nil
}

func sanitizeExtraCookies(raw string) string {
	var parts []string
	for _, seg := range strings.Split(raw, ";") {
		nv := strings.SplitN(strings.TrimSpace(seg), "=", 2)
		if len(nv) != 2 {
			continue
		}
		k := strings.TrimSpace(nv[0])
		v := strings.TrimSpace(nv[1])
		if k == "" || v == "" || strings.EqualFold(k, "BDUSS") || strings.EqualFold(k, "STOKEN") {
			continue
		}
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, "; ")
}

func (d *webSessionDriver) AccountID() string  { return d.accountID }
func (d *webSessionDriver) DriverName() string { return DriverName }

func (d *webSessionDriver) UpdateAccountRoute(route driver.AccountRoute) {
	d.routeMu.Lock()
	d.route = route
	d.routeMu.Unlock()
}

func (d *webSessionDriver) currentRoute() driver.AccountRoute {
	d.routeMu.RLock()
	r := d.route
	d.routeMu.RUnlock()
	return r
}

func (d *webSessionDriver) sessionCookieHeader() string {
	d.credMu.RLock()
	parts := make([]string, 0, 3)
	if d.bduss != "" {
		parts = append(parts, "BDUSS="+d.bduss)
	}
	if d.stoken != "" {
		parts = append(parts, "STOKEN="+d.stoken)
	}
	if d.extraCk != "" {
		parts = append(parts, d.extraCk)
	}
	d.credMu.RUnlock()
	return strings.Join(parts, "; ")
}

func (d *webSessionDriver) redactMsg(raw string) string {
	out := raw
	d.credMu.RLock()
	vals := []string{d.bduss, d.stoken, d.bdsTok}
	d.credMu.RUnlock()
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			out = strings.ReplaceAll(out, v, "***")
		}
	}
	return vault.Redact(out)
}

func (d *webSessionDriver) resolveBDSToken(ctx context.Context) (string, error) {
	d.credMu.RLock()
	tok := d.bdsTok
	d.credMu.RUnlock()
	if tok != "" {
		return tok, nil
	}
	if err := d.refreshWebSessionVars(ctx); err != nil {
		return "", err
	}
	d.credMu.RLock()
	tok = d.bdsTok
	d.credMu.RUnlock()
	return tok, nil
}

func (d *webSessionDriver) currentBDSToken(ctx context.Context) string {
	tok, _ := d.resolveBDSToken(ctx)
	return tok
}

func (d *webSessionDriver) httpClientForURL(ctx context.Context, rawURL string) (*http.Client, error) {
	policy := driver.HLSFetchPolicyFromContext(ctx)
	if !policy.Active {
		return d.httpCli, nil
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, errs.WrapWithDetail(errs.ErrOutboundBlocked, DriverName, "hls_ssrf", "invalid_url", "HLS 上游地址非法", err)
	}
	if vErr := driver.ValidateHLSUpstreamURL(parsed, policy.AllowLoopback); vErr != nil {
		return nil, vErr
	}
	return driver.NewHLSGuardedClient(ctx, d.httpCli, ".baidu.com", ".baidupcs.com"), nil
}

func (d *webSessionDriver) Init(ctx context.Context) error {
	d.credMu.RLock()
	needVars := d.stoken == "" || d.bdsTok == ""
	d.credMu.RUnlock()
	if needVars {
		_ = d.refreshWebSessionVars(ctx)
	}
	_, err := d.Quota(ctx)
	if err == nil {
		return nil
	}
	if errors.Is(err, errs.ErrNeedRelogin) {
		return err
	}
	// 启动期配额探测偶发网络抖动或限流时，不阻断用户打开网盘与读取目录。
	if errors.Is(err, errs.ErrNetwork) || errors.Is(err, errs.ErrRateLimited) {
		return nil
	}
	return err
}

func (d *webSessionDriver) formatHTTPError(op string, err error) error {
	redacted := d.redactMsg(err.Error())
	lower := strings.ToLower(redacted)
	msg := "请求百度网盘接口失败"
	if strings.Contains(lower, "forcibly closed") ||
		strings.Contains(lower, "connection reset") ||
		strings.Contains(lower, "broken pipe") ||
		strings.Contains(lower, "unexpected eof") ||
		strings.Contains(lower, "eof") {
		msg = "与百度网盘服务器连接被远端意外中断（请检查本机代理/VPN或稍后重试）"
	}
	return errs.WrapWithDetail(errs.ErrNetwork, DriverName, op, "http_error", msg, errors.New(redacted))
}

func (d *webSessionDriver) refreshWebSessionVars(ctx context.Context) error {
	return d.runner.DoMeta(ctx, "refresh_vars", "/", func(callCtx context.Context) error {
		rCtx := driver.WithAccountRoute(callCtx, d.currentRoute())
		mainURL := d.panBaseURL + "/disk/main"
		mainCli, err := d.httpClientForURL(rCtx, mainURL)
		if err != nil {
			return err
		}
		mainReq, err := http.NewRequestWithContext(rCtx, http.MethodGet, mainURL, nil)
		if err == nil {
			mainReq.Header.Set("User-Agent", webQRBrowserUA)
			mainReq.Header.Set("Cookie", d.sessionCookieHeader())
			if mainResp, mErr := mainCli.Do(mainReq); mErr == nil {
				for _, ck := range mainResp.Cookies() {
					if strings.EqualFold(ck.Name, "STOKEN") && strings.TrimSpace(ck.Value) != "" {
						d.credMu.Lock()
						d.stoken = strings.TrimSpace(ck.Value)
						d.credMu.Unlock()
					}
				}
				_, _ = io.Copy(io.Discard, io.LimitReader(mainResp.Body, 64*1024))
				_ = mainResp.Body.Close()
			} else if errors.Is(mErr, errs.ErrOutboundBlocked) {
				return mErr
			}
		}

		q := url.Values{}
		q.Set("fields", `["bdstoken","username","uk"]`)
		tplURL := d.panBaseURL + "/api/gettemplatevariable?" + q.Encode()
		tplCli, err := d.httpClientForURL(rCtx, tplURL)
		if err != nil {
			return err
		}
		tplReq, err := http.NewRequestWithContext(rCtx, http.MethodGet, tplURL, nil)
		if err != nil {
			return errs.Wrap(errs.ErrNetwork, DriverName, "refresh_vars", err)
		}
		tplReq.Header.Set("User-Agent", webQRBrowserUA)
		tplReq.Header.Set("Referer", d.panBaseURL+"/disk/main")
		tplReq.Header.Set("Cookie", d.sessionCookieHeader())
		tplResp, err := tplCli.Do(tplReq)
		if err != nil {
			if errors.Is(err, errs.ErrOutboundBlocked) {
				return err
			}
			return d.formatHTTPError("refresh_vars", err)
		}
		raw, rErr := io.ReadAll(io.LimitReader(tplResp.Body, baiduWebMaxJSONBytes))
		_ = tplResp.Body.Close()
		if rErr != nil {
			return errs.Wrap(errs.ErrNetwork, DriverName, "refresh_vars", rErr)
		}
		bdsTok, _ := parseBaiduTemplateVar(raw)
		if bdsTok != "" {
			d.credMu.Lock()
			d.bdsTok = bdsTok
			d.credMu.Unlock()
		}
		return nil
	})
}

func (d *webSessionDriver) Capabilities() driver.Capabilities {
	return driver.Capabilities{
		CanMkdir:          true,
		CanCreateFile:     true,
		CanRename:         true,
		CanMove:           true,
		CanNativeCopy:     true,
		CanDelete:         true,
		CanUpload:         true,
		NoOverwriteUpload: false,
		NoZeroByteUpload:  true,
	}
}

func (d *webSessionDriver) Close(_ context.Context) error {
	d.credMu.Lock()
	d.bduss = ""
	d.stoken = ""
	d.bdsTok = ""
	d.extraCk = ""
	d.credMu.Unlock()
	return nil
}

func (d *webSessionDriver) toCloudPath(relPath string) string {
	cleanRel := cleanBaiduRelPath(relPath)
	if d.rootFolder == "/" {
		return cleanRel
	}
	if cleanRel == "/" {
		return d.rootFolder
	}
	return stdpath.Join(d.rootFolder, strings.TrimPrefix(cleanRel, "/"))
}

func (d *webSessionDriver) toRelPath(cloudPath string) string {
	cleanCloud := cleanBaiduRelPath(cloudPath)
	if d.rootFolder != "/" {
		if cleanCloud == d.rootFolder {
			return "/"
		}
		if strings.HasPrefix(cleanCloud, d.rootFolder+"/") {
			return "/" + strings.TrimPrefix(cleanCloud, d.rootFolder+"/")
		}
	}
	return cleanCloud
}

func cleanBaiduRelPath(p string) string {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if s == "" || s == "/" {
		return "/"
	}
	return stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
}

func (d *webSessionDriver) doPanJSON(ctx context.Context, op, pathForLog, method, fullURL string, form url.Values, out any) error {
	return d.runner.DoMeta(ctx, op, pathForLog, func(callCtx context.Context) error {
		rCtx := driver.WithAccountRoute(callCtx, d.currentRoute())
		cli, err := d.httpClientForURL(rCtx, fullURL)
		if err != nil {
			return err
		}
		var bodyRdr io.Reader
		if form != nil {
			bodyRdr = strings.NewReader(form.Encode())
		}
		req, err := http.NewRequestWithContext(rCtx, method, fullURL, bodyRdr)
		if err != nil {
			return errs.Wrap(errs.ErrNetwork, DriverName, op, err)
		}
		req.Header.Set("User-Agent", webQRBrowserUA)
		req.Header.Set("Referer", d.panBaseURL+"/disk/main")
		req.Header.Set("Cookie", d.sessionCookieHeader())
		req.Header.Set("Accept", "application/json, text/plain, */*")
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
		}

		resp, err := cli.Do(req)
		if err != nil {
			if errors.Is(err, errs.ErrOutboundBlocked) {
				return err
			}
			return d.formatHTTPError(op, err)
		}
		raw, rErr := io.ReadAll(io.LimitReader(resp.Body, baiduWebMaxJSONBytes))
		_ = resp.Body.Close()
		if rErr != nil {
			return errs.Wrap(errs.ErrNetwork, DriverName, op, rErr)
		}
		for _, ck := range resp.Cookies() {
			if strings.EqualFold(ck.Name, "STOKEN") && strings.TrimSpace(ck.Value) != "" {
				d.credMu.Lock()
				d.stoken = strings.TrimSpace(ck.Value)
				d.credMu.Unlock()
			}
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			return errs.WrapWithDetail(errs.ErrRateLimited, DriverName, op, "rate_limited", "百度网盘接口触发限流，请稍后重试", nil)
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, op, "auth_invalid", "百度网盘网页会话已失效，请重新扫码登录", nil)
		}

		var errProbe struct {
			ErrNo  int    `json:"errno"`
			ErrMsg string `json:"errmsg"`
		}
		if uErr := json.Unmarshal(raw, &errProbe); uErr != nil {
			return errs.WrapWithDetail(errs.ErrNetwork, DriverName, op, "decode_failed", "解析百度网盘响应失败", uErr)
		}
		if errProbe.ErrNo != 0 {
			return d.mapBaiduErrno(op, errProbe.ErrNo, errProbe.ErrMsg)
		}
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				return errs.Wrap(errs.ErrNetwork, DriverName, op, err)
			}
		}
		return nil
	})
}

func (d *webSessionDriver) mapBaiduErrno(op string, code int, msg string) error {
	cleanMsg := d.redactMsg(strings.TrimSpace(msg))
	cause := fmt.Errorf("baidu errno %d: %s", code, cleanMsg)
	switch code {
	case -6, -62, 111, 20016, 20017:
		return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, op, "auth_invalid", "百度网盘登录态已失效，请重新扫码授权", cause)
	case -9, 31066:
		return errs.Wrap(errs.ErrNotFound, DriverName, op, cause)
	case -8, 12:
		return errs.Wrap(errs.ErrAlreadyExists, DriverName, op, cause)
	case -10:
		return errs.Wrap(errs.ErrQuotaExceeded, DriverName, op, cause)
	case 31034, 31045, 31326, 429:
		return errs.WrapWithDetail(errs.ErrRateLimited, DriverName, op, "baidu_rate_limit", "百度网盘接口请求频繁，请稍后重试", cause)
	case -7:
		return errs.WrapWithDetail(errs.ErrPermission, DriverName, op, "invalid_name", "文件名或路径包含不受支持的字符", cause)
	default:
		return errs.WrapWithDetail(errs.ErrNetwork, DriverName, op, fmt.Sprintf("baidu_errno_%d", code), fmt.Sprintf("百度网盘操作失败 (%d): %s", code, cleanMsg), cause)
	}
}

func (d *webSessionDriver) Quota(ctx context.Context) (driver.QuotaInfo, error) {
	q := url.Values{}
	q.Set("checkfree", "1")
	q.Set("checkexpire", "1")
	var parsed struct {
		Total int64 `json:"total"`
		Used  int64 `json:"used"`
	}
	err := d.doPanJSON(ctx, "quota", "/", http.MethodGet, d.panBaseURL+"/api/quota?"+q.Encode(), nil, &parsed)
	if err != nil {
		return driver.QuotaInfo{}, err
	}
	return driver.QuotaInfo{Total: parsed.Total, Used: parsed.Used}, nil
}

type baiduListItem struct {
	FsID           uint64 `json:"fs_id"`
	Path           string `json:"path"`
	ServerFilename string `json:"server_filename"`
	Size           int64  `json:"size"`
	IsDir          int    `json:"isdir"`
	ServerMTime    int64  `json:"server_mtime"`
	MD5            string `json:"md5"`
}

func (d *webSessionDriver) baiduItemToEntry(it baiduListItem, parentRel string) driver.Entry {
	name := strings.TrimSpace(it.ServerFilename)
	if name == "" && it.Path != "" {
		name = stdpath.Base(it.Path)
	}
	relP := d.toRelPath(it.Path)
	if relP == "/" && name != "" {
		relP = stdpath.Join(cleanBaiduRelPath(parentRel), name)
	}
	var modTime time.Time
	if it.ServerMTime > 0 {
		modTime = time.Unix(it.ServerMTime, 0)
	}
	var hashVal string
	if it.IsDir == 0 && strings.TrimSpace(it.MD5) != "" {
		hashVal = "md5:" + strings.ToLower(strings.TrimSpace(it.MD5))
	}
	return driver.Entry{
		ID:      strconv.FormatUint(it.FsID, 10),
		Path:    relP,
		Name:    name,
		Size:    it.Size,
		ModTime: modTime,
		IsDir:   it.IsDir == 1,
		Hash:    hashVal,
	}
}

func (d *webSessionDriver) List(ctx context.Context, dirPath string) ([]driver.Entry, error) {
	cleanRel := cleanBaiduRelPath(dirPath)
	cloudDir := d.toCloudPath(cleanRel)
	out := make([]driver.Entry, 0, 64)

	const pageSize = 1000
	for page := 1; page <= 50; page++ {
		q := url.Values{}
		q.Set("dir", cloudDir)
		q.Set("order", "name")
		q.Set("desc", "0")
		q.Set("num", strconv.Itoa(pageSize))
		q.Set("page", strconv.Itoa(page))
		q.Set("web", "1")
		q.Set("showempty", "0")

		var parsed struct {
			List []baiduListItem `json:"list"`
		}
		if err := d.doPanJSON(ctx, "list", cleanRel, http.MethodGet, d.panBaseURL+"/api/list?"+q.Encode(), nil, &parsed); err != nil {
			return nil, err
		}
		for _, it := range parsed.List {
			out = append(out, d.baiduItemToEntry(it, cleanRel))
		}
		if len(parsed.List) < pageSize {
			break
		}
	}
	return out, nil
}

func (d *webSessionDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	cleanRel := cleanBaiduRelPath(relPath)
	if cleanRel == "/" {
		return driver.Entry{Path: "/", Name: "/", IsDir: true}, nil
	}
	parentRel := stdpath.Dir(cleanRel)
	targetName := stdpath.Base(cleanRel)
	entries, err := d.List(ctx, parentRel)
	if err != nil {
		return driver.Entry{}, err
	}
	for _, ent := range entries {
		if ent.Name == targetName {
			return ent, nil
		}
	}
	return driver.Entry{}, errs.Wrap(errs.ErrNotFound, DriverName, "stat", nil)
}

func (d *webSessionDriver) MakeDir(ctx context.Context, parentPath, name string) error {
	cleanParent := cleanBaiduRelPath(parentPath)
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return errs.WrapWithDetail(errs.ErrPermission, DriverName, "mkdir", "empty_name", "文件夹名称不能为空", nil)
	}
	targetRel := stdpath.Join(cleanParent, cleanName)
	cloudTarget := d.toCloudPath(targetRel)

	q := url.Values{}
	q.Set("a", "commit")
	q.Set("channel", "chunlei")
	q.Set("web", "1")
	q.Set("app_id", baiduWebAppID)
	q.Set("clienttype", "0")
	if tok := d.currentBDSToken(ctx); tok != "" {
		q.Set("bdstoken", tok)
	}

	form := url.Values{}
	form.Set("path", cloudTarget)
	form.Set("isdir", "1")
	form.Set("block_list", "[]")
	return d.doPanJSON(ctx, "mkdir", targetRel, http.MethodPost, d.panBaseURL+"/api/create?"+q.Encode(), form, nil)
}

type fileManagerResp struct {
	Info []struct {
		Path  string `json:"path"`
		ErrNo int    `json:"errno"`
	} `json:"info"`
}

func (d *webSessionDriver) checkFileManagerInfo(op string, resp fileManagerResp) error {
	for _, item := range resp.Info {
		if item.ErrNo != 0 {
			return d.mapBaiduErrno(op, item.ErrNo, item.Path)
		}
	}
	return nil
}

func (d *webSessionDriver) fileManagerOp(ctx context.Context, opera, pathForLog string, fileList any) error {
	rawList, err := json.Marshal(fileList)
	if err != nil {
		return errs.Wrap(errs.ErrNetwork, DriverName, opera, err)
	}
	q := url.Values{}
	q.Set("opera", opera)
	q.Set("async", "0")
	if opera != "delete" {
		q.Set("onnest", "fail")
	}
	q.Set("channel", "chunlei")
	q.Set("web", "1")
	q.Set("app_id", baiduWebAppID)
	q.Set("clienttype", "0")
	if tok := d.currentBDSToken(ctx); tok != "" {
		q.Set("bdstoken", tok)
	}
	form := url.Values{}
	form.Set("filelist", string(rawList))

	var parsed fileManagerResp
	if err := d.doPanJSON(ctx, opera, pathForLog, http.MethodPost, d.panBaseURL+"/api/filemanager?"+q.Encode(), form, &parsed); err != nil {
		return err
	}
	return d.checkFileManagerInfo(opera, parsed)
}

func (d *webSessionDriver) Rename(ctx context.Context, relPath, newName string) error {
	cleanRel := cleanBaiduRelPath(relPath)
	cleanNew := strings.TrimSpace(newName)
	if cleanRel == "/" || cleanNew == "" {
		return errs.Wrap(errs.ErrPermission, DriverName, "rename", nil)
	}
	item := map[string]string{
		"path":    d.toCloudPath(cleanRel),
		"newname": cleanNew,
	}
	return d.fileManagerOp(ctx, "rename", cleanRel, []map[string]string{item})
}

func (d *webSessionDriver) Move(ctx context.Context, srcPath, dstDirPath string) error {
	cleanSrc := cleanBaiduRelPath(srcPath)
	cleanDst := cleanBaiduRelPath(dstDirPath)
	if cleanSrc == "/" {
		return errs.Wrap(errs.ErrPermission, DriverName, "move", nil)
	}
	item := map[string]string{
		"path":    d.toCloudPath(cleanSrc),
		"dest":    d.toCloudPath(cleanDst),
		"newname": stdpath.Base(cleanSrc),
		"ondup":   "fail",
	}
	return d.fileManagerOp(ctx, "move", cleanSrc, []map[string]string{item})
}

func (d *webSessionDriver) Copy(ctx context.Context, srcPath, dstDirPath string) error {
	cleanSrc := cleanBaiduRelPath(srcPath)
	cleanDst := cleanBaiduRelPath(dstDirPath)
	if cleanSrc == "/" {
		return errs.WrapWithDetail(errs.ErrPermission, DriverName, "copy", "copy_root_forbidden", "不能直接复制根目录", nil)
	}
	if cleanDst == cleanSrc || strings.HasPrefix(cleanDst, cleanSrc+"/") {
		return errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "copy", "copy_into_self", "不能将文件夹复制到其自身或子目录内", nil)
	}
	item := map[string]string{
		"path":    d.toCloudPath(cleanSrc),
		"dest":    d.toCloudPath(cleanDst),
		"newname": stdpath.Base(cleanSrc),
		"ondup":   "fail",
	}
	return d.fileManagerOp(ctx, "copy", cleanSrc, []map[string]string{item})
}

func (d *webSessionDriver) Remove(ctx context.Context, relPath string) error {
	cleanRel := cleanBaiduRelPath(relPath)
	if cleanRel == "/" {
		return errs.Wrap(errs.ErrPermission, DriverName, "remove", nil)
	}
	return d.fileManagerOp(ctx, "delete", cleanRel, []string{d.toCloudPath(cleanRel)})
}

func (d *webSessionDriver) Search(ctx context.Context, dirPath, keyword string, limit int) ([]driver.Entry, error) {
	cleanDir := cleanBaiduRelPath(dirPath)
	kw := strings.TrimSpace(keyword)
	if kw == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q := url.Values{}
	q.Set("dir", d.toCloudPath(cleanDir))
	q.Set("key", kw)
	q.Set("recursion", "1")
	q.Set("num", strconv.Itoa(limit))
	q.Set("page", "1")
	q.Set("web", "1")

	var parsed struct {
		List []baiduListItem `json:"list"`
	}
	if err := d.doPanJSON(ctx, "search", cleanDir, http.MethodGet, d.panBaseURL+"/api/search?"+q.Encode(), nil, &parsed); err != nil {
		return nil, err
	}
	out := make([]driver.Entry, 0, len(parsed.List))
	for _, it := range parsed.List {
		ent := d.baiduItemToEntry(it, cleanDir)
		out = append(out, ent)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (d *webSessionDriver) SupportsVideoStreams() bool { return true }

func (d *webSessionDriver) ListVideoStreams(ctx context.Context, relPath string) ([]driver.VideoStreamVariant, error) {
	cleanRel := cleanBaiduRelPath(relPath)
	ent, err := d.Stat(ctx, cleanRel)
	if err != nil {
		return nil, err
	}
	if ent.IsDir {
		return nil, errs.Wrap(errs.ErrIsDir, DriverName, "video_streams", nil)
	}
	cloudPath := d.toCloudPath(cleanRel)
	specs := []struct {
		quality string
		label   string
		streamT string
	}{
		{quality: "1080p", label: "1080P", streamT: "M3U8_AUTO_1080"},
		{quality: "720p", label: "720P", streamT: "M3U8_AUTO_720"},
		{quality: "480p", label: "480P", streamT: "M3U8_AUTO_480"},
	}
	out := make([]driver.VideoStreamVariant, 0, len(specs))
	for _, sp := range specs {
		streamType := sp.streamT
		out = append(out, driver.VideoStreamVariant{
			Quality: sp.quality,
			Label:   sp.label,
			Format:  "hls",
			LazyFetch: func(callCtx context.Context) (string, string, http.Header, error) {
				return d.fetchStreamingM3U8(callCtx, cleanRel, cloudPath, streamType)
			},
		})
	}
	return out, nil
}

func (d *webSessionDriver) fetchStreamingM3U8(ctx context.Context, cleanRel, cloudPath, streamType string) (string, string, http.Header, error) {
	policy := driver.HLSFetchPolicyFromContext(ctx)
	if !policy.Active {
		// 确保直接调用 fetchStreamingM3U8 时，其内部 bdstoken 刷新同样处于 HLS SSRF 守卫之下。
		ctx = driver.WithHLSFetchPolicy(ctx, policy)
		policy = driver.HLSFetchPolicyFromContext(ctx)
	}
	panParsed, panErr := url.Parse(strings.TrimSpace(d.panBaseURL))
	if panErr != nil {
		return "", "", nil, errs.WrapWithDetail(errs.ErrOutboundBlocked, DriverName, "video_stream", "invalid_pan_base_url", "百度流媒体基础地址非法", panErr)
	}
	// 在发出任何网络请求（含 bdstoken 刷新）前先执行 HLS SSRF 守卫，拦截自定义内网/回环 pan_base_url。
	if vErr := driver.ValidateHLSUpstreamURL(panParsed, policy.AllowLoopback); vErr != nil {
		return "", "", nil, vErr
	}

	var (
		playlist string
		baseURL  string
		outHdr   http.Header
	)
	err := d.runner.DoMeta(ctx, "video_stream", cleanRel, func(callCtx context.Context) error {
		rCtx := driver.WithAccountRoute(callCtx, d.currentRoute())
		q := url.Values{}
		q.Set("path", cloudPath)
		q.Set("app_id", baiduWebAppID)
		q.Set("isplayer", "1")
		q.Set("check_blue", "1")
		q.Set("type", streamType)
		q.Set("clienttype", "0")
		q.Set("channel", "chunlei")
		q.Set("web", "1")
		tok, tokErr := d.resolveBDSToken(rCtx)
		if tokErr != nil && errors.Is(tokErr, errs.ErrOutboundBlocked) {
			return tokErr
		}
		if tok != "" {
			q.Set("bdstoken", tok)
		}

		reqURL := d.panBaseURL + "/api/streaming?" + q.Encode()
		parsedReqURL, uErr := url.Parse(reqURL)
		if uErr != nil {
			return errs.WrapWithDetail(errs.ErrOutboundBlocked, DriverName, "video_stream", "invalid_url", "HLS 上游地址非法", uErr)
		}
		if vErr := driver.ValidateHLSUpstreamURL(parsedReqURL, policy.AllowLoopback); vErr != nil {
			return vErr
		}
		if policy.OnInitialURL != nil {
			policy.OnInitialURL(reqURL)
		}
		req, reqErr := http.NewRequestWithContext(rCtx, http.MethodGet, reqURL, nil)
		if reqErr != nil {
			return errs.Wrap(errs.ErrNetwork, DriverName, "video_stream", reqErr)
		}
		ckHdr := d.sessionCookieHeader()
		req.Header.Set("User-Agent", webQRBrowserUA)
		req.Header.Set("Referer", d.panBaseURL+"/disk/main")
		req.Header.Set("Cookie", ckHdr)
		req.Header.Set("Accept", "application/vnd.apple.mpegurl, application/x-mpegURL, text/plain, */*")
		req.Header.Set("Accept-Encoding", "identity")

		cli := driver.NewHLSGuardedClient(rCtx, d.httpCli, ".baidu.com", ".baidupcs.com")
		resp, doErr := cli.Do(req)
		if doErr != nil {
			if errors.Is(doErr, errs.ErrOutboundBlocked) {
				return doErr
			}
			return errs.WrapWithDetail(errs.ErrNetwork, DriverName, "video_stream", "streaming_failed", d.redactMsg(doErr.Error()), doErr)
		}
		raw, rdErr := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
		_ = resp.Body.Close()
		if rdErr != nil {
			return errs.Wrap(errs.ErrNetwork, DriverName, "video_stream", rdErr)
		}
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "video_stream", "auth_invalid", "百度网盘登录态已失效，请重新扫码", nil)
		case http.StatusTooManyRequests:
			return errs.WrapWithDetail(errs.ErrRateLimited, DriverName, "video_stream", "rate_limited", "百度网盘转码接口触发限流", nil)
		}
		if resp.StatusCode >= 400 {
			return errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "video_stream", "streaming_unavailable", fmt.Sprintf("云端转码流暂不可用 (HTTP %d)", resp.StatusCode), nil)
		}

		body := strings.TrimSpace(string(raw))
		if strings.HasPrefix(body, "#EXTM3U") {
			playlist = body
			if resp.Request != nil && resp.Request.URL != nil {
				baseURL = resp.Request.URL.String()
			} else {
				baseURL = reqURL
			}
			outHdr = make(http.Header)
			outHdr.Set("User-Agent", webQRBrowserUA)
			outHdr.Set("Referer", d.panBaseURL+"/disk/main")
			outHdr.Set("Cookie", ckHdr)
			outHdr.Set("Accept-Encoding", "identity")
			return nil
		}

		var errProbe struct {
			ErrNo  int    `json:"errno"`
			ErrMsg string `json:"errmsg"`
		}
		if json.Unmarshal(raw, &errProbe) == nil && errProbe.ErrNo != 0 {
			if errProbe.ErrNo == -6 || errProbe.ErrNo == -62 || errProbe.ErrNo == 111 {
				return d.mapBaiduErrno("video_stream", errProbe.ErrNo, errProbe.ErrMsg)
			}
			return errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "video_stream", fmt.Sprintf("streaming_errno_%d", errProbe.ErrNo), fmt.Sprintf("云端转码暂不可用 (%d)", errProbe.ErrNo), nil)
		}
		return errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "video_stream", "invalid_m3u8", "未返回有效 M3U8 播放列表", nil)
	})
	return playlist, baseURL, outHdr, err
}

func (d *webSessionDriver) ResolveLink(ctx context.Context, relPath string, _ http.Header) (*driver.ResolvedLink, error) {
	cleanRel := cleanBaiduRelPath(relPath)
	ent, err := d.Stat(ctx, cleanRel)
	if err != nil {
		return nil, err
	}
	if ent.IsDir {
		return nil, errs.Wrap(errs.ErrIsDir, DriverName, "link", nil)
	}
	cloudPath := d.toCloudPath(cleanRel)
	ckHdr := d.sessionCookieHeader()

	var candidates []string
	err = d.runner.DoMeta(ctx, "link", cleanRel, func(callCtx context.Context) error {
		rCtx := driver.WithAccountRoute(callCtx, d.currentRoute())
		q := url.Values{}
		q.Set("method", "locatedownload")
		q.Set("app_id", baiduWebAppID)
		q.Set("ver", "4.0")
		q.Set("path", cloudPath)

		req, reqErr := http.NewRequestWithContext(rCtx, http.MethodGet, d.pcsDownloadBaseURL+"/rest/2.0/pcs/file?"+q.Encode(), nil)
		if reqErr != nil {
			return errs.Wrap(errs.ErrNetwork, DriverName, "link", reqErr)
		}
		req.Header.Set("User-Agent", baiduPCSStreamUA)
		req.Header.Set("Cookie", ckHdr)
		req.Header.Set("Accept", "application/json, */*")
		req.Header.Set("Accept-Encoding", "identity")

		resp, doErr := d.httpCli.Do(req)
		if doErr != nil {
			return errs.WrapWithDetail(errs.ErrNetwork, DriverName, "link", "locatedownload_failed", d.redactMsg(doErr.Error()), doErr)
		}
		raw, rdErr := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
		_ = resp.Body.Close()
		if rdErr == nil && resp.StatusCode == http.StatusOK {
			var locatePayload struct {
				ErrorCode int    `json:"error_code"`
				ErrorMsg  string `json:"error_msg"`
				ClientIP  string `json:"client_ip"`
				URLs      []struct {
					URL string `json:"url"`
				} `json:"urls"`
			}
			if json.Unmarshal(raw, &locatePayload) == nil {
				if locatePayload.ErrorCode == 31023 || locatePayload.ErrorCode == 31066 {
					return errs.Wrap(errs.ErrNotFound, DriverName, "link", errors.New(locatePayload.ErrorMsg))
				}
				if locatePayload.ErrorCode == 31045 || locatePayload.ErrorCode == 31029 {
					return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "link", "pcs_auth_invalid", "百度网盘登录态已失效，请重新扫码", nil)
				}
				seen := make(map[string]struct{}, len(locatePayload.URLs)+1)
				var httpsURLs, httpURLs []string
				for _, u := range locatePayload.URLs {
					rawU := strings.TrimSpace(u.URL)
					if _, dup := seen[rawU]; dup {
						continue
					}
					if strings.HasPrefix(rawU, "https://") {
						seen[rawU] = struct{}{}
						httpsURLs = append(httpsURLs, rawU)
					} else if strings.HasPrefix(rawU, "http://") {
						seen[rawU] = struct{}{}
						httpURLs = append(httpURLs, rawU)
					}
				}
				candidates = append(candidates, httpsURLs...)
				candidates = append(candidates, httpURLs...)
			}
		}

		// 追加官方 PCS 直链 download 端点作为最终兜底镜像（依赖官方 User-Agent 与 BDUSS Cookie 由本机网关中继）。
		dq := url.Values{}
		dq.Set("method", "download")
		dq.Set("app_id", baiduWebAppID)
		dq.Set("path", cloudPath)
		fallbackURL := d.pcsDownloadBaseURL + "/rest/2.0/pcs/file?" + dq.Encode()
		found := false
		for _, c := range candidates {
			if c == fallbackURL {
				found = true
				break
			}
		}
		if !found {
			candidates = append(candidates, fallbackURL)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	resolvedURL := candidates[0]
	hdr := make(http.Header)
	hdr.Set("User-Agent", baiduPCSStreamUA)
	hdr.Set("Cookie", ckHdr)
	hdr.Set("Referer", d.panBaseURL+"/")
	hdr.Set("Accept-Encoding", "identity")

	candsCopy := append([]string(nil), candidates...)
	return &driver.ResolvedLink{
		URL:           resolvedURL,
		Header:        hdr,
		Policy:        driver.LinkMustProxy,
		ContentLength: ent.Size,
		OpenRange: func(streamCtx context.Context, start, length int64) (io.ReadCloser, error) {
			return d.openRangeCandidates(streamCtx, candsCopy, hdr, start, length)
		},
	}, nil
}

func (d *webSessionDriver) openRangeCandidates(ctx context.Context, candidates []string, hdr http.Header, start, length int64) (io.ReadCloser, error) {
	if len(candidates) == 0 {
		return nil, errs.Wrap(errs.ErrNotFound, DriverName, "range_read", errors.New("no download candidate url"))
	}
	cli := driver.NewRedirectHeaderPreservingClient(d.httpCli, ".baidu.com", ".baidupcs.com")
	var lastErr error
	for idx, targetURL := range candidates {
		streamCtx, cancel := context.WithCancel(driver.WithAccountRoute(ctx, d.currentRoute()))
		req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, targetURL, nil)
		if err != nil {
			cancel()
			lastErr = errs.Wrap(errs.ErrNetwork, DriverName, "range_read", err)
			continue
		}
		for k, vals := range hdr {
			for _, v := range vals {
				req.Header.Add(k, v)
			}
		}
		if req.Header.Get("Accept-Encoding") == "" {
			req.Header.Set("Accept-Encoding", "identity")
		}
		if start > 0 || length >= 0 {
			if length > 0 {
				req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, start+length-1))
			} else if start > 0 {
				req.Header.Set("Range", fmt.Sprintf("bytes=%d-", start))
			}
		}
		resp, err := cli.Do(req)
		if err != nil {
			cancel()
			if ctx.Err() != nil {
				return nil, errs.Wrap(errs.ErrCanceled, DriverName, "range_read", ctx.Err())
			}
			lastErr = errs.WrapWithDetail(errs.ErrNetwork, DriverName, "range_read", "stream_failed", d.redactMsg(err.Error()), err)
			continue
		}
		if resp.StatusCode < 400 {
			return guard.NewIdleTimeoutReadCloser(resp.Body, cancel, DriverName, d.idleTimeout), nil
		}
		code := resp.StatusCode
		_ = resp.Body.Close()
		cancel()

		switch code {
		case http.StatusNotFound:
			lastErr = errs.Wrap(errs.ErrNotFound, DriverName, "range_read", errors.New("upstream 404"))
		case http.StatusUnauthorized:
			lastErr = errs.Wrap(errs.ErrNeedRelogin, DriverName, "range_read", errors.New("upstream auth failed"))
		case http.StatusForbidden, http.StatusGone:
			lastErr = errs.WrapWithDetail(errs.ErrTokenExpired, DriverName, "range_read", "link_expired", "百度网盘临时下载直链已失效，正在重新签发", fmt.Errorf("upstream HTTP %d", code))
		case http.StatusTooManyRequests:
			lastErr = errs.Wrap(errs.ErrRateLimited, DriverName, "range_read", errors.New("upstream 429"))
		default:
			lastErr = errs.Wrap(errs.ErrNetwork, DriverName, "range_read", fmt.Errorf("upstream HTTP %d", code))
		}
		retryable := code == http.StatusForbidden || code == http.StatusGone || code == http.StatusNotFound || code == http.StatusTooManyRequests || code >= 500
		if !retryable || idx == len(candidates)-1 {
			return nil, lastErr
		}
	}
	return nil, lastErr
}

func (d *webSessionDriver) Put(ctx context.Context, dstDirPath, name string, r io.Reader, size int64, modTime time.Time) error {
	cleanDst := cleanBaiduRelPath(dstDirPath)
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return errs.WrapWithDetail(errs.ErrPermission, DriverName, "put", "empty_name", "文件名不能为空", nil)
	}
	if size == 0 {
		return errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "put", "empty_file_not_allowed", "百度网盘官方接口不支持直接上传 0 字节空文件", nil)
	}

	targetRel := stdpath.Join(cleanDst, cleanName)
	cloudTarget := d.toCloudPath(targetRel)

	// 流式落地至只用完即删的临时分片缓冲文件，避免大文件占满内存，并逐片计算 4MiB block_list MD5。
	tmpF, err := os.CreateTemp("", "rp-baidu-put-*")
	if err != nil {
		return errs.Wrap(errs.ErrNetwork, DriverName, "put", err)
	}
	tmpPath := tmpF.Name()
	defer func() {
		_ = tmpF.Close()
		_ = os.Remove(tmpPath)
	}()

	var totalSize int64
	blockHashes := make([]string, 0, 4)
	sliceBuf := make([]byte, baiduSliceBytes)
	for {
		n, rdErr := io.ReadFull(r, sliceBuf)
		if n > 0 {
			if _, wErr := tmpF.Write(sliceBuf[:n]); wErr != nil {
				return errs.Wrap(errs.ErrNetwork, DriverName, "put", wErr)
			}
			sum := md5.Sum(sliceBuf[:n])
			blockHashes = append(blockHashes, hex.EncodeToString(sum[:]))
			totalSize += int64(n)
		}
		if rdErr == io.EOF || rdErr == io.ErrUnexpectedEOF {
			break
		}
		if rdErr != nil {
			return errs.Wrap(errs.ErrNetwork, DriverName, "put", rdErr)
		}
	}
	if totalSize == 0 {
		return errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "put", "empty_file_not_allowed", "百度网盘官方接口不支持直接上传 0 字节空文件", nil)
	}

	blockJSON, _ := json.Marshal(blockHashes)
	bdsTok := d.currentBDSToken(ctx)

	// 1. precreate 获取 uploadid。
	preQ := url.Values{}
	preQ.Set("channel", "chunlei")
	preQ.Set("web", "1")
	preQ.Set("app_id", baiduWebAppID)
	preQ.Set("clienttype", "0")
	if bdsTok != "" {
		preQ.Set("bdstoken", bdsTok)
	}
	preForm := url.Values{}
	preForm.Set("path", cloudTarget)
	preForm.Set("size", strconv.FormatInt(totalSize, 10))
	preForm.Set("isdir", "0")
	preForm.Set("autoinit", "1")
	preForm.Set("rtype", "3")
	preForm.Set("block_list", string(blockJSON))

	var preResp struct {
		UploadID   string `json:"uploadid"`
		ReturnType int    `json:"return_type"`
	}
	if err := d.doPanJSON(ctx, "precreate", targetRel, http.MethodPost, d.panBaseURL+"/api/precreate?"+preQ.Encode(), preForm, &preResp); err != nil {
		return err
	}

	// 2. 上传分片（除非服务端 return_type==2 已完成秒传）。
	if preResp.ReturnType != 2 {
		if strings.TrimSpace(preResp.UploadID) == "" {
			return errs.WrapWithDetail(errs.ErrNetwork, DriverName, "put", "empty_uploadid", "百度网盘 precreate 未返回 uploadid", nil)
		}
		if _, err := tmpF.Seek(0, io.SeekStart); err != nil {
			return errs.Wrap(errs.ErrNetwork, DriverName, "put", err)
		}
		for seq := range blockHashes {
			if err := ctx.Err(); err != nil {
				return errs.Wrap(errs.ErrCanceled, DriverName, "put", err)
			}
			partBytes := make([]byte, baiduSliceBytes)
			n, rdErr := io.ReadFull(tmpF, partBytes)
			if rdErr != nil && rdErr != io.EOF && rdErr != io.ErrUnexpectedEOF {
				return errs.Wrap(errs.ErrNetwork, DriverName, "put", rdErr)
			}
			if n <= 0 {
				break
			}
			if err := d.uploadSlice(ctx, targetRel, cloudTarget, preResp.UploadID, seq, cleanName, partBytes[:n]); err != nil {
				return err
			}
		}
	}

	// 3. commit 创建最终文件记录。
	crQ := url.Values{}
	crQ.Set("isdir", "0")
	crQ.Set("rtype", "3")
	crQ.Set("channel", "chunlei")
	crQ.Set("web", "1")
	crQ.Set("app_id", baiduWebAppID)
	crQ.Set("clienttype", "0")
	if bdsTok != "" {
		crQ.Set("bdstoken", bdsTok)
	}
	crForm := url.Values{}
	crForm.Set("path", cloudTarget)
	crForm.Set("size", strconv.FormatInt(totalSize, 10))
	crForm.Set("isdir", "0")
	crForm.Set("rtype", "3")
	if preResp.UploadID != "" {
		crForm.Set("uploadid", preResp.UploadID)
	}
	crForm.Set("block_list", string(blockJSON))
	if !modTime.IsZero() {
		crForm.Set("local_mtime", strconv.FormatInt(modTime.Unix(), 10))
	}
	return d.doPanJSON(ctx, "create", targetRel, http.MethodPost, d.panBaseURL+"/api/create?"+crQ.Encode(), crForm, nil)
}

func (d *webSessionDriver) uploadSlice(ctx context.Context, targetRel, cloudTarget, uploadID string, partSeq int, fileName string, data []byte) error {
	return d.runner.DoStreamSetup(ctx, "superfile2", targetRel, func(callCtx context.Context) error {
		rCtx := driver.WithAccountRoute(callCtx, d.currentRoute())

		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, err := mw.CreateFormFile("file", fileName)
		if err != nil {
			return errs.Wrap(errs.ErrNetwork, DriverName, "superfile2", err)
		}
		if _, err := fw.Write(data); err != nil {
			return errs.Wrap(errs.ErrNetwork, DriverName, "superfile2", err)
		}
		_ = mw.Close()

		q := url.Values{}
		q.Set("method", "upload")
		q.Set("app_id", baiduWebAppID)
		q.Set("type", "tmpfile")
		q.Set("path", cloudTarget)
		q.Set("uploadid", uploadID)
		q.Set("partseq", strconv.Itoa(partSeq))

		req, err := http.NewRequestWithContext(rCtx, http.MethodPost, d.pcsUploadBaseURL+"/rest/2.0/pcs/superfile2?"+q.Encode(), &body)
		if err != nil {
			return errs.Wrap(errs.ErrNetwork, DriverName, "superfile2", err)
		}
		req.Header.Set("User-Agent", baiduPCSStreamUA)
		req.Header.Set("Cookie", d.sessionCookieHeader())
		req.Header.Set("Content-Type", mw.FormDataContentType())

		resp, err := d.httpCli.Do(req)
		if err != nil {
			return errs.WrapWithDetail(errs.ErrNetwork, DriverName, "superfile2", "slice_upload_failed", d.redactMsg(err.Error()), err)
		}
		raw, rErr := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		_ = resp.Body.Close()
		if rErr != nil {
			return errs.Wrap(errs.ErrNetwork, DriverName, "superfile2", rErr)
		}
		if resp.StatusCode >= 400 {
			var pcsErr struct {
				ErrorCode int    `json:"error_code"`
				ErrorMsg  string `json:"error_msg"`
			}
			_ = json.Unmarshal(raw, &pcsErr)
			if pcsErr.ErrorCode != 0 {
				return errs.WrapWithDetail(errs.ErrNetwork, DriverName, "superfile2", fmt.Sprintf("pcs_%d", pcsErr.ErrorCode), d.redactMsg(pcsErr.ErrorMsg), nil)
			}
			return errs.Wrap(errs.ErrNetwork, DriverName, "superfile2", fmt.Errorf("HTTP %d", resp.StatusCode))
		}
		return nil
	})
}
