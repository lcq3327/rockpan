package gw

import (
	"bytes"
	"container/list"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

const (
	hlsSegRegistryMaxEntries = 4096
	hlsSegRegistryTTL        = 30 * time.Minute
	hlsPlaylistCacheMax      = 128
	hlsPlaylistCacheTTL      = 90 * time.Second
	hlsMaxPlaylistBytes      = 2 * 1024 * 1024
	defaultHLSCacheMaxBytes  = 32 * 1024 * 1024
	hlsMaxCachedSegBytes     = 16 * 1024 * 1024
	hlsMinCacheMaxBytes      = 8 * 1024 * 1024
	hlsMaxCacheMaxBytes      = 256 * 1024 * 1024
)

// HLSCacheStats 报告本地 HLS 分片 LRU 缓存、下一片预取与断线重试统计。
type HLSCacheStats struct {
	MaxBytes   int64  `json:"max_bytes"`
	UsedBytes  int64  `json:"used_bytes"`
	Hits       uint64 `json:"hits"`
	Misses     uint64 `json:"misses"`
	Prefetches uint64 `json:"prefetches"`
	Retries    uint64 `json:"retries"`
}

var (
	reM3U8AttrURI         = regexp.MustCompile(`URI="([^"]+)"`)
	hlsAllowedAuthDomains = []string{".baidu.com", ".baidupcs.com"}
)

type hlsSegEntry struct {
	targetURL string
	header    http.Header
	createdAt time.Time
	expiresAt time.Time
}

type hlsSegCacheItem struct {
	token       string
	contentType string
	data        []byte
	size        int64
}

type hlsSegFlight struct {
	done        chan struct{}
	contentType string
	data        []byte
	err         error
}

type hlsPlaylistCacheEntry struct {
	content   string
	expiresAt time.Time
}

type hlsProxyState struct {
	mu            sync.Mutex
	segments      map[string]hlsSegEntry
	nextSegment   map[string]string
	playlists     map[string]hlsPlaylistCacheEntry
	segLRU        *list.List
	segMap        map[string]*list.Element
	flights       map[string]*hlsSegFlight
	prefetchSem   chan struct{}
	maxBytes      int64
	usedBytes     int64
	hits          uint64
	misses        uint64
	prefetches    uint64
	retries       uint64
	httpCli       *http.Client
	allowLoopback bool
}

func newHLSProxyState(allowLoopback bool) *hlsProxyState {
	return &hlsProxyState{
		segments:      make(map[string]hlsSegEntry),
		nextSegment:   make(map[string]string),
		playlists:     make(map[string]hlsPlaylistCacheEntry),
		segLRU:        list.New(),
		segMap:        make(map[string]*list.Element),
		flights:       make(map[string]*hlsSegFlight),
		prefetchSem:   make(chan struct{}, 2),
		maxBytes:      defaultHLSCacheMaxBytes,
		httpCli:       newHLSHTTPClient(allowLoopback),
		allowLoopback: allowLoopback,
	}
}

func validateHLSUpstreamURL(u *url.URL, allowLoopback bool) error {
	if u == nil || strings.TrimSpace(u.Host) == "" {
		return errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "hls_ssrf", "invalid_url", "HLS 上游地址非法", nil)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "hls_ssrf", "bad_scheme", "HLS 仅允许 HTTP/HTTPS 协议", nil)
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "hls_ssrf", "empty_host", "HLS 上游主机名为空", nil)
	}
	if !allowLoopback {
		if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
			return errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "hls_ssrf", "local_host", "禁止 HLS 代理访问本机或内网保留域名", nil)
		}
	}
	if ip := net.ParseIP(host); ip != nil && isBlockedRedirectIP(ip, allowLoopback) {
		return errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "hls_ssrf", "blocked_ip", "禁止 HLS 代理访问回环、私网、链路本地或云元数据 IP", nil)
	}
	return nil
}

