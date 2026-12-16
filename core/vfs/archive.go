package vfs

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	stdpath "path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
)

const (
	// ArchivePageSize 定义基于 Range 分页缓存的单页大小（64 KiB）。
	ArchivePageSize = 64 * 1024
	// ArchiveMaxCachedPages 定义单次归档浏览保留的最大 LRU 分页数量（128 × 64 KiB = 8 MiB）。
	ArchiveMaxCachedPages = 128
	// ArchiveMaxEntries 限制单次归档目录列出条目上限，防恶意超巨索引耗尽内存。
	ArchiveMaxEntries = 50_000
	// ArchiveMaxExtractBytes 硬限制归档内单文件按需解压体积上限（512 MiB）。
	ArchiveMaxExtractBytes int64 = 512 * 1024 * 1024
	// ArchiveMaxCompressionRatio 限制单文件最大解压膨胀比（100:1），超限视为压缩炸弹立即中止。
	ArchiveMaxCompressionRatio int64 = 100
	// ArchiveBombMinCheckBytes 低于 64 KiB 的正常微型文本允许高压缩率而不误判。
	ArchiveBombMinCheckBytes int64 = 64 * 1024
	// ArchiveListTimeout 定义归档目录与成员打开的操作超时上限。
	ArchiveListTimeout = 30 * time.Second
)

var (
	// ErrArchiveSlip 表示归档成员包含 ..、盘符或绝对路径等目录穿越风险。
	ErrArchiveSlip = errors.New("vfs: 归档包含非法或越界成员路径 (Zip Slip)")
	// ErrArchiveBomb 表示归档体积或膨胀率超过安全上限，疑似压缩炸弹。
	ErrArchiveBomb = errors.New("vfs: 归档体积或膨胀率超出安全阈值，已中止解压")
	// ErrArchiveUnsupported 表示归档格式不受支持或源端不响应 Range 分片读取。
	ErrArchiveUnsupported = errors.New("vfs: 不支持的归档格式或服务端不支持分片范围读取")
	// ErrArchiveEntryNotFound 表示归档中未找到目标成员文件。
	ErrArchiveEntryNotFound = errors.New("vfs: 归档中未找到指定文件")
)

// ArchiveFormat 标识受支持的归档封装格式。
type ArchiveFormat string

const (
	ArchiveFormatZip   ArchiveFormat = "zip"
	ArchiveFormatTar   ArchiveFormat = "tar"
	ArchiveFormatTarGz ArchiveFormat = "tar.gz"
)

// ArchiveEntry 表示归档包内的单个文件或目录元信息。
type ArchiveEntry struct {
	Name           string `json:"name"`
	Path           string `json:"path"`
	Size           int64  `json:"size"`
	CompressedSize int64  `json:"compressed_size"`
	IsDir          bool   `json:"is_dir"`
	ModTime        int64  `json:"mod_time"`
}

// ArchiveListResult 汇总归档目录浏览结果及分片读取流量统计。
type ArchiveListResult struct {
	Format     ArchiveFormat  `json:"format"`
	Truncated  bool           `json:"truncated"`
	Entries    []ArchiveEntry `json:"entries"`
	BytesRead  int64          `json:"-"`
	RangeCalls int64          `json:"-"`
}

// RangeOpener 按字节区间 [start, start+length) 打开只读数据流。
type RangeOpener func(ctx context.Context, start, length int64) (io.ReadCloser, error)

// DetectArchiveFormat 根据文件名识别是否属于支持在线免整包浏览的 ZIP/TAR/TAR.GZ 归档。
func DetectArchiveFormat(filename string) (ArchiveFormat, bool) {
	lower := strings.ToLower(strings.TrimSpace(filename))
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return ArchiveFormatTarGz, true
	case strings.HasSuffix(lower, ".tar"):
		return ArchiveFormatTar, true
	case strings.HasSuffix(lower, ".zip"):
		return ArchiveFormatZip, true
	default:
		return "", false
	}
}

