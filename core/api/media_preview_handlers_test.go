package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func doAuthedJSONRequest(t *testing.T, srv *Server, method, path string, bodyObj any) (*http.Response, []byte) {
	t.Helper()
	var bodyReader io.Reader
	if bodyObj != nil {
		raw, err := json.Marshal(bodyObj)
		if err != nil {
			t.Fatal(err)
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, srv.BaseURL()+path, bodyReader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	req.Header.Set("X-RockPan-Client", "webview")
	req.Header.Set("Origin", srv.BaseURL())
	if bodyObj != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp, raw
}

func TestSubtitleDiscoveryAndSRTToWebVTT(t *testing.T) {
	ctx := context.Background()
	srv, _, fakeDrv, driveID := newPreviewStreamTestEnv(t, false)

	videoBytes := []byte("fake mp4 bytes")
	_ = fakeDrv.Put(ctx, "/", "movie.mp4", bytes.NewReader(videoBytes), int64(len(videoBytes)), time.Now())

	srtPayload := "\xEF\xBB\xBF1\r\n00:00:01,500 --> 00:00:04,250\r\n<b>你好</b><script>alert(1)</script> RockPan\r\n\r\n2\r\n00:00:05,000 --> 00:00:07,000\r\n第二行字幕\r\n"
	_ = fakeDrv.Put(ctx, "/", "movie.zh.srt", strings.NewReader(srtPayload), int64(len(srtPayload)), time.Now())

	vttPayload := "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHello RockPan\n"
	_ = fakeDrv.Put(ctx, "/", "movie.en.vtt", strings.NewReader(vttPayload), int64(len(vttPayload)), time.Now())

	otherSRT := "1\n00:00:01,000 --> 00:00:02,000\nUnrelated\n"
	_ = fakeDrv.Put(ctx, "/", "other.srt", strings.NewReader(otherSRT), int64(len(otherSRT)), time.Now())

	resp, raw := doAuthedTestRequest(t, srv, http.MethodGet, "/api/drives/"+driveID+"/subtitles?path="+url.QueryEscape("/movie.mp4"))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("subtitles status = %d, body = %s", resp.StatusCode, string(raw))
	}
	var listRes struct {
		OK     bool                    `json:"ok"`
		Tracks []DriveSubtitleTrackDTO `json:"tracks"`
	}
	if err := json.Unmarshal(raw, &listRes); err != nil {
		t.Fatal(err)
	}
	if !listRes.OK || len(listRes.Tracks) != 2 {
		t.Fatalf("期望匹配 2 条同前缀字幕轨（不含 other.srt），实际 = %+v", listRes.Tracks)
	}
	if listRes.Tracks[0].Ext != ".vtt" || listRes.Tracks[0].Lang != "en" {
		t.Fatalf("期望 .vtt 英文轨排首位，实际 = %+v", listRes.Tracks[0])
	}
	if listRes.Tracks[1].Ext != ".srt" || listRes.Tracks[1].Lang != "zh" {
		t.Fatalf("期望次条为中文 .srt，实际 = %+v", listRes.Tracks[1])
	}

	subResp, subRaw := doAuthedTestRequest(t, srv, http.MethodGet, "/api/drives/"+driveID+"/subtitle?path="+url.QueryEscape("/movie.zh.srt"))
	if subResp.StatusCode != http.StatusOK {
		t.Fatalf("subtitle serve status = %d, body = %s", subResp.StatusCode, string(subRaw))
	}
	if ct := strings.ToLower(subResp.Header.Get("Content-Type")); !strings.HasPrefix(ct, "text/vtt") {
		t.Fatalf("期望 text/vtt Content-Type，实际 = %q", ct)
	}
	if subResp.Header.Get("X-Content-Type-Options") != "nosniff" || subResp.Header.Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("字幕响应缺少安全头: nosniff=%q csp=%q", subResp.Header.Get("X-Content-Type-Options"), subResp.Header.Get("Content-Security-Policy"))
	}
	vttText := string(subRaw)
	if !strings.HasPrefix(vttText, "WEBVTT\n") {
		t.Fatalf("SRT 转 VTT 缺少 WEBVTT 头: %q", vttText)
	}
	if !strings.Contains(vttText, "00:00:01.500 --> 00:00:04.250") {
		t.Fatalf("SRT 时间轴逗号应替换为点号: %q", vttText)
	}
	if strings.Contains(strings.ToLower(vttText), "<script") || strings.Contains(vttText, "alert(1)") || strings.Contains(vttText, "<b>") {
		t.Fatalf("字幕内容未过滤脚本与 HTML 标签: %q", vttText)
	}
	if !strings.Contains(vttText, "你好 RockPan") {
		t.Fatalf("合法字幕正文被误删: %q", vttText)
	}
}

