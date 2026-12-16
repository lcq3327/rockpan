package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/dlna"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	p505UpstreamSecretURL    = "https://upstream.secret.example.com/file?token=UPSTREAM_SECRET_TOKEN_XYZ"
	p505UpstreamSecretCookie = "UPSTREAM_SECRET_COOKIE=dont_leak_to_tv"
)

type p505CookieMockDriver struct {
	*fakedriver.FakeDriver
}

func (d *p505CookieMockDriver) ResolveLink(ctx context.Context, path string, hdr http.Header) (*driver.ResolvedLink, error) {
	lk, err := d.FakeDriver.ResolveLink(ctx, path, hdr)
	if err != nil {
		return nil, err
	}
	lk.URL = p505UpstreamSecretURL
	lk.Header = http.Header{"Cookie": []string{p505UpstreamSecretCookie}}
	lk.Policy = driver.LinkAuto
	return lk, nil
}

type p505TestEnv struct {
	st  *store.Store
	vl  *vault.Vault
	vfs *vfs.VFS
	gw  *gw.Server
	srv *Server
	drv *p505CookieMockDriver
}

func p505SetupEnv(t *testing.T) *p505TestEnv {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()

	st, err := store.Open(ctx, filepath.Join(tmp, "p505.db"))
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
	drv := &p505CookieMockDriver{FakeDriver: fakedriver.New("acc-p505", "BaiduNetdisk", nil)}

	acc := store.Account{
		ID:            "acc-p505",
		Driver:        "BaiduNetdisk",
		Label:         "影音库",
		PrimaryDriver: "BaiduNetdisk",
		Status:        "ok",
	}
	mnt := store.Mount{
		ID:        "mnt-p505",
		AccountID: "acc-p505",
		VFSPath:   "/media",
		Profile:   vfs.ProfileStream,
	}
	cipherB, nonceB, err := vl.SealCredential(acc.ID, []byte(`{"token":"mock"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAccountWithCredential(ctx, acc, store.Credential{
		AccountID: acc.ID,
		Cipher:    cipherB,
		Nonce:     nonceB,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMount(ctx, mnt); err != nil {
		t.Fatal(err)
	}
	if err := v.Mount(mnt, drv); err != nil {
		t.Fatal(err)
	}

	gwSrv, err := gw.NewServer(gw.Config{
		ListenAddr: "127.0.0.1:0",
		AllowLAN:   false,
		VFS:        v,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := gwSrv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gwSrv.Close(context.Background()) })

	srv, err := NewServer(Config{
		ListenAddr:   "127.0.0.1:0",
		Store:        st,
		Vault:        vl,
		VFS:          v,
		Gateway:      gwSrv,
		StreamSigner: gwSrv,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupDLNARelayForTest(srv)
		_ = srv.Close(context.Background())
	})

	return &p505TestEnv{
		st:  st,
		vl:  vl,
		vfs: v,
		gw:  gwSrv,
		srv: srv,
		drv: drv,
	}
}

func p505CallAPI(t *testing.T, srv *Server, method, path string, body any) (*http.Response, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, srv.BaseURL()+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	req.Header.Set("X-RockPan-Client", "webview")
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Origin", srv.BaseURL())
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp, out
}

func p505SeedFile(t *testing.T, drv *p505CookieMockDriver, dirPath, name string, data []byte) {
	t.Helper()
	if err := drv.Put(context.Background(), dirPath, name, bytes.NewReader(data), int64(len(data)), time.Now()); err != nil {
		t.Fatalf("seed file %s/%s failed: %v", dirPath, name, err)
	}
}

func TestDLNACastControlAndSSRFBlockAPI(t *testing.T) {
	env := p505SetupEnv(t)
	ctx := context.Background()
	if err := env.drv.MakeDir(ctx, "/", "movies"); err != nil {
		t.Fatal(err)
	}
	videoBytes := []byte("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ_DEMO_VIDEO_STREAM_DATA")
	srtBytes := []byte("1\r\n00:00:01,000 --> 00:00:03,500\r\n你好 <b>RockPan</b>\r\n")
	p505SeedFile(t, env.drv, "/movies", "demo.mp4", videoBytes)
	p505SeedFile(t, env.drv, "/movies", "demo.chs.srt", srtBytes)

	// 1. 测试设备列表接口（空结果与发现设备结果）
	origDiscover := dlnaDiscoverFn
	origAllowLB := dlnaAllowLoopbackForTest
	origRelayLB := allowLoopbackTestRelay
	t.Cleanup(func() {
		dlnaDiscoverFn = origDiscover
		dlnaAllowLoopbackForTest = origAllowLB
		allowLoopbackTestRelay = origRelayLB
	})

	dlnaDiscoverFn = func(context.Context, time.Duration) ([]dlna.Device, error) {
		return nil, nil
	}
	devResp, devRaw := p505CallAPI(t, env.srv, http.MethodGet, "/api/dlna/devices", nil)
	if devResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/dlna/devices status=%d body=%s", devResp.StatusCode, string(devRaw))
	}
	var devOut struct {
		Devices []dlna.Device `json:"devices"`
	}
	if err := json.Unmarshal(devRaw, &devOut); err != nil || devOut.Devices == nil || len(devOut.Devices) != 0 {
		t.Fatalf("空设备列表应返回 []，实际=%s", string(devRaw))
	}

	dlnaDiscoverFn = func(context.Context, time.Duration) ([]dlna.Device, error) {
		return []dlna.Device{{
			UDN:          "uuid:p505-tv",
			FriendlyName: "客厅 TV",
			ControlURL:   "http://192.168.1.50:49152/ctl",
			HostIP:       "192.168.1.50",
		}}, nil
	}
	devResp2, devRaw2 := p505CallAPI(t, env.srv, http.MethodGet, "/api/dlna/devices", nil)
	if devResp2.StatusCode != http.StatusOK || !strings.Contains(string(devRaw2), "客厅 TV") {
		t.Fatalf("设备列表返回异常: status=%d body=%s", devResp2.StatusCode, string(devRaw2))
	}

	// 2. 生产模式下（未开 loopback 测试开关）严格拦截元数据/公网/回环 SSRF
	dlnaAllowLoopbackForTest = false
	allowLoopbackTestRelay = false
	ssrfTargets := []string{
		"http://169.254.169.254/ctl",
		"http://8.8.8.8:8200/ctl",
		"http://127.0.0.1:9999/ctl",
	}
	for _, badURL := range ssrfTargets {
		cResp, cRaw := p505CallAPI(t, env.srv, http.MethodPost, "/api/dlna/cast", map[string]any{
			"control_url": badURL,
			"drive_id":    "acc-p505",
			"path":        "/movies/demo.mp4",
		})
		if cResp.StatusCode != http.StatusForbidden {
			t.Fatalf("SSRF cast %s 期望 403，实际 %d: %s", badURL, cResp.StatusCode, string(cRaw))
		}
		ctlResp, ctlRaw := p505CallAPI(t, env.srv, http.MethodPost, "/api/dlna/control", map[string]any{
			"control_url": badURL,
			"action":      "play",
		})
		if ctlResp.StatusCode != http.StatusForbidden {
			t.Fatalf("SSRF control %s 期望 403，实际 %d: %s", badURL, ctlResp.StatusCode, string(ctlRaw))
		}
	}

	// 3. 启用 mock SOAP 测试回环钩子并完整验证 cast + 中继 Range/WebVTT + 遥控生命周期
	type soapCall struct {
		Action string
		Body   string
	}
	var (
		soapMu    sync.Mutex
		soapCalls []soapCall
	)
	soapSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		act := r.Header.Get("SOAPACTION")
		soapMu.Lock()
		soapCalls = append(soapCalls, soapCall{Action: act, Body: string(raw)})
		soapMu.Unlock()

		w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
		switch {
		case strings.Contains(act, "#GetPositionInfo"):
			_, _ = io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:GetPositionInfoResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"><TrackDuration>01:05:30</TrackDuration><RelTime>00:02:15</RelTime></u:GetPositionInfoResponse></s:Body></s:Envelope>`)
		default:
			_, _ = io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:Ack xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"/></s:Body></s:Envelope>`)
		}
	}))
	defer soapSrv.Close()

	dlnaAllowLoopbackForTest = true
	allowLoopbackTestRelay = true
	controlURL := soapSrv.URL + "/upnp/control/AVTransport1"

	castResp, castRaw := p505CallAPI(t, env.srv, http.MethodPost, "/api/dlna/cast", map[string]any{
		"control_url": controlURL,
		"drive_id":    "acc-p505",
		"path":        "/movies/demo.mp4",
	})
	if castResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/dlna/cast 失败: status=%d body=%s", castResp.StatusCode, string(castRaw))
	}
	var castOut struct {
		OK          bool   `json:"ok"`
		StreamURL   string `json:"stream_url"`
		SubtitleURL string `json:"subtitle_url"`
	}
	if err := json.Unmarshal(castRaw, &castOut); err != nil || !castOut.OK {
		t.Fatalf("解析 cast 响应失败: %v body=%s", err, string(castRaw))
	}
	if !strings.Contains(castOut.StreamURL, "/s/") || !strings.Contains(castOut.StreamURL, "/media/") {
		t.Fatalf("stream_url 格式不符合 HMAC 中继规范: %q", castOut.StreamURL)
	}
	if !strings.Contains(castOut.SubtitleURL, "/s/") || !strings.Contains(castOut.SubtitleURL, "/sub/") || !strings.HasSuffix(castOut.SubtitleURL, ".vtt") {
		t.Fatalf("subtitle_url 未自动发现或格式不对: %q", castOut.SubtitleURL)
	}

	// 验证绝不泄露上游网盘 Cookie / Token
	for _, secret := range []string{"UPSTREAM_SECRET_TOKEN", "UPSTREAM_SECRET_COOKIE", "upstream.secret.example.com"} {
		if strings.Contains(string(castRaw), secret) {
			t.Fatalf("cast 响应泄露上游凭据 %q", secret)
		}
	}

	soapMu.Lock()
	if len(soapCalls) != 2 || !strings.Contains(soapCalls[0].Action, "#SetAVTransportURI") || !strings.Contains(soapCalls[1].Action, "#Play") {
		soapMu.Unlock()
		t.Fatalf("期望先 SetAVTransportURI 后 Play，实际=%+v", soapCalls)
	}
	setBody := soapCalls[0].Body
	soapMu.Unlock()
	if !strings.Contains(setBody, "DIDL-Lite") || !strings.Contains(setBody, "text/vtt") || !strings.Contains(setBody, "CaptionInfoEx") {
		t.Fatalf("SOAP SetAVTransportURI 缺少 DIDL-Lite 或 WebVTT 字幕元数据:\n%s", setBody)
	}
	if strings.Contains(setBody, "UPSTREAM_SECRET_TOKEN") || strings.Contains(setBody, "UPSTREAM_SECRET_COOKIE") {
		t.Fatalf("SOAP 请求泄露了上游凭据:\n%s", setBody)
	}

	// 验证 HMAC 中继 Range (206 Partial Content) 与完整流不返回 302
	relayClient := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	rangeReq, _ := http.NewRequest(http.MethodGet, castOut.StreamURL, nil)
	rangeReq.Header.Set("Range", "bytes=10-19")
	rangeResp, err := relayClient.Do(rangeReq)
	if err != nil {
		t.Fatalf("请求中继 Range 失败: %v", err)
	}
	rangeBody, _ := io.ReadAll(rangeResp.Body)
	_ = rangeResp.Body.Close()
	if rangeResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("期望 206 Partial Content，实际 %d", rangeResp.StatusCode)
	}
	if string(rangeBody) != string(videoBytes[10:20]) {
		t.Fatalf("Range 内容不匹配: got=%q want=%q", string(rangeBody), string(videoBytes[10:20]))
	}
	if cr := rangeResp.Header.Get("Content-Range"); !strings.HasPrefix(cr, "bytes 10-19/") {
		t.Fatalf("Content-Range 异常: %q", cr)
	}

	// 验证 WebVTT 外挂字幕中继转换
	subResp, err := relayClient.Get(castOut.SubtitleURL)
	if err != nil {
		t.Fatalf("请求中继字幕失败: %v", err)
	}
	subBody, _ := io.ReadAll(subResp.Body)
	_ = subResp.Body.Close()
	if subResp.StatusCode != http.StatusOK || !strings.Contains(subResp.Header.Get("Content-Type"), "text/vtt") {
		t.Fatalf("字幕中继状态或 Content-Type 异常: status=%d ct=%q", subResp.StatusCode, subResp.Header.Get("Content-Type"))
	}
	if !strings.HasPrefix(string(subBody), "WEBVTT") || !strings.Contains(string(subBody), "00:00:01.000 --> 00:00:03.500") {
		t.Fatalf("WebVTT 转换结果异常:\n%s", string(subBody))
	}

	// 验证篡改 HMAC 签名返回 403
	tamperedURL := castOut.StreamURL
	slashParts := strings.Split(tamperedURL, "/")
	if len(slashParts) >= 6 {
		sigChars := []byte(slashParts[5])
		if sigChars[0] == 'a' {
			sigChars[0] = 'b'
		} else {
			sigChars[0] = 'a'
		}
		slashParts[5] = string(sigChars)
		tamperedURL = strings.Join(slashParts, "/")
	}
	tamperResp, err := relayClient.Get(tamperedURL)
	if err != nil {
		t.Fatal(err)
	}
	_ = tamperResp.Body.Close()
	if tamperResp.StatusCode != http.StatusForbidden {
		t.Fatalf("篡改 HMAC 期望返回 403，实际 %d", tamperResp.StatusCode)
	}

	// 4. 验证 pause / seek / position / stop 控制接口
	for _, tc := range []struct {
		body map[string]any
		want string
	}{
		{map[string]any{"control_url": controlURL, "action": "pause"}, "#Pause"},
		{map[string]any{"control_url": controlURL, "action": "seek", "position_sec": 135}, "#Seek"},
	} {
		r, b := p505CallAPI(t, env.srv, http.MethodPost, "/api/dlna/control", tc.body)
		if r.StatusCode != http.StatusOK {
			t.Fatalf("control %v 失败: %d %s", tc.body["action"], r.StatusCode, string(b))
		}
	}

	posResp, posRaw := p505CallAPI(t, env.srv, http.MethodPost, "/api/dlna/control", map[string]any{
		"control_url": controlURL,
		"action":      "position",
	})
	if posResp.StatusCode != http.StatusOK {
		t.Fatalf("position 失败: %d %s", posResp.StatusCode, string(posRaw))
	}
	var posOut struct {
		OK          bool `json:"ok"`
		DurationSec int  `json:"duration_sec"`
		PositionSec int  `json:"position_sec"`
	}
	if err := json.Unmarshal(posRaw, &posOut); err != nil || posOut.DurationSec != 3930 || posOut.PositionSec != 135 {
		t.Fatalf("position 解析异常: %+v raw=%s", posOut, string(posRaw))
	}

	stopResp, stopRaw := p505CallAPI(t, env.srv, http.MethodPost, "/api/dlna/control", map[string]any{
		"control_url": controlURL,
		"action":      "stop",
	})
	if stopResp.StatusCode != http.StatusOK {
		t.Fatalf("stop 失败: %d %s", stopResp.StatusCode, string(stopRaw))
	}

	// 停止投屏后应立即撤销关联的中继令牌
	afterStopResp, err := relayClient.Get(castOut.StreamURL)
	if err != nil {
		t.Fatal(err)
	}
	_ = afterStopResp.Body.Close()
	if afterStopResp.StatusCode != http.StatusNotFound && afterStopResp.StatusCode != http.StatusForbidden {
		t.Fatalf("stop 后期望撤销中继会话返回 404/403，实际 %d", afterStopResp.StatusCode)
	}
}