// SanitizeArchiveMemberPath 校验并归一化归档内部成员相对路径，严格拦截目录穿越与绝对路径。
func SanitizeArchiveMemberPath(raw string) (string, error) {
	if strings.ContainsRune(raw, 0) {
		return "", ErrArchiveSlip
	}
	s := strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/")
	if s == "" {
		return "", ErrArchiveSlip
	}
	if strings.HasPrefix(s, "/") {
		return "", ErrArchiveSlip
	}
	if len(s) >= 2 && s[1] == ':' && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) {
		return "", ErrArchiveSlip
	}
	s = strings.TrimSuffix(s, "/")
	if s == "" {
		return "", ErrArchiveSlip
	}

	parts := strings.Split(s, "/")
	cleaned := make([]string, 0, len(parts))
	for i, seg := range parts {
		if seg == "" {
			return "", ErrArchiveSlip
		}
		if seg == ".." {
			return "", ErrArchiveSlip
		}
		if seg == "." {
			// 允许打包命令产生的前导 "./dir/file"，禁止中间出现隐匿 "." 段或单独 "."。
			if i == 0 && len(parts) > 1 {
				continue
			}
			return "", ErrArchiveSlip
		}
		cleaned = append(cleaned, seg)
	}
	if len(cleaned) == 0 {
		return "", ErrArchiveSlip
	}
	return strings.Join(cleaned, "/"), nil
}

type rangeLRUPage struct {
	pageIdx int64
	data    []byte
}

// RangeReaderAt 基于受控 OpenRange 与 64 KiB × 128 有界 LRU 缓存实现随机只读 io.ReaderAt，
// 使 archive/zip 无需下载整包即可精确拉取 EOCD 与中央目录。
type RangeReaderAt struct {
	ctx       context.Context
	size      int64
	openRange RangeOpener
	pageSize  int64
	maxPages  int

	mu    sync.Mutex
	ll    *list.List
	pages map[int64]*list.Element

	bytesFetched  atomic.Int64
	rangeRequests atomic.Int64
}

// NewRangeReaderAt 创建默认 64 KiB 分页、最多缓存 128 页（8 MiB）的受控 ReaderAt。
func NewRangeReaderAt(ctx context.Context, size int64, openRange RangeOpener) *RangeReaderAt {
	return &RangeReaderAt{
		ctx:       ctx,
		size:      size,
		openRange: openRange,
		pageSize:  ArchivePageSize,
		maxPages:  ArchiveMaxCachedPages,
		ll:        list.New(),
		pages:     make(map[int64]*list.Element, 16),
	}
}

// BytesFetched 返回底层实际拉取的字节总数。
func (r *RangeReaderAt) BytesFetched() int64 {
	return r.bytesFetched.Load()
}

// RangeRequests 返回触发的远端 Range 请求次数。
func (r *RangeReaderAt) RangeRequests() int64 {
	return r.rangeRequests.Load()
}

func (r *RangeReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("vfs: negative ReadAt offset")
	}
	if len(p) == 0 {
		return 0, nil
	}
	if off >= r.size {
		return 0, io.EOF
	}
	if r.openRange == nil {
		return 0, ErrArchiveUnsupported
	}

	targetEnd := off + int64(len(p))
	wantEOF := false
	if targetEnd > r.size {
		targetEnd = r.size
		wantEOF = true
	}

	copied := 0
	pos := off
	for pos < targetEnd {
		pageIdx := pos / r.pageSize
		pageData, err := r.getPage(pageIdx)
		if err != nil {
			return copied, err
		}
		inOff := int(pos % r.pageSize)
		if inOff >= len(pageData) {
			return copied, io.EOF
		}
		need := int(targetEnd - pos)
		avail := len(pageData) - inOff
		if need > avail {
			need = avail
		}
		copy(p[copied:copied+need], pageData[inOff:inOff+need])
		copied += need
		pos += int64(need)
	}

	if wantEOF {
		return copied, io.EOF
	}
	return copied, nil
}

