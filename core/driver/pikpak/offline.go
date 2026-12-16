package pikpak

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	stdpath "path"
	"strconv"
	"strings"
	"sync"
	"time"

	openlistpikpak "github.com/OpenListTeam/OpenList/v4/drivers/pikpak"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

const (
	defaultDriveAPIBase = "https://api-drive.mypikpak.net"
	defaultUserAPIBase  = "https://user.mypikpak.net"
	maxOfflineListPages = 20
	maxOfflineRespBytes = 4 << 20
)

// OfflineConfig 配置 PikPak 原生离线下载受控客户端。
type OfflineConfig struct {
	AccountID         string
	RawAdditionJSON   string
	HTTPClient        *http.Client
	Route             driver.AccountRoute
	DriveAPIBase      string
	UserAPIBase       string
	OnPersistAddition func(ctx context.Context, updatedJSON string) error
	ResolveParentID   func(ctx context.Context, targetDir string) (string, error)
}

type platformClientMeta struct {
	clientID      string
	clientSecret  string
	clientVersion string
	packageName   string
	sdkVersion    string
	userAgent     string
}

// OfflineClient 通过自有受控 HTTP 请求实现 PikPak 云端离线下载（不修改 third_party/openlist）。
type OfflineClient struct {
	accountID         string
	httpCli           *http.Client
	route             driver.AccountRoute
	driveAPIBase      string
	userAPIBase       string
	onPersistAddition func(ctx context.Context, updatedJSON string) error
	resolveParentID   func(ctx context.Context, targetDir string) (string, error)
	meta              platformClientMeta

	mu           sync.Mutex
	rawMap       map[string]any
	username     string
	rootFolderID string
	deviceID     string
	accessToken  string
	refreshToken string
	captchaTok   string
	userID       string
}

var _ driver.OfflineDownloader = (*OfflineClient)(nil)

// NewOfflineClient 解析 PikPak 账号凭据并构建受控离线下载客户端。
func NewOfflineClient(cfg OfflineConfig) (*OfflineClient, error) {
	if strings.TrimSpace(cfg.RawAdditionJSON) == "" {
		return nil, errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "offline_init", "missing_credentials", "缺少 PikPak 登录凭据", nil)
	}
	rawMap := make(map[string]any)
	if err := json.Unmarshal([]byte(cfg.RawAdditionJSON), &rawMap); err != nil {
		return nil, errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "offline_init", "invalid_json", "PikPak 凭据 JSON 格式非法", err)
	}

	user, _ := rawMap["username"].(string)
	loginPwd, _ := rawMap["password"].(string)
	rt, _ := rawMap["refresh_token"].(string)
	at, _ := rawMap["access_token"].(string)
	capTok, _ := rawMap["captcha_token"].(string)
	devID, _ := rawMap["device_id"].(string)
	rootID, _ := rawMap["root_folder_id"].(string)
	plat, _ := rawMap["platform"].(string)

	user = strings.TrimSpace(user)
	rt = strings.TrimSpace(rt)
	at = strings.TrimSpace(at)
	capTok = strings.TrimSpace(capTok)
	devID = strings.TrimSpace(devID)
	rootID = strings.TrimSpace(rootID)

	if rt == "" && at == "" {
		return nil, errs.WrapWithDetail(
			errs.ErrNeedRelogin,
			DriverName,
			"offline_init",
			"pikpak_missing_refresh_token",
			"PikPak 原生离线下载需要有效的 refresh_token 会话，请先重新验证或连接账号",
			nil,
		)
	}

	if devID == "" {
		sum := md5.Sum([]byte(strings.TrimSpace(cfg.AccountID) + ":" + user + ":" + strings.TrimSpace(loginPwd)))
		devID = hex.EncodeToString(sum[:])
	}

	meta := resolvePlatformClientMeta(plat, devID)
	cli := cfg.HTTPClient
	if cli == nil {
		cli = &http.Client{Timeout: 30 * time.Second}
	}
	driveBase := strings.TrimRight(strings.TrimSpace(cfg.DriveAPIBase), "/")
	if driveBase == "" {
		driveBase = defaultDriveAPIBase
	}
	userBase := strings.TrimRight(strings.TrimSpace(cfg.UserAPIBase), "/")
	if userBase == "" {
		userBase = defaultUserAPIBase
	}
	route := cfg.Route
	if route.DriverName == "" {
		route.DriverName = DriverName
	}
	if route.AccountID == "" {
		route.AccountID = cfg.AccountID
	}

	return &OfflineClient{
		accountID:         strings.TrimSpace(cfg.AccountID),
		httpCli:           cli,
		route:             route,
		driveAPIBase:      driveBase,
		userAPIBase:       userBase,
		onPersistAddition: cfg.OnPersistAddition,
		resolveParentID:   cfg.ResolveParentID,
		meta:              meta,
		rawMap:            rawMap,
		username:          user,
		rootFolderID:      rootID,
		deviceID:          devID,
		accessToken:       at,
		refreshToken:      rt,
		captchaTok:        capTok,
	}, nil
}

