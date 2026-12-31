package api

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

type stubVideoThumbDriver struct {
	accountID        string
	entries          map[string]driver.Entry
	dirEntries       map[string][]driver.Entry
	fileData         map[string][]byte
	videoResolveHits atomic.Int32
}

func (d *stubVideoThumbDriver) AccountID() string  { return d.accountID }
func (d *stubVideoThumbDriver) DriverName() string { return "Quark" }
func (d *stubVideoThumbDriver) List(_ context.Context, dirPath string) ([]driver.Entry, error) {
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