func (r *RangeReaderAt) getPage(pageIdx int64) ([]byte, error) {
	r.mu.Lock()
	if elem, ok := r.pages[pageIdx]; ok {
		r.ll.MoveToFront(elem)
		data := elem.Value.(*rangeLRUPage).data
		r.mu.Unlock()
		return data, nil
	}
	r.mu.Unlock()

	pageStart := pageIdx * r.pageSize
	if pageStart >= r.size {
		return nil, io.EOF
	}
	pageLen := r.pageSize
	if pageStart+pageLen > r.size {
		pageLen = r.size - pageStart
	}

	pageCtx, pageCancel := context.WithTimeout(r.ctx, ArchiveListTimeout)
	defer pageCancel()

	rc, err := r.openRange(pageCtx, pageStart, pageLen)
	if err != nil {
		return nil, err
	}
	idleRC := guard.NewIdleTimeoutReadCloser(rc, pageCancel, "archive_range", ArchiveListTimeout)
	data, readErr := io.ReadAll(io.LimitReader(idleRC, pageLen))
	_ = idleRC.Close()
	if readErr != nil {
		return nil, readErr
	}
	if len(data) == 0 {
		return nil, io.ErrUnexpectedEOF
	}

	r.bytesFetched.Add(int64(len(data)))
	r.rangeRequests.Add(1)

	r.mu.Lock()
	defer r.mu.Unlock()
	if elem, ok := r.pages[pageIdx]; ok {
		r.ll.MoveToFront(elem)
		return elem.Value.(*rangeLRUPage).data, nil
	}
	for r.ll.Len() >= r.maxPages {
		tail := r.ll.Back()
		if tail == nil {
			break
		}
		r.ll.Remove(tail)
		delete(r.pages, tail.Value.(*rangeLRUPage).pageIdx)
	}
	elem := r.ll.PushFront(&rangeLRUPage{pageIdx: pageIdx, data: data})
	r.pages[pageIdx] = elem
	return data, nil
}

// NewHTTPRangeOpener 基于受控 HTTP 传输器为直链 ResolvedLink 构造分片读取函数；
// 若请求 start > 0 而服务器忽略 Range 回退 200 OK，则显式拒绝对话避免拉取整包。
func NewHTTPRangeOpener(rt http.RoundTripper, lk *driver.ResolvedLink) RangeOpener {
	if lk == nil {
		return nil
	}
	if lk.OpenRange != nil {
		return lk.OpenRange
	}
	targetURL := strings.TrimSpace(lk.URL)
	if targetURL == "" {
		return nil
	}
	if rt == nil {
		rt = &http.Transport{Proxy: nil}
	}
	cli := &http.Client{Transport: rt}
	baseHdr := lk.Header.Clone()

	return func(ctx context.Context, start, length int64) (io.ReadCloser, error) {
		if ctx == nil {
			return nil, errs.WrapWithDetail(errs.ErrCanceled, "vfs", "archive_http_range", "nil_ctx", "禁止传入 nil context", nil)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
		if err != nil {
			return nil, err
		}
		for k, vals := range baseHdr {
			if strings.EqualFold(k, "Range") {
				continue
			}
			for _, v := range vals {
				req.Header.Add(k, v)
			}
		}
		if length > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, start+length-1))
		} else if start > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", start))
		}

		resp, err := cli.Do(req)
		if err != nil {
			return nil, errs.Wrap(errs.ErrNetwork, "vfs", "archive_http_range", err)
		}
		switch resp.StatusCode {
		case http.StatusPartialContent:
			return resp.Body, nil
		case http.StatusOK:
			if start > 0 {
				_ = resp.Body.Close()
				return nil, ErrArchiveUnsupported
			}
			return resp.Body, nil
		case http.StatusRequestedRangeNotSatisfiable:
			_ = resp.Body.Close()
			return io.NopCloser(bytes.NewReader(nil)), nil
		case http.StatusUnauthorized, http.StatusForbidden:
			_ = resp.Body.Close()
			return nil, errs.Wrap(errs.ErrPermission, "vfs", "archive_http_range", fmt.Errorf("HTTP %d", resp.StatusCode))
		default:
			_ = resp.Body.Close()
			return nil, errs.Wrap(errs.ErrNetwork, "vfs", "archive_http_range", fmt.Errorf("HTTP %d", resp.StatusCode))
		}
	}
}

