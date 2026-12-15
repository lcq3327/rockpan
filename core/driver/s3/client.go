package s3

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	stdpath "path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
)

const (
	emptySHA256Hex     = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	unsignedPayloadTag = "UNSIGNED-PAYLOAD"
	defaultPlaceholder = ".openlist"
	maxS3ListPages     = 200
)

type s3AdditionConfig struct {
	Bucket            string `json:"bucket"`
	Endpoint          string `json:"endpoint"`
	Region            string `json:"region"`
	AccessKeyID       string `json:"access_key_id"`
	SecretAccessKey   string `json:"secret_access_key"`
	SessionToken      string `json:"session_token"`
	CustomHost        string `json:"custom_host"`
	ForcePathStyle    bool   `json:"force_path_style"`
	ListObjectVersion string `json:"list_object_version"`
	RootFolderPath    string `json:"root_folder_path"`
}

type s3Driver struct {
	accountID string
	cfg       s3AdditionConfig
	epURL     *url.URL
	pathStyle bool
	httpCli   *http.Client
	runner    *guard.Runner

	routeMu sync.RWMutex
	route   driver.AccountRoute
}

func instantiateS3Driver(_ context.Context, deps driver.CustomDriverDeps) (driver.FSDriver, bool, error) {
	var cfg s3AdditionConfig
	if err := json.Unmarshal([]byte(deps.SanitizedAdditionJSON), &cfg); err != nil {
		return nil, true, errs.WrapWithDetail(errs.ErrNeedRelogin, DriverName, "init", "invalid_json", "解析 S3 配置失败", err)
	}
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || u.Host == "" {
		return nil, true, errs.WrapWithDetail(errs.ErrNotSupported, DriverName, "init", "invalid_endpoint", "S3 端点 URL 非法", err)
	}
	cli := deps.HTTPClient
	if cli == nil {
		cli = http.DefaultClient
	}
	runner := deps.Runner
	if runner == nil {
		runner = guard.NewRunner(guard.Config{
			AccountID:  deps.Account.ID,
			DriverName: DriverName,
		})
	}
	hostOnly := strings.Trim(u.Hostname(), "[]")
	forcePath := cfg.ForcePathStyle || strings.EqualFold(hostOnly, "localhost")
	if !forcePath {
		if _, ipErr := netip.ParseAddr(hostOnly); ipErr == nil {
			forcePath = true
		}
	}
	return &s3Driver{
		accountID: deps.Account.ID,
		cfg:       cfg,
		epURL:     u,
		pathStyle: forcePath,
		httpCli:   cli,
		runner:    runner,
		route:     deps.Route,
	}, true, nil
}

func (d *s3Driver) AccountID() string  { return d.accountID }
func (d *s3Driver) DriverName() string { return DriverName }

func (d *s3Driver) Capabilities() driver.Capabilities {
	return driver.Capabilities{
		CanUpload:     true,
		CanMkdir:      true,
		CanCreateFile: true,
		CanRename:     true,
		CanMove:       true,
		CanNativeCopy: true,
		CanDelete:     true,
	}
}

func (d *s3Driver) UpdateAccountRoute(route driver.AccountRoute) {
	d.routeMu.Lock()
	d.route = route
	d.routeMu.Unlock()
}

func (d *s3Driver) currentRoute() driver.AccountRoute {
	d.routeMu.RLock()
	r := d.route
	d.routeMu.RUnlock()
	if r.DriverName == "" {
		r.DriverName = DriverName
	}
	if r.AccountID == "" {
		r.AccountID = d.accountID
	}
	return r
}

func (d *s3Driver) cleanRel(relPath string) string {
	s := strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/")
	if s == "" || s == "/" || s == "." {
		return "/"
	}
	return stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
}

func (d *s3Driver) keyForPath(relPath string, isDir bool) string {
	rootPrefix := strings.Trim(d.cfg.RootFolderPath, "/")
	clean := d.cleanRel(relPath)
	rel := strings.Trim(clean, "/")
	var combined string
	switch {
	case rootPrefix == "" && rel == "":
		combined = ""
	case rootPrefix == "":
		combined = rel
	case rel == "":
		combined = rootPrefix
	default:
		combined = rootPrefix + "/" + rel
	}
	if combined != "" && isDir {
		combined += "/"
	}
	return combined
}

