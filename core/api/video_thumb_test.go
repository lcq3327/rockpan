package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

type stubVideoThumbDriver struct {
	accountID         string
	entries           map[string]driver.Entry
	dirEntries        map[string][]driver.Entry
	fileData          map[string][]byte
	videoResolveHits  atomic.Int32
	posterResolveHits atomic.Int32
	listHits          atomic.Int32
}

func (d *stubVideoThumbDriver) AccountID() string  { return d.accountID }
func (d *stubVideoThumbDriver) DriverName() string { return "Quark" }
func (d *stubVideoThumbDriver) List(_ context.Context, dirPath string) ([]driver.Entry, error) {
	d.listHits.Add(1)
	return d.dirEntries[dirPath], nil
}
func (d *stubVideoThumbDriver) Stat(_ context.Context, relPath string) (driver.Entry, error) {
	ent, ok := d.entries[relPath]
	if !ok {
		return driver.Entry{}, errs.Wrap(errs.ErrNotFound, "stub", "stat", nil)
	}
	return ent, nil
}
func (d *stubVideoThumbDriver) ResolveLink(_ context.Context, relPath string, _ http.Header) (*driver.ResolvedLink, error) {
	if isVideoThumbnailFile(relPath) {
		d.videoResolveHits.Add(1)
	} else {
		d.posterResolveHits.Add(1)
	}
	data, ok := d.fileData[relPath]
	if !ok {
		return nil, errs.Wrap(errs.ErrNotFound, "stub", "link", nil)
	}
	return &driver.ResolvedLink{
		Policy:        driver.LinkMustProxy,
		ContentLength: int64(len(data)),
		Header:        make(http.Header),
		OpenRange: func(_ context.Context, start, length int64) (io.ReadCloser, error) {
			if start >= int64(len(data)) {
				return io.NopCloser(bytes.NewReader(nil)), nil
			}
			end := int64(len(data))
			if length > 0 && start+length < end {
				end = start + length
			}
			return io.NopCloser(bytes.NewReader(data[start:end])), nil
		},
	}, nil
}
func (d *stubVideoThumbDriver) MakeDir(context.Context, string, string) error {
	return errs.ErrNotSupported
}
func (d *stubVideoThumbDriver) Rename(context.Context, string, string) error {
	return errs.ErrNotSupported
}
func (d *stubVideoThumbDriver) Move(context.Context, string, string) error {
	return errs.ErrNotSupported
}
func (d *stubVideoThumbDriver) Remove(context.Context, string) error {
	return errs.ErrNotSupported
}
func (d *stubVideoThumbDriver) Put(context.Context, string, string, io.Reader, int64, time.Time) error {
	return errs.ErrNotSupported
}
func (d *stubVideoThumbDriver) Quota(context.Context) (driver.QuotaInfo, error) {
	return driver.QuotaInfo{}, nil
}
func (d *stubVideoThumbDriver) Close(context.Context) error { return nil }

func makeTestPNGBytes(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func newVideoThumbTestServer(t *testing.T, drv driver.FSDriver, cryptScope string) (*Server, string) {
	t.Helper()
	tmp := t.TempDir()
	fs := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "stage")})
	srv, st, vl := newS803TestServer(t, func(cfg *Config) {
		cfg.VFS = fs
	})
	accID := drv.AccountID()
	mountDrv := drv
	if cryptScope != "" {
		salt, sErr := vfs.GenerateCryptSalt()
		if sErr != nil {
			t.Fatalf("crypt salt: %v", sErr)
		}
		scopePrefix := ""
		if cryptScope != "/" {
			scopePrefix = cryptScope
		}
		cd, cErr := vfs.NewCryptDriver(drv, vfs.CryptOptions{
			Passphrase:   "pass-video-thumb-crypt",
			Salt:         salt,
			EncryptNames: true,
			ScopePrefix:  scopePrefix,
			KDF:          vfs.CryptKDFParams{Time: 1, MemoryKiB: 1024, Threads: 1},
		})
		if cErr != nil {
			t.Fatalf("new crypt driver: %v", cErr)
		}
		mountDrv = cd
	}

	mnt := store.Mount{
		ID:        "mnt-" + accID,
		AccountID: accID,
		VFSPath:   "/" + accID,
		Profile:   vfs.ProfileStream,
	}
	s801SeedAccountAndMount(t, st, vl, fs,
		store.Account{ID: accID, Driver: "Quark", Label: "测试盘", Status: "ok"},
		mnt,
		mountDrv,
	)
	return srv, accID
}