func newHLSHTTPClient(allowLoopback bool) *http.Client {
	dialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	tr := &http.Transport{
		Proxy:                 nil,
		MaxIdleConns:          16,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			cleanHost := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
			if !allowLoopback {
				if cleanHost == "localhost" || strings.HasSuffix(cleanHost, ".localhost") || strings.HasSuffix(cleanHost, ".local") || strings.HasSuffix(cleanHost, ".internal") {
					return nil, errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "hls_ssrf", "local_host", "禁止 HLS 代理拨号本机或内网保留域名", nil)
				}
			}
			var ips []net.IP
			if parsed := net.ParseIP(cleanHost); parsed != nil {
				ips = []net.IP{parsed}
			} else {
				resolved, rErr := net.DefaultResolver.LookupIP(ctx, "ip", cleanHost)
				if rErr != nil {
					return nil, rErr
				}
				ips = resolved
			}
			for _, ip := range ips {
				if isBlockedRedirectIP(ip, allowLoopback) {
					return nil, errs.WrapWithDetail(errs.ErrOutboundBlocked, "gw", "hls_ssrf", "blocked_ip", "禁止 HLS 代理连接回环、私网、链路本地或云元数据 IP", nil)
				}
			}
			var lastErr error
			for _, ip := range ips {
				conn, dErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if dErr == nil {
					return conn, nil
				}
				lastErr = dErr
			}
			if lastErr == nil {
				lastErr = errors.New("未解析到可用目标 IP")
			}
			return nil, lastErr
		},
	}
	return &http.Client{
		Transport: tr,
		Timeout:   60 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("HLS 上游重定向次数过多")
			}
			return validateHLSUpstreamURL(req.URL, allowLoopback)
		},
	}
}

func effectiveURLPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

func isSameOriginURL(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) &&
		effectiveURLPort(a) == effectiveURLPort(b)
}

func matchesHLSDomainSuffix(host string, allowed []string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return false
	}
	for _, raw := range allowed {
		bare := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), ".")
		if bare == "" {
			continue
		}
		if h == bare || strings.HasSuffix(h, "."+bare) {
			return true
		}
	}
	return false
}

// filterHLSSegmentHeader 仅在与播放列表同源或显式允许域名后缀匹配时保留 Cookie/Authorization 等敏感头，防止 M3U8 指向任意第三方主机时外泄凭据。
func filterHLSSegmentHeader(baseURL, targetURL string, hdr http.Header, allowedDomains []string) http.Header {
	if len(hdr) == 0 {
		return nil
	}
	out := hdr.Clone()
	allowSensitive := false
	if targetU, err := url.Parse(strings.TrimSpace(targetURL)); err == nil && targetU.Hostname() != "" {
		var baseU *url.URL
		if strings.TrimSpace(baseURL) != "" {
			baseU, _ = url.Parse(strings.TrimSpace(baseURL))
		}
		if baseU != nil && isSameOriginURL(baseU, targetU) {
			allowSensitive = true
		} else if matchesHLSDomainSuffix(targetU.Hostname(), allowedDomains) {
			// 禁止 HTTPS 播放列表向明文 HTTP 允许域降级透传敏感头。
			if baseU == nil || !strings.EqualFold(baseU.Scheme, "https") || strings.EqualFold(targetU.Scheme, "https") {
				allowSensitive = true
			}
		}
	}
	if !allowSensitive {
		out.Del("Cookie")
		out.Del("Authorization")
		out.Del("Proxy-Authorization")
	}
	return out
}

func (h *hlsProxyState) linkNextSegment(prevTok, nextTok string) {
	if prevTok == "" || nextTok == "" || prevTok == nextTok {
		return
	}
	h.mu.Lock()
	if len(h.nextSegment) >= hlsSegRegistryMaxEntries {
		for k := range h.nextSegment {
			if _, alive := h.segments[k]; !alive {
				delete(h.nextSegment, k)
			}
		}
	}
	if len(h.nextSegment) >= hlsSegRegistryMaxEntries {
		for k := range h.nextSegment {
			delete(h.nextSegment, k)
			break
		}
	}
	h.nextSegment[prevTok] = nextTok
	h.mu.Unlock()
}

func (h *hlsProxyState) getNextSegment(token string) string {
	h.mu.Lock()
	next := h.nextSegment[token]
	h.mu.Unlock()
	return next
}