func (d *s3Driver) dirPrefixFor(relDir string) string {
	return d.keyForPath(relDir, true)
}

func (d *s3Driver) endpointRequestURL(objectKey string, query url.Values) (string, string) {
	scheme := strings.ToLower(d.epURL.Scheme)
	host := d.epURL.Host
	basePath := strings.TrimRight(d.epURL.Path, "/")

	var uriPath string
	if d.pathStyle {
		uriPath = basePath + "/" + d.cfg.Bucket
		if objectKey != "" {
			uriPath += "/" + strings.TrimPrefix(objectKey, "/")
		} else {
			uriPath += "/"
		}
	} else {
		host = d.cfg.Bucket + "." + host
		uriPath = basePath + "/" + strings.TrimPrefix(objectKey, "/")
	}
	if uriPath == "" {
		uriPath = "/"
	}
	canonicalURI := encodeS3Path(uriPath)
	rawURL := scheme + "://" + host + canonicalURI
	if len(query) > 0 {
		rawURL += "?" + canonicalQueryString(query)
	}
	return rawURL, canonicalURI
}

func encodeS3URIParam(s string, keepSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') ||
			(c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') ||
			c == '_' || c == '-' || c == '~' || c == '.' ||
			(keepSlash && c == '/') {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func encodeS3Path(p string) string {
	if p == "" {
		return "/"
	}
	return encodeS3URIParam(p, true)
}

func canonicalQueryString(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		ek := encodeS3URIParam(k, false)
		for _, v := range vals {
			parts = append(parts, ek+"="+encodeS3URIParam(v, false))
		}
	}
	return strings.Join(parts, "&")
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(data))
	return mac.Sum(nil)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (d *s3Driver) signRequest(req *http.Request, canonicalURI string, query url.Values, payloadHash string, now time.Time) {
	if payloadHash == "" {
		payloadHash = emptySHA256Hex
	}
	utc := now.UTC()
	amzDate := utc.Format("20060102T150405Z")
	dateStamp := utc.Format("20060102")

	req.Header.Set("Host", req.URL.Host)
	req.Host = req.URL.Host
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)
	if d.cfg.SessionToken != "" {
		req.Header.Set("x-amz-security-token", d.cfg.SessionToken)
	}

	signedHeaderMap := map[string]string{
		"host":                 strings.TrimSpace(req.Host),
		"x-amz-content-sha256": payloadHash,
		"x-amz-date":           amzDate,
	}
	if d.cfg.SessionToken != "" {
		signedHeaderMap["x-amz-security-token"] = strings.TrimSpace(d.cfg.SessionToken)
	}
	if copySrc := strings.TrimSpace(req.Header.Get("x-amz-copy-source")); copySrc != "" {
		signedHeaderMap["x-amz-copy-source"] = copySrc
	}

	headerKeys := make([]string, 0, len(signedHeaderMap))
	for k := range signedHeaderMap {
		headerKeys = append(headerKeys, k)
	}
	sort.Strings(headerKeys)

	var canonicalHeaders strings.Builder
	for _, k := range headerKeys {
		canonicalHeaders.WriteString(k)
		canonicalHeaders.WriteByte(':')
		canonicalHeaders.WriteString(signedHeaderMap[k])
		canonicalHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(headerKeys, ";")

	canonicalReq := strings.Join([]string{
		req.Method,
		canonicalURI,
		canonicalQueryString(query),
		canonicalHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, d.cfg.Region)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		sha256Hex([]byte(canonicalReq)),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+d.cfg.SecretAccessKey), dateStamp)
	kRegion := hmacSHA256(kDate, d.cfg.Region)
	kService := hmacSHA256(kRegion, "s3")
	kSigning := hmacSHA256(kService, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	authVal := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		d.cfg.AccessKeyID, scope, signedHeaders, sig)
	req.Header.Set("Authorization", authVal)
}

type s3XMLError struct {
	Code    string `xml:"Code"`
	Message string `xml:"Message"`
}

func parseS3HTTPError(status int, body []byte) error {
	var xmlErr s3XMLError
	if len(body) > 0 && xml.Unmarshal(body, &xmlErr) == nil && (xmlErr.Code != "" || xmlErr.Message != "") {
		return fmt.Errorf("%s: %s (%d)", xmlErr.Code, xmlErr.Message, status)
	}
	trimmed := strings.TrimSpace(string(body))
	if len(trimmed) > 256 {
		trimmed = trimmed[:256]
	}
	if trimmed != "" {
		return fmt.Errorf("s3 status %d: %s", status, trimmed)
	}
	return fmt.Errorf("s3 status %d", status)
}

func (d *s3Driver) doMetaRequest(ctx context.Context, op, relPath, method, objectKey string, query url.Values, extraHeaders map[string]string) (*http.Response, []byte, error) {
	var resp *http.Response
	var respBody []byte
	err := d.runner.DoMeta(ctx, op, relPath, func(callCtx context.Context) error {
		rCtx := driver.WithAccountRoute(callCtx, d.currentRoute())
		rawURL, canonicalURI := d.endpointRequestURL(objectKey, query)
		req, err := http.NewRequestWithContext(rCtx, method, rawURL, nil)
		if err != nil {
			return toRockErr(op, err)
		}
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}
		d.signRequest(req, canonicalURI, query, emptySHA256Hex, time.Now())

		res, err := d.httpCli.Do(req)
		if err != nil {
			return toRockErr(op, err)
		}
		defer res.Body.Close()
		b, readErr := io.ReadAll(io.LimitReader(res.Body, 4*1024*1024))
		if readErr != nil {
			return toRockErr(op, readErr)
		}
		if res.StatusCode >= 400 {
			return toRockErr(op, parseS3HTTPError(res.StatusCode, b))
		}
		resp = res
		respBody = b
		return nil
	})
	return resp, respBody, err
}