func TestVideoThumbnailSSRFValidation(t *testing.T) {
	orig := videoThumbAllowLoopbackForTest
	videoThumbAllowLoopbackForTest = false
	defer func() { videoThumbAllowLoopbackForTest = orig }()

	blocked := []string{
		"",
		"file:///etc/passwd",
		"ftp://example.com/a.jpg",
		"http://127.0.0.1:8080/thumb.jpg",
		"http://localhost/thumb.jpg",
		"http://10.0.0.2/thumb.jpg",
		"http://172.16.5.4/thumb.jpg",
		"http://192.168.1.9/thumb.jpg",
		"http://169.254.169.254/latest/meta-data/",
		"http://100.64.0.9/tailscale.jpg",
		"http://[::1]/thumb.jpg",
		"http://0.0.0.0/thumb.jpg",
	}
	for _, raw := range blocked {
		if _, err := validateVideoThumbURL(raw); err == nil {
			t.Errorf("期望拦截危险缩略图 URL %q，但放行了", raw)
		}
	}
	if _, err := validateVideoThumbURL("https://img.example.com/video/cover.jpg?x=1"); err != nil {
		t.Errorf("合法公网 HTTPS 缩略图地址不应被拦截: %v", err)
	}
}

func TestHandleDriveThumbnailVideoProxyCacheAndFallback(t *testing.T) {
	orig := videoThumbAllowLoopbackForTest
	videoThumbAllowLoopbackForTest = true
	defer func() { videoThumbAllowLoopbackForTest = orig }()

	pngBytes := makeTestPNGBytes(t, 400, 240, color.RGBA{R: 32, G: 112, B: 224, A: 255})
	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.png":
			upstreamHits.Add(1)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
		case "/redirect-loop":
			http.Redirect(w, r, "/redirect-loop", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	posterBytes := makeTestPNGBytes(t, 320, 180, color.RGBA{R: 220, G: 96, B: 48, A: 255})
	modTime := time.Unix(1735000000, 0)
	drv := &stubVideoThumbDriver{
		accountID: "acc-vid",
		entries: map[string]driver.Entry{
			"/movie.mp4": {
				ID:       "v1",
				Path:     "/movie.mp4",
				Name:     "movie.mp4",
				Size:     2 * 1024 * 1024 * 1024,
				ModTime:  modTime,
				ThumbURL: upstream.URL + "/ok.png",
			},
			"/poster_demo.mkv": {
				ID:      "v2",
				Path:    "/poster_demo.mkv",
				Name:    "poster_demo.mkv",
				Size:    1024 * 1024 * 1024,
				ModTime: modTime,
			},
			"/poster_demo.jpg": {
				ID:      "p2",
				Path:    "/poster_demo.jpg",
				Name:    "poster_demo.jpg",
				Size:    int64(len(posterBytes)),
				ModTime: modTime,
			},
			"/no_cover.mp4": {
				ID:       "v3",
				Path:     "/no_cover.mp4",
				Name:     "no_cover.mp4",
				Size:     500 * 1024 * 1024,
				ModTime:  modTime,
				ThumbURL: upstream.URL + "/svg",
			},
			"/sub/bare.mp4": {
				ID:       "v4",
				Path:     "/sub/bare.mp4",
				Name:     "bare.mp4",
				Size:     300 * 1024 * 1024,
				ModTime:  modTime,
				ThumbURL: upstream.URL + "/redirect-loop",
			},
		},
		dirEntries: map[string][]driver.Entry{
			"/": {
				{ID: "v2", Path: "/poster_demo.mkv", Name: "poster_demo.mkv", Size: 1024, ModTime: modTime},
				{ID: "p2", Path: "/poster_demo.jpg", Name: "poster_demo.jpg", Size: int64(len(posterBytes)), ModTime: modTime},
			},
			"/sub": {
				{ID: "v4", Path: "/sub/bare.mp4", Name: "bare.mp4", Size: 300, ModTime: modTime},
			},
		},
		fileData: map[string][]byte{
			"/poster_demo.jpg": posterBytes,
		},
	}

	srv, accID := newVideoThumbTestServer(t, drv, "")

	reqThumb := func(path string) (*http.Response, []byte) {
		return callS803API(t, srv, http.MethodGet, "/api/drives/"+accID+"/thumb?path="+path+"&w=240", nil)
	}

	// 1. 原生缩略图代理成功 + JPEG 编码输出 + LRU 缓存命中
	resp1, body1 := reqThumb("/movie.mp4")
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("期望 200，实际=%d body=%s", resp1.StatusCode, string(body1))
	}
	if ct := resp1.Header.Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("期望 image/jpeg，实际=%s", ct)
	}
	if resp1.Header.Get("X-RockPan-Thumb-Cache") != "MISS" {
		t.Fatalf("首次请求期望 MISS，实际=%s", resp1.Header.Get("X-RockPan-Thumb-Cache"))
	}
	if _, err := jpeg.Decode(bytes.NewReader(body1)); err != nil {
		t.Fatalf("响应体不是有效 JPEG: %v", err)
	}

	resp2, _ := reqThumb("/movie.mp4")
	if resp2.StatusCode != http.StatusOK || resp2.Header.Get("X-RockPan-Thumb-Cache") != "HIT" {
		t.Fatalf("二次请求期望缓存命中，code=%d cache=%s", resp2.StatusCode, resp2.Header.Get("X-RockPan-Thumb-Cache"))
	}
	if upstreamHits.Load() != 1 {
		t.Fatalf("命中缓存后不应重复请求上游，实际 hits=%d", upstreamHits.Load())
	}

	// 2. 同目录同名海报回退
	respPoster, bodyPoster := reqThumb("/poster_demo.mkv")
	if respPoster.StatusCode != http.StatusOK {
		t.Fatalf("同目录海报回退期望 200，实际=%d body=%s", respPoster.StatusCode, string(bodyPoster))
	}

	// 3. 危险 SVG 或重定向超限且无海报 -> 404，绝不下载完整视频文件
	respNoCover, _ := reqThumb("/no_cover.mp4")
	if respNoCover.StatusCode != http.StatusNotFound {
		t.Fatalf("SVG 拦截且无海报期望 404，实际=%d", respNoCover.StatusCode)
	}
	respLoop, _ := reqThumb("/sub/bare.mp4")
	if respLoop.StatusCode != http.StatusNotFound {
		t.Fatalf("重定向超限且无海报期望 404，实际=%d", respLoop.StatusCode)
	}
	if drv.videoResolveHits.Load() != 0 {
		t.Fatalf("视频缩略图严禁解析/下载原视频文件，实际 ResolveLink 命中 %d 次", drv.videoResolveHits.Load())
	}
}