func resolvePlatformClientMeta(plat, deviceID string) platformClientMeta {
	switch strings.ToLower(strings.TrimSpace(plat)) {
	case "web":
		return platformClientMeta{
			clientID:      openlistpikpak.WebClientID,
			clientSecret:  openlistpikpak.WebClientSecret,
			clientVersion: openlistpikpak.WebClientVersion,
			packageName:   openlistpikpak.WebPackageName,
			sdkVersion:    openlistpikpak.WebSdkVersion,
			userAgent:     "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/117.0.0.0 Safari/537.36",
		}
	case "pc":
		return platformClientMeta{
			clientID:      openlistpikpak.PCClientID,
			clientSecret:  openlistpikpak.PCClientSecret,
			clientVersion: openlistpikpak.PCClientVersion,
			packageName:   openlistpikpak.PCPackageName,
			sdkVersion:    openlistpikpak.PCSdkVersion,
			userAgent:     "MainWindow Mozilla/5.0 (Windows NT 10.0; WOW64) AppleWebKit/537.36 (KHTML, like Gecko) PikPak/2.6.11.4955 Chrome/100.0.4896.160 Electron/18.3.15 Safari/537.36",
		}
	default:
		ua := openlistpikpak.BuildCustomUserAgent(
			deviceID,
			openlistpikpak.AndroidClientID,
			openlistpikpak.AndroidPackageName,
			openlistpikpak.AndroidSdkVersion,
			openlistpikpak.AndroidClientVersion,
			openlistpikpak.AndroidPackageName,
			"",
		)
		return platformClientMeta{
			clientID:      openlistpikpak.AndroidClientID,
			clientSecret:  openlistpikpak.AndroidClientSecret,
			clientVersion: openlistpikpak.AndroidClientVersion,
			packageName:   openlistpikpak.AndroidPackageName,
			sdkVersion:    openlistpikpak.AndroidSdkVersion,
			userAgent:     ua,
		}
	}
}

// ValidateOfflineURL 校验离线下载源链接，仅允许 HTTP / HTTPS / Magnet / ED2K 协议。
func ValidateOfflineURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "offline_validate", "empty_url", "下载链接不能为空", nil)
	}
	if strings.ContainsAny(trimmed, "\r\n\x00") {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "offline_validate", "invalid_url_chars", "下载链接包含非法换行或空字符", nil)
	}
	lower := strings.ToLower(trimmed)
	switch {
	case strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "https://"):
		u, err := url.Parse(trimmed)
		if err != nil || strings.TrimSpace(u.Host) == "" {
			return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "offline_validate", "invalid_http_url", "HTTP(S) 下载链接缺少有效主机地址", err)
		}
		return trimmed, nil
	case strings.HasPrefix(lower, "magnet:?"):
		if len(trimmed) <= len("magnet:?") {
			return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "offline_validate", "invalid_magnet_url", "Magnet 磁力链接内容不完整", nil)
		}
		return trimmed, nil
	case strings.HasPrefix(lower, "ed2k://"):
		if len(trimmed) <= len("ed2k://") {
			return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "offline_validate", "invalid_ed2k_url", "ED2K 链接内容不完整", nil)
		}
		return trimmed, nil
	default:
		return "", errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "offline_validate", "unsupported_scheme", "离线下载仅支持 HTTP、HTTPS、Magnet 与 ED2K 链接", nil)
	}
}