type listBucketV2Result struct {
	IsTruncated           bool   `xml:"IsTruncated"`
	NextContinuationToken string `xml:"NextContinuationToken"`
	NextMarker            string `xml:"NextMarker"`
	Contents              []struct {
		Key          string `xml:"Key"`
		LastModified string `xml:"LastModified"`
		ETag         string `xml:"ETag"`
		Size         int64  `xml:"Size"`
	} `xml:"Contents"`
	CommonPrefixes []struct {
		Prefix string `xml:"Prefix"`
	} `xml:"CommonPrefixes"`
}

func parseS3Time(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.000Z",
		http.TimeFormat,
	} {
		if ts, err := time.Parse(layout, s); err == nil {
			return ts
		}
	}
	return time.Time{}
}

func (d *s3Driver) listPrefix(ctx context.Context, op, relPath, prefix string, recursive bool) ([]driver.Entry, error) {
	useV1 := d.cfg.ListObjectVersion == "v1"
	var marker string
	var contToken string
	var out []driver.Entry
	seen := make(map[string]bool)

	cleanRel := d.cleanRel(relPath)

	for page := 0; page < maxS3ListPages; page++ {
		q := url.Values{}
		if !recursive {
			q.Set("delimiter", "/")
		}
		if prefix != "" {
			q.Set("prefix", prefix)
		}
		if useV1 {
			if marker != "" {
				q.Set("marker", marker)
			}
		} else {
			q.Set("list-type", "2")
			if contToken != "" {
				q.Set("continuation-token", contToken)
			}
		}

		_, body, err := d.doMetaRequest(ctx, op, relPath, http.MethodGet, "", q, nil)
		if err != nil {
			return nil, err
		}

		var res listBucketV2Result
		if err := xml.Unmarshal(body, &res); err != nil {
			return nil, errs.Wrap(errs.ErrNetwork, DriverName, op, err)
		}

		for _, cp := range res.CommonPrefixes {
			trimmed := strings.TrimPrefix(strings.TrimSuffix(cp.Prefix, "/"), prefix)
			name := stdpath.Base(strings.Trim(trimmed, "/"))
			if name == "" || name == "." || name == ".." {
				continue
			}
			entPath := stdpath.Join(cleanRel, name)
			if seen["dir:"+entPath] {
				continue
			}
			seen["dir:"+entPath] = true
			out = append(out, driver.Entry{
				ID:    entPath,
				Path:  entPath,
				Name:  name,
				IsDir: true,
			})
		}

		var lastKey string
		for _, obj := range res.Contents {
			lastKey = obj.Key
			if obj.Key == prefix {
				continue
			}
			relPart := strings.TrimPrefix(obj.Key, prefix)
			if relPart == "" || strings.HasSuffix(obj.Key, "/") {
				continue
			}
			if !recursive && strings.Contains(relPart, "/") {
				continue
			}
			name := stdpath.Base(relPart)
			if name == defaultPlaceholder || name == "" || name == "." || name == ".." {
				continue
			}
			entPath := stdpath.Join(cleanRel, relPart)
			if seen["file:"+entPath] {
				continue
			}
			seen["file:"+entPath] = true
			out = append(out, driver.Entry{
				ID:      obj.Key,
				Path:    entPath,
				Name:    name,
				Size:    obj.Size,
				ModTime: parseS3Time(obj.LastModified),
				Hash:    normalizeS3ETag(obj.ETag),
			})
		}

		if !res.IsTruncated {
			break
		}
		if useV1 {
			next := res.NextMarker
			if next == "" {
				next = lastKey
			}
			if next == "" || next == marker {
				break
			}
			marker = next
		} else {
			if res.NextContinuationToken == "" || res.NextContinuationToken == contToken {
				break
			}
			contToken = res.NextContinuationToken
		}
	}
	return out, nil
}