func TestHandleDriveThumbnailVideoBlocksCryptScope(t *testing.T) {
	orig := videoThumbAllowLoopbackForTest
	videoThumbAllowLoopbackForTest = true
	defer func() { videoThumbAllowLoopbackForTest = orig }()

	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	drv := &stubVideoThumbDriver{
		accountID: "acc-crypt",
		entries: map[string]driver.Entry{
			"/secret.mp4": {
				ID:       "cv1",
				Path:     "/secret.mp4",
				Name:     "secret.mp4",
				Size:     100 * 1024 * 1024,
				ModTime:  time.Unix(1735000000, 0),
				ThumbURL: upstream.URL + "/cover.jpg",
			},
		},
		dirEntries: map[string][]driver.Entry{},
		fileData:   map[string][]byte{},
	}

	srv, accID := newVideoThumbTestServer(t, drv, "/")

	resp, body := callS803API(t, srv, http.MethodGet, "/api/drives/"+accID+"/thumb?path=/secret.mp4&w=240", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("D-020 加密目录视频缩略图期望 403，实际=%d body=%s", resp.StatusCode, string(body))
	}
	if !strings.Contains(string(body), "crypt_video_thumb_blocked") {
		t.Fatalf("期望返回 crypt_video_thumb_blocked，实际=%s", string(body))
	}
	if upstreamHits.Load() != 0 {
		t.Fatalf("加密目录严禁请求上游缩略图，实际 hits=%d", upstreamHits.Load())
	}
}

func TestVaultMasterPasswordVerifyAction(t *testing.T) {
	drv := &stubVideoThumbDriver{
		accountID:  "acc-verify",
		entries:    map[string]driver.Entry{},
		dirEntries: map[string][]driver.Entry{},
		fileData:   map[string][]byte{},
	}
	srv, _ := newVideoThumbTestServer(t, drv, "")

	// 开启主密码
	respEnable, bodyEnable := callS803API(t, srv, http.MethodPost, "/api/vault/master-password", map[string]any{
		"action":       "enable",
		"new_password": "my-strong-password",
	})
	if respEnable.StatusCode != http.StatusOK {
		t.Fatalf("开启主密码失败: code=%d body=%s", respEnable.StatusCode, string(bodyEnable))
	}

	// 错误密码验证返回 403
	respBad, bodyBad := callS803API(t, srv, http.MethodPost, "/api/vault/master-password", map[string]any{
		"action":           "verify",
		"current_password": "wrong-password",
	})
	if respBad.StatusCode != http.StatusForbidden {
		t.Fatalf("错误主密码验证期望 403，实际=%d body=%s", respBad.StatusCode, string(bodyBad))
	}

	// 正确密码验证返回 200 且保持解锁状态
	respOK, bodyOK := callS803API(t, srv, http.MethodPost, "/api/vault/master-password", map[string]any{
		"action":           "verify",
		"current_password": "my-strong-password",
	})
	if respOK.StatusCode != http.StatusOK {
		t.Fatalf("正确主密码验证期望 200，实际=%d body=%s", respOK.StatusCode, string(bodyOK))
	}
}