func (h *hlsProxyState) removeSegElemLocked(elem *list.Element) {
	if elem == nil {
		return
	}
	item := elem.Value.(*hlsSegCacheItem)
	delete(h.segMap, item.token)
	h.usedBytes -= item.size
	if h.usedBytes < 0 {
		h.usedBytes = 0
	}
	h.segLRU.Remove(elem)
}

func (h *hlsProxyState) getCachedSeg(token string) (contentType string, data []byte, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	elem, exists := h.segMap[token]
	if !exists {
		return "", nil, false
	}
	h.segLRU.MoveToFront(elem)
	h.hits++
	item := elem.Value.(*hlsSegCacheItem)
	return item.contentType, item.data, true
}

func (h *hlsProxyState) hasCachedSeg(token string) bool {
	h.mu.Lock()
	_, exists := h.segMap[token]
	h.mu.Unlock()
	return exists
}

func (h *hlsProxyState) putCachedSeg(token, contentType string, data []byte) {
	sz := int64(len(data))
	if token == "" || sz <= 0 || sz > hlsMaxCachedSegBytes {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.maxBytes <= 0 || sz > h.maxBytes {
		return
	}
	if existing, ok := h.segMap[token]; ok {
		h.removeSegElemLocked(existing)
	}
	for h.usedBytes+sz > h.maxBytes && h.segLRU.Len() > 0 {
		tail := h.segLRU.Back()
		if tail == nil {
			break
		}
		h.removeSegElemLocked(tail)
	}
	if h.usedBytes+sz > h.maxBytes {
		return
	}
	elem := h.segLRU.PushFront(&hlsSegCacheItem{
		token:       token,
		contentType: contentType,
		data:        data,
		size:        sz,
	})
	h.segMap[token] = elem
	h.usedBytes += sz
}

func (h *hlsProxyState) recordMiss() {
	h.mu.Lock()
	h.misses++
	h.mu.Unlock()
}

func (h *hlsProxyState) recordRetry() {
	h.mu.Lock()
	h.retries++
	h.mu.Unlock()
}

func (h *hlsProxyState) clearPlaylists() {
	h.mu.Lock()
	clear(h.playlists)
	h.mu.Unlock()
}

func (h *hlsProxyState) stats() HLSCacheStats {
	if h == nil {
		return HLSCacheStats{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return HLSCacheStats{
		MaxBytes:   h.maxBytes,
		UsedBytes:  h.usedBytes,
		Hits:       h.hits,
		Misses:     h.misses,
		Prefetches: h.prefetches,
		Retries:    h.retries,
	}
}

func isRetryableHLSErr(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errs.ErrOutboundBlocked) {
		return false
	}
	if errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ECONNABORTED) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	low := strings.ToLower(err.Error())
	for _, kw := range []string{
		"forcibly closed",
		"connection reset",
		"broken pipe",
		"unexpected eof",
		"tls handshake timeout",
		"http2: stream error",
		"http2: client connection lost",
		"http2: server sent goaway",
		"server closed idle connection",
		"wsarecv",
		"i/o timeout",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func (h *hlsProxyState) doRequestWithRetry(ctx context.Context, cli *http.Client, req *http.Request, maxRetries int) (*http.Response, error) {
	resp, err := cli.Do(req)
	if err == nil || maxRetries <= 0 || !isRetryableHLSErr(err) || ctx.Err() != nil {
		return resp, err
	}
	for attempt := 1; attempt <= maxRetries; attempt++ {
		if attempt == 1 && h.httpCli != nil {
			h.httpCli.CloseIdleConnections()
		}
		h.recordRetry()
		wait := 150 * time.Millisecond * time.Duration(1<<uint(attempt-1))
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, err
		case <-timer.C:
		}
		clone := req.Clone(ctx)
		clone.Close = true
		resp, err = cli.Do(clone)
		if err == nil || !isRetryableHLSErr(err) || ctx.Err() != nil {
			return resp, err
		}
	}
	return nil, err
}

func (h *hlsProxyState) setMaxBytes(maxBytes int64) {
	if h == nil {
		return
	}
	if maxBytes < hlsMinCacheMaxBytes {
		maxBytes = hlsMinCacheMaxBytes
	}
	if maxBytes > hlsMaxCacheMaxBytes {
		maxBytes = hlsMaxCacheMaxBytes
	}
	h.mu.Lock()
	h.maxBytes = maxBytes
	for h.usedBytes > h.maxBytes && h.segLRU.Len() > 0 {
		tail := h.segLRU.Back()
		if tail == nil {
			break
		}
		h.removeSegElemLocked(tail)
	}
	h.mu.Unlock()
}

func (h *hlsProxyState) clearCache() int64 {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	freed := h.usedBytes
	h.segLRU = list.New()
	h.segMap = make(map[string]*list.Element)
	h.usedBytes = 0
	h.mu.Unlock()
	return freed
}

// HLSCacheStats 返回本地 HLS 分片 LRU 缓存实时统计。
func (s *Server) HLSCacheStats() HLSCacheStats {
	if s == nil || s.hlsState == nil {
		return HLSCacheStats{}
	}
	return s.hlsState.stats()
}

// SetHLSCacheMaxBytes 热调整本地 HLS 分片 LRU 缓存上限（[8 MiB, 256 MiB]）。
func (s *Server) SetHLSCacheMaxBytes(maxBytes int64) {
	if s == nil || s.hlsState == nil {
		return
	}
	s.hlsState.setMaxBytes(maxBytes)
}

// ClearHLSCache 清空本地 HLS 分片缓存并返回释放的字节数。
func (s *Server) ClearHLSCache() int64 {
	if s == nil || s.hlsState == nil {
		return 0
	}
	return s.hlsState.clearCache()
}

func (h *hlsProxyState) registerSegment(absURL string, hdr http.Header) string {
	now := time.Now()
	tokBytes := make([]byte, 16)
	_, _ = rand.Read(tokBytes)
	token := hex.EncodeToString(tokBytes)

	hdrCopy := make(http.Header, len(hdr))
	for k, vals := range hdr {
		cp := make([]string, len(vals))
		copy(cp, vals)
		hdrCopy[k] = cp
	}

	h.mu.Lock()
	if len(h.segments) >= hlsSegRegistryMaxEntries {
		for k, v := range h.segments {
			if !now.Before(v.expiresAt) {
				delete(h.segments, k)
			}
		}
	}
	if len(h.segments) >= hlsSegRegistryMaxEntries {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range h.segments {
			if oldestKey == "" || v.createdAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.createdAt
			}
		}
		if oldestKey != "" {
			delete(h.segments, oldestKey)
		}
	}
	h.segments[token] = hlsSegEntry{
		targetURL: absURL,
		header:    hdrCopy,
		createdAt: now,
		expiresAt: now.Add(hlsSegRegistryTTL),
	}
	h.mu.Unlock()
	return token
}

func (h *hlsProxyState) lookupSegment(token string) (hlsSegEntry, bool) {
	now := time.Now()
	h.mu.Lock()
	entry, ok := h.segments[token]
	if ok && !now.Before(entry.expiresAt) {
		delete(h.segments, token)
		ok = false
	}
	h.mu.Unlock()
	return entry, ok
}

func (h *hlsProxyState) getPlaylist(key string) (string, bool) {
	now := time.Now()
	h.mu.Lock()
	entry, ok := h.playlists[key]
	if ok && !now.Before(entry.expiresAt) {
		delete(h.playlists, key)
		ok = false
	}
	h.mu.Unlock()
	return entry.content, ok
}

func (h *hlsProxyState) putPlaylist(key, content string) {
	now := time.Now()
	h.mu.Lock()
	if len(h.playlists) >= hlsPlaylistCacheMax {
		for k, v := range h.playlists {
			if !now.Before(v.expiresAt) {
				delete(h.playlists, k)
			}
		}
	}
	if len(h.playlists) >= hlsPlaylistCacheMax {
		for k := range h.playlists {
			delete(h.playlists, k)
			break
		}
	}
	h.playlists[key] = hlsPlaylistCacheEntry{
		content:   content,
		expiresAt: now.Add(hlsPlaylistCacheTTL),
	}
	h.mu.Unlock()
}

// SignHLSURL 签发受 HMAC 保护的云端 HLS M3U8 代理地址（URL 以 /index.m3u8 结尾以便播放器直接识别）。
func (s *Server) SignHLSURL(vfsPath, quality string, ttl time.Duration) string {
	if ttl <= 0 {
		ttl = 2 * time.Hour
	}
	cleanP := normalizeReqPath(vfsPath)
	cleanQ := strings.ToLower(strings.TrimSpace(quality))
	if cleanQ == "" {
		cleanQ = "auto"
	}
	exp := strconv.FormatInt(time.Now().Add(ttl).Unix(), 10)
	sig := s.computeHLSHMAC("hls", exp, cleanQ, cleanP)

	segs := strings.Split(strings.TrimPrefix(cleanP, "/"), "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return fmt.Sprintf("%s/s-hls/%s/%s/%s/%s/index.m3u8", s.BaseURL(), exp, sig, url.PathEscape(cleanQ), strings.Join(segs, "/"))
}

func (s *Server) computeHLSHMAC(kind, expStr, mode, cleanVFSPath string) string {
	mac := hmac.New(sha256.New, s.hmacKey)
	_, _ = mac.Write([]byte(kind + "\n" + expStr + "\n" + mode + "\n" + cleanVFSPath))
	return hex.EncodeToString(mac.Sum(nil))
}

// RewriteM3U8Playlist 将 M3U8 播放列表中的分片地址及 KEY/MAP/MEDIA 属性 URI 统一改写为本地代理地址。
func RewriteM3U8Playlist(playlist, baseURL string, registerURL func(absURL string) string) string {
	var parsedBase *url.URL
	if strings.TrimSpace(baseURL) != "" {
		parsedBase, _ = url.Parse(strings.TrimSpace(baseURL))
	}
	resolve := func(rawRef string) string {
		ref := strings.TrimSpace(rawRef)
		if ref == "" {
			return ref
		}
		if parsedRef, err := url.Parse(ref); err == nil {
			if parsedRef.Scheme != "" {
				return registerURL(parsedRef.String())
			}
			if parsedBase != nil {
				return registerURL(parsedBase.ResolveReference(parsedRef).String())
			}
		}
		return registerURL(ref)
	}

	normalized := strings.ReplaceAll(playlist, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			out = append(out, "")
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			if strings.Contains(trimmed, `URI="`) {
				line = reM3U8AttrURI.ReplaceAllStringFunc(trimmed, func(match string) string {
					sub := reM3U8AttrURI.FindStringSubmatch(match)
					if len(sub) < 2 {
						return match
					}
					return `URI="` + resolve(sub[1]) + `"`
				})
				out = append(out, line)
				continue
			}
			out = append(out, trimmed)
			continue
		}
		out = append(out, resolve(trimmed))
	}
	return strings.Join(out, "\n")
}

func (s *Server) handleSignedHLSPlaylist(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	trimmed := strings.TrimPrefix(r.URL.Path, "/s-hls/")
	parts := strings.SplitN(trimmed, "/", 4)
	if len(parts) < 4 {
		http.Error(w, "Bad HLS URL", http.StatusBadRequest)
		return
	}
	expStr, sigHex, rawQuality, rawRest := parts[0], parts[1], parts[2], parts[3]
	quality, err := url.PathUnescape(rawQuality)
	if err != nil {
		http.Error(w, "Bad Quality", http.StatusBadRequest)
		return
	}
	quality = strings.ToLower(strings.TrimSpace(quality))
	rawRest = strings.TrimSuffix(rawRest, "/index.m3u8")
	cleanVFSPath := normalizeReqPath("/" + rawRest)

	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > expUnix {
		http.Error(w, "HLS Link Expired", http.StatusForbidden)
		return
	}
	expectedSig := s.computeHLSHMAC("hls", expStr, quality, cleanVFSPath)
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(sigHex)), []byte(expectedSig)) != 1 {
		http.Error(w, "Invalid HLS Signature", http.StatusForbidden)
		return
	}

	cacheKey := cleanVFSPath + "|" + quality
	if r.Method == http.MethodGet {
		s.MarkMediaStreamActive()
	}
	if cached, ok := s.hlsState.getPlaylist(cacheKey); ok {
		writeM3U8Response(w, r, cached)
		return
	}

	variants, _, err := s.cfg.VFS.ResolveVideoStreams(r.Context(), cleanVFSPath)
	if err != nil {
		http.Error(w, err.Error(), errs.HTTPStatus(err))
		return
	}
	if len(variants) == 0 {
		http.Error(w, "No Cloud Video Streams Available", http.StatusNotFound)
		return
	}

	ordered := orderHLSVariants(variants, quality)
	var lastErr error
	for _, v := range ordered {
		playlist, baseURL, hdr, fetchErr := s.resolveVariantPlaylist(r, v)
		if fetchErr != nil {
			lastErr = fetchErr
			continue
		}
		if !strings.HasPrefix(strings.TrimSpace(playlist), "#EXTM3U") {
			continue
		}
		rewritten := s.rewriteAndChainPlaylist(playlist, baseURL, hdr)
		s.hlsState.putPlaylist(cacheKey, rewritten)
		writeM3U8Response(w, r, rewritten)
		return
	}
	if lastErr != nil {
		http.Error(w, lastErr.Error(), errs.HTTPStatus(lastErr))
		return
	}
	http.Error(w, "Cloud HLS Stream Unavailable", http.StatusNotFound)
}