func normalizeS3ETag(raw string) string {
	s := strings.Trim(strings.TrimSpace(raw), `"`)
	if s == "" || strings.Contains(s, "-") {
		return ""
	}
	if len(s) == 32 {
		return "md5:" + strings.ToLower(s)
	}
	return s
}

func (d *s3Driver) List(ctx context.Context, dirPath string) ([]driver.Entry, error) {
	prefix := d.dirPrefixFor(dirPath)
	return d.listPrefix(ctx, "list", dirPath, prefix, false)
}

func (d *s3Driver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	clean := d.cleanRel(relPath)
	if clean == "/" {
		return driver.Entry{
			ID:    "/",
			Path:  "/",
			Name:  "/",
			IsDir: true,
		}, nil
	}

	objKey := d.keyForPath(clean, false)
	res, _, headErr := d.doMetaRequest(ctx, "stat", clean, http.MethodHead, objKey, nil, nil)
	if headErr == nil {
		var sz int64
		if cl := res.Header.Get("Content-Length"); cl != "" {
			sz, _ = strconv.ParseInt(cl, 10, 64)
		}
		var mt time.Time
		if lm := res.Header.Get("Last-Modified"); lm != "" {
			mt = parseS3Time(lm)
		}
		return driver.Entry{
			ID:      objKey,
			Path:    clean,
			Name:    stdpath.Base(clean),
			Size:    sz,
			ModTime: mt,
			Hash:    normalizeS3ETag(res.Header.Get("ETag")),
		}, nil
	}

	dirPrefix := d.keyForPath(clean, true)
	q := url.Values{}
	q.Set("prefix", dirPrefix)
	q.Set("delimiter", "/")
	q.Set("max-keys", "1")
	if d.cfg.ListObjectVersion != "v1" {
		q.Set("list-type", "2")
	}
	_, body, listErr := d.doMetaRequest(ctx, "stat", clean, http.MethodGet, "", q, nil)
	if listErr == nil {
		var parsed listBucketV2Result
		if xml.Unmarshal(body, &parsed) == nil && (len(parsed.Contents) > 0 || len(parsed.CommonPrefixes) > 0) {
			return driver.Entry{
				ID:    dirPrefix,
				Path:  clean,
				Name:  stdpath.Base(clean),
				IsDir: true,
			}, nil
		}
	}
	return driver.Entry{}, errs.Wrap(errs.ErrNotFound, DriverName, "stat", headErr)
}