func TestMediaProgressPersistenceAndAutoClear(t *testing.T) {
	srv, _, _, driveID := newPreviewStreamTestEnv(t, false)

	// 1. 初始读取返回 0。
	r0, raw0 := doAuthedTestRequest(t, srv, http.MethodGet, "/api/media/progress?drive_id="+url.QueryEscape(driveID)+"&path="+url.QueryEscape("/video/ep01.mp4"))
	if r0.StatusCode != http.StatusOK {
		t.Fatalf("initial progress status = %d, body = %s", r0.StatusCode, string(raw0))
	}
	var got struct {
		OK          bool    `json:"ok"`
		Cleared     bool    `json:"cleared"`
		PositionSec float64 `json:"position_sec"`
		DurationSec float64 `json:"duration_sec"`
	}
	_ = json.Unmarshal(raw0, &got)
	if !got.OK || got.PositionSec != 0 {
		t.Fatalf("初始进度应为 0: %+v", got)
	}

	// 2. 保存播放进度。
	r1, raw1 := doAuthedJSONRequest(t, srv, http.MethodPost, "/api/media/progress", map[string]any{
		"drive_id":     driveID,
		"path":         "/video/ep01.mp4",
		"position_sec": 124.5,
		"duration_sec": 600,
	})
	if r1.StatusCode != http.StatusOK {
		t.Fatalf("save progress status = %d, body = %s", r1.StatusCode, string(raw1))
	}
	_ = json.Unmarshal(raw1, &got)
	if got.Cleared || got.PositionSec != 124.5 {
		t.Fatalf("保存进度返回值异常: %+v", got)
	}

	// 3. 再次读取命中保存点。
	_, raw2 := doAuthedTestRequest(t, srv, http.MethodGet, "/api/media/progress?drive_id="+url.QueryEscape(driveID)+"&path="+url.QueryEscape("/video/ep01.mp4"))
	_ = json.Unmarshal(raw2, &got)
	if got.PositionSec != 124.5 || got.DurationSec != 600 {
		t.Fatalf("读取持久化进度失败: %+v", got)
	}

	// 4. 接近播放完毕（>= 97%）自动清除记忆。
	_, raw3 := doAuthedJSONRequest(t, srv, http.MethodPost, "/api/media/progress", map[string]any{
		"drive_id":     driveID,
		"path":         "/video/ep01.mp4",
		"position_sec": 588,
		"duration_sec": 600,
	})
	_ = json.Unmarshal(raw3, &got)
	if !got.Cleared || got.PositionSec != 0 {
		t.Fatalf("接近完播时期望自动清理续播进度: %+v", got)
	}

	// 5. 超出 200 条上限时自动截断淘汰最旧记录。
	for i := 0; i < maxMediaResumeItems+5; i++ {
		_, _ = doAuthedJSONRequest(t, srv, http.MethodPost, "/api/media/progress", map[string]any{
			"drive_id":     driveID,
			"path":         fmt.Sprintf("/video/item-%03d.mp4", i),
			"position_sec": 45,
			"duration_sec": 300,
		})
	}
	srv.mediaProgressMu.Lock()
	stored, err := srv.loadMediaResumeListLocked(context.Background())
	srv.mediaProgressMu.Unlock()
	if err != nil || len(stored) != maxMediaResumeItems {
		t.Fatalf("续播持久化上限应控制在 %d 条以内，实际=%d err=%v", maxMediaResumeItems, len(stored), err)
	}
}

