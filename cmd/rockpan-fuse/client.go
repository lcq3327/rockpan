package main

import (
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"encoding/xml"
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
)

const (
	davBlockSizeBytes = 2 * 1024 * 1024
	davCacheCapBytes  = 32 * 1024 * 1024
)

var (
	errDAVNotFound   = errors.New("dav: not found")
	errDAVPermission = errors.New("dav: permission denied")
	errDAVExists     = errors.New("dav: already exists")
	errDAVIsDir      = errors.New("dav: is directory")
)

// DAVEntry 描述从本机回环 WebDAV 获取的文件或目录元数据。
type DAVEntry struct {
	Name    string
	Path    string
	Size    int64
	ModTime time.Time
	IsDir   bool
}

type blockKey struct {
	vfsPath  string
	size     int64
	mtimeSec int64
	idx      int64
}

type cachedBlock struct {
	key  blockKey
	data []byte
}

// DAVClient 封装对本机回环 WebDAV 与受保护 API 的薄客户端，并内置 2 MiB / 32 MiB LRU Range 读缓存。
type DAVClient struct {
	endpoint   string
	authUser   string
	authKey    string
	apiBaseURL string
	apiAuthKey string
	httpCli    *http.Client

	cacheMu   sync.Mutex
	lruList   *list.List
	lruMap    map[blockKey]*list.Element
	usedBytes int64
	cacheCap  int64
	blockSize int64
	hits      uint64
	misses    uint64
	evictions uint64
}

func NewDAVClient(endpoint, authUser, authKey, apiBaseURL, apiAuthKey string) *DAVClient {
	return &DAVClient{
		endpoint:   strings.TrimRight(endpoint, "/"),
		authUser:   authUser,
		authKey:    authKey,
		apiBaseURL: strings.TrimRight(apiBaseURL, "/"),
		apiAuthKey: apiAuthKey,
		httpCli: &http.Client{
			Timeout: 120 * time.Second,
			Transport: &http.Transport{
				MaxIdleConnsPerHost: 16,
				IdleConnTimeout:     60 * time.Second,
			},
		},
		lruList:   list.New(),
		lruMap:    make(map[blockKey]*list.Element),
		cacheCap:  davCacheCapBytes,
		blockSize: davBlockSizeBytes,
	}
}

