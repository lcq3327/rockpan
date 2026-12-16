package api

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

type archiveRangeMockDriver struct {
	*fakedriver.FakeDriver
	mu       sync.RWMutex
	urlFiles map[string]archiveURLTarget
}

type archiveURLTarget struct {
	url  string
	size int64
}

func newArchiveRangeMockDriver(accountID, name string) *archiveRangeMockDriver {
	return &archiveRangeMockDriver{
		FakeDriver: fakedriver.New(accountID, name, nil),
		urlFiles:   make(map[string]archiveURLTarget),
	}
}

func (d *archiveRangeMockDriver) setURLFile(path string, targetURL string, size int64) {
	d.mu.Lock()
	d.urlFiles[path] = archiveURLTarget{url: targetURL, size: size}
	d.mu.Unlock()
}

func (d *archiveRangeMockDriver) ResolveLink(ctx context.Context, path string, hdr http.Header) (*driver.ResolvedLink, error) {
	d.mu.RLock()
	tgt, ok := d.urlFiles[path]
	d.mu.RUnlock()
	if ok {
		return &driver.ResolvedLink{
			URL:           tgt.url,
			ContentLength: tgt.size,
		}, nil
	}
	return d.FakeDriver.ResolveLink(ctx, path, hdr)
}

type archiveTestEnv struct {
	st     *store.Store
	vl     *vault.Vault
	vfs    *vfs.VFS
	srv    *Server
	srcDrv *archiveRangeMockDriver
	dstDrv *fakedriver.FakeDriver
	roDrv  *fakedriver.FakeDriver
}

func setupArchiveTestEnv(t *testing.T) *archiveTestEnv {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()

	st, err := store.Open(ctx, filepath.Join(tmp, "archive_api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	memSeal, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	vl := vault.New(memSeal)
	env, err := vl.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	}); err != nil {
		t.Fatal(err)
	}

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	srcDrv := newArchiveRangeMockDriver("acc-src", "Quark")
	dstDrv := fakedriver.New("acc-dst", "BaiduNetdisk", nil)
	roDrv := fakedriver.New("acc-ro", "Quark", nil)

	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-src", Driver: "Quark", Label: "源网盘", PrimaryDriver: "Quark", Status: "ok"},
		store.Mount{ID: "mnt-src", AccountID: "acc-src", VFSPath: "/src", Profile: vfs.ProfileDocs},
		srcDrv,
	)
	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-dst", Driver: "BaiduNetdisk", Label: "目标网盘", PrimaryDriver: "BaiduNetdisk", Status: "ok"},
		store.Mount{ID: "mnt-dst", AccountID: "acc-dst", VFSPath: "/dst", Profile: vfs.ProfileDocs},
		dstDrv,
	)
	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-ro", Driver: "Quark", Label: "只读网盘", PrimaryDriver: "Quark", Status: "ok"},
		store.Mount{ID: "mnt-ro", AccountID: "acc-ro", VFSPath: "/ro", Profile: vfs.ProfileDocs, ReadOnly: true},
		roDrv,
	)

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		VFS:        v,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })

	return &archiveTestEnv{
		st:     st,
		vl:     vl,
		vfs:    v,
		srv:    srv,
		srcDrv: srcDrv,
		dstDrv: dstDrv,
		roDrv:  roDrv,
	}
}

func (e *archiveTestEnv) doReq(t *testing.T, method, path string, body any) (int, http.Header, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.srv.BaseURL()+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.srv.AuthKey())
	req.Header.Set("X-RockPan-Client", "webview")
	req.Header.Set("Origin", e.srv.BaseURL())
	cli := &http.Client{Timeout: 15 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, raw
}

func buildValid1x1PNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 12, G: 120, B: 240, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type zipEntrySpec struct {
	name   string
	data   []byte
	method uint16
}