func TestDriveSaveTextConflictAndSecurity(t *testing.T) {
	ctx := context.Background()
	srv, _, fakeDrv, driveID := newPreviewStreamTestEnv(t, false)

	_ = fakeDrv.MakeDir(ctx, "/", "notes")
	initialContent := "# Todo v1\n- item 1\n"
	t1 := time.Now().Add(-2 * time.Minute).Truncate(time.Second)
	if err := fakeDrv.Put(ctx, "/notes", "todo.md", strings.NewReader(initialContent), int64(len(initialContent)), t1); err != nil {
		t.Fatal(err)
	}

	// 1. 预览返回并发校验头。
	prevResp, prevRaw := doAuthedTestRequest(t, srv, http.MethodGet, "/api/drives/"+driveID+"/preview?path="+url.QueryEscape("/notes/todo.md"))
	if prevResp.StatusCode != http.StatusOK || string(prevRaw) != initialContent {
		t.Fatalf("preview 响应异常: status=%d body=%q", prevResp.StatusCode, string(prevRaw))
	}
	expMod, _ := strconv.ParseInt(prevResp.Header.Get("X-RockPan-Mod-Time"), 10, 64)
	expSize, _ := strconv.ParseInt(prevResp.Header.Get("X-RockPan-Size"), 10, 64)
	if expMod <= 0 || expSize != int64(len(initialContent)) {
		t.Fatalf("缺少 X-RockPan-Mod-Time / X-RockPan-Size 头: mod=%d size=%d", expMod, expSize)
	}

	// 2. 携带正确预期版本号保存成功。
	v2Content := "# Todo v2\n- updated line\n"
	saveResp, saveRaw := doAuthedJSONRequest(t, srv, http.MethodPost, "/api/drives/"+driveID+"/save-text", map[string]any{
		"path":              "/notes/todo.md",
		"content":           v2Content,
		"expected_mod_time": expMod,
		"expected_size":     expSize,
	})
	if saveResp.StatusCode != http.StatusOK {
		t.Fatalf("save-text 失败: status=%d body=%s", saveResp.StatusCode, string(saveRaw))
	}

	// 3. 再次使用过期版本触发 409 冲突拦截。
	conflictResp, conflictRaw := doAuthedJSONRequest(t, srv, http.MethodPost, "/api/drives/"+driveID+"/save-text", map[string]any{
		"path":              "/notes/todo.md",
		"content":           "# Stale overwrite",
		"expected_mod_time": expMod,
		"expected_size":     expSize,
	})
	if conflictResp.StatusCode != http.StatusConflict || !strings.Contains(string(conflictRaw), `"conflict"`) {
		t.Fatalf("期望返回 409 conflict，实际 status=%d body=%s", conflictResp.StatusCode, string(conflictRaw))
	}

	// 4. force=true 确认覆盖成功。
	forceResp, forceRaw := doAuthedJSONRequest(t, srv, http.MethodPost, "/api/drives/"+driveID+"/save-text", map[string]any{
		"path":    "/notes/todo.md",
		"content": "# Forced v3",
		"force":   true,
	})
	if forceResp.StatusCode != http.StatusOK {
		t.Fatalf("force save-text 失败: status=%d body=%s", forceResp.StatusCode, string(forceRaw))
	}
	_, checkRaw := doAuthedTestRequest(t, srv, http.MethodGet, "/api/drives/"+driveID+"/preview?path="+url.QueryEscape("/notes/todo.md"))
	if string(checkRaw) != "# Forced v3" {
		t.Fatalf("强覆盖后内容未生效: %q", string(checkRaw))
	}

	// 5. 安全边界：.html 禁止 (415)、NUL 字节禁止 (400)、超大文本禁止 (413)、只读挂载禁止 (403)。
	rHTML, _ := doAuthedJSONRequest(t, srv, http.MethodPost, "/api/drives/"+driveID+"/save-text", map[string]any{
		"path":    "/notes/evil.html",
		"content": "<script>alert(1)</script>",
	})
	if rHTML.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("保存 .html 期望 415，实际=%d", rHTML.StatusCode)
	}
	rNUL, _ := doAuthedJSONRequest(t, srv, http.MethodPost, "/api/drives/"+driveID+"/save-text", map[string]any{
		"path":    "/notes/todo.md",
		"content": "bad\x00content",
	})
	if rNUL.StatusCode != http.StatusBadRequest {
		t.Fatalf("含 NUL 字节期望 400，实际=%d", rNUL.StatusCode)
	}
	rTooBig, _ := doAuthedJSONRequest(t, srv, http.MethodPost, "/api/drives/"+driveID+"/save-text", map[string]any{
		"path":    "/notes/todo.md",
		"content": strings.Repeat("a", previewMaxTextBytes+1),
	})
	if rTooBig.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("超限文本期望 413，实际=%d", rTooBig.StatusCode)
	}

	mnts, _ := srv.cfg.Store.ListMounts(ctx)
	for _, m := range mnts {
		if m.AccountID == driveID {
			m.ReadOnly = true
			_ = srv.cfg.Store.SaveMount(ctx, m)
			_ = srv.cfg.VFS.Mount(m, fakeDrv)
		}
	}
	rRO, _ := doAuthedJSONRequest(t, srv, http.MethodPost, "/api/drives/"+driveID+"/save-text", map[string]any{
		"path":    "/notes/todo.md",
		"content": "blocked readonly",
		"force":   true,
	})
	if rRO.StatusCode != http.StatusForbidden {
		t.Fatalf("只读挂载保存期望 403，实际=%d", rRO.StatusCode)
	}
}