func orderHLSVariants(variants []driver.VideoStreamVariant, wanted string) []driver.VideoStreamVariant {
	if wanted == "" || wanted == "auto" {
		return variants
	}
	var matched, rest []driver.VideoStreamVariant
	for _, v := range variants {
		if strings.EqualFold(v.Quality, wanted) {
			matched = append(matched, v)
		} else {
			rest = append(rest, v)
		}
	}
	if len(matched) > 0 {
		return matched
	}
	return rest
}

func (s *Server) resolveVariantPlaylist(r *http.Request, v driver.VideoStreamVariant) (string, string, http.Header, error) {
	if strings.TrimSpace(v.Playlist) != "" {
		return v.Playlist, v.BaseURL, v.Header, nil
	}
	if v.LazyFetch != nil {
		return v.LazyFetch(r.Context())
	}
	if strings.TrimSpace(v.URL) == "" {
		return "", "", nil, errs.Wrap(errs.ErrNotFound, "gw", "hls_variant", nil)
	}
	u, err := url.Parse(strings.TrimSpace(v.URL))
	if err != nil {
		return "", "", nil, errs.Wrap(errs.ErrOutboundBlocked, "gw", "hls_variant", err)
	}
	if vErr := validateHLSUpstreamURL(u, s.hlsState.allowLoopback); vErr != nil {
		return "", "", nil, vErr
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, u.String(), nil)
	if err != nil {
		return "", "", nil, err
	}
	for k, vals := range v.Header {
		for _, val := range vals {
			req.Header.Add(k, val)
		}
	}
	if req.Header.Get("Accept-Encoding") == "" {
		req.Header.Set("Accept-Encoding", "identity")
	}
	cli := driver.NewRedirectHeaderPreservingClient(s.hlsState.httpCli, hlsAllowedAuthDomains...)
	resp, err := s.hlsState.doRequestWithRetry(r.Context(), cli, req, 2)
	if err != nil {
		return "", "", nil, err
	}
	raw, rdErr := io.ReadAll(io.LimitReader(resp.Body, hlsMaxPlaylistBytes))
	_ = resp.Body.Close()
	if rdErr != nil {
		return "", "", nil, rdErr
	}
	if resp.StatusCode >= 400 {
		return "", "", nil, errs.Wrap(errs.ErrNotSupported, "gw", "hls_variant", fmt.Errorf("upstream HTTP %d", resp.StatusCode))
	}
	finalBase := u.String()
	if resp.Request != nil && resp.Request.URL != nil {
		finalBase = resp.Request.URL.String()
	}
	return string(raw), finalBase, v.Header, nil
}