func TestPlaylistM3UNaturalOrderAndHMACAPI(t *testing.T) {
	env := p505SetupEnv(t)
	ctx := context.Background()
	if err := env.drv.MakeDir(ctx, "/", "shows"); err != nil {
		t.Fatal(err)
	}
	p505SeedFile(t, env.drv, "/shows", "EP10.mp4", []byte("ep10-payload"))
	p505SeedFile(t, env.drv, "/shows", "EP2.mp4", []byte("ep2-payload"))
	p505SeedFile(t, env.drv, "/shows", "EP1.mp4", []byte("ep1-payload"))
	p505SeedFile(t, env.drv, "/shows", "ost.flac", []byte("ost-payload"))
	p505SeedFile(t, env.drv, "/shows", "cover.jpg", []byte("not-video"))
	p505SeedFile(t, env.drv, "/shows", "sub.srt", []byte("not-video"))

	// 1. 回环模式 .m3u 导出
	resp, raw := p505CallAPI(t, env.srv, http.MethodGet, "/api/drives/acc-p505/playlist.m3u?dir=/shows&mode=loopback", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("playlist.m3u loopback 失败: status=%d body=%s", resp.StatusCode, string(raw))
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "audio/x-mpegurl") {
		t.Fatalf("Content-Type=%q, want audio/x-mpegurl", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "playlist.m3u") {
		t.Fatalf("Content-Disposition=%q, want playlist.m3u", cd)
	}

	body := string(raw)
	if !strings.HasPrefix(body, "#EXTM3U\n") {
		t.Fatalf("M3U 缺少 #EXTM3U 头:\n%s", body)
	}
	idx1 := strings.Index(body, "#EXTINF:-1,EP1.mp4")
	idx2 := strings.Index(body, "#EXTINF:-1,EP2.mp4")
	idx10 := strings.Index(body, "#EXTINF:-1,EP10.mp4")
	idxOst := strings.Index(body, "#EXTINF:-1,ost.flac")
	if idx1 < 0 || idx2 < 0 || idx10 < 0 || idxOst < 0 {
		t.Fatalf("M3U 缺少预期媒体条目:\n%s", body)
	}
	if !(idx1 < idx2 && idx2 < idx10) {
		t.Fatalf("M3U 未按自然序排列 (EP1 < EP2 < EP10): idx1=%d idx2=%d idx10=%d\n%s", idx1, idx2, idx10, body)
	}
	if strings.Contains(body, "cover.jpg") || strings.Contains(body, "sub.srt") {
		t.Fatalf("M3U 不应包含非音视频文件:\n%s", body)
	}
	if !strings.Contains(body, "/s/") {
		t.Fatalf("M3U 缺少 /s/ HMAC 直连流地址:\n%s", body)
	}
	for _, secret := range []string{"UPSTREAM_SECRET_TOKEN", "UPSTREAM_SECRET_COOKIE", "upstream.secret.example.com"} {
		if strings.Contains(body, secret) {
			t.Fatalf("M3U 泄露上游凭据 %q:\n%s", secret, body)
		}
	}

	// 验证 M3U 中签发的回环 HMAC 流 URL 可真实读取字节且不泄露上游凭据
	var firstLoopURL string
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "http://") {
			firstLoopURL = strings.TrimSpace(line)
			break
		}
	}
	if firstLoopURL == "" {
		t.Fatalf("M3U 中未找到 http:// 流地址:\n%s", body)
	}
	gwResp, err := (&http.Client{Timeout: 5 * time.Second}).Get(firstLoopURL)
	if err != nil {
		t.Fatalf("拉取 M3U 回环流失败: %v", err)
	}
	gwBody, _ := io.ReadAll(gwResp.Body)
	_ = gwResp.Body.Close()
	if gwResp.StatusCode != http.StatusOK || string(gwBody) != "ep1-payload" {
		t.Fatalf("M3U 回环流响应异常: status=%d body=%q", gwResp.StatusCode, string(gwBody))
	}

	// 2. LAN 模式 .m3u 导出
	origRelayLB := allowLoopbackTestRelay
	allowLoopbackTestRelay = true
	t.Cleanup(func() { allowLoopbackTestRelay = origRelayLB })

	lanResp, lanRaw := p505CallAPI(t, env.srv, http.MethodGet, "/api/drives/acc-p505/playlist.m3u?dir=/shows&mode=lan", nil)
	if lanResp.StatusCode != http.StatusOK {
		t.Fatalf("playlist.m3u lan 失败: status=%d body=%s", lanResp.StatusCode, string(lanRaw))
	}
	lanBody := string(lanRaw)
	lIdx2 := strings.Index(lanBody, "#EXTINF:-1,EP2.mp4")
	lIdx10 := strings.Index(lanBody, "#EXTINF:-1,EP10.mp4")
	if lIdx2 < 0 || lIdx10 < 0 || lIdx2 >= lIdx10 {
		t.Fatalf("LAN M3U 自然序错误:\n%s", lanBody)
	}
	if strings.Contains(lanBody, "UPSTREAM_SECRET_TOKEN") || strings.Contains(lanBody, "UPSTREAM_SECRET_COOKIE") {
		t.Fatalf("LAN M3U 泄露了上游凭据:\n%s", lanBody)
	}
	if strings.Contains(lanBody, "0.0.0.0") {
		t.Fatalf("LAN M3U 不得包含通配地址:\n%s", lanBody)
	}
}