func (c *DAVClient) buildDAVURL(vfsPath string, isDir bool) string {
	clean := normalizeVFSPath(vfsPath)
	if clean == "/" {
		return c.endpoint + "/"
	}
	parts := strings.Split(strings.TrimPrefix(clean, "/"), "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	joined := c.endpoint + "/" + strings.Join(parts, "/")
	if isDir && !strings.HasSuffix(joined, "/") {
		joined += "/"
	}
	return joined
}

func normalizeVFSPath(raw string) string {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if s == "" || s == "/" {
		return "/"
	}
	return stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
}

func mapDAVStatusError(status int, op string) error {
	switch status {
	case http.StatusNotFound:
		return errDAVNotFound
	case http.StatusForbidden, http.StatusUnauthorized:
		return errDAVPermission
	case http.StatusMethodNotAllowed, http.StatusConflict:
		return errDAVExists
	default:
		return fmt.Errorf("dav %s failed with status %d", op, status)
	}
}

type davMultiStatus struct {
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href     string        `xml:"href"`
	PropStat []davPropStat `xml:"propstat"`
}

type davPropStat struct {
	Prop   davProp `xml:"prop"`
	Status string  `xml:"status"`
}

type davProp struct {
	DisplayName   string          `xml:"displayname"`
	ContentLength string          `xml:"getcontentlength"`
	LastModified  string          `xml:"getlastmodified"`
	ResourceType  davResourceType `xml:"resourcetype"`
}

type davResourceType struct {
	Collection *struct{} `xml:"collection"`
}

func parsePropfindResponse(raw []byte, reqPath string, includeSelf bool) ([]DAVEntry, error) {
	var ms davMultiStatus
	if err := xml.Unmarshal(raw, &ms); err != nil {
		return nil, fmt.Errorf("解析 PROPFIND XML 失败: %w", err)
	}
	normReq := normalizeVFSPath(reqPath)
	out := make([]DAVEntry, 0, len(ms.Responses))
	for _, r := range ms.Responses {
		href := strings.TrimSpace(r.Href)
		if u, err := url.Parse(href); err == nil && u.Path != "" {
			href = u.Path
		}
		if unesc, err := url.PathUnescape(href); err == nil {
			href = unesc
		}
		entPath := normalizeVFSPath(href)
		if !includeSelf && entPath == normReq {
			continue
		}
		var prop davProp
		foundOK := false
		for _, ps := range r.PropStat {
			if strings.Contains(ps.Status, " 200 ") || strings.HasPrefix(strings.TrimSpace(ps.Status), "HTTP/1.1 200") || strings.HasPrefix(strings.TrimSpace(ps.Status), "HTTP/1.0 200") {
				prop = ps.Prop
				foundOK = true
				break
			}
		}
		if !foundOK && len(r.PropStat) > 0 {
			prop = r.PropStat[0].Prop
		}
		isDir := prop.ResourceType.Collection != nil
		var sz int64
		if !isDir && strings.TrimSpace(prop.ContentLength) != "" {
			sz, _ = strconv.ParseInt(strings.TrimSpace(prop.ContentLength), 10, 64)
			if sz < 0 {
				sz = 0
			}
		}
		var mt time.Time
		if lm := strings.TrimSpace(prop.LastModified); lm != "" {
			if parsed, err := http.ParseTime(lm); err == nil {
				mt = parsed
			}
		}
		if mt.IsZero() {
			mt = time.Now()
		}
		name := stdpath.Base(entPath)
		if entPath == "/" {
			name = "/"
		}
		out = append(out, DAVEntry{
			Name:    name,
			Path:    entPath,
			Size:    sz,
			ModTime: mt,
			IsDir:   isDir,
		})
	}
	return out, nil
}

func (c *DAVClient) propfind(ctx context.Context, vfsPath string, depth string) ([]byte, error) {
	body := `<?xml version="1.0" encoding="utf-8"?><D:propfind xmlns:D="DAV:"><D:prop><D:displayname/><D:getcontentlength/><D:getlastmodified/><D:resourcetype/></D:prop></D:propfind>`
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", c.buildDAVURL(vfsPath, false), strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(c.authUser, c.authKey)
	req.Header.Set("Depth", depth)
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")

	resp, err := c.httpCli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusMultiStatus && resp.StatusCode != http.StatusOK {
		return nil, mapDAVStatusError(resp.StatusCode, "PROPFIND")
	}
	return raw, nil
}

func (c *DAVClient) Stat(ctx context.Context, vfsPath string) (DAVEntry, error) {
	raw, err := c.propfind(ctx, vfsPath, "0")
	if err != nil {
		return DAVEntry{}, err
	}
	ents, err := parsePropfindResponse(raw, vfsPath, true)
	if err != nil {
		return DAVEntry{}, err
	}
	if len(ents) == 0 {
		return DAVEntry{}, errDAVNotFound
	}
	return ents[0], nil
}

func (c *DAVClient) ListDir(ctx context.Context, vfsPath string) ([]DAVEntry, error) {
	raw, err := c.propfind(ctx, vfsPath, "1")
	if err != nil {
		return nil, err
	}
	return parsePropfindResponse(raw, vfsPath, false)
}

func (c *DAVClient) Mkdir(ctx context.Context, vfsPath string) error {
	req, err := http.NewRequestWithContext(ctx, "MKCOL", c.buildDAVURL(vfsPath, true), nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.authUser, c.authKey)
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return mapDAVStatusError(resp.StatusCode, "MKCOL")
}

func (c *DAVClient) Remove(ctx context.Context, vfsPath string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.buildDAVURL(vfsPath, false), nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.authUser, c.authKey)
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	c.InvalidatePath(vfsPath)
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusAccepted {
		return nil
	}
	return mapDAVStatusError(resp.StatusCode, "DELETE")
}

func (c *DAVClient) Rename(ctx context.Context, oldPath, newPath string) error {
	req, err := http.NewRequestWithContext(ctx, "MOVE", c.buildDAVURL(oldPath, false), nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.authUser, c.authKey)
	req.Header.Set("Destination", c.buildDAVURL(newPath, false))
	req.Header.Set("Overwrite", "T")
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	c.InvalidatePath(oldPath)
	c.InvalidatePath(newPath)
	if resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK {
		return nil
	}
	return mapDAVStatusError(resp.StatusCode, "MOVE")
}

func (c *DAVClient) PutStream(ctx context.Context, vfsPath string, r io.Reader, size int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.buildDAVURL(vfsPath, false), r)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.authUser, c.authKey)
	req.ContentLength = size
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	c.InvalidatePath(vfsPath)
	if resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK {
		return nil
	}
	return mapDAVStatusError(resp.StatusCode, "PUT")
}

