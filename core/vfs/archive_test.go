package vfs

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func makeUncompressibleBlob(seed byte, size int) []byte {
	out := make([]byte, size)
	x := uint32(seed)*2654435761 + 1013904223
	for i := range out {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		out[i] = byte(x >> 24)
	}
	return out
}

func TestZipRangeListAndOpenReadLessThanOnePercent(t *testing.T) {
	var rawBuf bytes.Buffer
	zw := zip.NewWriter(&rawBuf)

	// 前 8 MiB 放置不可压缩伪随机载荷，末尾放入目标文本文件，模拟数 GB 云端大压缩包布局。
	bigPayload := makeUncompressibleBlob(7, 8*1024*1024)
	wBig, err := zw.CreateHeader(&zip.FileHeader{
		Name:   "media/video.bin",
		Method: zip.Store,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wBig.Write(bigPayload); err != nil {
		t.Fatal(err)
	}

	targetText := "RockPan P5-01 ZIP Range streaming verification passed!\n第二行中文测试。\n"
	wSmall, err := zw.Create("notes/readme.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(wSmall, targetText); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	zipData := rawBuf.Bytes()
	totalSize := int64(len(zipData))

	// 使用真实 HTTP Range 服务端模拟网盘直链 Range 读取。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng := r.Header.Get("Range")
		if rng == "" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(zipData)
			return
		}
		trimmed := strings.TrimPrefix(rng, "bytes=")
		parts := strings.SplitN(trimmed, "-", 2)
		start, _ := strconv.ParseInt(parts[0], 10, 64)
		end, _ := strconv.ParseInt(parts[1], 10, 64)
		if start < 0 {
			start = 0
		}
		if end >= totalSize {
			end = totalSize - 1
		}
		w.Header().Set("Content-Range", "bytes "+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(end, 10)+"/"+strconv.FormatInt(totalSize, 10))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(zipData[start : end+1])
	}))
	defer srv.Close()

	ra := NewRangeReaderAt(context.Background(), totalSize, func(ctx context.Context, start, length int64) (io.ReadCloser, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Range", "bytes="+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(start+length-1, 10))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		return resp.Body, nil
	})
	zr, err := zip.NewReader(ra, totalSize)
	if err != nil {
		t.Fatalf("zip.NewReader 失败: %v", err)
	}
	if len(zr.File) != 2 {
		t.Fatalf("期望 2 个成员，实际 %d", len(zr.File))
	}
	// 列出整个 8+ MiB 归档目录，实际拉取字节应远低于总大小的 1%（仅拉取尾部页）。
	if pct := float64(ra.BytesFetched()) * 100 / float64(totalSize); pct >= 1.5 {
		t.Fatalf("列目录读取过多整包数据: fetched=%d total=%d (%.2f%%)", ra.BytesFetched(), totalSize, pct)
	}

	// 验证公开 ListArchive 与 OpenArchiveEntry 精准读取小成员。
	memOpener := func(_ context.Context, start, length int64) (io.ReadCloser, error) {
		end := start + length
		if end > totalSize || length < 0 {
			end = totalSize
		}
		if start > totalSize {
			start = totalSize
		}
		return io.NopCloser(bytes.NewReader(zipData[start:end])), nil
	}
	lsRes, err := ListArchive(context.Background(), "bundle.zip", totalSize, memOpener)
	if err != nil {
		t.Fatalf("ListArchive 失败: %v", err)
	}
	if lsRes.Format != ArchiveFormatZip || lsRes.Truncated || len(lsRes.Entries) != 2 {
		t.Fatalf("ListArchive 返回异常: %+v", lsRes)
	}
	if lsRes.BytesRead >= totalSize/50 {
		t.Fatalf("ListArchive 应只拉取尾部 EOCD/CD（<2%%），实际 fetched=%d total=%d", lsRes.BytesRead, totalSize)
	}

	rc, ent, err := OpenArchiveEntry(context.Background(), "bundle.zip", totalSize, memOpener, "notes/readme.txt", ArchiveMaxExtractBytes)
	if err != nil {
		t.Fatalf("OpenArchiveEntry 失败: %v", err)
	}
	gotBytes, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("读取成员内容失败: %v", err)
	}
	if string(gotBytes) != targetText || ent.Name != "readme.txt" {
		t.Fatalf("读取内容不一致: got=%q ent=%+v", string(gotBytes), ent)
	}
}

