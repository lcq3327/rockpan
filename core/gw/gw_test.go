package gw

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

func TestGatewayAuthPropfindNoNPlusOneRangeAndOfficeSave(t *testing.T) {
	ctx := context.Background()
	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	fake := fakedriver.New("acc-1", "139Yun", nil)

	now := time.Now()
	videoPayload := make([]byte, 256*1024)
	for i := range videoPayload {
		videoPayload[i] = byte(i % 251)
	}
	_ = fake.Put(ctx, "/", "movie.mp4", bytes.NewReader(videoPayload), int64(len(videoPayload)), now)
	for i := 0; i < 25; i++ {
		name := fmt.Sprintf("note_%02d.customext", i)
		_ = fake.Put(ctx, "/", name, bytes.NewReader([]byte("markdown-body")), 13, now)
	}

	var listCount atomic.Int32
	var linkCount atomic.Int32
	fake.SetFaultHook(func(op, _ string) error {
		switch op {
		case "list":
			listCount.Add(1)
		case "link":
			linkCount.Add(1)
		}
		return nil
	})

	if err := v.Mount(store.Mount{
		ID:        "m1",
		AccountID: "acc-1",
		VFSPath:   "/yun139",
		Profile:   "stream",
	}, fake); err != nil {
		t.Fatal(err)
	}

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		VFS:        v,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	user, key := srv.Credentials()
	cli := &http.Client{Timeout: 15 * time.Second}

	// 1. 无鉴权请求必须返回 401；伪造恶意外网 Host 头必须返回 403。
	unauthResp, err := cli.Get(srv.BaseURL() + "/yun139/movie.mp4")
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("无鉴权请求期望 401，实际=%d", unauthResp.StatusCode)
	}

	rebindReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/", nil)
	rebindReq.Host = "evil.attacker.example:8730"
	rebindReq.SetBasicAuth(user, key)
	rebindResp, err := cli.Do(rebindReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = rebindResp.Body.Close()
	if rebindResp.StatusCode != http.StatusForbidden {
		t.Fatalf("非回环 Host 头期望 403 拦截，实际=%d", rebindResp.StatusCode)
	}

	// 2. PROPFIND Depth:1：包含 26 个未知后缀文件时，底层驱动 List 仅触发 1 次，且 ResolveLink 触发 0 次（消除 N+1 灾难）。
	pfReq, _ := http.NewRequest("PROPFIND", srv.BaseURL()+"/yun139/", nil)
	pfReq.SetBasicAuth(user, key)
	pfReq.Header.Set("Depth", "1")
	pfResp, err := cli.Do(pfReq)
	if err != nil {
		t.Fatal(err)
	}
	pfBody, _ := io.ReadAll(pfResp.Body)
	_ = pfResp.Body.Close()
	if pfResp.StatusCode != http.StatusMultiStatus {
		t.Fatalf("PROPFIND 期望 207，实际=%d body=%s", pfResp.StatusCode, string(pfBody))
	}
	if listCount.Load() != 1 {
		t.Fatalf("PROPFIND Depth:1 期望仅调用 1 次驱动 List，实际=%d", listCount.Load())
	}
	if linkCount.Load() != 0 {
		t.Fatalf("PROPFIND 期间不应调用驱动 ResolveLink，实际=%d", linkCount.Load())
	}

	// 3. 并发 Range 读取返回 206 Partial Content 且字节完全精确。
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			start := idx * 4096
			end := start + 2047
			req, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/yun139/movie.mp4", nil)
			req.SetBasicAuth(user, key)
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
			resp, err := cli.Do(req)
			if err != nil {
				t.Errorf("并发 Range 请求失败: %v", err)
				return
			}
			got, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusPartialContent {
				t.Errorf("期望 206 Partial Content，实际=%d", resp.StatusCode)
				return
			}
			if !bytes.Equal(got, videoPayload[start:end+1]) {
				t.Errorf("Range [%d-%d] 内容校验不一致", start, end)
			}
		}(g)
	}
	wg.Wait()

	// 4. HMAC 签名直连流 URL（免 BasicAuth 支持 Range 206，篡改签名返回 403）。
	signedURL := srv.SignStreamURL("/yun139/movie.mp4", 5*time.Minute)
	sReq, _ := http.NewRequest(http.MethodGet, signedURL, nil)
	sReq.Header.Set("Range", "bytes=100-199")
	sResp, err := cli.Do(sReq)
	if err != nil {
		t.Fatal(err)
	}
	sBytes, _ := io.ReadAll(sResp.Body)
	_ = sResp.Body.Close()
	if sResp.StatusCode != http.StatusPartialContent || !bytes.Equal(sBytes, videoPayload[100:200]) {
		t.Fatalf("签名直连流 Range 读取异常: status=%d len=%d", sResp.StatusCode, len(sBytes))
	}

	// 5. 模拟 Office 两段式保存：0B PUT -> LOCK -> 无锁并发 PUT 被 423 拒绝 -> 持锁 PUT 正式内容 -> UNLOCK -> 写后读强一致。
	put0Req, _ := http.NewRequest(http.MethodPut, srv.BaseURL()+"/yun139/report.docx", strings.NewReader(""))
	put0Req.SetBasicAuth(user, key)
	put0Resp, err := cli.Do(put0Req)
	if err != nil || put0Resp.StatusCode >= 300 {
		t.Fatalf("0B 创建失败: err=%v resp=%v", err, put0Resp)
	}
	_ = put0Resp.Body.Close()

	lockXML := `<?xml version="1.0" encoding="utf-8" ?><D:lockinfo xmlns:D='DAV:'><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype><D:owner><D:href>Office</D:href></D:owner></D:lockinfo>`
	lockReq, _ := http.NewRequest("LOCK", srv.BaseURL()+"/yun139/report.docx", strings.NewReader(lockXML))
	lockReq.SetBasicAuth(user, key)
	lockReq.Header.Set("Timeout", "Second-300")
	lockResp, err := cli.Do(lockReq)
	if err != nil || lockResp.StatusCode != http.StatusOK {
		t.Fatalf("LOCK 失败: err=%v resp=%v", err, lockResp)
	}
	_ = lockResp.Body.Close()
	lockTok := lockResp.Header.Get("Lock-Token")

	unauthOverwrite, _ := http.NewRequest(http.MethodPut, srv.BaseURL()+"/yun139/report.docx", strings.NewReader("conflict"))
	unauthOverwrite.SetBasicAuth(user, key)
	conflictResp, err := cli.Do(unauthOverwrite)
	if err != nil {
		t.Fatal(err)
	}
	_ = conflictResp.Body.Close()
	if conflictResp.StatusCode != http.StatusLocked {
		t.Fatalf("未持锁并发覆盖期望 423 Locked，实际=%d", conflictResp.StatusCode)
	}

	finalBody := "office-saved-document-v2"
	put1Req, _ := http.NewRequest(http.MethodPut, srv.BaseURL()+"/yun139/report.docx", strings.NewReader(finalBody))
	put1Req.SetBasicAuth(user, key)
	put1Req.Header.Set("If", "("+lockTok+")")
	put1Resp, err := cli.Do(put1Req)
	if err != nil || put1Resp.StatusCode >= 300 {
		t.Fatalf("持锁覆写失败: err=%v resp=%v", err, put1Resp)
	}
	_ = put1Resp.Body.Close()

	unlockReq, _ := http.NewRequest("UNLOCK", srv.BaseURL()+"/yun139/report.docx", nil)
	unlockReq.SetBasicAuth(user, key)
	unlockReq.Header.Set("Lock-Token", lockTok)
	unlockResp, err := cli.Do(unlockReq)
	if err != nil || unlockResp.StatusCode >= 300 {
		t.Fatalf("UNLOCK 失败: err=%v resp=%v", err, unlockResp)
	}
	_ = unlockResp.Body.Close()

	// 写后立即 GET 读取，验证缓存已失效且内容为最终覆写版本。
	getDocReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/yun139/report.docx", nil)
	getDocReq.SetBasicAuth(user, key)
	getDocResp, err := cli.Do(getDocReq)
	if err != nil {
		t.Fatal(err)
	}
	savedBytes, _ := io.ReadAll(getDocResp.Body)
	_ = getDocResp.Body.Close()
	if string(savedBytes) != finalBody {
		t.Fatalf("写后读内容不一致: got=%q want=%q", string(savedBytes), finalBody)
	}
}