func buildZipBytes(t *testing.T, files []zipEntrySpec) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, spec := range files {
		hdr := &zip.FileHeader{
			Name:     spec.name,
			Method:   spec.method,
			Modified: time.Unix(1730000000, 0),
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(spec.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func buildTarGzBytes(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, data := range files {
		hdr := &tar.Header{
			Name:    name,
			Mode:    0o644,
			Size:    int64(len(data)),
			ModTime: time.Unix(1730000000, 0),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestP5ArchiveRouterDispatch(t *testing.T) {
	env := setupArchiveTestEnv(t)

	wrongMethods := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/drives/acc-src/archive/ls?path=/a.zip"},
		{http.MethodPost, "/api/drives/acc-src/archive/preview?path=/a.zip&entry=a.txt"},
		{http.MethodGet, "/api/drives/acc-src/archive/extract"},
	}
	for _, tc := range wrongMethods {
		code, _, _ := env.doReq(t, tc.method, tc.path, nil)
		if code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s 状态码 = %d，期望 405 Method Not Allowed", tc.method, tc.path, code)
		}
	}

	// 未知网盘 ID 应已脱离 501 桩，正常路由进 handler 返回 404。
	code, _, _ := env.doReq(t, http.MethodGet, "/api/drives/missing-drive/archive/ls?path=/a.zip", nil)
	if code == http.StatusNotImplemented || code != http.StatusNotFound {
		t.Fatalf("GET unknown drive archive/ls = %d，期望 404 (非 501)", code)
	}

	// 保险箱锁定状态下所有 P5-01 接口应受 423 Locked 守卫拦截。
	env.vl.Lock()
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/drives/acc-src/archive/ls?path=/a.zip"},
		{http.MethodGet, "/api/drives/acc-src/archive/preview?path=/a.zip&entry=a.txt"},
		{http.MethodPost, "/api/drives/acc-src/archive/extract"},
	} {
		lockCode, _, _ := env.doReq(t, tc.method, tc.path, nil)
		if lockCode != http.StatusLocked {
			t.Fatalf("保险箱锁定时 %s %s = %d，期望 423 Locked", tc.method, tc.path, lockCode)
		}
	}
}

func TestArchiveAPIListPreviewAndSecurityGuards(t *testing.T) {
	ctx := context.Background()
	env := setupArchiveTestEnv(t)

	pngBytes := buildValid1x1PNG(t)
	bigPayload := bytes.Repeat([]byte("A"), 12*1024*1024+131)
	bigZip := buildZipBytes(t, []zipEntrySpec{
		{name: "filler.bin", data: bigPayload, method: zip.Store},
		{name: "docs/readme.txt", data: []byte("hello from range zip"), method: zip.Deflate},
		{name: "pix.png", data: pngBytes, method: zip.Store},
		{name: "evil/page.html", data: []byte("<html><script>alert(1)</script></html>"), method: zip.Deflate},
		{name: "evil/icon.svg", data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), method: zip.Deflate},
		{name: "evil/fake_png.png", data: []byte("<html><body>not png</body></html>"), method: zip.Deflate},
	})

	var servedBytes atomic.Int64
	var rangeCalls atomic.Int64
	rangeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			rangeCalls.Add(1)
		}
		cw := &countingResponseWriter{ResponseWriter: w, n: &servedBytes}
		http.ServeContent(cw, r, "big.zip", time.Unix(1730000000, 0), bytes.NewReader(bigZip))
	}))
	t.Cleanup(rangeSrv.Close)

	// 在 FakeDriver 创建占位元信息，并覆盖 ResolveLink 为 HTTP Range 直链。
	if err := env.srcDrv.Put(ctx, "/", "big.zip", bytes.NewReader(make([]byte, len(bigZip))), int64(len(bigZip)), time.Now()); err != nil {
		t.Fatal(err)
	}
	env.srcDrv.setURLFile("/big.zip", rangeSrv.URL+"/big.zip", int64(len(bigZip)))

	// 1. 免整包列表：HTTP 读取流量必须 < 1%
	code, _, body := env.doReq(t, http.MethodGet, "/api/drives/acc-src/archive/ls?path=/big.zip", nil)
	if code != http.StatusOK {
		t.Fatalf("GET archive/ls = %d, body=%s", code, string(body))
	}
	var lsResp struct {
		OK          bool               `json:"ok"`
		Format      string             `json:"format"`
		Entries     []vfs.ArchiveEntry `json:"entries"`
		BytesRead   int64              `json:"bytes_read"`
		RangeCalls  int64              `json:"range_calls"`
	}
	if err := json.Unmarshal(body, &lsResp); err != nil {
		t.Fatal(err)
	}
	if !lsResp.OK || lsResp.Format != "zip" || len(lsResp.Entries) != 6 {
		t.Fatalf("unexpected archive/ls response: %+v", lsResp)
	}
	if got, limit := servedBytes.Swap(0), int64(len(bigZip))/100; got <= 0 || got >= limit {
		t.Fatalf("HTTP Range 列目录拉取字节 %d 未严格小于整包 1%% (%d)", got, limit)
	}
	if rangeCalls.Load() == 0 {
		t.Fatalf("期望通过 HTTP Range 分片读取，实测 rangeCalls=0")
	}

	// 2. 在线沙箱预览（text / PNG / HEAD）各自仅按 Range 拉取，远低于整包 1%
	code, hdr, body := env.doReq(t, http.MethodGet, "/api/drives/acc-src/archive/preview?path=/big.zip&entry=docs/readme.txt", nil)
	if code != http.StatusOK || string(body) != "hello from range zip" {
		t.Fatalf("text preview failed: code=%d body=%q", code, string(body))
	}
	if hdr.Get("X-Content-Type-Options") != "nosniff" || hdr.Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("missing sandbox headers on archive preview: %v", hdr)
	}
	if got, limit := servedBytes.Swap(0), int64(len(bigZip))/100; got <= 0 || got >= limit {
		t.Fatalf("文本预览 HTTP Range 流量 %d 超出整包 1%% (%d)", got, limit)
	}

	code, hdr, body = env.doReq(t, http.MethodGet, "/api/drives/acc-src/archive/preview?path=/big.zip&entry=pix.png", nil)
	if code != http.StatusOK || !bytes.Equal(body, pngBytes) {
		t.Fatalf("png preview failed: code=%d len=%d", code, len(body))
	}
	if hdr.Get("Content-Type") != "image/png" || hdr.Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("unexpected png headers: %v", hdr)
	}
	if got, limit := servedBytes.Swap(0), int64(len(bigZip))/100; got <= 0 || got >= limit {
		t.Fatalf("图片预览 HTTP Range 流量 %d 超出整包 1%% (%d)", got, limit)
	}

	code, hdr, body = env.doReq(t, http.MethodHead, "/api/drives/acc-src/archive/preview?path=/big.zip&entry=pix.png", nil)
	if code != http.StatusOK || len(body) != 0 || hdr.Get("Content-Length") != strconv.Itoa(len(pngBytes)) {
		t.Fatalf("HEAD preview failed: code=%d bodyLen=%d cl=%q", code, len(body), hdr.Get("Content-Length"))
	}
	if got, limit := servedBytes.Swap(0), int64(len(bigZip))/100; got >= limit {
		t.Fatalf("HEAD 预览 HTTP Range 流量 %d 超出整包 1%% (%d)", got, limit)
	}

	// 3. 安全拦截：HTML / SVG / 伪装 PNG 均返回 415
	for _, blocked := range []string{"evil/page.html", "evil/icon.svg", "evil/fake_png.png"} {
		bCode, _, _ := env.doReq(t, http.MethodGet, "/api/drives/acc-src/archive/preview?path=/big.zip&entry="+blocked, nil)
		if bCode != http.StatusUnsupportedMediaType {
			t.Fatalf("preview(%s) = %d，期望 415 Unsupported Media Type", blocked, bCode)
		}
	}

	// 4. Zip Slip 拦截返回 400
	slipCode, _, slipBody := env.doReq(t, http.MethodGet, "/api/drives/acc-src/archive/preview?path=/big.zip&entry=../../etc/passwd", nil)
	if slipCode != http.StatusBadRequest || !strings.Contains(string(slipBody), "archive_slip") {
		t.Fatalf("entry traversal = %d body=%s，期望 400 archive_slip", slipCode, string(slipBody))
	}
	slipZip := buildZipBytes(t, []zipEntrySpec{
		{name: "../outside.txt", data: []byte("slip"), method: zip.Store},
	})
	if err := env.srcDrv.Put(ctx, "/", "slip.zip", bytes.NewReader(slipZip), int64(len(slipZip)), time.Now()); err != nil {
		t.Fatal(err)
	}
	slipZipCode, _, slipZipBody := env.doReq(t, http.MethodGet, "/api/drives/acc-src/archive/ls?path=/slip.zip", nil)
	if slipZipCode != http.StatusBadRequest || !strings.Contains(string(slipZipBody), "archive_slip") {
		t.Fatalf("slip.zip ls = %d body=%s，期望 400 archive_slip", slipZipCode, string(slipZipBody))
	}

	// 5. Zip Bomb（>100:1 膨胀率且 >64 KiB）拦截返回 422
	bombZip := buildZipBytes(t, []zipEntrySpec{
		{name: "zero.txt", data: make([]byte, 2*1024*1024), method: zip.Deflate},
	})
	if err := env.srcDrv.Put(ctx, "/", "bomb.zip", bytes.NewReader(bombZip), int64(len(bombZip)), time.Now()); err != nil {
		t.Fatal(err)
	}
	bombCode, _, bombBody := env.doReq(t, http.MethodGet, "/api/drives/acc-src/archive/preview?path=/bomb.zip&entry=zero.txt", nil)
	if bombCode != http.StatusUnprocessableEntity || !strings.Contains(string(bombBody), "archive_bomb") {
		t.Fatalf("bomb.zip preview = %d body=%s，期望 422 archive_bomb", bombCode, string(bombBody))
	}

	// 6. .tar.gz 在线列举与单文件预览
	tgzBytes := buildTarGzBytes(t, map[string][]byte{
		"notes/a.txt": []byte("tarball-text"),
	})
	if err := env.srcDrv.Put(ctx, "/", "sample.tar.gz", bytes.NewReader(tgzBytes), int64(len(tgzBytes)), time.Now()); err != nil {
		t.Fatal(err)
	}
	tCode, _, tBody := env.doReq(t, http.MethodGet, "/api/drives/acc-src/archive/ls?path=/sample.tar.gz", nil)
	if tCode != http.StatusOK || !strings.Contains(string(tBody), "tar.gz") || !strings.Contains(string(tBody), "notes/a.txt") {
		t.Fatalf("sample.tar.gz ls failed: code=%d body=%s", tCode, string(tBody))
	}
	tpCode, _, tpBody := env.doReq(t, http.MethodGet, "/api/drives/acc-src/archive/preview?path=/sample.tar.gz&entry=notes/a.txt", nil)
	if tpCode != http.StatusOK || string(tpBody) != "tarball-text" {
		t.Fatalf("sample.tar.gz preview failed: code=%d body=%q", tpCode, string(tpBody))
	}
}

