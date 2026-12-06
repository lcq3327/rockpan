// Package share 实现设计方案 §21.3～§21.8 的分享链接识别、目录树解析、7 天自动过期临时只读挂载与免转存导出能力。
// 严守 §17 与 §21.8 合规红线：
// 1. 不内置任何第三方账号凭据、不提供分享资源搜索或聚合索引；
// 2. 免转存直链能力默认关闭，必须经用户显式知情同意且仅在用户本机已登录的自有账号下执行；
// 3. 所有外部请求均经 core/guard Runner 包装（30s/60s 元数据超时、熔断器、限流与 panic 隔离）。
package share

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	stdpath "path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
)

// DefaultTempMountTTL 为临时分享只读挂载默认保留时长（7 天自动过期清理，见设计方案 §21.5）。
const DefaultTempMountTTL = 7 * 24 * time.Hour

var (
	urlExtractRe  = regexp.MustCompile(`https?://[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+`)
	passExtractRe = regexp.MustCompile(`(?:提取码|口令|访问码|密码)\s*[:：=]?\s*([A-Za-z0-9]{4,8})`)
)

// DetectedShare 描述从粘贴文本中自动识别出的网盘类型、分享标识与能力矩阵。
type DetectedShare struct {
	Provider            string `json:"provider"`
	DriverName          string `json:"driver_name"`
	DisplayName         string `json:"display_name"`
	ShareID             string `json:"share_id"`
	CleanURL            string `json:"clean_url"`
	Passcode            string `json:"passcode"`
	SupportsParse       bool   `json:"supports_parse"`
	SupportsDirectLink  bool   `json:"supports_direct_link"`
	SupportsTempMount   bool   `json:"supports_temp_mount"`
	SupportsSaveToCloud bool   `json:"supports_save_to_cloud"`
	Notice              string `json:"notice"`
}

// ShareNode 表示分享链接内的单个文件或目录节点。
type ShareNode struct {
	FID           string    `json:"fid"`
	ShareFIDToken string    `json:"share_fid_token"`
	Name          string    `json:"name"`
	Size          int64     `json:"size"`
	IsDir         bool      `json:"is_dir"`
	ModTime       time.Time `json:"mod_time"`
}

// ShareSession 表示已完成口令校验的分享会话快照。
type ShareSession struct {
	Provider string      `json:"provider"`
	ShareID  string      `json:"share_id"`
	CleanURL string      `json:"clean_url"`
	Passcode string      `json:"passcode"`
	SToken   string      `json:"stoken"`
	Title    string      `json:"title"`
	Author   string      `json:"author"`
	Entries  []ShareNode `json:"entries"`
}

// ExportBundle 封装面向本机受保护 UI 面板展示的导出命令格式（纯直链 / curl / aria2c）。
type ExportBundle struct {
	URL                string `json:"url"`
	FileName           string `json:"file_name"`
	CurlCommand        string `json:"curl_command"`
	Aria2cCommand      string `json:"aria2c_command"`
	ContainsAuthHeader bool   `json:"contains_auth_header"`
}