func (d *s3Driver) ResolveLink(ctx context.Context, relPath string, _ http.Header) (*driver.ResolvedLink, error) {
	ent, err := d.Stat(ctx, relPath)
	if err != nil {
		return nil, err
	}
	if ent.IsDir {
		return nil, errs.Wrap(errs.ErrIsDir, DriverName, "link", nil)
	}
	objKey := d.keyForPath(ent.Path, false)
	return &driver.ResolvedLink{
		Policy:        driver.LinkMustProxy,
		ContentLength: ent.Size,
		Header:        make(http.Header),
		OpenRange: func(streamCtx context.Context, start, length int64) (io.ReadCloser, error) {
			rCtx := driver.WithAccountRoute(streamCtx, d.currentRoute())
			rawURL, canonicalURI := d.endpointRequestURL(objKey, nil)
			req, reqErr := http.NewRequestWithContext(rCtx, http.MethodGet, rawURL, nil)
			if reqErr != nil {
				return nil, toRockErr("open_range", reqErr)
			}
			if start > 0 || length >= 0 {
				var rangeVal string
				if length >= 0 {
					rangeVal = fmt.Sprintf("bytes=%d-%d", start, start+length-1)
				} else {
					rangeVal = fmt.Sprintf("bytes=%d-", start)
				}
				req.Header.Set("Range", rangeVal)
			}
			d.signRequest(req, canonicalURI, nil, emptySHA256Hex, time.Now())
			resp, doErr := d.httpCli.Do(req)
			if doErr != nil {
				return nil, toRockErr("open_range", doErr)
			}
			if resp.StatusCode >= 400 {
				errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8*1024))
				_ = resp.Body.Close()
				return nil, toRockErr("open_range", parseS3HTTPError(resp.StatusCode, errBody))
			}
			return resp.Body, nil
		},
	}, nil
}

func (d *s3Driver) MakeDir(ctx context.Context, parentPath, name string) error {
	target := stdpath.Join(d.cleanRel(parentPath), name)
	markerKey := d.keyForPath(target, true)
	_, _, err := d.doMetaRequest(ctx, "mkdir", target, http.MethodPut, markerKey, nil, nil)
	return err
}

func (d *s3Driver) Put(ctx context.Context, dstDirPath, name string, r io.Reader, size int64, _ time.Time) error {
	target := stdpath.Join(d.cleanRel(dstDirPath), name)
	objKey := d.keyForPath(target, false)
	if r == nil || size == 0 {
		_, _, err := d.doMetaRequest(ctx, "put", target, http.MethodPut, objKey, nil, nil)
		return err
	}

	rawURL, canonicalURI := d.endpointRequestURL(objKey, nil)
	rCtx := driver.WithAccountRoute(ctx, d.currentRoute())
	req, err := http.NewRequestWithContext(rCtx, http.MethodPut, rawURL, r)
	if err != nil {
		return toRockErr("put", err)
	}
	if size > 0 {
		req.ContentLength = size
	}
	d.signRequest(req, canonicalURI, nil, unsignedPayloadTag, time.Now())

	res, err := d.httpCli.Do(req)
	if err != nil {
		return toRockErr("put", err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		errBody, _ := io.ReadAll(io.LimitReader(res.Body, 8*1024))
		return toRockErr("put", parseS3HTTPError(res.StatusCode, errBody))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4*1024))
	return nil
}

func (d *s3Driver) copyObjectKey(ctx context.Context, relPath, srcKey, dstKey string) error {
	copySource := "/" + d.cfg.Bucket + "/" + encodeS3Path(strings.TrimPrefix(srcKey, "/"))
	_, _, err := d.doMetaRequest(ctx, "copy", relPath, http.MethodPut, dstKey, nil, map[string]string{
		"x-amz-copy-source": copySource,
	})
	return err
}

func (d *s3Driver) listAllRawKeys(ctx context.Context, op, relPath, prefix string) ([]string, error) {
	useV1 := d.cfg.ListObjectVersion == "v1"
	var marker string
	var contToken string
	var keys []string

	for page := 0; page < maxS3ListPages; page++ {
		q := url.Values{}
		if prefix != "" {
			q.Set("prefix", prefix)
		}
		if useV1 {
			if marker != "" {
				q.Set("marker", marker)
			}
		} else {
			q.Set("list-type", "2")
			if contToken != "" {
				q.Set("continuation-token", contToken)
			}
		}

		_, body, err := d.doMetaRequest(ctx, op, relPath, http.MethodGet, "", q, nil)
		if err != nil {
			return nil, err
		}
		var res listBucketV2Result
		if err := xml.Unmarshal(body, &res); err != nil {
			return nil, errs.Wrap(errs.ErrNetwork, DriverName, op, err)
		}
		var lastKey string
		for _, obj := range res.Contents {
			lastKey = obj.Key
			keys = append(keys, obj.Key)
		}
		if !res.IsTruncated {
			break
		}
		if useV1 {
			next := res.NextMarker
			if next == "" {
				next = lastKey
			}
			if next == "" || next == marker {
				break
			}
			marker = next
		} else {
			if res.NextContinuationToken == "" || res.NextContinuationToken == contToken {
				break
			}
			contToken = res.NextContinuationToken
		}
	}
	return keys, nil
}