func makeRIFFWebPChunk(chunkID string, payload []byte) []byte {
	var chunk bytes.Buffer
	chunk.WriteString(chunkID)
	var sz [4]byte
	binary.LittleEndian.PutUint32(sz[:], uint32(len(payload)))
	chunk.Write(sz[:])
	chunk.Write(payload)
	if len(payload)%2 == 1 {
		chunk.WriteByte(0)
	}
	return chunk.Bytes()
}

func wrapRIFFWebP(chunks ...[]byte) []byte {
	var body bytes.Buffer
	body.WriteString("WEBP")
	for _, c := range chunks {
		body.Write(c)
	}
	var out bytes.Buffer
	out.WriteString("RIFF")
	var sz [4]byte
	binary.LittleEndian.PutUint32(sz[:], uint32(body.Len()))
	out.Write(sz[:])
	out.Write(body.Bytes())
	return out.Bytes()
}

func makeTestWebPVP8(w, h int) []byte {
	payload := make([]byte, 12)
	payload[0] = 0x10 // key frame (bit 0 == 0)
	payload[3] = 0x9d
	payload[4] = 0x01
	payload[5] = 0x2a
	binary.LittleEndian.PutUint16(payload[6:8], uint16(w)&0x3FFF)
	binary.LittleEndian.PutUint16(payload[8:10], uint16(h)&0x3FFF)
	return wrapRIFFWebP(makeRIFFWebPChunk("VP8 ", payload))
}

func makeTestWebPVP8L(w, h int) []byte {
	payload := make([]byte, 8)
	payload[0] = 0x2F
	bits := uint32((w-1)&0x3FFF) | (uint32((h-1)&0x3FFF) << 14)
	binary.LittleEndian.PutUint32(payload[1:5], bits)
	return wrapRIFFWebP(makeRIFFWebPChunk("VP8L", payload))
}

func makeTestWebPVP8X(w, h int, flags byte, extraChunks ...[]byte) []byte {
	payload := make([]byte, 10)
	payload[0] = flags
	wm1 := w - 1
	hm1 := h - 1
	payload[4] = byte(wm1 & 0xFF)
	payload[5] = byte((wm1 >> 8) & 0xFF)
	payload[6] = byte((wm1 >> 16) & 0xFF)
	payload[7] = byte(hm1 & 0xFF)
	payload[8] = byte((hm1 >> 8) & 0xFF)
	payload[9] = byte((hm1 >> 16) & 0xFF)
	chunks := append([][]byte{makeRIFFWebPChunk("VP8X", payload)}, extraChunks...)
	return wrapRIFFWebP(chunks...)
}