func (s *Server) rewriteAndChainPlaylist(playlist, baseURL string, hdr http.Header) string {
	var prevTok string
	return RewriteM3U8Playlist(playlist, baseURL, func(absURL string) string {
		segHdr := filterHLSSegmentHeader(baseURL, absURL, hdr, hlsAllowedAuthDomains)
		tok := s.hlsState.registerSegment(absURL, segHdr)
		isPlaylist := false
		if parsed, err := url.Parse(absURL); err == nil {
			isPlaylist = strings.Contains(strings.ToLower(parsed.Path), ".m3u8")
		}
		if !isPlaylist {
			if prevTok != "" {
				s.hlsState.linkNextSegment(prevTok, tok)
			}
			prevTok = tok
		}
		return s.BaseURL() + "/s-hls-seg/" + tok
	})
}

func (s *Server) spawnHLSSegmentPrefetch(token string) {
	if token == "" || s.hlsState == nil {
		return
	}
	if s.hlsState.hasCachedSeg(token) {
		return
	}
	entry, ok := s.hlsState.lookupSegment(token)
	if !ok {
		return
	}
	u, err := url.Parse(entry.targetURL)
	if err != nil || validateHLSUpstreamURL(u, s.hlsState.allowLoopback) != nil || strings.Contains(strings.ToLower(u.Path), ".m3u8") {
		return
	}

	s.hlsState.mu.Lock()
	if _, exists := s.hlsState.flights[token]; exists || s.hlsState.maxBytes <= 0 {
		s.hlsState.mu.Unlock()
		return
	}
	select {
	case s.hlsState.prefetchSem <- struct{}{}:
	default:
		s.hlsState.mu.Unlock()
		return
	}
	fl := &hlsSegFlight{done: make(chan struct{})}
	s.hlsState.flights[token] = fl
	s.hlsState.prefetches++
	s.hlsState.mu.Unlock()

	go func() {
		defer func() { <-s.hlsState.prefetchSem }()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		var (
			ct   string
			data []byte
			fErr error
		)
		req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if rErr != nil {
			fErr = rErr
		} else {
			for k, vals := range entry.header {
				for _, val := range vals {
					req.Header.Add(k, val)
				}
			}
			if req.Header.Get("Accept-Encoding") == "" {
				req.Header.Set("Accept-Encoding", "identity")
			}
			cli := driver.NewRedirectHeaderPreservingClient(s.hlsState.httpCli, hlsAllowedAuthDomains...)
			resp, dErr := s.hlsState.doRequestWithRetry(ctx, cli, req, 2)
			if dErr != nil {
				fErr = dErr
			} else {
				defer resp.Body.Close()
				rawCT := strings.ToLower(resp.Header.Get("Content-Type"))
				if resp.StatusCode == http.StatusOK && !strings.Contains(rawCT, "mpegurl") {
					buf, rdErr := io.ReadAll(io.LimitReader(resp.Body, hlsMaxCachedSegBytes+1))
					if rdErr == nil && len(buf) > 0 && int64(len(buf)) <= hlsMaxCachedSegBytes {
						ct = resp.Header.Get("Content-Type")
						data = buf
						s.hlsState.putCachedSeg(token, ct, data)
					} else {
						fErr = rdErr
					}
				}
			}
		}

		s.hlsState.mu.Lock()
		fl.contentType = ct
		fl.data = data
		fl.err = fErr
		delete(s.hlsState.flights, token)
		close(fl.done)
		s.hlsState.mu.Unlock()
	}()
}