// SubmitOfflineTask 向 PikPak 提交云端离线下载任务（URL / Magnet / ED2K）。
func (c *OfflineClient) SubmitOfflineTask(ctx context.Context, parentDir, rawURL, name string) (driver.OfflineJob, error) {
	cleanURL, err := ValidateOfflineURL(rawURL)
	if err != nil {
		return driver.OfflineJob{}, err
	}

	parentID := c.rootFolderID
	cleanDir := strings.TrimSpace(parentDir)
	if cleanDir != "" && cleanDir != "/" && cleanDir != "." {
		cleanDir = stdpath.Clean("/" + strings.TrimPrefix(cleanDir, "/"))
		if cleanDir != "/" && c.resolveParentID != nil {
			resolvedID, rErr := c.resolveParentID(ctx, cleanDir)
			if rErr != nil {
				return driver.OfflineJob{}, rErr
			}
			if strings.TrimSpace(resolvedID) != "" {
				parentID = strings.TrimSpace(resolvedID)
			}
		}
	}

	reqBody := map[string]any{
		"kind":        "drive#file",
		"name":        strings.TrimSpace(name),
		"upload_type": "UPLOAD_TYPE_URL",
		"url": map[string]any{
			"url": cleanURL,
		},
		"parent_id":   parentID,
		"folder_type": "",
	}

	var resp openlistpikpak.OfflineDownloadResp
	if err := c.doAuthedJSON(ctx, "offline_submit", http.MethodPost, c.driveAPIBase+"/drive/v1/files", reqBody, &resp); err != nil {
		return driver.OfflineJob{}, err
	}

	job := mapPikPakTaskToJob(resp.Task)
	if job.SourceURL == "" {
		job.SourceURL = cleanURL
	}
	if job.Name == "" {
		job.Name = strings.TrimSpace(name)
	}
	return job, nil
}

// ListOfflineTasks 查询 PikPak 云端离线任务列表与实时进度。
func (c *OfflineClient) ListOfflineTasks(ctx context.Context, cursor string) ([]driver.OfflineJob, error) {
	phases := "PHASE_TYPE_RUNNING,PHASE_TYPE_ERROR,PHASE_TYPE_COMPLETE,PHASE_TYPE_PENDING"
	filtersJSON, err := json.Marshal(map[string]any{
		"phase": map[string]string{"in": phases},
	})
	if err != nil {
		return nil, err
	}

	out := make([]driver.OfflineJob, 0)
	pageToken := strings.TrimSpace(cursor)
	seenTokens := make(map[string]bool)

	for page := 0; page < maxOfflineListPages; page++ {
		u, parseErr := url.Parse(c.driveAPIBase + "/drive/v1/tasks")
		if parseErr != nil {
			return nil, parseErr
		}
		q := u.Query()
		q.Set("type", "offline")
		q.Set("thumbnail_size", "SIZE_SMALL")
		q.Set("limit", "100")
		q.Set("with", "reference_resource")
		q.Set("filters", string(filtersJSON))
		if pageToken != "" {
			q.Set("page_token", pageToken)
		}
		u.RawQuery = q.Encode()

		var resp openlistpikpak.OfflineListResp
		if err := c.doAuthedJSON(ctx, "offline_list", http.MethodGet, u.String(), nil, &resp); err != nil {
			return nil, err
		}
		for _, t := range resp.Tasks {
			out = append(out, mapPikPakTaskToJob(t))
		}
		nextTok := strings.TrimSpace(resp.NextPageToken)
		if nextTok == "" || seenTokens[nextTok] {
			break
		}
		seenTokens[nextTok] = true
		pageToken = nextTok
	}
	return out, nil
}