func TestWebPHeaderValidationAndThumbnailGuards(t *testing.T) {
	orig := videoThumbAllowLoopbackForTest
	videoThumbAllowLoopbackForTest = true
	defer func() { videoThumbAllowLoopbackForTest = orig }()

	staticVP8 := makeTestWebPVP8(640, 360)
	staticVP8L := makeTestWebPVP8L(800, 600)
	staticVP8X := makeTestWebPVP8X(1280, 720, 0x00, makeRIFFWebPChunk("VP8 ", makeTestWebPVP8(1280, 720)[20:]))
	animatedVP8X := makeTestWebPVP8X(640, 360, 0x02)
	hiddenAnimVP8X := makeTestWebPVP8X(640, 360, 0x00, makeRIFFWebPChunk("ANIM", make([]byte, 6)))
	bombVP8XDim := makeTestWebPVP8X(thumbMaxDimension+1, 100, 0x00)
	bombVP8XPixels := makeTestWebPVP8X(9000, 9000, 0x00) // 81,000,000 > 64,000,000
	bombVP8LPixels := makeTestWebPVP8L(9000, 9000)
	bombVP8Pixels := makeTestWebPVP8(9000, 9000)
	corruptWebP := []byte("RIFF\x10\x00\x00\x00WEBPVP8 \x04\x00\x00\x00bad!")

	// 1. 直接单元测试解析器
	for _, tc := range []struct {
		name     string
		data     []byte
		wantCode int
		wantW    int
		wantH    int
	}{
		{"static_vp8", staticVP8, 0, 640, 360},
		{"static_vp8l", staticVP8L, 0, 800, 600},
		{"static_vp8x", staticVP8X, 0, 1280, 720},
		{"animated_vp8x_flag", animatedVP8X, http.StatusUnsupportedMediaType, 0, 0},
		{"animated_vp8x_anim_chunk", hiddenAnimVP8X, http.StatusUnsupportedMediaType, 0, 0},
		{"bomb_vp8x_dim", bombVP8XDim, http.StatusRequestEntityTooLarge, thumbMaxDimension + 1, 100},
		{"bomb_vp8x_pixels", bombVP8XPixels, http.StatusRequestEntityTooLarge, 9000, 9000},
		{"bomb_vp8l_pixels", bombVP8LPixels, http.StatusRequestEntityTooLarge, 9000, 9000},
		{"bomb_vp8_pixels", bombVP8Pixels, http.StatusRequestEntityTooLarge, 9000, 9000},
		{"corrupt_webp", corruptWebP, http.StatusUnsupportedMediaType, 0, 0},
	} {
		w, h, code, msg := parseAndValidateStaticWebP(tc.data)
		if code != tc.wantCode {
			t.Errorf("%s: code=%d want=%d (w=%d h=%d msg=%s)", tc.name, code, tc.wantCode, w, h, msg)
		}
		if tc.wantCode == 0 && (w != tc.wantW || h != tc.wantH) {
			t.Errorf("%s: dims=%dx%d want=%dx%d", tc.name, w, h, tc.wantW, tc.wantH)
		}
	}

	// 2. 端到端 HTTP 检验：图片直出 .webp 与视频上游封面 WebP 均拦截动画与超像素炸弹
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/webp")
		switch r.URL.Path {
		case "/ok.webp":
			_, _ = w.Write(staticVP8L)
		case "/anim.webp":
			_, _ = w.Write(animatedVP8X)
		case "/bomb.webp":
			_, _ = w.Write(bombVP8XPixels)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	modTime := time.Unix(1735000000, 0)
	drv := &stubVideoThumbDriver{
		accountID: "acc-webp",
		entries: map[string]driver.Entry{
			"/ok.webp":     {ID: "i1", Path: "/ok.webp", Name: "ok.webp", Size: int64(len(staticVP8)), ModTime: modTime},
			"/anim.webp":   {ID: "i2", Path: "/anim.webp", Name: "anim.webp", Size: int64(len(animatedVP8X)), ModTime: modTime},
			"/bomb.webp":   {ID: "i3", Path: "/bomb.webp", Name: "bomb.webp", Size: int64(len(bombVP8XPixels)), ModTime: modTime},
			"/v_ok.mp4":    {ID: "v1", Path: "/v_ok.mp4", Name: "v_ok.mp4", Size: 1024, ModTime: modTime, ThumbURL: upstream.URL + "/ok.webp"},
			"/v_anim.mp4":  {ID: "v2", Path: "/v_anim.mp4", Name: "v_anim.mp4", Size: 1024, ModTime: modTime, ThumbURL: upstream.URL + "/anim.webp"},
			"/v_bomb.mp4":  {ID: "v3", Path: "/v_bomb.mp4", Name: "v_bomb.mp4", Size: 1024, ModTime: modTime, ThumbURL: upstream.URL + "/bomb.webp"},
		},
		dirEntries: map[string][]driver.Entry{},
		fileData: map[string][]byte{
			"/ok.webp":   staticVP8,
			"/anim.webp": animatedVP8X,
			"/bomb.webp": bombVP8XPixels,
		},
	}
	srv, accID := newVideoThumbTestServer(t, drv, "")

	for _, tc := range []struct {
		path       string
		wantStatus int
		wantCT     string
	}{
		{"/ok.webp", http.StatusOK, "image/webp"},
		{"/anim.webp", http.StatusUnsupportedMediaType, ""},
		{"/bomb.webp", http.StatusRequestEntityTooLarge, ""},
		{"/v_ok.mp4", http.StatusOK, "image/webp"},
		{"/v_anim.mp4", http.StatusUnsupportedMediaType, ""},
		{"/v_bomb.mp4", http.StatusRequestEntityTooLarge, ""},
	} {
		resp, body := callS803API(t, srv, http.MethodGet, "/api/drives/"+accID+"/thumb?path="+url.QueryEscape(tc.path)+"&w=240", nil)
		if resp.StatusCode != tc.wantStatus {
			t.Fatalf("path=%s: status=%d want=%d body=%s", tc.path, resp.StatusCode, tc.wantStatus, string(body))
		}
		if tc.wantCT != "" && resp.Header.Get("Content-Type") != tc.wantCT {
			t.Fatalf("path=%s: ct=%s want=%s", tc.path, resp.Header.Get("Content-Type"), tc.wantCT)
		}
	}
}

func TestHandleDriveThumbnailVideoPartialCryptScopeZeroRead(t *testing.T) {
	orig := videoThumbAllowLoopbackForTest
	videoThumbAllowLoopbackForTest = true
	defer func() { videoThumbAllowLoopbackForTest = orig }()

	pngBytes := makeTestPNGBytes(t, 320, 180, color.RGBA{R: 16, G: 185, B: 129, A: 255})
	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer upstream.Close()

	modTime := time.Unix(1735000000, 0)
	drv := &stubVideoThumbDriver{
		accountID: "acc-partial-crypt",
		entries: map[string]driver.Entry{
			"/公开目录/open.mp4": {
				ID:       "pub1",
				Path:     "/公开目录/open.mp4",
				Name:     "open.mp4",
				Size:     1024 * 1024,
				ModTime:  modTime,
				ThumbURL: upstream.URL + "/open.png",
			},
			"/私密保险箱/family.mp4": {
				ID:       "sec1",
				Path:     "/私密保险箱/family.mp4",
				Name:     "family.mp4",
				Size:     1024 * 1024,
				ModTime:  modTime,
				ThumbURL: upstream.URL + "/secret.png",
			},
			"/私密保险箱/family.jpg": {
				ID:      "secp1",
				Path:    "/私密保险箱/family.jpg",
				Name:    "family.jpg",
				Size:    int64(len(pngBytes)),
				ModTime: modTime,
			},
		},
		dirEntries: map[string][]driver.Entry{
			"/私密保险箱": {
				{ID: "sec1", Path: "/私密保险箱/family.mp4", Name: "family.mp4", Size: 1024, ModTime: modTime},
				{ID: "secp1", Path: "/私密保险箱/family.jpg", Name: "family.jpg", Size: int64(len(pngBytes)), ModTime: modTime},
			},
		},
		fileData: map[string][]byte{
			"/私密保险箱/family.jpg": pngBytes,
		},
	}

	srv, accID := newVideoThumbTestServer(t, drv, "/私密保险箱")

	// 1. 局部加密前缀下的视频：必须 403，且上游封面与同目录海报均零读取
	respSec, bodySec := callS803API(t, srv, http.MethodGet, "/api/drives/"+accID+"/thumb?path="+url.QueryEscape("/私密保险箱/family.mp4")+"&w=240", nil)
	if respSec.StatusCode != http.StatusForbidden || !strings.Contains(string(bodySec), "crypt_video_thumb_blocked") {
		t.Fatalf("局部加密路径视频封面期望 403 crypt_video_thumb_blocked，实际=%d body=%s", respSec.StatusCode, string(bodySec))
	}
	if upstreamHits.Load() != 0 || drv.posterResolveHits.Load() != 0 || drv.listHits.Load() != 0 || drv.videoResolveHits.Load() != 0 {
		t.Fatalf("局部加密目录禁止任何上游或海报读取: upstream=%d poster=%d list=%d video=%d",
			upstreamHits.Load(), drv.posterResolveHits.Load(), drv.listHits.Load(), drv.videoResolveHits.Load())
	}

	// 2. 同盘非加密前缀路径不受影响，正常代理返回 200
	respPub, bodyPub := callS803API(t, srv, http.MethodGet, "/api/drives/"+accID+"/thumb?path="+url.QueryEscape("/公开目录/open.mp4")+"&w=240", nil)
	if respPub.StatusCode != http.StatusOK {
		t.Fatalf("同盘非加密目录视频封面期望 200，实际=%d body=%s", respPub.StatusCode, string(bodyPub))
	}
	if upstreamHits.Load() != 1 {
		t.Fatalf("非加密目录期望触发 1 次上游封面读取，实际=%d", upstreamHits.Load())
	}
}

func TestVideoThumbnailSSRFControllableDNSAndRedirectToPrivate(t *testing.T) {
	origAllow := videoThumbAllowLoopbackForTest
	origLookup := videoThumbLookupIPFunc
	origDial := videoThumbDialIPFunc
	videoThumbAllowLoopbackForTest = false
	defer func() {
		videoThumbAllowLoopbackForTest = origAllow
		videoThumbLookupIPFunc = origLookup
		videoThumbDialIPFunc = origDial
	}()

	var firstHopHits atomic.Int32
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		firstHopHits.Add(1)
		switch r.URL.Path {
		case "/redirect-to-ip":
			http.Redirect(w, r, "http://192.168.1.50/secret.jpg", http.StatusFound)
		case "/redirect-to-dns-private":
			http.Redirect(w, r, "http://internal-target.example.test/secret.jpg", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer redirectSrv.Close()

	var nonPublicDials atomic.Int32
	videoThumbLookupIPFunc = func(_ context.Context, host string) ([]net.IP, error) {
		switch strings.ToLower(host) {
		case "rebind-loopback.example.test":
			return []net.IP{net.ParseIP("127.0.0.1")}, nil
		case "rebind-ula.example.test":
			return []net.IP{net.ParseIP("fd12:3456:789a::1")}, nil
		case "public-cdn.example.test":
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		case "internal-target.example.test":
			return []net.IP{net.ParseIP("10.0.0.8")}, nil
		default:
			return nil, errors.New("unexpected dns host: " + host)
		}
	}
	videoThumbDialIPFunc = func(ctx context.Context, dialer *net.Dialer, network, ipStr, port string) (net.Conn, error) {
		if ipStr == "93.184.216.34" {
			return dialer.DialContext(ctx, network, redirectSrv.Listener.Addr().String())
		}
		nonPublicDials.Add(1)
		return nil, errors.New("unexpected dial to non-public ip: " + ipStr)
	}

	client := buildVideoThumbHTTPClient()

	// 1. 可控 DNS 解析至 127.0.0.1 -> 拦截
	if _, err := client.Get("http://rebind-loopback.example.test/cover.jpg"); err == nil || !errors.Is(err, errs.ErrOutboundBlocked) {
		t.Fatalf("DNS 解析到 127.0.0.1 期望 ErrOutboundBlocked，实际=%v", err)
	}
	// 2. 可控 DNS 解析至 IPv6 ULA (fc00::/7) -> 拦截
	if _, err := client.Get("http://rebind-ula.example.test/cover.jpg"); err == nil || !errors.Is(err, errs.ErrOutboundBlocked) {
		t.Fatalf("DNS 解析到 IPv6 ULA 期望 ErrOutboundBlocked，实际=%v", err)
	}
	// 3. 公网首跳重定向至私网字面量 IP (192.168.1.50) -> 拦截
	if _, err := client.Get("http://public-cdn.example.test/redirect-to-ip"); err == nil {
		t.Fatalf("公网首跳重定向至 192.168.1.50 期望被拦截，但成功了")
	}
	// 4. 公网首跳重定向至私网 DNS 域名 (10.0.0.8) -> 拦截
	if _, err := client.Get("http://public-cdn.example.test/redirect-to-dns-private"); err == nil || !errors.Is(err, errs.ErrOutboundBlocked) {
		t.Fatalf("公网首跳重定向至私网 DNS 期望 ErrOutboundBlocked，实际=%v", err)
	}
	if firstHopHits.Load() != 2 {
		t.Fatalf("期望命中 2 次公网首跳重定向桩，实际=%d", firstHopHits.Load())
	}
	if nonPublicDials.Load() != 0 {
		t.Fatalf("严禁对私网或回环地址发起拨号，实际=%d", nonPublicDials.Load())
	}
}

func TestVaultMasterPasswordSharedRateLimiterAndRace(t *testing.T) {
	drv := &stubVideoThumbDriver{
		accountID:  "acc-ratelimit",
		entries:    map[string]driver.Entry{},
		dirEntries: map[string][]driver.Entry{},
		fileData:   map[string][]byte{},
	}
	srv, _ := newVideoThumbTestServer(t, drv, "")

	var clockMu sync.Mutex
	fakeNow := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	srv.vaultPwdLimiter = &masterPasswordRateLimiter{
		nowFn: func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return fakeNow
		},
	}
	advanceClock := func(d time.Duration) {
		clockMu.Lock()
		fakeNow = fakeNow.Add(d)
		clockMu.Unlock()
	}

	const secretPwd = "MasterPwd#2026Safe!"
	const wrongPwd = "WrongAttempt#999999!"

	respEnable, bodyEnable := callS803API(t, srv, http.MethodPost, "/api/vault/master-password", map[string]any{
		"action":       "enable",
		"new_password": secretPwd,
	})
	if respEnable.StatusCode != http.StatusOK {
		t.Fatalf("开启主密码失败: code=%d body=%s", respEnable.StatusCode, string(bodyEnable))
	}

	// 1. 跨接口共享计数：verify(2次) + change(1次) + disable(1次) 均返回 403
	for i := 0; i < 2; i++ {
		r, _ := callS803API(t, srv, http.MethodPost, "/api/vault/master-password", map[string]any{
			"action":           "verify",
			"current_password": wrongPwd,
		})
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("第 %d 次错误 verify 期望 403，实际=%d", i+1, r.StatusCode)
		}
	}
	if r, _ := callS803API(t, srv, http.MethodPost, "/api/vault/master-password", map[string]any{
		"action":           "change",
		"current_password": wrongPwd,
		"new_password":     "AnotherNewPwd#123",
	}); r.StatusCode != http.StatusForbidden {
		t.Fatalf("第 3 次错误 change 期望 403，实际=%d", r.StatusCode)
	}
	if r, _ := callS803API(t, srv, http.MethodPost, "/api/vault/master-password", map[string]any{
		"action":           "disable",
		"current_password": wrongPwd,
	}); r.StatusCode != http.StatusForbidden {
		t.Fatalf("第 4 次错误 disable 期望 403，实际=%d", r.StatusCode)
	}

	// 2. 锁定保险箱后第 5 次错误 unlock 触发共享限流并返回 429 + Retry-After
	if r, body := callS803API(t, srv, http.MethodPost, "/api/vault/lock", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("锁定保险箱失败: code=%d body=%s", r.StatusCode, string(body))
	}
	r5, b5 := callS803API(t, srv, http.MethodPost, "/api/vault/unlock", map[string]any{
		"password": wrongPwd,
	})
	if r5.StatusCode != http.StatusTooManyRequests || strings.TrimSpace(r5.Header.Get("Retry-After")) == "" {
		t.Fatalf("第 5 次连续错误期望 429 且带 Retry-After，实际 code=%d retry=%q body=%s",
			r5.StatusCode, r5.Header.Get("Retry-After"), string(b5))
	}

	// 3. 锁定期内即使输入正确密码也必须返回 429
	rLockedRight, _ := callS803API(t, srv, http.MethodPost, "/api/vault/unlock", map[string]any{
		"password": secretPwd,
	})
	if rLockedRight.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("限流锁定期内正确密码也应被拒 429，实际=%d", rLockedRight.StatusCode)
	}

	// 4. 经过 61 秒冷却后恢复，正确密码解锁成功并重置计数
	advanceClock(61 * time.Second)
	rUnlockOK, bUnlockOK := callS803API(t, srv, http.MethodPost, "/api/vault/unlock", map[string]any{
		"password": secretPwd,
	})
	if rUnlockOK.StatusCode != http.StatusOK {
		t.Fatalf("冷却后正确解锁期望 200，实际=%d body=%s", rUnlockOK.StatusCode, string(bUnlockOK))
	}

	// 5. 失败 3 次后成功 1 次应清零计数，再次失败不应立刻 429
	for i := 0; i < 3; i++ {
		if r, _ := callS803API(t, srv, http.MethodPost, "/api/vault/master-password", map[string]any{
			"action":           "verify",
			"current_password": wrongPwd,
		}); r.StatusCode != http.StatusForbidden {
			t.Fatalf("重置后第 %d 次错误期望 403，实际=%d", i+1, r.StatusCode)
		}
	}
	if r, _ := callS803API(t, srv, http.MethodPost, "/api/vault/master-password", map[string]any{
		"action":           "verify",
		"current_password": secretPwd,
	}); r.StatusCode != http.StatusOK {
		t.Fatalf("正确验证期望 200，实际=%d", r.StatusCode)
	}
	if r, _ := callS803API(t, srv, http.MethodPost, "/api/vault/master-password", map[string]any{
		"action":           "verify",
		"current_password": wrongPwd,
	}); r.StatusCode != http.StatusForbidden {
		t.Fatalf("成功后计数应已重置，首次错误期望 403，实际=%d", r.StatusCode)
	}

	// 6. 并发 -race 压测 + 审计日志脱敏校验（严禁出现明文主密码）
	var wg sync.WaitGroup
	var got429 atomic.Int32
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			action := "verify"
			if idx%2 == 1 {
				action = "disable"
			}
			r, _ := callS803API(t, srv, http.MethodPost, "/api/vault/master-password", map[string]any{
				"action":           action,
				"current_password": wrongPwd,
			})
			if r.StatusCode == http.StatusTooManyRequests {
				got429.Add(1)
			}
		}(g)
	}
	wg.Wait()
	if got429.Load() == 0 {
		t.Fatalf("并发 8 次错误尝试后期望触发至少一次 429 限流")
	}

	if srv.diagLogs != nil {
		for _, entry := range srv.diagLogs.Snapshot() {
			if strings.Contains(entry, secretPwd) || strings.Contains(entry, wrongPwd) {
				t.Fatalf("审计日志严禁包含明文主密码: %s", entry)
			}
		}
	}
}
