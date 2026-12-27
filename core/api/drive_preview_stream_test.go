package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

type previewSizedFakeDriver struct {
	*fakedriver.FakeDriver
	sizeOverrides map[string]int64
}

func (d *previewSizedFakeDriver) Stat(ctx context.Context, path string) (driver.Entry, error) {
	ent, err := d.FakeDriver.Stat(ctx, path)
	if err == nil {
		if sz, ok := d.sizeOverrides[path]; ok {
			ent.Size = sz
		}
	}
	return ent, err
}

func newPreviewStreamTestEnv(t *testing.T, withGateway bool) (*Server, *gw.Server, *previewSizedFakeDriver, string) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "rockpan.db"))
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	vl := vault.New(sealer)
	metaEnv, err := vl.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: metaEnv.HasMasterPwd,
		WrappedDEK:   metaEnv.WrappedDEK,
		Nonce:        metaEnv.Nonce,
		Salt:         metaEnv.Salt,
	}); err != nil {
		t.Fatal(err)
	}

	driveID := "acc-preview-1"
	credCipher, credNonce, err := vl.SealCredential(driveID, []byte(`{"cookie":"preview_unit_fixture"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            driveID,
		Driver:        "Quark",
		Label:         "预览测试盘",
		PrimaryDriver: "Quark",
		Status:        "ok",
	}, store.Credential{
		AccountID: driveID,
		Cipher:    credCipher,
		Nonce:     credNonce,
	}); err != nil {
		t.Fatal(err)
	}

	mgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: tmp,
		TempDir: tmp,
		Store:   st,
		Vault:   vl,
	})
	if err != nil {
		t.Fatal(err)
	}
	fakeDrv := &previewSizedFakeDriver{
		FakeDriver:    fakedriver.New(driveID, "Quark", nil),
		sizeOverrides: make(map[string]int64),
	}
	mgr.RegisterCustomDriver(driveID, fakeDrv)

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	var gwSrv *gw.Server
	if withGateway {
		gwSrv, err = gw.NewServer(gw.Config{ListenAddr: "127.0.0.1:0", VFS: v})
		if err != nil {
			t.Fatal(err)
		}
		if err := gwSrv.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = gwSrv.Close(ctx) })
	}

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		DriverMgr:  mgr,
		VFS:        v,
		Gateway:    gwSrv,
		Platform:   newFakeMountPlatform(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })

	return srv, gwSrv, fakeDrv, driveID
}

func doAuthedTestRequest(t *testing.T, srv *Server, method, path string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, srv.BaseURL()+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	req.Header.Set("X-RockPan-Client", "webview")
	req.Header.Set("Origin", srv.BaseURL())
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp, raw
}

func TestDrivePreviewPDFSecurityAndValidation(t *testing.T) {
	ctx := context.Background()
	srv, _, fakeDrv, driveID := newPreviewStreamTestEnv(t, true)

	pdfBody := []byte("%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<<>>\n%%EOF\n")
	if err := fakeDrv.Put(ctx, "/", "report.pdf", bytes.NewReader(pdfBody), int64(len(pdfBody)), time.Now()); err != nil {
		t.Fatal(err)
	}
	scriptBody := []byte("<html><script>alert(1)</script></html>")
	if err := fakeDrv.Put(ctx, "/", "disguised.pdf", bytes.NewReader(scriptBody), int64(len(scriptBody)), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := fakeDrv.Put(ctx, "/", "huge.pdf", bytes.NewReader(pdfBody), int64(len(pdfBody)), time.Now()); err != nil {
		t.Fatal(err)
	}
	fakeDrv.sizeOverrides["/huge.pdf"] = previewMaxPDFBytes + 1

	resp, raw := doAuthedTestRequest(t, srv, http.MethodGet, "/api/drives/"+driveID+"/preview?path=/report.pdf")
	if resp.StatusCode != http.StatusOK ||
		resp.Header.Get("Content-Type") != "application/pdf" ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		resp.Header.Get("Content-Security-Policy") != "sandbox" ||
		resp.Header.Get("Cache-Control") != "private, no-store" ||
		!bytes.Equal(raw, pdfBody) {
		t.Fatalf("合法 PDF 预览失败: status=%d hdr=%v len=%d", resp.StatusCode, resp.Header, len(raw))
	}

	badResp, _ := doAuthedTestRequest(t, srv, http.MethodGet, "/api/drives/"+driveID+"/preview?path=/disguised.pdf")
	if badResp.StatusCode != http.StatusUnsupportedMediaType ||
		badResp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		badResp.Header.Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("伪装 PDF 脚本期望 415 + 沙箱头，实际=%d hdr=%v", badResp.StatusCode, badResp.Header)
	}

	hugeResp, _ := doAuthedTestRequest(t, srv, http.MethodGet, "/api/drives/"+driveID+"/preview?path=/huge.pdf")
	if hugeResp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("超限 PDF 期望 413，实际=%d", hugeResp.StatusCode)
	}
}

func TestDriveStreamURLSignAndClassification(t *testing.T) {
	ctx := context.Background()

	// 1. 未注入 StreamSigner 时返回 503
	srvNoGW, _, fakeNoGW, idNoGW := newPreviewStreamTestEnv(t, false)
	_ = fakeNoGW.Put(ctx, "/", "movie.mp4", bytes.NewReader([]byte("mp4-demo")), 8, time.Now())
	resp503, _ := doAuthedTestRequest(t, srvNoGW, http.MethodGet, "/api/drives/"+idNoGW+"/stream-url?path=/movie.mp4")
	if resp503.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("无 StreamSigner 期望 503，实际=%d", resp503.StatusCode)
	}

	// 2. 完整网关签发与类型分类校验
	srv, gwSrv, fakeDrv, driveID := newPreviewStreamTestEnv(t, true)
	mp4Payload := []byte("ftypisom-mock-video-payload")
	_ = fakeDrv.Put(ctx, "/", "movie.mp4", bytes.NewReader(mp4Payload), int64(len(mp4Payload)), time.Now())
	_ = fakeDrv.Put(ctx, "/", "music.flac", bytes.NewReader([]byte("fLaC-mock-audio")), 15, time.Now())
	_ = fakeDrv.Put(ctx, "/", "clip.mkv", bytes.NewReader([]byte("mkv-mock-video")), 14, time.Now())
	_ = fakeDrv.MakeDir(ctx, "/", "Movies")

	cases := []struct {
		path       string
		wantMIME   string
		wantKind   string
		wantInline bool
	}{
		{"/movie.mp4", "video/mp4", "video", true},
		{"/music.flac", "audio/flac", "audio", true},
		{"/clip.mkv", "video/x-matroska", "video", false},
	}

	var signedMP4URL string
	for _, tc := range cases {
		r, raw := doAuthedTestRequest(t, srv, http.MethodGet, "/api/drives/"+driveID+"/stream-url?path="+url.QueryEscape(tc.path))
		if r.StatusCode != http.StatusOK {
			t.Fatalf("stream-url (%s) 期望 200，实际=%d %s", tc.path, r.StatusCode, string(raw))
		}
		var dto struct {
			OK              bool   `json:"ok"`
			StreamURL       string `json:"stream_url"`
			ProxyStreamURL  string `json:"proxy_stream_url"`
			Driver          string `json:"driver"`
			MIMEType        string `json:"mime_type"`
			FileName        string `json:"file_name"`
			Size            int64  `json:"size"`
			MediaKind       string `json:"media_kind"`
			InlineSupported bool   `json:"inline_supported"`
			Qualities       []struct {
				ID        string `json:"id"`
				Label     string `json:"label"`
				URL       string `json:"url"`
				Type      string `json:"type"`
				IsDefault bool   `json:"is_default"`
			} `json:"qualities"`
		}
		if err := json.Unmarshal(raw, &dto); err != nil {
			t.Fatal(err)
		}
		if !dto.OK || dto.MIMEType != tc.wantMIME || dto.MediaKind != tc.wantKind || dto.InlineSupported != tc.wantInline {
			t.Fatalf("stream-url (%s) 分类不符: got=%+v want=(%s,%s,%v)", tc.path, dto, tc.wantMIME, tc.wantKind, tc.wantInline)
		}
		if !strings.HasPrefix(dto.StreamURL, gwSrv.BaseURL()+"/s/") {
			t.Fatalf("stream_url 必须指向本机签名流 %s/s/...，实际=%s", gwSrv.BaseURL(), dto.StreamURL)
		}
		if dto.ProxyStreamURL != dto.StreamURL+"?proxy=1" {
			t.Fatalf("proxy_stream_url 期望=%s?proxy=1，实际=%s", dto.StreamURL, dto.ProxyStreamURL)
		}
		if tc.wantKind == "video" && len(dto.Qualities) == 0 {
			t.Fatalf("视频流必须返回至少包含原画的 qualities 列表: %+v", dto)
		}
		if tc.path == "/movie.mp4" {
			signedMP4URL = dto.StreamURL
		}
	}

	// 验证经签名直连流实际读取 MP4 返回显式 video/mp4 MIME（不依赖 Windows 注册表）
	streamResp, err := (&http.Client{Timeout: 10 * time.Second}).Get(signedMP4URL)
	if err != nil {
		t.Fatal(err)
	}
	streamBody, _ := io.ReadAll(streamResp.Body)
	_ = streamResp.Body.Close()
	if streamResp.StatusCode != http.StatusOK ||
		!strings.HasPrefix(streamResp.Header.Get("Content-Type"), "video/mp4") ||
		!bytes.Equal(streamBody, mp4Payload) {
		t.Fatalf("签名直连流播放响应异常: status=%d ct=%q len=%d", streamResp.StatusCode, streamResp.Header.Get("Content-Type"), len(streamBody))
	}

	// 3. 目录与路径越界拦截 (400)
	dirResp, _ := doAuthedTestRequest(t, srv, http.MethodGet, "/api/drives/"+driveID+"/stream-url?path=/Movies")
	if dirResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("目录获取 stream-url 期望 400，实际=%d", dirResp.StatusCode)
	}
	dotResp, _ := doAuthedTestRequest(t, srv, http.MethodGet, "/api/drives/"+driveID+"/stream-url?path="+url.QueryEscape("/../etc/passwd"))
	if dotResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("越界路径期望 400，实际=%d", dotResp.StatusCode)
	}
}

func TestRecentMediaProgressAndQRPngEndpoints(t *testing.T) {
	ctx := context.Background()
	srv, _, fakeDrv, driveID := newPreviewStreamTestEnv(t, true)

	// 写入两部模拟视频并挂载以检验加密范围过滤
	_ = fakeDrv.Put(ctx, "/", "ep1.mp4", bytes.NewReader([]byte("ep1")), 3, time.Now())
	_ = fakeDrv.Put(ctx, "/", "ep2.mp4", bytes.NewReader([]byte("ep2")), 3, time.Now())
	if err := srv.cfg.VFS.Mount(store.Mount{
		ID:        "mnt-preview-1",
		AccountID: driveID,
		VFSPath:   "/preview",
		Profile:   vfs.ProfileStream,
	}, fakeDrv); err != nil {
		t.Fatal(err)
	}

	saveProgress := func(path string, pos, dur float64) {
		body, _ := json.Marshal(map[string]any{
			"drive_id":     driveID,
			"path":         path,
			"position_sec": pos,
			"duration_sec": dur,
		})
		req, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/media/progress", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		req.Header.Set("Content-Type", "application/json")
		resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("save progress (%s) 期望 200，实际=%d", path, resp.StatusCode)
		}
	}

	saveProgress("/ep1.mp4", 42.5, 600)
	time.Sleep(5 * time.Millisecond)
	saveProgress("/ep2.mp4", 120, 1200)

	// 正常读取 + limit=1
	r1, raw1 := doAuthedTestRequest(t, srv, http.MethodGet, "/api/media/progress/recent?limit=1")
	if r1.StatusCode != http.StatusOK {
		t.Fatalf("recent progress 期望 200，实际=%d %s", r1.StatusCode, string(raw1))
	}
	var dto struct {
		OK    bool                         `json:"ok"`
		Items []RecentMediaProgressItemDTO `json:"items"`
	}
	if err := json.Unmarshal(raw1, &dto); err != nil {
		t.Fatal(err)
	}
	if !dto.OK || len(dto.Items) != 1 || dto.Items[0].FileName != "ep2.mp4" || dto.Items[0].DriveLabel == "" {
		t.Fatalf("recent progress(limit=1) 异常: %+v", dto)
	}

	// 将挂载替换为一个加密作用域覆盖 /ep2.mp4 的 CryptDriver，验证加密记录被过滤
	salt, _ := vfs.GenerateCryptSalt()
	cd, err := vfs.NewCryptDriver(fakeDrv, vfs.CryptOptions{
		Passphrase:   "unit-test-pass",
		Salt:         salt,
		EncryptNames: false,
		ScopePrefix:  "/",
		KDF:          vfs.CryptKDFParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.cfg.VFS.Mount(store.Mount{
		ID:        "mnt-preview-1",
		AccountID: driveID,
		VFSPath:   "/preview",
		Profile:   vfs.ProfileStream,
	}, cd); err != nil {
		t.Fatal(err)
	}
	r2, raw2 := doAuthedTestRequest(t, srv, http.MethodGet, "/api/media/progress/recent")
	if r2.StatusCode != http.StatusOK {
		t.Fatalf("recent progress(crypt) 期望 200，实际=%d", r2.StatusCode)
	}
	var dtoCrypt struct {
		Items []RecentMediaProgressItemDTO `json:"items"`
	}
	_ = json.Unmarshal(raw2, &dtoCrypt)
	if len(dtoCrypt.Items) != 0 {
		t.Fatalf("加密作用域下的观看记录必须被过滤，实际=%+v", dtoCrypt.Items)
	}

	// 二维码 PNG 接口校验
	qrResp, qrBytes := doAuthedTestRequest(t, srv, http.MethodGet, "/api/tools/qr-png?text="+url.QueryEscape("http://192.168.1.2:8899/import/abc"))
	if qrResp.StatusCode != http.StatusOK || qrResp.Header.Get("Content-Type") != "image/png" || !bytes.HasPrefix(qrBytes, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		t.Fatalf("qr-png 返回非法 PNG: status=%d ct=%q len=%d", qrResp.StatusCode, qrResp.Header.Get("Content-Type"), len(qrBytes))
	}
	badEmpty, _ := doAuthedTestRequest(t, srv, http.MethodGet, "/api/tools/qr-png")
	if badEmpty.StatusCode != http.StatusBadRequest {
		t.Fatalf("空 text 期望 400，实际=%d", badEmpty.StatusCode)
	}
	badLong, _ := doAuthedTestRequest(t, srv, http.MethodGet, "/api/tools/qr-png?text="+strings.Repeat("a", 513))
	if badLong.StatusCode != http.StatusBadRequest {
		t.Fatalf("超长 text 期望 400，实际=%d", badLong.StatusCode)
	}
}

func TestMediaMetaPosterAndEncryptedFiltering(t *testing.T) {
	ctx := context.Background()
	srv, _, fakeDrv, driveID := newPreviewStreamTestEnv(t, true)
	if err := srv.cfg.VFS.Mount(store.Mount{
		ID:        "mnt-meta-1",
		AccountID: driveID,
		VFSPath:   "/meta",
		Profile:   vfs.ProfileStream,
	}, fakeDrv); err != nil {
		t.Fatal(err)
	}
	_ = fakeDrv.Put(ctx, "/shows", "ep1.mp4", bytes.NewReader([]byte("ep1")), 3, time.Now())
	_ = fakeDrv.Put(ctx, "/shows", "ep1.jpg", bytes.NewReader([]byte("jpg")), 3, time.Now())
	_ = fakeDrv.Put(ctx, "/shows", "ep2.mp4", bytes.NewReader([]byte("ep2")), 3, time.Now())

	postProgress := func(payload map[string]any) int {
		body, _ := json.Marshal(payload)
		req, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/media/progress", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		req.Header.Set("Content-Type", "application/json")
		resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	// 1. 保存进度含海报路径，验证 recent 与 meta 均可读出
	if code := postProgress(map[string]any{
		"drive_id":     driveID,
		"path":         "/shows/ep1.mp4",
		"position_sec": 45.0,
		"duration_sec": 600.0,
		"poster_path":  "/shows/ep1.jpg",
	}); code != http.StatusOK {
		t.Fatalf("save progress with poster 期望 200，实际=%d", code)
	}
	if code := postProgress(map[string]any{
		"drive_id":     driveID,
		"path":         "/shows/ep1.mp4",
		"position_sec": 10.0,
		"duration_sec": 100.0,
		"poster_path":  "/../bad.jpg",
	}); code != http.StatusBadRequest {
		t.Fatalf("越界 poster_path 期望 400，实际=%d", code)
	}

	rRecent, rawRecent := doAuthedTestRequest(t, srv, http.MethodGet, "/api/media/progress/recent")
	if rRecent.StatusCode != http.StatusOK {
		t.Fatalf("recent progress 期望 200，实际=%d", rRecent.StatusCode)
	}
	var recentDto struct {
		Items []RecentMediaProgressItemDTO `json:"items"`
	}
	_ = json.Unmarshal(rawRecent, &recentDto)
	if len(recentDto.Items) != 1 || recentDto.Items[0].PosterPath != "/shows/ep1.jpg" {
		t.Fatalf("recent progress 未保留 poster_path: %+v", recentDto.Items)
	}

	// 2. 完播 (>= 97%) 后从继续观看移除，但 meta 保留 completed=true 与 duration_sec/poster_path
	if code := postProgress(map[string]any{
		"drive_id":     driveID,
		"path":         "/shows/ep1.mp4",
		"position_sec": 595.0,
		"duration_sec": 600.0,
	}); code != http.StatusOK {
		t.Fatalf("finish progress 期望 200，实际=%d", code)
	}
	_, rawRecentAfter := doAuthedTestRequest(t, srv, http.MethodGet, "/api/media/progress/recent")
	var recentAfter struct {
		Items []RecentMediaProgressItemDTO `json:"items"`
	}
	_ = json.Unmarshal(rawRecentAfter, &recentAfter)
	if len(recentAfter.Items) != 0 {
		t.Fatalf("完播视频应从继续观看清除，实际=%+v", recentAfter.Items)
	}
	rMeta, rawMeta := doAuthedTestRequest(t, srv, http.MethodGet, "/api/media/meta?drive_id="+url.QueryEscape(driveID)+"&dir="+url.QueryEscape("/shows"))
	if rMeta.StatusCode != http.StatusOK {
		t.Fatalf("get media meta 期望 200，实际=%d %s", rMeta.StatusCode, string(rawMeta))
	}
	var metaDto struct {
		OK    bool            `json:"ok"`
		Items []MediaMetaItem `json:"items"`
	}
	_ = json.Unmarshal(rawMeta, &metaDto)
	if !metaDto.OK || len(metaDto.Items) != 1 || !metaDto.Items[0].Completed || metaDto.Items[0].DurationSec != 600 || metaDto.Items[0].PosterPath != "/shows/ep1.jpg" {
		t.Fatalf("完播后 meta 状态异常: %+v", metaDto)
	}

	// 3. 手动清除继续观看 (position_sec=0) 保留 duration_sec 与 poster_path
	if code := postProgress(map[string]any{
		"drive_id":     driveID,
		"path":         "/shows/ep1.mp4",
		"position_sec": 0.0,
		"duration_sec": 600.0,
	}); code != http.StatusOK {
		t.Fatalf("clear progress 期望 200，实际=%d", code)
	}
	_, rawMetaCleared := doAuthedTestRequest(t, srv, http.MethodGet, "/api/media/meta?drive_id="+url.QueryEscape(driveID)+"&dir="+url.QueryEscape("/shows"))
	var metaCleared struct {
		Items []MediaMetaItem `json:"items"`
	}
	_ = json.Unmarshal(rawMetaCleared, &metaCleared)
	if len(metaCleared.Items) != 1 || metaCleared.Items[0].Completed || metaCleared.Items[0].PositionSec != 0 || metaCleared.Items[0].DurationSec != 600 || metaCleared.Items[0].PosterPath != "/shows/ep1.jpg" {
		t.Fatalf("手动清除进度应保留时长和海报: %+v", metaCleared.Items)
	}

	// 4. 加密作用域过滤验证
	salt, _ := vfs.GenerateCryptSalt()
	cd, err := vfs.NewCryptDriver(fakeDrv, vfs.CryptOptions{
		Passphrase:   "unit-test-pass",
		Salt:         salt,
		EncryptNames: false,
		ScopePrefix:  "/",
		KDF:          vfs.CryptKDFParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.cfg.VFS.Mount(store.Mount{
		ID:        "mnt-meta-1",
		AccountID: driveID,
		VFSPath:   "/meta",
		Profile:   vfs.ProfileStream,
	}, cd); err != nil {
		t.Fatal(err)
	}
	_, rawMetaCrypt := doAuthedTestRequest(t, srv, http.MethodGet, "/api/media/meta?drive_id="+url.QueryEscape(driveID)+"&dir="+url.QueryEscape("/shows"))
	var metaCrypt struct {
		Items []MediaMetaItem `json:"items"`
	}
	_ = json.Unmarshal(rawMetaCrypt, &metaCrypt)
	if len(metaCrypt.Items) != 0 {
		t.Fatalf("加密作用域下的 media meta 必须被过滤，实际=%+v", metaCrypt.Items)
	}
}