type archiveCountingReader struct {
	r io.Reader
	n atomic.Int64
}

func (c *archiveCountingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.n.Add(int64(n))
	}
	return n, err
}

func (c *archiveCountingReader) Count() int64 {
	return c.n.Load()
}

type bombGuardedReader struct {
	r              io.Reader
	maxOut         int64
	outBytes       int64
	checkRatio     bool
	fixedCompBytes int64
	dynCompBytes   func() int64
}

func (b *bombGuardedReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if n > 0 {
		b.outBytes += int64(n)
		if b.maxOut > 0 && b.outBytes > b.maxOut {
			return n, ErrArchiveBomb
		}
		if b.checkRatio && b.outBytes >= ArchiveBombMinCheckBytes {
			comp := b.fixedCompBytes
			if b.dynCompBytes != nil {
				if d := b.dynCompBytes(); d > comp {
					comp = d
				}
			}
			if comp <= 0 {
				comp = 1
			}
			if b.outBytes > comp*ArchiveMaxCompressionRatio {
				return n, ErrArchiveBomb
			}
		}
	}
	return n, err
}

type multiCloser struct {
	r       io.Reader
	closers []io.Closer
}

func (m *multiCloser) Read(p []byte) (int, error) {
	return m.r.Read(p)
}

func (m *multiCloser) Close() error {
	var firstErr error
	for _, c := range m.closers {
		if c == nil {
			continue
		}
		if err := c.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// ListArchive 无需整包下载即可列出 ZIP（走 EOCD/CD Range 读取）或 TAR/TAR.GZ（有界流扫）的内部目录树。
func ListArchive(ctx context.Context, filename string, size int64, openRange RangeOpener) (ArchiveListResult, error) {
	if ctx == nil {
		return ArchiveListResult{}, errs.WrapWithDetail(errs.ErrCanceled, "vfs", "archive_ls", "nil_ctx", "禁止传入 nil context", nil)
	}
	format, ok := DetectArchiveFormat(filename)
	if !ok {
		return ArchiveListResult{}, ErrArchiveUnsupported
	}
	if openRange == nil {
		return ArchiveListResult{}, ErrArchiveUnsupported
	}
	opCtx, cancel := context.WithTimeout(ctx, ArchiveListTimeout)
	defer cancel()

	switch format {
	case ArchiveFormatZip:
		return listZipArchive(opCtx, size, openRange)
	case ArchiveFormatTar, ArchiveFormatTarGz:
		return listTarArchive(opCtx, format, size, openRange)
	default:
		return ArchiveListResult{}, ErrArchiveUnsupported
	}
}

func listZipArchive(ctx context.Context, size int64, openRange RangeOpener) (ArchiveListResult, error) {
	if size <= 0 {
		return ArchiveListResult{}, ErrArchiveUnsupported
	}
	ra := NewRangeReaderAt(ctx, size, openRange)
	zr, err := zip.NewReader(ra, size)
	if err != nil {
		if errors.Is(err, ErrArchiveUnsupported) {
			return ArchiveListResult{}, err
		}
		return ArchiveListResult{}, fmt.Errorf("vfs: 解析 ZIP 目录失败: %w", err)
	}

	res := ArchiveListResult{
		Format:     ArchiveFormatZip,
		Entries:    make([]ArchiveEntry, 0, minInt(len(zr.File), 1024)),
		BytesRead:  ra.BytesFetched(),
		RangeCalls: ra.RangeRequests(),
	}

	for _, f := range zr.File {
		if len(res.Entries) >= ArchiveMaxEntries {
			res.Truncated = true
			break
		}
		rawName := strings.TrimSpace(f.Name)
		if rawName == "./" || rawName == "." || rawName == "/" {
			continue
		}
		cleanPath, slipErr := SanitizeArchiveMemberPath(f.Name)
		if slipErr != nil {
			return ArchiveListResult{}, slipErr
		}
		isDir := f.FileInfo().IsDir() || strings.HasSuffix(strings.ReplaceAll(f.Name, `\`, "/"), "/")
		res.Entries = append(res.Entries, ArchiveEntry{
			Name:           stdpath.Base(cleanPath),
			Path:           cleanPath,
			Size:           int64(f.UncompressedSize64),
			CompressedSize: int64(f.CompressedSize64),
			IsDir:          isDir,
			ModTime:        f.Modified.Unix(),
		})
	}
	return res, nil
}

func listTarArchive(ctx context.Context, format ArchiveFormat, size int64, openRange RangeOpener) (ArchiveListResult, error) {
	rc, err := openRange(ctx, 0, size)
	if err != nil {
		return ArchiveListResult{}, err
	}
	idleRC := guard.NewIdleTimeoutReadCloser(rc, func() {}, "archive_tar_ls", ArchiveListTimeout)
	defer idleRC.Close()

	cr := &archiveCountingReader{r: idleRC}
	var tr *tar.Reader
	if format == ArchiveFormatTarGz {
		gz, gErr := gzip.NewReader(cr)
		if gErr != nil {
			return ArchiveListResult{}, fmt.Errorf("vfs: 解压 TAR.GZ 头失败: %w", gErr)
		}
		defer gz.Close()
		tr = tar.NewReader(&bombGuardedReader{
			r:            gz,
			maxOut:       4 * ArchiveMaxExtractBytes,
			checkRatio:   true,
			dynCompBytes: cr.Count,
		})
	} else {
		tr = tar.NewReader(&bombGuardedReader{
			r:          cr,
			maxOut:     4 * ArchiveMaxExtractBytes,
			checkRatio: false,
		})
	}

	res := ArchiveListResult{
		Format:  format,
		Entries: make([]ArchiveEntry, 0, 128),
	}

	for {
		if ctx.Err() != nil {
			if len(res.Entries) > 0 {
				res.Truncated = true
				break
			}
			return ArchiveListResult{}, ctx.Err()
		}
		hdr, tErr := tr.Next()
		if errors.Is(tErr, io.EOF) {
			break
		}
		if tErr != nil {
			if errors.Is(tErr, ErrArchiveBomb) {
				return ArchiveListResult{}, ErrArchiveBomb
			}
			if len(res.Entries) > 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
				res.Truncated = true
				break
			}
			return ArchiveListResult{}, fmt.Errorf("vfs: 读取 TAR 成员失败: %w", tErr)
		}
		if hdr.Typeflag == tar.TypeXHeader || hdr.Typeflag == tar.TypeXGlobalHeader || hdr.Typeflag == tar.TypeGNULongName || hdr.Typeflag == tar.TypeGNULongLink {
			continue
		}
		trimmed := strings.TrimSpace(strings.ReplaceAll(hdr.Name, `\`, "/"))
		if trimmed == "." || trimmed == "./" || trimmed == "" || trimmed == "/" {
			continue
		}
		cleanPath, slipErr := SanitizeArchiveMemberPath(hdr.Name)
		if slipErr != nil {
			return ArchiveListResult{}, slipErr
		}
		if len(res.Entries) >= ArchiveMaxEntries {
			res.Truncated = true
			break
		}
		isDir := hdr.Typeflag == tar.TypeDir || strings.HasSuffix(trimmed, "/")
		res.Entries = append(res.Entries, ArchiveEntry{
			Name:           stdpath.Base(cleanPath),
			Path:           cleanPath,
			Size:           hdr.Size,
			CompressedSize: hdr.Size,
			IsDir:          isDir,
			ModTime:        hdr.ModTime.Unix(),
		})
	}
	res.BytesRead = cr.Count()
	res.RangeCalls = 1
	return res, nil
}

// OpenArchiveEntry 按需只读打开归档中的单个常规文件流，强制执行 512 MiB 与 100:1 炸弹熔断及路径穿越校验。
func OpenArchiveEntry(ctx context.Context, filename string, size int64, openRange RangeOpener, memberPath string, maxBytes int64) (io.ReadCloser, ArchiveEntry, error) {
	if ctx == nil {
		return nil, ArchiveEntry{}, errs.WrapWithDetail(errs.ErrCanceled, "vfs", "archive_open", "nil_ctx", "禁止传入 nil context", nil)
	}
	format, ok := DetectArchiveFormat(filename)
	if !ok {
		return nil, ArchiveEntry{}, ErrArchiveUnsupported
	}
	if openRange == nil {
		return nil, ArchiveEntry{}, ErrArchiveUnsupported
	}
	cleanTarget, err := SanitizeArchiveMemberPath(memberPath)
	if err != nil {
		return nil, ArchiveEntry{}, err
	}
	if maxBytes <= 0 || maxBytes > ArchiveMaxExtractBytes {
		maxBytes = ArchiveMaxExtractBytes
	}

	switch format {
	case ArchiveFormatZip:
		return openZipMember(ctx, size, openRange, cleanTarget, maxBytes)
	case ArchiveFormatTar, ArchiveFormatTarGz:
		return openTarMember(ctx, format, size, openRange, cleanTarget, maxBytes)
	default:
		return nil, ArchiveEntry{}, ErrArchiveUnsupported
	}
}

func openZipMember(ctx context.Context, size int64, openRange RangeOpener, cleanTarget string, maxBytes int64) (io.ReadCloser, ArchiveEntry, error) {
	if size <= 0 {
		return nil, ArchiveEntry{}, ErrArchiveUnsupported
	}
	ra := NewRangeReaderAt(ctx, size, openRange)
	zr, err := zip.NewReader(ra, size)
	if err != nil {
		return nil, ArchiveEntry{}, fmt.Errorf("vfs: 解析 ZIP 目录失败: %w", err)
	}

	var matched *zip.File
	for _, f := range zr.File {
		cp, sErr := SanitizeArchiveMemberPath(f.Name)
		if sErr != nil {
			continue
		}
		if cp == cleanTarget {
			matched = f
			break
		}
	}
	if matched == nil {
		return nil, ArchiveEntry{}, ErrArchiveEntryNotFound
	}
	if matched.FileInfo().IsDir() || strings.HasSuffix(strings.ReplaceAll(matched.Name, `\`, "/"), "/") {
		return nil, ArchiveEntry{}, errs.WrapWithDetail(errs.ErrIsDir, "vfs", "archive_open", "entry_is_dir", "不能直接打开归档内的文件夹", nil)
	}
	if matched.UncompressedSize64 > uint64(maxBytes) {
		return nil, ArchiveEntry{}, ErrArchiveBomb
	}
	checkRatio := matched.Method != zip.Store
	if checkRatio && int64(matched.UncompressedSize64) >= ArchiveBombMinCheckBytes {
		comp := int64(matched.CompressedSize64)
		if comp <= 0 {
			comp = 1
		}
		if int64(matched.UncompressedSize64) > comp*ArchiveMaxCompressionRatio {
			return nil, ArchiveEntry{}, ErrArchiveBomb
		}
	}

	rawStream, err := matched.Open()
	if err != nil {
		return nil, ArchiveEntry{}, err
	}
	guarded := &bombGuardedReader{
		r:              rawStream,
		maxOut:         maxBytes,
		checkRatio:     checkRatio,
		fixedCompBytes: int64(matched.CompressedSize64),
	}
	ent := ArchiveEntry{
		Name:           stdpath.Base(cleanTarget),
		Path:           cleanTarget,
		Size:           int64(matched.UncompressedSize64),
		CompressedSize: int64(matched.CompressedSize64),
		IsDir:          false,
		ModTime:        matched.Modified.Unix(),
	}
	return &multiCloser{
		r:       guarded,
		closers: []io.Closer{rawStream},
	}, ent, nil
}

func openTarMember(ctx context.Context, format ArchiveFormat, size int64, openRange RangeOpener, cleanTarget string, maxBytes int64) (io.ReadCloser, ArchiveEntry, error) {
	rc, err := openRange(ctx, 0, size)
	if err != nil {
		return nil, ArchiveEntry{}, err
	}
	idleRC := guard.NewIdleTimeoutReadCloser(rc, func() {}, "archive_tar_open", ArchiveListTimeout)
	cr := &archiveCountingReader{r: idleRC}

	var closers []io.Closer
	var baseReader io.Reader = cr
	if format == ArchiveFormatTarGz {
		gz, gErr := gzip.NewReader(cr)
		if gErr != nil {
			_ = idleRC.Close()
			return nil, ArchiveEntry{}, fmt.Errorf("vfs: 解压 TAR.GZ 头失败: %w", gErr)
		}
		closers = append(closers, gz)
		baseReader = &bombGuardedReader{
			r:            gz,
			maxOut:       4 * ArchiveMaxExtractBytes,
			checkRatio:   true,
			dynCompBytes: cr.Count,
		}
	}
	closers = append(closers, idleRC)

	closeAll := func() {
		for _, c := range closers {
			if c != nil {
				_ = c.Close()
			}
		}
	}

	tr := tar.NewReader(baseReader)
	for {
		hdr, tErr := tr.Next()
		if errors.Is(tErr, io.EOF) {
			closeAll()
			return nil, ArchiveEntry{}, ErrArchiveEntryNotFound
		}
		if tErr != nil {
			closeAll()
			if errors.Is(tErr, ErrArchiveBomb) {
				return nil, ArchiveEntry{}, ErrArchiveBomb
			}
			return nil, ArchiveEntry{}, tErr
		}
		if hdr.Typeflag == tar.TypeXHeader || hdr.Typeflag == tar.TypeXGlobalHeader || hdr.Typeflag == tar.TypeGNULongName || hdr.Typeflag == tar.TypeGNULongLink {
			continue
		}
		cp, sErr := SanitizeArchiveMemberPath(hdr.Name)
		if sErr != nil {
			continue
		}
		if cp != cleanTarget {
			continue
		}
		if hdr.Typeflag == tar.TypeDir {
			closeAll()
			return nil, ArchiveEntry{}, errs.WrapWithDetail(errs.ErrIsDir, "vfs", "archive_open", "entry_is_dir", "不能直接打开归档内的文件夹", nil)
		}
		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
			closeAll()
			return nil, ArchiveEntry{}, ErrArchiveSlip
		}
		if hdr.Size > maxBytes {
			closeAll()
			return nil, ArchiveEntry{}, ErrArchiveBomb
		}
		guarded := &bombGuardedReader{
			r:            tr,
			maxOut:       maxBytes,
			checkRatio:   format == ArchiveFormatTarGz,
			dynCompBytes: cr.Count,
		}
		ent := ArchiveEntry{
			Name:           stdpath.Base(cleanTarget),
			Path:           cleanTarget,
			Size:           hdr.Size,
			CompressedSize: hdr.Size,
			IsDir:          false,
			ModTime:        hdr.ModTime.Unix(),
		}
		return &multiCloser{
			r:       guarded,
			closers: closers,
		}, ent, nil
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