// CancelOfflineTask 在 PikPak 云端取消/移除指定的离线下载任务（不删除已完成的云端文件）。
func (c *OfflineClient) CancelOfflineTask(ctx context.Context, remoteTaskID string) error {
	taskID := strings.TrimSpace(remoteTaskID)
	if taskID == "" {
		return errs.WrapWithDetail(errs.ErrNotFound, DriverName, "offline_cancel", "empty_task_id", "缺少远端离线任务 ID", nil)
	}
	u, err := url.Parse(c.driveAPIBase + "/drive/v1/tasks")
	if err != nil {
		return err
	}
	q := u.Query()
	q.Set("task_ids", taskID)
	q.Set("delete_files", "false")
	u.RawQuery = q.Encode()

	return c.doAuthedJSON(ctx, "offline_cancel", http.MethodDelete, u.String(), nil, nil)
}

func (c *OfflineClient) doAuthedJSON(ctx context.Context, op, method, targetURL string, body any, out any) error {
	c.mu.Lock()
	hasAccess := c.accessToken != ""
	c.mu.Unlock()

	if !hasAccess {
		if err := c.refreshAccessToken(ctx); err != nil {
			return err
		}
	}

	var bodyBytes []byte
	if body != nil {
		var mErr error
		bodyBytes, mErr = json.Marshal(body)
		if mErr != nil {
			return errs.Wrap(errs.ErrNetwork, DriverName, op, mErr)
		}
	}

	for attempt := 0; attempt < 2; attempt++ {
		c.mu.Lock()
		at := c.accessToken
		devID := c.deviceID
		capTok := c.captchaTok
		userID := c.userID
		c.mu.Unlock()

		var bodyReader io.Reader
		if len(bodyBytes) > 0 {
			bodyReader = bytes.NewReader(bodyBytes)
		}

		reqCtx := driver.WithAccountRoute(ctx, c.route)
		req, err := http.NewRequestWithContext(reqCtx, method, targetURL, bodyReader)
		if err != nil {
			return errs.Wrap(errs.ErrNetwork, DriverName, op, err)
		}
		if len(bodyBytes) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("User-Agent", c.userAgentFor(devID, userID))
		req.Header.Set("X-Device-ID", devID)
		if capTok != "" {
			req.Header.Set("X-Captcha-Token", capTok)
		}
		if at != "" {
			req.Header.Set("Authorization", "Bearer "+at)
		}

		resp, err := c.httpCli.Do(req)
		if err != nil {
			return toRockErr(op, err)
		}
		respBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, maxOfflineRespBytes))
		_ = resp.Body.Close()
		if readErr != nil {
			return toRockErr(op, readErr)
		}

		var apiErr openlistpikpak.ErrResp
		_ = json.Unmarshal(respBytes, &apiErr)

		// 令牌过期（HTTP 401 或 error_code 16 / 4121 / 4122）时刷新并重试一次
		tokenExpired := resp.StatusCode == http.StatusUnauthorized ||
			apiErr.ErrorCode == 16 || apiErr.ErrorCode == 4121 || apiErr.ErrorCode == 4122
		if tokenExpired && attempt == 0 {
			if rErr := c.refreshAccessToken(ctx); rErr != nil {
				return rErr
			}
			continue
		}

		if apiErr.IsError() {
			return mapPikPakAPIError(op, resp.StatusCode, apiErr)
		}
		if resp.StatusCode >= 400 {
			return mapPikPakHTTPStatus(op, resp.StatusCode, string(respBytes))
		}
		if out != nil && len(bytes.TrimSpace(respBytes)) > 0 {
			if uErr := json.Unmarshal(respBytes, out); uErr != nil {
				return errs.Wrap(errs.ErrNetwork, DriverName, op, uErr)
			}
		}
		return nil
	}
	return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, op, "pikpak_auth_failed", "PikPak 授权令牌已过期且重试失败", nil)
}