func TestDriveThumbnailGenerationCacheAndSecurity(t *testing.T) {
	ctx := context.Background()
	srv, _, fakeDrv, driveID := newPreviewStreamTestEnv(t, false)

	_ = fakeDrv.MakeDir(ctx, "/", "photos")

	// 生成 640x480 真实透明+彩色 PNG。
	img := image.NewNRGBA(image.Rect(0, 0, 640, 480))
	for y := 0; y < 480; y++ {
		for x := 0; x < 640; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x % 256), G: uint8(y % 256), B: 200, A: 220})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	if err := fakeDrv.Put(ctx, "/photos", "cover.png", bytes.NewReader(pngBuf.Bytes()), int64(pngBuf.Len()), time.Now()); err != nil {
		t.Fatal(err)
	}

	evilSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	_ = fakeDrv.Put(ctx, "/photos", "evil.png", bytes.NewReader(evilSVG), int64(len(evilSVG)), time.Now())

	mdBytes := []byte("# readme\n")
	_ = fakeDrv.Put(ctx, "/photos", "readme.md", bytes.NewReader(mdBytes), int64(len(mdBytes)), time.Now())

	// 1. 首次请求缩略图（w=160 -> 160x120 JPEG，MISS）。
	t1Resp, t1Raw := doAuthedTestRequest(t, srv, http.MethodGet, "/api/drives/"+driveID+"/thumb?path="+url.QueryEscape("/photos/cover.png")+"&w=160")
	if t1Resp.StatusCode != http.StatusOK {
		t.Fatalf("thumb status = %d, body = %s", t1Resp.StatusCode, string(t1Raw))
	}
	if ct := strings.ToLower(t1Resp.Header.Get("Content-Type")); ct != "image/jpeg" {
		t.Fatalf("期望缩略图输出 image/jpeg，实际=%q", ct)
	}
	if t1Resp.Header.Get("X-Content-Type-Options") != "nosniff" || t1Resp.Header.Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("缩略图缺少安全响应头")
	}
	if t1Resp.Header.Get("X-RockPan-Thumb-Cache") != "MISS" {
		t.Fatalf("首次请求期望 MISS，实际=%q", t1Resp.Header.Get("X-RockPan-Thumb-Cache"))
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(t1Raw))
	if err != nil || cfg.Width != 160 || cfg.Height != 120 {
		t.Fatalf("缩略图尺寸期望 160x120 JPEG，实际=%+v err=%v", cfg, err)
	}

	// 2. 二次请求命中 LRU 缓存（HIT）。
	t2Resp, t2Raw := doAuthedTestRequest(t, srv, http.MethodGet, "/api/drives/"+driveID+"/thumb?path="+url.QueryEscape("/photos/cover.png")+"&w=160")
	if t2Resp.StatusCode != http.StatusOK || t2Resp.Header.Get("X-RockPan-Thumb-Cache") != "HIT" || !bytes.Equal(t1Raw, t2Raw) {
		t.Fatalf("二次缩略图期望 HIT 且内容一致，status=%d cache=%q", t2Resp.StatusCode, t2Resp.Header.Get("X-RockPan-Thumb-Cache"))
	}

	// 3. 伪装 PNG 的 SVG 与非图片后缀返回 415。
	evilResp, _ := doAuthedTestRequest(t, srv, http.MethodGet, "/api/drives/"+driveID+"/thumb?path="+url.QueryEscape("/photos/evil.png"))
	if evilResp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("伪造 SVG 应返回 415，实际=%d", evilResp.StatusCode)
	}
	mdResp, _ := doAuthedTestRequest(t, srv, http.MethodGet, "/api/drives/"+driveID+"/thumb?path="+url.QueryEscape("/photos/readme.md"))
	if mdResp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("非图片文档请求缩略图应返回 415，实际=%d", mdResp.StatusCode)
	}
}

func TestShiftWebVTTTimestampsAndSubtitleOffset(t *testing.T) {
	sample := "WEBVTT\n\n00:00:01.000 --> 00:00:03.500 align:start\nHello\n\n00:05.250 --> 00:07.000\nWorld\n"

	// 1. 零偏移原样返回
	if got := shiftWebVTTTimestamps(sample, 0); got != sample {
		t.Fatalf("offset=0 should return unchanged text, got:\n%s", got)
	}

	// 2. 正向偏移保留 cue 后缀并归一化 MM:SS.mmm
	pos := shiftWebVTTTimestamps(sample, 1500)
	if !strings.Contains(pos, "00:00:02.500 --> 00:00:05.000 align:start") {
		t.Fatalf("positive shift mismatch:\n%s", pos)
	}
	if !strings.Contains(pos, "00:00:06.750 --> 00:00:08.500") {
		t.Fatalf("short timestamp shift mismatch:\n%s", pos)
	}

	// 3. 负向偏移夹紧至 00:00:00.000 且 end >= start
	neg := shiftWebVTTTimestamps(sample, -2000)
	if !strings.Contains(neg, "00:00:00.000 --> 00:00:01.500 align:start") {
		t.Fatalf("negative shift clamp mismatch:\n%s", neg)
	}

	// 4. 超界偏移夹紧至 ±60000ms
	if clampSubtitleOffsetMs(999_999) != maxSubtitleOffsetMs || clampSubtitleOffsetMs(-999_999) != -maxSubtitleOffsetMs {
		t.Fatalf("clamp bounds mismatch")
	}
}