// CommitStage 提交本地暂存文件（async=false 同步写回，async=true 入后台传输队列）。
func (c *DAVClient) CommitStage(ctx context.Context, vfsPath, stageFile string, async bool, deleteStage bool) error {
	if c.apiBaseURL == "" || c.apiAuthKey == "" {
		return errors.New("未配置本机回环 API 通道，无法提交暂存文件")
	}
	payload, err := json.Marshal(struct {
		VFSPath     string `json:"vfs_path"`
		StageFile   string `json:"stage_file"`
		Async       bool   `json:"async"`
		DeleteStage bool   `json:"delete_stage"`
	}{
		VFSPath:     normalizeVFSPath(vfsPath),
		StageFile:   stageFile,
		Async:       async,
		DeleteStage: deleteStage,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiBaseURL+"/api/local-mount/commit-stage", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiAuthKey)
	req.Header.Set("X-RockPan-Client", "android-native")
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	c.InvalidatePath(vfsPath)
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusAccepted {
		return nil
	}
	return fmt.Errorf("commit-stage status=%d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
}

// InvalidatePath 失效指定路径的缓存块。
func (c *DAVClient) InvalidatePath(vfsPath string) {
	norm := normalizeVFSPath(vfsPath)
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	for k, elem := range c.lruMap {
		if k.vfsPath == norm {
			blk := elem.Value.(*cachedBlock)
			c.usedBytes -= int64(len(blk.data))
			c.lruList.Remove(elem)
			delete(c.lruMap, k)
		}
	}
}

func (c *DAVClient) getCachedBlock(key blockKey) ([]byte, bool) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if elem, ok := c.lruMap[key]; ok {
		c.lruList.MoveToFront(elem)
		c.hits++
		return elem.Value.(*cachedBlock).data, true
	}
	c.misses++
	return nil, false
}

func (c *DAVClient) putCachedBlock(key blockKey, data []byte) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if elem, ok := c.lruMap[key]; ok {
		c.lruList.MoveToFront(elem)
		return
	}
	blk := &cachedBlock{key: key, data: data}
	elem := c.lruList.PushFront(blk)
	c.lruMap[key] = elem
	c.usedBytes += int64(len(data))
	for c.usedBytes > c.cacheCap && c.lruList.Len() > 0 {
		back := c.lruList.Back()
		if back == nil {
			break
		}
		old := back.Value.(*cachedBlock)
		c.usedBytes -= int64(len(old.data))
		c.lruList.Remove(back)
		delete(c.lruMap, old.key)
		c.evictions++
	}
}

func (c *DAVClient) fetchRange(ctx context.Context, vfsPath string, start, end int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.buildDAVURL(vfsPath, false), nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(c.authUser, c.authKey)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		return nil, mapDAVStatusError(resp.StatusCode, "GET")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (end-start+1)+64))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusOK && start > 0 {
		if int64(len(data)) <= start {
			return nil, io.EOF
		}
		hi := end + 1
		if hi > int64(len(data)) {
			hi = int64(len(data))
		}
		return append([]byte(nil), data[start:hi]...), nil
	}
	return data, nil
}

// ReadAt 执行带 2 MiB 分块 / 32 MiB LRU 缓存的随机 Range 读取。
func (c *DAVClient) ReadAt(ctx context.Context, vfsPath string, totalSize int64, modTime time.Time, dst []byte, offset int64) (int, error) {
	if len(dst) == 0 || offset < 0 {
		return 0, nil
	}
	if totalSize >= 0 && offset >= totalSize {
		return 0, io.EOF
	}
	norm := normalizeVFSPath(vfsPath)
	want := len(dst)
	if totalSize >= 0 && offset+int64(want) > totalSize {
		want = int(totalSize - offset)
	}
	written := 0
	for written < want {
		curOff := offset + int64(written)
		idx := curOff / c.blockSize
		blkStart := idx * c.blockSize
		blkEnd := blkStart + c.blockSize - 1
		if totalSize >= 0 && blkEnd >= totalSize {
			blkEnd = totalSize - 1
		}
		key := blockKey{
			vfsPath:  norm,
			size:     totalSize,
			mtimeSec: modTime.Unix(),
			idx:      idx,
		}
		blkData, ok := c.getCachedBlock(key)
		if !ok {
			fetched, err := c.fetchRange(ctx, norm, blkStart, blkEnd)
			if err != nil {
				if written > 0 {
					return written, nil
				}
				return 0, err
			}
			if len(fetched) == 0 {
				break
			}
			blkData = fetched
			c.putCachedBlock(key, blkData)
		}
		inBlk := int(curOff - blkStart)
		if inBlk >= len(blkData) {
			break
		}
		n := copy(dst[written:want], blkData[inBlk:])
		written += n
		if n == 0 {
			break
		}
	}
	if written == 0 {
		return 0, io.EOF
	}
	return written, nil
}