func (c *OfflineClient) userAgentFor(devID, userID string) string {
	if c.meta.clientID == openlistpikpak.AndroidClientID && userID != "" {
		return openlistpikpak.BuildCustomUserAgent(
			devID,
			openlistpikpak.AndroidClientID,
			openlistpikpak.AndroidPackageName,
			openlistpikpak.AndroidSdkVersion,
			openlistpikpak.AndroidClientVersion,
			openlistpikpak.AndroidPackageName,
			userID,
		)
	}
	return c.meta.userAgent
}

func (c *OfflineClient) refreshAccessToken(ctx context.Context) error {
	c.mu.Lock()
	rt := c.refreshToken
	c.mu.Unlock()

	if rt == "" {
		return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "offline_refresh", "pikpak_missing_refresh_token", "缺少 refresh_token，请重新连接 PikPak 账号", nil)
	}

	u, err := url.Parse(c.userAPIBase + "/v1/auth/token")
	if err != nil {
		return err
	}
	q := u.Query()
	q.Set("client_id", c.meta.clientID)
	u.RawQuery = q.Encode()

	payload := map[string]string{
		"client_id":     c.meta.clientID,
		"client_secret": c.meta.clientSecret,
		"grant_type":    "refresh_token",
		"refresh_token": rt,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	reqCtx := driver.WithAccountRoute(ctx, c.route)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, u.String(), bytes.NewReader(bodyBytes))
	if err != nil {
		return errs.Wrap(errs.ErrNetwork, DriverName, "offline_refresh", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "")

	resp, err := c.httpCli.Do(req)
	if err != nil {
		return toRockErr("offline_refresh", err)
	}
	respBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, maxOfflineRespBytes))
	_ = resp.Body.Close()
	if readErr != nil {
		return toRockErr("offline_refresh", readErr)
	}

	var apiErr openlistpikpak.ErrResp
	_ = json.Unmarshal(respBytes, &apiErr)
	if apiErr.IsError() {
		if apiErr.ErrorCode == 4126 {
			return toRockErr("offline_refresh", errors.New("invalid_grant: "+apiErr.Error()))
		}
		return mapPikPakAPIError("offline_refresh", resp.StatusCode, apiErr)
	}
	if resp.StatusCode >= 400 {
		return mapPikPakHTTPStatus("offline_refresh", resp.StatusCode, string(respBytes))
	}

	var authResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		Sub          string `json:"sub"`
	}
	if err := json.Unmarshal(respBytes, &authResp); err != nil {
		return errs.Wrap(errs.ErrNetwork, DriverName, "offline_refresh", err)
	}
	newAT := strings.TrimSpace(authResp.AccessToken)
	newRT := strings.TrimSpace(authResp.RefreshToken)
	if newAT == "" {
		return errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "offline_refresh", "empty_access_token", "PikPak 刷新令牌未返回有效 access_token", nil)
	}

	var updatedAdditionJSON string
	c.mu.Lock()
	c.accessToken = newAT
	if strings.TrimSpace(authResp.Sub) != "" {
		c.userID = strings.TrimSpace(authResp.Sub)
	}
	if newRT != "" && newRT != c.refreshToken {
		c.refreshToken = newRT
		c.rawMap["refresh_token"] = newRT
		c.rawMap["device_id"] = c.deviceID
		if b, mErr := json.Marshal(c.rawMap); mErr == nil {
			updatedAdditionJSON = string(b)
		}
	}
	c.mu.Unlock()

	if updatedAdditionJSON != "" && c.onPersistAddition != nil {
		if pErr := c.onPersistAddition(ctx, updatedAdditionJSON); pErr != nil {
			return pErr
		}
	}
	return nil
}