// TempShareMountMeta 为持久化在 pref 中的无凭据临时分享挂载元数据（Cookie 仅按 AccountID 从 Vault 读取）。
type TempShareMountMeta struct {
	ID        string `json:"id"`
	AccountID string `json:"account_id"`
	Provider  string `json:"provider"`
	ShareID   string `json:"share_id"`
	CleanURL  string `json:"clean_url"`
	Passcode  string `json:"passcode"`
	Title     string `json:"title"`
	VFSPath   string `json:"vfs_path"`
	Letter    string `json:"letter"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
}

// IsExpired 判断临时分享挂载是否已到自动清理时间。
func (m TempShareMountMeta) IsExpired(now time.Time) bool {
	return m.ExpiresAt > 0 && !now.Before(time.Unix(m.ExpiresAt, 0))
}

// DetectShareLink 从任意粘贴文本（含中文分享文案）提取链接、口令并匹配九盘能力矩阵。
func DetectShareLink(rawText string, explicitPasscode string) (DetectedShare, error) {
	trimmed := strings.TrimSpace(rawText)
	if trimmed == "" {
		return DetectedShare{}, errs.WrapWithDetail(errs.ErrNotSupported, "share", "detect", "empty_link", "请粘贴有效的网盘分享链接或口令文本", nil)
	}

	rawURL := urlExtractRe.FindString(trimmed)
	if rawURL == "" {
		return DetectedShare{}, errs.WrapWithDetail(errs.ErrNotSupported, "share", "detect", "no_url", "未在输入内容中识别到 http/https 分享链接", nil)
	}
	rawURL = strings.TrimRight(rawURL, ".,;，。；！!")

	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return DetectedShare{}, errs.WrapWithDetail(errs.ErrNotSupported, "share", "detect", "invalid_url", "分享链接 URL 格式非法", err)
	}

	pass := strings.TrimSpace(explicitPasscode)
	if pass == "" {
		q := u.Query()
		for _, k := range []string{"pwd", "code", "password", "passcode"} {
			if v := strings.TrimSpace(q.Get(k)); v != "" {
				pass = v
				break
			}
		}
	}
	if pass == "" {
		if m := passExtractRe.FindStringSubmatch(trimmed); len(m) == 2 {
			pass = strings.TrimSpace(m[1])
		}
	}

	host := strings.ToLower(u.Hostname())
	shareID := extractShareIDFromPath(u.Path)

	switch {
	case strings.HasSuffix(host, "pan.quark.cn"):
		if shareID == "" {
			return DetectedShare{}, errs.WrapWithDetail(errs.ErrNotSupported, "Quark", "detect", "missing_share_id", "夸克分享链接缺少 /s/<share_id> 路径段", nil)
		}
		return DetectedShare{
			Provider:            "Quark",
			DriverName:          "Quark",
			DisplayName:         "夸克网盘",
			ShareID:             shareID,
			CleanURL:            "https://pan.quark.cn/s/" + shareID,
			Passcode:            pass,
			SupportsParse:       true,
			SupportsDirectLink:  true,
			SupportsTempMount:   true,
			SupportsSaveToCloud: true,
			Notice:              "支持解析文件树、转存至个人盘、7 天临时只读挂载及免转存直链（免转存需开启知情同意并绑定自有夸克账号）",
		}, nil

	case strings.HasSuffix(host, "drive.uc.cn") || strings.HasSuffix(host, "fast.uc.cn"):
		if shareID == "" {
			return DetectedShare{}, errs.WrapWithDetail(errs.ErrNotSupported, "UC", "detect", "missing_share_id", "UC 网盘分享链接缺少 /s/<share_id> 路径段", nil)
		}
		return DetectedShare{
			Provider:            "UC",
			DriverName:          "UC",
			DisplayName:         "UC 网盘",
			ShareID:             shareID,
			CleanURL:            "https://drive.uc.cn/s/" + shareID,
			Passcode:            pass,
			SupportsParse:       true,
			SupportsDirectLink:  true,
			SupportsTempMount:   true,
			SupportsSaveToCloud: true,
			Notice:              "支持解析文件树、转存至个人盘、7 天临时只读挂载及免转存直链（免转存需开启知情同意并绑定自有 UC 账号）",
		}, nil

	case strings.HasSuffix(host, "alipan.com") || strings.HasSuffix(host, "aliyundrive.com"):
		return DetectedShare{
			Provider:     "AliyundriveOpen",
			DriverName:   "AliyundriveOpen",
			DisplayName:  "阿里云盘",
			ShareID:      shareID,
			CleanURL:     "https://" + host + u.Path,
			Passcode:     pass,
			Notice:       "按能力矩阵（§21.3），阿里云盘不支持免转存直链，请先转存至个人网盘后通过本地挂载盘直接访问",
		}, nil

	case strings.HasSuffix(host, "pan.xunlei.com"):
		return DetectedShare{
			Provider:     "Thunder",
			DriverName:   "Thunder",
			DisplayName:  "迅雷云盘",
			ShareID:      shareID,
			CleanURL:     "https://" + host + u.Path,
			Passcode:     pass,
			Notice:       "按能力矩阵（§21.3），迅雷云盘不支持免转存直链，请先转存至个人网盘后通过本地挂载盘访问",
		}, nil

	case strings.HasSuffix(host, "pan.baidu.com"):
		return DetectedShare{
			Provider:     "BaiduNetdisk",
			DriverName:   "BaiduNetdisk",
			DisplayName:  "百度网盘",
			ShareID:      shareID,
			CleanURL:     "https://" + host + u.Path,
			Passcode:     pass,
			Notice:       "百度网盘仅开放官方转存后访问（严守不做非官方破解红线），请转存至自有百度盘后经挂载盘读取",
		}, nil

	case strings.HasSuffix(host, "cloud.189.cn"):
		return DetectedShare{
			Provider:     "189CloudPC",
			DriverName:   "189CloudPC",
			DisplayName:  "天翼云盘",
			ShareID:      shareID,
			CleanURL:     "https://" + host + u.Path,
			Passcode:     pass,
			Notice:       "天翼云盘暂未开放免转存直链，建议转存至自有天翼盘后经挂载盘读取",
		}, nil

	case strings.HasSuffix(host, "139.com"):
		return DetectedShare{
			Provider:     "139Yun",
			DriverName:   "139Yun",
			DisplayName:  "中国移动云盘",
			ShareID:      shareID,
			CleanURL:     "https://" + host + u.Path,
			Passcode:     pass,
			Notice:       "移动云盘暂未开放免转存直链，建议转存至自有移动盘后经挂载盘读取",
		}, nil

	case strings.HasSuffix(host, "wo.cn"):
		return DetectedShare{
			Provider:     "WoPan",
			DriverName:   "WoPan",
			DisplayName:  "中国联通云盘",
			ShareID:      shareID,
			CleanURL:     "https://" + host + u.Path,
			Passcode:     pass,
			Notice:       "联通云盘暂未开放免转存直链，建议转存至自有联通盘后经挂载盘读取",
		}, nil

	case strings.HasSuffix(host, "drive.google.com"):
		return DetectedShare{
			Provider:     "GoogleDrive",
			DriverName:   "GoogleDrive",
			DisplayName:  "Google Drive",
			ShareID:      shareID,
			CleanURL:     "https://" + host + u.Path,
			Passcode:     pass,
			Notice:       "Google Drive 共享文件可在“与我共享”或添加快捷方式后经挂载盘直接读取",
		}, nil
	}

	return DetectedShare{}, errs.WrapWithDetail(errs.ErrNotSupported, "share", "detect", "unknown_domain", fmt.Sprintf("暂不支持识别分享域名 %s", host), nil)
}

func extractShareIDFromPath(p string) string {
	segs := strings.Split(strings.Trim(p, "/"), "/")
	for i := 0; i < len(segs); i++ {
		if (segs[i] == "s" || segs[i] == "t" || segs[i] == "web") && i+1 < len(segs) {
			return strings.TrimSpace(segs[i+1])
		}
	}
	if len(segs) > 0 && segs[len(segs)-1] != "" {
		return segs[len(segs)-1]
	}
	return ""
}

// FormatExportCommands 将解析到的下载源格式化为纯直链、curl 与 aria2c 命令（设计方案 §21.3）。
func FormatExportCommands(fileName string, lk *driver.ResolvedLink) ExportBundle {
	safeName := sanitizeShellFilename(fileName)
	if lk == nil || lk.URL == "" {
		return ExportBundle{FileName: safeName}
	}

	var curlHeaders []string
	var ariaHeaders []string
	hasAuth := false

	for k, vals := range lk.Header {
		lkLower := strings.ToLower(k)
		if lkLower == "cookie" || lkLower == "authorization" {
			hasAuth = true
		}
		val := strings.Join(vals, "; ")
		headerLine := fmt.Sprintf("%s: %s", k, val)
		curlHeaders = append(curlHeaders, fmt.Sprintf("-H %s", shellSingleQuote(headerLine)))
		ariaHeaders = append(ariaHeaders, fmt.Sprintf("--header=%s", shellSingleQuote(headerLine)))
	}

	curlParts := []string{"curl -L -C -"}
	curlParts = append(curlParts, curlHeaders...)
	curlParts = append(curlParts, "-o", shellSingleQuote(safeName), shellSingleQuote(lk.URL))

	ariaParts := []string{"aria2c -c -x 8 -s 8"}
	ariaParts = append(ariaParts, ariaHeaders...)
	ariaParts = append(ariaParts, "--out="+shellSingleQuote(safeName), shellSingleQuote(lk.URL))

	return ExportBundle{
		URL:                lk.URL,
		FileName:           safeName,
		CurlCommand:        strings.Join(curlParts, " "),
		Aria2cCommand:      strings.Join(ariaParts, " "),
		ContainsAuthHeader: hasAuth,
	}
}

func sanitizeShellFilename(name string) string {
	clean := strings.TrimSpace(stdpath.Base(strings.ReplaceAll(name, "\\", "/")))
	if clean == "" || clean == "." || clean == "/" {
		return "download.bin"
	}
	return clean
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

// ShareFSDriver 将夸克/UC 分享链接包装为受 core/guard 保护的只读 driver.FSDriver，供 VFS 临时挂载。
type ShareFSDriver struct {
	accountID   string
	provider    string
	shareID     string
	passcode    string
	client      *QuarkUCShareClient
	cookieFn    func(ctx context.Context) (string, error)
	optInGateFn func(ctx context.Context) bool
	runner      *guard.Runner

	mu        sync.Mutex
	stoken    string
	nodeCache map[string]ShareNode   // cleanRelPath -> ShareNode
	dirLoaded map[string][]ShareNode // cleanDirPath -> children
}

// ShareFSConfig 定义构造只读分享挂载驱动的参数。
type ShareFSConfig struct {
	AccountID   string
	Provider    string
	ShareID     string
	Passcode    string
	InitialSTok string
	Client      *QuarkUCShareClient
	CookieFn    func(ctx context.Context) (string, error)
	OptInGateFn func(ctx context.Context) bool
}

// NewShareFSDriver 创建受 core/guard 熔断与超时保护的临时只读分享挂载驱动。
func NewShareFSDriver(cfg ShareFSConfig) (*ShareFSDriver, error) {
	if cfg.Client == nil {
		cfg.Client = NewQuarkUCShareClient(Endpoints{})
	}
	if cfg.CookieFn == nil {
		return nil, errors.New("share: CookieFn 不能为空")
	}
	if cfg.OptInGateFn == nil {
		cfg.OptInGateFn = func(context.Context) bool { return false }
	}
	drv := &ShareFSDriver{
		accountID:   cfg.AccountID,
		provider:    cfg.Provider,
		shareID:     cfg.ShareID,
		passcode:    cfg.Passcode,
		stoken:      cfg.InitialSTok,
		client:      cfg.Client,
		cookieFn:    cfg.CookieFn,
		optInGateFn: cfg.OptInGateFn,
		runner: guard.NewRunner(guard.Config{
			AccountID:  cfg.AccountID,
			DriverName: cfg.Provider + "Share",
		}),
		nodeCache: map[string]ShareNode{
			"/": {FID: "0", Name: "/", IsDir: true, ModTime: time.Now()},
		},
		dirLoaded: make(map[string][]ShareNode),
	}
	return drv, nil
}

func (d *ShareFSDriver) AccountID() string  { return d.accountID }
func (d *ShareFSDriver) DriverName() string { return d.provider + "Share" }
func (d *ShareFSDriver) Close(_ context.Context) error {
	return nil
}

func (d *ShareFSDriver) Quota(_ context.Context) (driver.QuotaInfo, error) {
	return driver.QuotaInfo{}, nil
}

func (d *ShareFSDriver) ensureSTokenUnlocked(ctx context.Context) (string, error) {
	d.mu.Lock()
	tok := d.stoken
	d.mu.Unlock()
	if tok != "" {
		return tok, nil
	}
	newTok, _, _, err := d.client.ExchangeSToken(ctx, d.provider, d.shareID, d.passcode)
	if err != nil {
		return "", err
	}
	d.mu.Lock()
	d.stoken = newTok
	d.mu.Unlock()
	return newTok, nil
}

func (d *ShareFSDriver) resolveNodeUnlocked(ctx context.Context, cleanPath string) (ShareNode, error) {
	if cleanPath == "/" {
		return ShareNode{FID: "0", Name: "/", IsDir: true}, nil
	}
	d.mu.Lock()
	if n, ok := d.nodeCache[cleanPath]; ok {
		d.mu.Unlock()
		return n, nil
	}
	d.mu.Unlock()

	segs := strings.Split(strings.TrimPrefix(cleanPath, "/"), "/")
	curDir := "/"
	for _, seg := range segs {
		if _, err := d.listDirUnlocked(ctx, curDir); err != nil {
			return ShareNode{}, err
		}
		nextPath := stdpath.Join(curDir, seg)
		d.mu.Lock()
		child, ok := d.nodeCache[nextPath]
		d.mu.Unlock()
		if !ok {
			return ShareNode{}, errs.Wrap(errs.ErrNotFound, d.DriverName(), "stat", nil)
		}
		curDir = nextPath
		if nextPath == cleanPath {
			return child, nil
		}
	}
	return ShareNode{}, errs.Wrap(errs.ErrNotFound, d.DriverName(), "stat", nil)
}

func (d *ShareFSDriver) listDirUnlocked(ctx context.Context, cleanDir string) ([]ShareNode, error) {
	parent, err := d.resolveNodeUnlocked(ctx, cleanDir)
	if err != nil {
		return nil, err
	}
	if !parent.IsDir {
		return nil, errs.Wrap(errs.ErrNotDir, d.DriverName(), "list", nil)
	}

	cookieStr, err := d.cookieFn(ctx)
	if err != nil {
		return nil, err
	}
	stok, err := d.ensureSTokenUnlocked(ctx)
	if err != nil {
		return nil, err
	}

	nodes, err := d.client.ListDir(ctx, d.provider, cookieStr, d.shareID, stok, parent.FID)
	if err != nil {
		return nil, err
	}

	d.mu.Lock()
	d.dirLoaded[cleanDir] = nodes
	for _, n := range nodes {
		childPath := stdpath.Join(cleanDir, n.Name)
		d.nodeCache[childPath] = n
	}
	d.mu.Unlock()
	return nodes, nil
}

func (d *ShareFSDriver) List(ctx context.Context, dirPath string) ([]driver.Entry, error) {
	cleanDir := cleanShareRelPath(dirPath)
	var out []driver.Entry
	err := d.runner.DoMeta(ctx, "list", cleanDir, func(callCtx context.Context) error {
		nodes, err := d.listDirUnlocked(callCtx, cleanDir)
		if err != nil {
			return err
		}
		out = make([]driver.Entry, 0, len(nodes))
		for _, n := range nodes {
			p := stdpath.Join(cleanDir, n.Name)
			out = append(out, driver.Entry{
				ID:      n.FID,
				Path:    p,
				Name:    n.Name,
				Size:    n.Size,
				ModTime: n.ModTime,
				IsDir:   n.IsDir,
			})
		}
		return nil
	})
	return out, err
}

func (d *ShareFSDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	cleanP := cleanShareRelPath(relPath)
	var ent driver.Entry
	err := d.runner.DoMeta(ctx, "stat", cleanP, func(callCtx context.Context) error {
		n, err := d.resolveNodeUnlocked(callCtx, cleanP)
		if err != nil {
			return err
		}
		ent = driver.Entry{
			ID:      n.FID,
			Path:    cleanP,
			Name:    n.Name,
			Size:    n.Size,
			ModTime: n.ModTime,
			IsDir:   n.IsDir,
		}
		return nil
	})
	return ent, err
}

func (d *ShareFSDriver) ResolveLink(ctx context.Context, relPath string, _ http.Header) (*driver.ResolvedLink, error) {
	cleanP := cleanShareRelPath(relPath)
	var lk *driver.ResolvedLink
	err := d.runner.DoMeta(ctx, "link", cleanP, func(callCtx context.Context) error {
		n, err := d.resolveNodeUnlocked(callCtx, cleanP)
		if err != nil {
			return err
		}
		if n.IsDir {
			return errs.Wrap(errs.ErrIsDir, d.DriverName(), "link", nil)
		}
		cookieStr, err := d.cookieFn(callCtx)
		if err != nil {
			return err
		}
		stok, err := d.ensureSTokenUnlocked(callCtx)
		if err != nil {
			return err
		}
		lk, err = d.client.ResolveDirectLink(callCtx, d.provider, cookieStr, d.shareID, stok, n, d.optInGateFn(callCtx))
		return err
	})
	return lk, err
}

func (d *ShareFSDriver) readOnlyErr(op string) error {
	return errs.WrapWithDetail(errs.ErrPermission, d.DriverName(), op, "share_read_only", "临时分享挂载为只读存储，禁止写入或删除操作", nil)
}

func (d *ShareFSDriver) MakeDir(_ context.Context, _, _ string) error { return d.readOnlyErr("mkdir") }
func (d *ShareFSDriver) Rename(_ context.Context, _, _ string) error  { return d.readOnlyErr("rename") }
func (d *ShareFSDriver) Move(_ context.Context, _, _ string) error    { return d.readOnlyErr("move") }
func (d *ShareFSDriver) Remove(_ context.Context, _ string) error     { return d.readOnlyErr("remove") }
func (d *ShareFSDriver) Put(_ context.Context, _, _ string, _ io.Reader, _ int64, _ time.Time) error {
	return d.readOnlyErr("put")
}

func cleanShareRelPath(p string) string {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if s == "" || s == "/" {
		return "/"
	}
	return stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
}