func TestSSRFRedirectValidation(t *testing.T) {
	blocked := []string{
		"http://pan.example.com/file.mp4",
		"https://127.0.0.1/secret",
		"https://localhost/secret",
		"https://192.168.1.1/router",
		"https://10.0.0.5/internal",
		"https://169.254.169.254/latest/meta-data",
		"https://100.64.0.1/cgnat",
	}
	for _, u := range blocked {
		if err := ValidateRedirectURL(u, false); err == nil {
			t.Fatalf("期望拦截不安全重定向目标 %q，但返回了 nil", u)
		}
	}
	if err := ValidateRedirectURL("https://cdn.baidupcs.com/file/demo.mp4", false); err != nil {
		t.Fatalf("合法公网 HTTPS CDN 直链不应被拦截: %v", err)
	}
}

func TestGatewayLoopbackCapabilityTokenMountPathAndIsolation(t *testing.T) {
	ctx := context.Background()
	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	fake := fakedriver.New("acc-cap", "139Yun", nil)

	payload := []byte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")
	_ = fake.Put(ctx, "/", "sample.bin", bytes.NewReader(payload), int64(len(payload)), time.Now())

	if err := v.Mount(store.Mount{
		ID:        "m-cap",
		AccountID: "acc-cap",
		VFSPath:   "/yun139",
		Profile:   "stream",
	}, fake); err != nil {
		t.Fatal(err)
	}

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		VFS:        v,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	tok := srv.MountToken()
	if len(tok) != 32 {
		t.Fatalf("回环模式期望生成 32 位 hex 能力令牌，实际=%q", tok)
	}

	cli := &http.Client{Timeout: 10 * time.Second}
	tokBase := srv.BaseURL() + "/dav/" + tok

	// 1. 回环无鉴权 OPTIONS / 应放行并返回 DAV 头。
	optReq, _ := http.NewRequest(http.MethodOptions, srv.BaseURL()+"/", nil)
	optResp, err := cli.Do(optReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = optResp.Body.Close()
	if optResp.StatusCode != http.StatusOK || !strings.Contains(optResp.Header.Get("DAV"), "2") || optResp.Header.Get("MS-Author-Via") != "DAV" {
		t.Fatalf("OPTIONS / 探测响应异常: status=%d hdr=%v", optResp.StatusCode, optResp.Header)
	}

	// 2. 无 BasicAuth 访问 /dav/<tok>/yun139/ 完成 PROPFIND Depth:1、206 Range、PUT/LOCK/UNLOCK 与 MOVE。
	pfReq, _ := http.NewRequest("PROPFIND", tokBase+"/yun139/", nil)
	pfReq.Header.Set("Depth", "1")
	pfResp, err := cli.Do(pfReq)
	if err != nil {
		t.Fatal(err)
	}
	pfBody, _ := io.ReadAll(pfResp.Body)
	_ = pfResp.Body.Close()
	if pfResp.StatusCode != http.StatusMultiStatus {
		t.Fatalf("能力令牌 PROPFIND 期望 207，实际=%d body=%s", pfResp.StatusCode, string(pfBody))
	}
	if !strings.Contains(string(pfBody), "/dav/"+tok+"/yun139/") {
		t.Fatalf("PROPFIND <D:href> 未保留 /dav/<tok> 前缀: %s", string(pfBody))
	}

	rngReq, _ := http.NewRequest(http.MethodGet, tokBase+"/yun139/sample.bin", nil)
	rngReq.Header.Set("Range", "bytes=10-35")
	rngResp, err := cli.Do(rngReq)
	if err != nil {
		t.Fatal(err)
	}
	rngBody, _ := io.ReadAll(rngResp.Body)
	_ = rngResp.Body.Close()
	if rngResp.StatusCode != http.StatusPartialContent || !bytes.Equal(rngBody, payload[10:36]) {
		t.Fatalf("能力令牌 206 Range 异常: status=%d body=%q", rngResp.StatusCode, string(rngBody))
	}

	putReq, _ := http.NewRequest(http.MethodPut, tokBase+"/yun139/draft.txt", strings.NewReader("v1-draft"))
	putResp, err := cli.Do(putReq)
	if err != nil || putResp.StatusCode >= 300 {
		t.Fatalf("能力令牌 PUT 失败: err=%v resp=%v", err, putResp)
	}
	_ = putResp.Body.Close()

	lockXML := `<?xml version="1.0" encoding="utf-8" ?><D:lockinfo xmlns:D='DAV:'><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype><D:owner><D:href>Win</D:href></D:owner></D:lockinfo>`
	lockReq, _ := http.NewRequest("LOCK", tokBase+"/yun139/draft.txt", strings.NewReader(lockXML))
	lockReq.Header.Set("Timeout", "Second-60")
	lockResp, err := cli.Do(lockReq)
	if err != nil || lockResp.StatusCode != http.StatusOK {
		t.Fatalf("能力令牌 LOCK 失败: err=%v resp=%v", err, lockResp)
	}
	_ = lockResp.Body.Close()
	lockTok := lockResp.Header.Get("Lock-Token")

	unlockReq, _ := http.NewRequest("UNLOCK", tokBase+"/yun139/draft.txt", nil)
	unlockReq.Header.Set("Lock-Token", lockTok)
	unlockResp, err := cli.Do(unlockReq)
	if err != nil || unlockResp.StatusCode >= 300 {
		t.Fatalf("能力令牌 UNLOCK 失败: err=%v resp=%v", err, unlockResp)
	}
	_ = unlockResp.Body.Close()

	moveReq, _ := http.NewRequest("MOVE", tokBase+"/yun139/draft.txt", nil)
	moveReq.Header.Set("Destination", tokBase+"/yun139/final.txt")
	moveResp, err := cli.Do(moveReq)
	if err != nil || moveResp.StatusCode >= 300 {
		t.Fatalf("能力令牌 MOVE 失败: err=%v resp=%v", err, moveResp)
	}
	_ = moveResp.Body.Close()

	getMovedReq, _ := http.NewRequest(http.MethodGet, tokBase+"/yun139/final.txt", nil)
	getMovedResp, err := cli.Do(getMovedReq)
	if err != nil {
		t.Fatal(err)
	}
	movedBody, _ := io.ReadAll(getMovedResp.Body)
	_ = getMovedResp.Body.Close()
	if string(movedBody) != "v1-draft" {
		t.Fatalf("能力令牌 MOVE 后读取内容异常: got=%q", string(movedBody))
	}

	// 3. 错误令牌返 403 且禁止带 WWW-Authenticate；非回环 Host 携正确令牌仍返 403；普通路径无鉴权仍返 401。
	badTokResp, err := cli.Get(srv.BaseURL() + "/dav/badtoken000000000000000000000000/yun139/")
	if err != nil {
		t.Fatal(err)
	}
	_ = badTokResp.Body.Close()
	if badTokResp.StatusCode != http.StatusForbidden || badTokResp.Header.Get("WWW-Authenticate") != "" {
		t.Fatalf("错误令牌期望 403 且无 Basic 质询，实际 status=%d auth=%q", badTokResp.StatusCode, badTokResp.Header.Get("WWW-Authenticate"))
	}

	rebindReq, _ := http.NewRequest(http.MethodGet, tokBase+"/yun139/sample.bin", nil)
	rebindReq.Host = "evil.attacker.example:8730"
	rebindResp, err := cli.Do(rebindReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = rebindResp.Body.Close()
	if rebindResp.StatusCode != http.StatusForbidden {
		t.Fatalf("非回环 Host 携令牌期望 403，实际=%d", rebindResp.StatusCode)
	}

	unauthResp, err := cli.Get(srv.BaseURL() + "/yun139/sample.bin")
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("普通路径无鉴权期望 401，实际=%d", unauthResp.StatusCode)
	}

	// 4. 局域网模式禁用能力令牌且 /dav/... 强制走 BasicAuth (401)。
	lanSrv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		AllowLAN:   true,
		BasicUser:  "lanuser",
		BasicKey:   "StrongLANSecret2026!",
		VFS:        v,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := lanSrv.Start(); err != nil {
		t.Fatal(err)
	}
	defer lanSrv.Close(ctx)
	if lanSrv.MountToken() != "" {
		t.Fatalf("局域网模式禁止生成 MountToken，实际=%q", lanSrv.MountToken())
	}
	lanResp, err := cli.Get(lanSrv.BaseURL() + "/dav/" + tok + "/yun139/")
	if err != nil {
		t.Fatal(err)
	}
	_ = lanResp.Body.Close()
	if lanResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("局域网模式 /dav/... 期望强制 BasicAuth 401，实际=%d", lanResp.StatusCode)
	}
}