func mapPikPakAPIError(op string, statusCode int, apiErr openlistpikpak.ErrResp) error {
	raw := apiErr.Error()
	lower := strings.ToLower(raw)
	switch {
	case apiErr.ErrorCode == 9 || strings.Contains(lower, "captcha") || strings.Contains(lower, "verification"):
		return toRockErr(op, errors.New("captcha verification required: "+raw))
	case apiErr.ErrorCode == 10 || statusCode == http.StatusTooManyRequests || strings.Contains(lower, "too_many_requests"):
		return toRockErr(op, errors.New("too_many_requests 429: "+raw))
	case strings.Contains(lower, "file_space_not_enough") || strings.Contains(lower, "quota"):
		return toRockErr(op, errors.New("file_space_not_enough: "+raw))
	case statusCode == http.StatusNotFound || strings.Contains(lower, "not_found") || strings.Contains(lower, "not found"):
		return toRockErr(op, errors.New("not_found 404: "+raw))
	case statusCode == http.StatusUnauthorized || apiErr.ErrorCode == 16 || apiErr.ErrorCode == 4121 || apiErr.ErrorCode == 4122 || apiErr.ErrorCode == 4126:
		return toRockErr(op, errors.New("unauthorized invalid_grant: "+raw))
	default:
		return toRockErr(op, errors.New(raw))
	}
}

func mapPikPakHTTPStatus(op string, statusCode int, body string) error {
	switch statusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return toRockErr(op, fmt.Errorf("unauthorized %d: %s", statusCode, strings.TrimSpace(body)))
	case http.StatusNotFound:
		return toRockErr(op, fmt.Errorf("not found %d: %s", statusCode, strings.TrimSpace(body)))
	case http.StatusTooManyRequests:
		return toRockErr(op, fmt.Errorf("too_many_requests %d: %s", statusCode, strings.TrimSpace(body)))
	default:
		return toRockErr(op, fmt.Errorf("http %d: %s", statusCode, strings.TrimSpace(body)))
	}
}

func mapPikPakTaskToJob(t openlistpikpak.OfflineTask) driver.OfflineJob {
	name := strings.TrimSpace(t.Name)
	if name == "" {
		name = strings.TrimSpace(t.FileName)
	}
	if name == "" {
		name = strings.TrimSpace(t.ReferenceResource.Name)
	}
	status := mapPikPakPhase(t.Phase)
	pct := int(t.Progress)
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	if status == "done" {
		pct = 100
	}
	sizeBytes, _ := strconv.ParseInt(strings.TrimSpace(t.FileSize), 10, 64)
	if sizeBytes <= 0 && strings.TrimSpace(t.ReferenceResource.Size) != "" {
		sizeBytes, _ = strconv.ParseInt(strings.TrimSpace(t.ReferenceResource.Size), 10, 64)
	}
	if sizeBytes <= 0 && t.StatusSize > 0 {
		sizeBytes = t.StatusSize
	}
	var created time.Time
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, strings.TrimSpace(t.CreatedTime)); err == nil {
			created = parsed
			break
		}
	}
	return driver.OfflineJob{
		RemoteID:    strings.TrimSpace(t.ID),
		Name:        name,
		SourceURL:   strings.TrimSpace(t.Params.URL),
		Status:      status,
		ProgressPct: pct,
		TotalBytes:  sizeBytes,
		ErrMsg:      strings.TrimSpace(t.Message),
		CreatedAt:   created,
	}
}

func mapPikPakPhase(phase string) string {
	switch strings.ToUpper(strings.TrimSpace(phase)) {
	case "PHASE_TYPE_COMPLETE":
		return "done"
	case "PHASE_TYPE_RUNNING":
		return "running"
	case "PHASE_TYPE_ERROR":
		return "failed"
	case "PHASE_TYPE_PENDING", "":
		return "queued"
	default:
		return "running"
	}
}