func (s *Server) handleHLSSegment(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	token := strings.TrimPrefix(r.URL.Path, "/s-hls-seg/")
	token = strings.TrimSpace(token)
	if token == "" || strings.Contains(token, "/") {
		http.Error(w, "Bad Segment Token", http.StatusBadRequest)
		return
	}
	entry, ok := s.hlsState.lookupSegment(token)
	if !ok {
		http.Error(w, "Segment Token Expired", http.StatusForbidden)
		return
	}
	u, err := url.Parse(entry.targetURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		http.Error(w, "Bad Segment URL", http.StatusBadRequest)
		return
	}
	if vErr := validateHLSUpstreamURL(u, s.hlsState.allowLoopback); vErr != nil {
		http.Error(w, vErr.Error(), http.StatusForbidden)
		return
	}
	if r.Method == http.MethodGet {
		s.MarkMediaStreamActive()
	}

	rng := strings.TrimSpace(r.Header.Get("Range"))
	cacheableGet := r.Method == http.MethodGet && rng == "" && !strings.Contains(strings.ToLower(u.Path), ".m3u8")
	if cacheableGet {
		if ct, data, hit := s.hlsState.getCachedSeg(token); hit {
			if ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			if nextTok := s.hlsState.getNextSegment(token); nextTok != "" {
				s.spawnHLSSegmentPrefetch(nextTok)
			}
			return
		}
		s.hlsState.mu.Lock()
		fl := s.hlsState.flights[token]
		s.hlsState.mu.Unlock()
		if fl != nil {
			select {
			case <-fl.done:
				if fl.err == nil && len(fl.data) > 0 {
					s.hlsState.mu.Lock()
					s.hlsState.hits++
					s.hlsState.mu.Unlock()
					if fl.contentType != "" {
						w.Header().Set("Content-Type", fl.contentType)
					}
					w.Header().Set("Content-Length", strconv.Itoa(len(fl.data)))
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write(fl.data)
					if nextTok := s.hlsState.getNextSegment(token); nextTok != "" {
						s.spawnHLSSegmentPrefetch(nextTok)
					}
					return
				}
			case <-r.Context().Done():
				return
			}
		}
		s.hlsState.recordMiss()
	}

	req, err := http.NewRequestWithContext(r.Context(), r.Method, u.String(), nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	for k, vals := range entry.header {
		for _, val := range vals {
			req.Header.Add(k, val)
		}
	}
	if req.Header.Get("Accept-Encoding") == "" {
		req.Header.Set("Accept-Encoding", "identity")
	}
	if rng != "" {
		req.Header.Set("Range", rng)
	}

	cli := driver.NewRedirectHeaderPreservingClient(s.hlsState.httpCli, hlsAllowedAuthDomains...)
	resp, err := s.hlsState.doRequestWithRetry(r.Context(), cli, req, 2)
	if err != nil {
		if errors.Is(err, errs.ErrOutboundBlocked) {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	isNestedM3U8 := resp.StatusCode == http.StatusOK &&
		r.Method == http.MethodGet &&
		(strings.Contains(strings.ToLower(u.Path), ".m3u8") || strings.Contains(ct, "mpegurl"))

	if isNestedM3U8 {
		raw, rdErr := io.ReadAll(io.LimitReader(resp.Body, hlsMaxPlaylistBytes))
		if rdErr != nil {
			http.Error(w, rdErr.Error(), http.StatusBadGateway)
			return
		}
		trimmed := strings.TrimSpace(string(raw))
		if strings.HasPrefix(trimmed, "#EXTM3U") {
			finalBase := u.String()
			if resp.Request != nil && resp.Request.URL != nil {
				finalBase = resp.Request.URL.String()
			}
			rewritten := s.rewriteAndChainPlaylist(trimmed, finalBase, entry.header)
			writeM3U8Response(w, r, rewritten)
			return
		}
		w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(raw)
		return
	}

	for _, hdrName := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if v := resp.Header.Get(hdrName); v != "" {
			w.Header().Set(hdrName, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	shouldCacheBody := cacheableGet &&
		resp.StatusCode == http.StatusOK &&
		resp.ContentLength > 0 &&
		resp.ContentLength <= hlsMaxCachedSegBytes
	bufPtr := relayBufPool.Get().(*[]byte)
	defer relayBufPool.Put(bufPtr)
	if shouldCacheBody {
		var capture bytes.Buffer
		capture.Grow(int(resp.ContentLength))
		tee := io.TeeReader(resp.Body, &capture)
		_, cpErr := io.CopyBuffer(w, tee, *bufPtr)
		if cpErr == nil && int64(capture.Len()) == resp.ContentLength {
			s.hlsState.putCachedSeg(token, resp.Header.Get("Content-Type"), capture.Bytes())
			if nextTok := s.hlsState.getNextSegment(token); nextTok != "" {
				s.spawnHLSSegmentPrefetch(nextTok)
			}
		}
		return
	}
	_, _ = io.CopyBuffer(w, resp.Body, *bufPtr)
}

func writeM3U8Response(w http.ResponseWriter, r *http.Request, body string) {
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.WriteString(w, body)
}