func (d *s3Driver) Copy(ctx context.Context, srcPath, dstDirPath string) error {
	cleanSrc := d.cleanRel(srcPath)
	cleanDstDir := d.cleanRel(dstDirPath)
	target := stdpath.Join(cleanDstDir, stdpath.Base(cleanSrc))
	return d.copyTree(ctx, "copy", cleanSrc, target, false)
}

func (d *s3Driver) copyTree(ctx context.Context, op, cleanSrc, cleanDst string, deleteAfter bool) error {
	ent, err := d.Stat(ctx, cleanSrc)
	if err != nil {
		return err
	}
	if !ent.IsDir {
		srcKey := d.keyForPath(cleanSrc, false)
		dstKey := d.keyForPath(cleanDst, false)
		if err := d.copyObjectKey(ctx, cleanDst, srcKey, dstKey); err != nil {
			return err
		}
		if deleteAfter {
			_, _, err = d.doMetaRequest(ctx, op, cleanSrc, http.MethodDelete, srcKey, nil, nil)
			return err
		}
		return nil
	}

	srcPrefix := d.keyForPath(cleanSrc, true)
	dstPrefix := d.keyForPath(cleanDst, true)
	keys, err := d.listAllRawKeys(ctx, op, cleanSrc, srcPrefix)
	if err != nil {
		return err
	}
	for _, k := range keys {
		suffix := strings.TrimPrefix(k, srcPrefix)
		dstKey := dstPrefix + suffix
		if err := d.copyObjectKey(ctx, cleanDst, k, dstKey); err != nil {
			return err
		}
	}
	if deleteAfter {
		for _, k := range keys {
			if _, _, err := d.doMetaRequest(ctx, op, cleanSrc, http.MethodDelete, k, nil, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *s3Driver) Rename(ctx context.Context, relPath, newName string) error {
	cleanSrc := d.cleanRel(relPath)
	cleanDst := stdpath.Join(stdpath.Dir(cleanSrc), newName)
	if cleanSrc == cleanDst {
		return nil
	}
	return d.copyTree(ctx, "rename", cleanSrc, cleanDst, true)
}

func (d *s3Driver) Move(ctx context.Context, srcPath, dstDirPath string) error {
	cleanSrc := d.cleanRel(srcPath)
	cleanDst := stdpath.Join(d.cleanRel(dstDirPath), stdpath.Base(cleanSrc))
	if cleanSrc == cleanDst {
		return nil
	}
	return d.copyTree(ctx, "move", cleanSrc, cleanDst, true)
}

func (d *s3Driver) Remove(ctx context.Context, relPath string) error {
	clean := d.cleanRel(relPath)
	if clean == "/" {
		return errs.Wrap(errs.ErrPermission, DriverName, "remove", nil)
	}
	ent, err := d.Stat(ctx, clean)
	if err != nil {
		return err
	}
	if !ent.IsDir {
		objKey := d.keyForPath(clean, false)
		_, _, err := d.doMetaRequest(ctx, "remove", clean, http.MethodDelete, objKey, nil, nil)
		return err
	}
	dirPrefix := d.keyForPath(clean, true)
	keys, err := d.listAllRawKeys(ctx, "remove", clean, dirPrefix)
	if err != nil {
		return err
	}
	for _, k := range keys {
		if _, _, err := d.doMetaRequest(ctx, "remove", clean, http.MethodDelete, k, nil, nil); err != nil {
			return err
		}
	}
	return nil
}

func (d *s3Driver) Quota(_ context.Context) (driver.QuotaInfo, error) {
	return driver.QuotaInfo{}, errs.Wrap(errs.ErrNotSupported, DriverName, "quota", nil)
}

func (d *s3Driver) Close(_ context.Context) error {
	return nil
}

// Compile-time interface assertions.
var (
	_ driver.FSDriver           = (*s3Driver)(nil)
	_ driver.Copier             = (*s3Driver)(nil)
	_ driver.RouteUpdater       = (*s3Driver)(nil)
	_ driver.CapabilityReporter = (*s3Driver)(nil)
	_ = bytes.NewReader
)