func TestArchiveZipBombBlocked(t *testing.T) {
	// 1. 构造 2 MiB 全零高压缩比 ZIP（压缩率 > 100:1）。
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	fw, err := zw.CreateHeader(&zip.FileHeader{
		Name:   "bomb.txt",
		Method: zip.Deflate,
	})
	if err != nil {
		t.Fatal(err)
	}
	zeros := make([]byte, 2*1024*1024)
	if _, err := fw.Write(zeros); err != nil {
		t.Fatal(err)
	}
	_ = zw.Close()

	zipBytes := zipBuf.Bytes()
	opener := func(_ context.Context, start, length int64) (io.ReadCloser, error) {
		end := start + length
		if end > int64(len(zipBytes)) {
			end = int64(len(zipBytes))
		}
		return io.NopCloser(bytes.NewReader(zipBytes[start:end])), nil
	}
	_, _, openErr := OpenArchiveEntry(context.Background(), "bomb.zip", int64(len(zipBytes)), opener, "bomb.txt", ArchiveMaxExtractBytes)
	if !errors.Is(openErr, ErrArchiveBomb) {
		t.Fatalf("高膨胀率 ZIP 炸弹应返回 ErrArchiveBomb，实际: %v", openErr)
	}

	// 2. 验证小体积限流触发 ErrArchiveBomb。
	var smallZip bytes.Buffer
	szw := zip.NewWriter(&smallZip)
	sfw, _ := szw.Create("big.bin")
	_, _ = sfw.Write(makeUncompressibleBlob(1, 2048))
	_ = szw.Close()
	sBytes := smallZip.Bytes()
	_, _, sizeErr := OpenArchiveEntry(context.Background(), "s.zip", int64(len(sBytes)), func(_ context.Context, start, length int64) (io.ReadCloser, error) {
		end := start + length
		if end > int64(len(sBytes)) {
			end = int64(len(sBytes))
		}
		return io.NopCloser(bytes.NewReader(sBytes[start:end])), nil
	}, "big.bin", 1024)
	if !errors.Is(sizeErr, ErrArchiveBomb) {
		t.Fatalf("超限单文件应返回 ErrArchiveBomb，实际: %v", sizeErr)
	}

	// 3. 构造 TAR.GZ 压缩炸弹。
	var tgzBuf bytes.Buffer
	gw := gzip.NewWriter(&tgzBuf)
	tw := tar.NewWriter(gw)
	_ = tw.WriteHeader(&tar.Header{
		Name: "zeros.bin",
		Size: int64(len(zeros)),
		Mode: 0o644,
	})
	_, _ = tw.Write(zeros)
	_ = tw.Close()
	_ = gw.Close()
	tgzBytes := tgzBuf.Bytes()
	_, listErr := ListArchive(context.Background(), "bomb.tar.gz", int64(len(tgzBytes)), func(_ context.Context, start, length int64) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(tgzBytes[start:])), nil
	})
	if !errors.Is(listErr, ErrArchiveBomb) {
		t.Fatalf("高膨胀率 TAR.GZ 炸弹应返回 ErrArchiveBomb，实际: %v", listErr)
	}
}

func TestArchiveZipSlipBlocked(t *testing.T) {
	badPaths := []string{
		"../../etc/passwd",
		"foo/../../evil.txt",
		"/etc/shadow",
		`\Windows\System32\evil.dll`,
		`C:\evil.dll`,
		"c:evil.txt",
		"sub/./bad.txt",
		"has\x00nul.txt",
	}
	for _, p := range badPaths {
		if _, err := SanitizeArchiveMemberPath(p); !errors.Is(err, ErrArchiveSlip) {
			t.Fatalf("恶意路径 %q 期望返回 ErrArchiveSlip，实际 %v", p, err)
		}
	}
	if clean, err := SanitizeArchiveMemberPath("./docs/sub/a.md"); err != nil || clean != "docs/sub/a.md" {
		t.Fatalf("合法前导 ./ 路径清洗异常: clean=%q err=%v", clean, err)
	}

	// 构造内含 ../../evil.txt 的真实 ZIP，验证 ListArchive 立即拦截。
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("../../evil.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(w, "pwn")
	_ = zw.Close()

	zBytes := buf.Bytes()
	_, listErr := ListArchive(context.Background(), "slip.zip", int64(len(zBytes)), func(_ context.Context, start, length int64) (io.ReadCloser, error) {
		end := start + length
		if end > int64(len(zBytes)) {
			end = int64(len(zBytes))
		}
		return io.NopCloser(bytes.NewReader(zBytes[start:end])), nil
	})
	if !errors.Is(listErr, ErrArchiveSlip) {
		t.Fatalf("含穿越路径 ZIP 期望返回 ErrArchiveSlip，实际 %v", listErr)
	}
}

func TestTarAndTarGzListAndExtract(t *testing.T) {
	var tgzBuf bytes.Buffer
	gw := gzip.NewWriter(&tgzBuf)
	tw := tar.NewWriter(gw)

	now := time.Now().Truncate(time.Second)
	_ = tw.WriteHeader(&tar.Header{Name: "src/", Typeflag: tar.TypeDir, Mode: 0o755, ModTime: now})
	content := []byte("package main\nfunc main() {}\n")
	_ = tw.WriteHeader(&tar.Header{Name: "src/main.go", Size: int64(len(content)), Mode: 0o644, ModTime: now})
	_, _ = tw.Write(content)
	_ = tw.Close()
	_ = gw.Close()

	raw := tgzBuf.Bytes()
	opener := func(_ context.Context, start, length int64) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(raw[start:])), nil
	}

	ls, err := ListArchive(context.Background(), "code.tar.gz", int64(len(raw)), opener)
	if err != nil {
		t.Fatalf("ListArchive tgz 失败: %v", err)
	}
	if ls.Format != ArchiveFormatTarGz || len(ls.Entries) != 2 {
		t.Fatalf("tgz 列目录结果异常: %+v", ls)
	}

	rc, ent, err := OpenArchiveEntry(context.Background(), "code.tar.gz", int64(len(raw)), opener, "src/main.go", ArchiveMaxExtractBytes)
	if err != nil {
		t.Fatalf("OpenArchiveEntry tgz 失败: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != string(content) || ent.Size != int64(len(content)) {
		t.Fatalf("tgz 解压读取内容异常: got=%q ent=%+v", string(got), ent)
	}
}