func TestArchiveAPIExtractCloudAndLocal(t *testing.T) {
	ctx := context.Background()
	env := setupArchiveTestEnv(t)

	zipV1 := buildZipBytes(t, []zipEntrySpec{
		{name: "docs/nested/note.txt", data: []byte("nested-v1"), method: zip.Deflate},
		{name: "top.txt", data: []byte("top-v1"), method: zip.Deflate},
	})
	if err := env.srcDrv.Put(ctx, "/", "pack.zip", bytes.NewReader(zipV1), int64(len(zipV1)), time.Now()); err != nil {
		t.Fatal(err)
	}

	// 1. 解压到云端（含多级子目录）+ op_log 记录校验
	code, _, body := env.doReq(t, http.MethodPost, "/api/drives/acc-src/archive/extract", map[string]any{
		"archive_path":    "/pack.zip",
		"entries":         []string{"docs", "top.txt"},
		"target_kind":     "cloud",
		"target_drive_id": "acc-dst",
		"target_dir":      "/out",
		"on_conflict":     "rename",
	})
	if code != http.StatusOK {
		t.Fatalf("cloud extract failed: code=%d body=%s", code, string(body))
	}
	var exResp struct {
		OK        bool   `json:"ok"`
		BatchID   string `json:"batch_id"`
		Extracted int    `json:"extracted"`
		Skipped   int    `json:"skipped"`
	}
	if err := json.Unmarshal(body, &exResp); err != nil {
		t.Fatal(err)
	}
	if !exResp.OK || exResp.Extracted != 2 || exResp.Skipped != 0 || exResp.BatchID == "" {
		t.Fatalf("unexpected cloud extract resp: %+v", exResp)
	}
	gotNested, okNested := readFakeBytes(t, env.dstDrv, "/out/docs/nested/note.txt")
	gotTop, okTop := readFakeBytes(t, env.dstDrv, "/out/top.txt")
	if !okNested || !okTop || string(gotNested) != "nested-v1" || string(gotTop) != "top-v1" {
		t.Fatalf("云端解压文件内容不一致: nested=(%v,%q) top=(%v,%q)", okNested, string(gotNested), okTop, string(gotTop))
	}

	logs, totalLogs, err := env.st.ListOpLogs(ctx, store.OpLogFilter{
		BatchID: exResp.BatchID,
		OpType:  "archive_extract",
	})
	if err != nil || totalLogs != 2 || len(logs) != 2 {
		t.Fatalf("op_log 审计记录不符合预期: err=%v total=%d", err, totalLogs)
	}

	// 更新压缩包内容用于测试 4 种云端冲突策略：ask(409) / skip / rename / overwrite
	zipV2 := buildZipBytes(t, []zipEntrySpec{
		{name: "top.txt", data: []byte("top-v2"), method: zip.Deflate},
	})
	if err := env.srcDrv.Put(ctx, "/", "pack2.zip", bytes.NewReader(zipV2), int64(len(zipV2)), time.Now()); err != nil {
		t.Fatal(err)
	}

	askCode, _, _ := env.doReq(t, http.MethodPost, "/api/drives/acc-src/archive/extract", map[string]any{
		"archive_path":    "/pack2.zip",
		"entries":         []string{"top.txt"},
		"target_kind":     "cloud",
		"target_drive_id": "acc-dst",
		"target_dir":      "/out",
		"on_conflict":     "ask",
	})
	if askCode != http.StatusConflict {
		t.Fatalf("cloud ask conflict = %d，期望 409 Conflict", askCode)
	}

	skipCode, _, skipBody := env.doReq(t, http.MethodPost, "/api/drives/acc-src/archive/extract", map[string]any{
		"archive_path":    "/pack2.zip",
		"entries":         []string{"top.txt"},
		"target_kind":     "cloud",
		"target_drive_id": "acc-dst",
		"target_dir":      "/out",
		"on_conflict":     "skip",
	})
	if skipCode != http.StatusOK || !strings.Contains(string(skipBody), `"skipped":1`) {
		t.Fatalf("cloud skip failed: code=%d body=%s", skipCode, string(skipBody))
	}

	renCode, _, _ := env.doReq(t, http.MethodPost, "/api/drives/acc-src/archive/extract", map[string]any{
		"archive_path":    "/pack2.zip",
		"entries":         []string{"top.txt"},
		"target_kind":     "cloud",
		"target_drive_id": "acc-dst",
		"target_dir":      "/out",
		"on_conflict":     "rename",
	})
	if renCode != http.StatusOK {
		t.Fatalf("cloud rename failed: code=%d", renCode)
	}
	if renGot, ok := readFakeBytes(t, env.dstDrv, "/out/top (1).txt"); !ok || string(renGot) != "top-v2" {
		t.Fatalf("cloud rename 未产出 top (1).txt: ok=%v got=%q", ok, string(renGot))
	}

	ovCode, _, _ := env.doReq(t, http.MethodPost, "/api/drives/acc-src/archive/extract", map[string]any{
		"archive_path":    "/pack2.zip",
		"entries":         []string{"top.txt"},
		"target_kind":     "cloud",
		"target_drive_id": "acc-dst",
		"target_dir":      "/out",
		"on_conflict":     "overwrite",
	})
	if ovCode != http.StatusOK {
		t.Fatalf("cloud overwrite failed: code=%d", ovCode)
	}
	if ovGot, ok := readFakeBytes(t, env.dstDrv, "/out/top.txt"); !ok || string(ovGot) != "top-v2" {
		t.Fatalf("cloud overwrite 内容未更新: ok=%v got=%q", ok, string(ovGot))
	}

	// 2. 只读目标云盘返回 403
	roCode, _, _ := env.doReq(t, http.MethodPost, "/api/drives/acc-src/archive/extract", map[string]any{
		"archive_path":    "/pack2.zip",
		"entries":         []string{"top.txt"},
		"target_kind":     "cloud",
		"target_drive_id": "acc-ro",
		"target_dir":      "/",
		"on_conflict":     "rename",
	})
	if roCode != http.StatusForbidden {
		t.Fatalf("extract to readonly drive = %d，期望 403", roCode)
	}

	// 3. 解压到本地目录 + 本地冲突策略 + 受保护核心数据目录拦截 403
	localOut := filepath.Join(t.TempDir(), "local-extract")
	lCode, _, lBody := env.doReq(t, http.MethodPost, "/api/drives/acc-src/archive/extract", map[string]any{
		"archive_path": "/pack.zip",
		"entries":      []string{"docs/nested/note.txt", "top.txt"},
		"target_kind":  "local",
		"target_dir":   localOut,
		"on_conflict":  "rename",
	})
	if lCode != http.StatusOK {
		t.Fatalf("local extract failed: code=%d body=%s", lCode, string(lBody))
	}
	diskNested, err := os.ReadFile(filepath.Join(localOut, "docs", "nested", "note.txt"))
	if err != nil || string(diskNested) != "nested-v1" {
		t.Fatalf("local nested file mismatch: err=%v content=%q", err, string(diskNested))
	}

	lAskCode, _, _ := env.doReq(t, http.MethodPost, "/api/drives/acc-src/archive/extract", map[string]any{
		"archive_path": "/pack2.zip",
		"entries":      []string{"top.txt"},
		"target_kind":  "local",
		"target_dir":   localOut,
		"on_conflict":  "ask",
	})
	if lAskCode != http.StatusConflict {
		t.Fatalf("local ask conflict = %d，期望 409", lAskCode)
	}

	lOvCode, _, _ := env.doReq(t, http.MethodPost, "/api/drives/acc-src/archive/extract", map[string]any{
		"archive_path": "/pack2.zip",
		"entries":      []string{"top.txt"},
		"target_kind":  "local",
		"target_dir":   localOut,
		"on_conflict":  "overwrite",
	})
	if lOvCode != http.StatusOK {
		t.Fatalf("local overwrite failed: code=%d", lOvCode)
	}
	diskTop, _ := os.ReadFile(filepath.Join(localOut, "top.txt"))
	if string(diskTop) != "top-v2" {
		t.Fatalf("local overwrite content mismatch: %q", string(diskTop))
	}

	forbiddenBase := filepath.Join(t.TempDir(), "protected-env-base")
	t.Setenv("LOCALAPPDATA", forbiddenBase)
	t.Setenv("XDG_CONFIG_HOME", forbiddenBase)
	forbiddenTarget := filepath.Join(forbiddenBase, "rockpan", "vault-area")
	if runtime.GOOS == "windows" {
		forbiddenTarget = filepath.Join(forbiddenBase, "RockPan", "vault-area")
	}
	forbidCode, _, _ := env.doReq(t, http.MethodPost, "/api/drives/acc-src/archive/extract", map[string]any{
		"archive_path": "/pack2.zip",
		"entries":      []string{"top.txt"},
		"target_kind":  "local",
		"target_dir":   forbiddenTarget,
		"on_conflict":  "rename",
	})
	if forbidCode != http.StatusForbidden {
		t.Fatalf("extract into protected RockPan dir = %d，期望 403", forbidCode)
	}
}

func readFakeBytes(t *testing.T, drv *fakedriver.FakeDriver, path string) ([]byte, bool) {
	t.Helper()
	ctx := context.Background()
	lk, err := drv.ResolveLink(ctx, path, make(http.Header))
	if err != nil || lk == nil || lk.OpenRange == nil {
		return nil, false
	}
	rc, err := lk.OpenRange(ctx, 0, -1)
	if err != nil {
		return nil, false
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, false
	}
	return data, true
}

type countingResponseWriter struct {
	http.ResponseWriter
	n *atomic.Int64
}

func (w *countingResponseWriter) Write(p []byte) (int, error) {
	written, err := w.ResponseWriter.Write(p)
	if written > 0 {
		w.n.Add(int64(written))
	}
	return written, err
}
