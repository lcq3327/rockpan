package gw

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

type cdnCapableFakeDriver struct {
	*fakedriver.FakeDriver
	cdnBaseURL string
	linkCalls  atomic.Int32
}

func (d *cdnCapableFakeDriver) ResolveLink(ctx context.Context, relPath string, clientHeader http.Header) (*driver.ResolvedLink, error) {
	d.linkCalls.Add(1)
	base, err := d.FakeDriver.ResolveLink(ctx, relPath, clientHeader)
	if err != nil {
		return nil, err
	}
	base.URL = d.cdnBaseURL + relPath
	base.Policy = driver.LinkAuto
	return base, nil
}

func TestObsidianProfileForcesProxyETagAndConditionalHeaders(t *testing.T) {
	ctx := context.Background()
	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})

	baseFake := fakedriver.New("acc-obs", "139Yun", nil)
	now := time.Now().Truncate(time.Second)
	_ = baseFake.Put(ctx, "/", "daily.md", bytes.NewReader([]byte("# v1")), 4, now)

	drv := &cdnCapableFakeDriver{
		FakeDriver: baseFake,
		cdnBaseURL: "https://cdn.yun139-example.com",
	}

	// 即使传入 LinkMode="redirect"，obsidian 档也必须强制走本机 proxy 确保返回 ETag。
	if err := v.Mount(store.Mount{
		ID:        "m-obs",
		AccountID: "acc-obs",
		VFSPath:   "/vault",
		Profile:   vfs.ProfileObsidian,
		LinkMode:  "redirect",
	}, drv); err != nil {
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
	noRedirectCli := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// 1. obsidian 档下 GET 绝不返回 302，而是 200 中继并携带 ETag。
	getReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/vault/daily.md", nil)
	getReq.SetBasicAuth(user, key)
	getResp, err := noRedirectCli.Do(getReq)
	if err != nil {
		t.Fatal(err)
	}
	bodyV1, _ := io.ReadAll(getResp.Body)
	_ = getResp.Body.Close()
	if getResp.StatusCode != http.StatusOK || string(bodyV1) != "# v1" {
		t.Fatalf("obsidian 档期望 200 中继正文，实际 status=%d body=%q", getResp.StatusCode, string(bodyV1))
	}
	etagV1 := getResp.Header.Get("ETag")
	if etagV1 == "" {
		t.Fatalf("obsidian 档必须返回非空 ETag 响应头")
	}

	// 2. If-None-Match 命中当前 ETag 时返回 304 Not Modified，且不触发新的底层 ResolveLink。
	beforeLinks := drv.linkCalls.Load()
	inmReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/vault/daily.md", nil)
	inmReq.SetBasicAuth(user, key)
	inmReq.Header.Set("If-None-Match", etagV1)
	inmResp, err := noRedirectCli.Do(inmReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = inmResp.Body.Close()
	if inmResp.StatusCode != http.StatusNotModified {
		t.Fatalf("If-None-Match 命中期望 304，实际=%d", inmResp.StatusCode)
	}
	if drv.linkCalls.Load() != beforeLinks {
		t.Fatalf("304 缓存命中不应触发底层 ResolveLink: before=%d after=%d", beforeLinks, drv.linkCalls.Load())
	}

	// 3. PUT If-None-Match: * 对已存在笔记必须返回 412 防静默覆盖；对新笔记返回 201 Created。
	putCreateConflict, _ := http.NewRequest(http.MethodPut, srv.BaseURL()+"/vault/daily.md", strings.NewReader("# accidental overwrite"))
	putCreateConflict.SetBasicAuth(user, key)
	putCreateConflict.Header.Set("If-None-Match", "*")
	conflictResp, err := noRedirectCli.Do(putCreateConflict)
	if err != nil {
		t.Fatal(err)
	}
	_ = conflictResp.Body.Close()
	if conflictResp.StatusCode != http.StatusPreconditionFailed {
		t.Fatalf("已存在文件上 If-None-Match: * 期望 412，实际=%d", conflictResp.StatusCode)
	}

	putNewReq, _ := http.NewRequest(http.MethodPut, srv.BaseURL()+"/vault/inbox.md", strings.NewReader("# inbox"))
	putNewReq.SetBasicAuth(user, key)
	putNewReq.Header.Set("If-None-Match", "*")
	putNewResp, err := noRedirectCli.Do(putNewReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = putNewResp.Body.Close()
	if putNewResp.StatusCode != http.StatusCreated && putNewResp.StatusCode != http.StatusNoContent {
		t.Fatalf("新文件 If-None-Match: * 期望创建成功，实际=%d", putNewResp.StatusCode)
	}

	// 4. PUT If-Match 携带过期 ETag 返回 412；携带正确 ETag 覆写成功。
	stalePut, _ := http.NewRequest(http.MethodPut, srv.BaseURL()+"/vault/daily.md", strings.NewReader("# stale"))
	stalePut.SetBasicAuth(user, key)
	stalePut.Header.Set("If-Match", `"stale-etag-000"`)
	staleResp, err := noRedirectCli.Do(stalePut)
	if err != nil {
		t.Fatal(err)
	}
	_ = staleResp.Body.Close()
	if staleResp.StatusCode != http.StatusPreconditionFailed {
		t.Fatalf("过期 If-Match 期望 412 Precondition Failed，实际=%d", staleResp.StatusCode)
	}

	validPut, _ := http.NewRequest(http.MethodPut, srv.BaseURL()+"/vault/daily.md", strings.NewReader("# v2 updated"))
	validPut.SetBasicAuth(user, key)
	validPut.Header.Set("If-Match", etagV1)
	validResp, err := noRedirectCli.Do(validPut)
	if err != nil {
		t.Fatal(err)
	}
	_ = validResp.Body.Close()
	if validResp.StatusCode >= 300 {
		t.Fatalf("匹配 ETag 的 PUT 期望成功，实际=%d", validResp.StatusCode)
	}

	// 5. PROPPATCH 优雅返回 501 Not Implemented。
	ppReq, _ := http.NewRequest("PROPPATCH", srv.BaseURL()+"/vault/daily.md", strings.NewReader(`<?xml version="1.0"?><propertyupdate xmlns="DAV:"></propertyupdate>`))
	ppReq.SetBasicAuth(user, key)
	ppResp, err := noRedirectCli.Do(ppReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = ppResp.Body.Close()
	if ppResp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("PROPPATCH 期望 501 Not Implemented，实际=%d", ppResp.StatusCode)
	}

	// 6. 运行期免重挂热切回 stream 档：同一挂载路径立即切换为 302 直链重定向。
	if _, err := v.UpdateMountProfile("/vault", vfs.ProfileStream, ""); err != nil {
		t.Fatalf("热切换至 stream 失败: %v", err)
	}
	streamReq, _ := http.NewRequest(http.MethodGet, srv.BaseURL()+"/vault/daily.md", nil)
	streamReq.SetBasicAuth(user, key)
	streamResp, err := noRedirectCli.Do(streamReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = streamResp.Body.Close()
	if streamResp.StatusCode != http.StatusFound || streamResp.Header.Get("Location") != "https://cdn.yun139-example.com/daily.md" {
		t.Fatalf("热切换至 stream 后期望 302 直链，实际 status=%d loc=%q", streamResp.StatusCode, streamResp.Header.Get("Location"))
	}
}

type bulkObsidianVaultDriver struct {
	*fakedriver.FakeDriver
	entries   []driver.Entry
	listCount atomic.Int32
	statCount atomic.Int32
	linkCount atomic.Int32
}

func (b *bulkObsidianVaultDriver) List(_ context.Context, dirPath string) ([]driver.Entry, error) {
	b.listCount.Add(1)
	if dirPath == "/" || dirPath == "" {
		cp := make([]driver.Entry, len(b.entries))
		copy(cp, b.entries)
		return cp, nil
	}
	return nil, nil
}

func (b *bulkObsidianVaultDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	if relPath != "/" && relPath != "" {
		b.statCount.Add(1)
	}
	return b.FakeDriver.Stat(ctx, relPath)
}

func (b *bulkObsidianVaultDriver) ResolveLink(ctx context.Context, relPath string, hdr http.Header) (*driver.ResolvedLink, error) {
	b.linkCount.Add(1)
	return b.FakeDriver.ResolveLink(ctx, relPath, hdr)
}

func TestObsidian2500SmallFilesPropfindDepth1NoNPlusOne(t *testing.T) {
	ctx := context.Background()
	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})

	const totalFiles = 2500
	now := time.Now().Truncate(time.Second)
	entries := make([]driver.Entry, totalFiles)
	for i := 0; i < totalFiles; i++ {
		ext := ".md"
		switch {
		case i == totalFiles-1 || i%250 == 0:
			ext = ".obsidian-cfg" // 混入未知后缀文件验证绝不触发 N+1 OpenFile 嗅探
		case i%10 == 0:
			ext = ".canvas"
		case i%5 == 0:
			ext = ".json"
		}
		name := fmt.Sprintf("note_%04d%s", i, ext)
		entries[i] = driver.Entry{
			ID:      fmt.Sprintf("fid-%d", i),
			Path:    "/" + name,
			Name:    name,
			Size:    128,
			ModTime: now,
			IsDir:   false,
		}
	}

	vaultDrv := &bulkObsidianVaultDriver{
		FakeDriver: fakedriver.New("acc-2500", "Quark", nil),
		entries:    entries,
	}

	if err := v.Mount(store.Mount{
		ID:        "m-2500",
		AccountID: "acc-2500",
		VFSPath:   "/obsidian",
		Profile:   vfs.ProfileObsidian,
	}, vaultDrv); err != nil {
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

	start := time.Now()
	req, _ := http.NewRequest("PROPFIND", srv.BaseURL()+"/obsidian/", nil)
	req.SetBasicAuth(user, key)
	req.Header.Set("Depth", "1")
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	xmlBytes, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}

	if resp.StatusCode != http.StatusMultiStatus {
		t.Fatalf("2500 文件 PROPFIND 期望 207，实际=%d", resp.StatusCode)
	}
	if vaultDrv.listCount.Load() != 1 {
		t.Fatalf("2500 文件 PROPFIND 必须仅触发 1 次底层 List（消除 N+1），实际=%d", vaultDrv.listCount.Load())
	}
	if vaultDrv.statCount.Load() != 0 || vaultDrv.linkCount.Load() != 0 {
		t.Fatalf("2500 文件 PROPFIND 不应触发子文件 Stat(%d) 或 ResolveLink(%d)", vaultDrv.statCount.Load(), vaultDrv.linkCount.Load())
	}
	// 无 -race 生产态实测约 370ms；开启 CGO -race 时 1.48MB XML 反射序列化约有 6 倍插桩开销（~2.3s），设 5s 守门防抖。
	if elapsed > 5*time.Second {
		t.Fatalf("2500 文件 PROPFIND 耗时超出性能红线: %s", elapsed)
	}
	t.Logf("2500 小文件 PROPFIND Depth:1 实测耗时: %s (XML 大小: %d bytes)", elapsed, len(xmlBytes))

	xmlStr := string(xmlBytes)
	for _, mustTag := range []string{"getetag", "getcontentlength", "getcontenttype", "getlastmodified", "resourcetype", "note_0001.md", "note_2499.obsidian-cfg"} {
		if !strings.Contains(xmlStr, mustTag) {
			t.Fatalf("PROPFIND XML 缺少 Obsidian 必需标签或条目 %q", mustTag)
		}
	}
}

func TestDynamicLANServerValidationAndAGPLSourceCodeFile(t *testing.T) {
	ctx := context.Background()
	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	fakeDrv := fakedriver.New("acc-lan", "139Yun", nil)
	_ = fakeDrv.Put(ctx, "/", "readme.txt", bytes.NewReader([]byte("lan-vfs-content")), 15, time.Now())
	if err := v.Mount(store.Mount{
		ID:        "m-lan",
		AccountID: "acc-lan",
		VFSPath:   "/cloud",
		Profile:   vfs.ProfileDocs,
	}, fakeDrv); err != nil {
		t.Fatal(err)
	}

	// 1. 直接以 AllowLAN=true 构造必须拒绝通配地址、公网 IP、域名与弱凭据。
	badSpecs := []struct {
		addr string
		key  string
	}{
		{"0.0.0.0:8730", "strong_lan_pass_123456"},
		{"[::]:8730", "strong_lan_pass_123456"},
		{"8.8.8.8:8730", "strong_lan_pass_123456"},
		{"example.com:8730", "strong_lan_pass_123456"},
		{"192.168.1.10:8730", "short"},
	}
	for _, tc := range badSpecs {
		if _, err := NewServer(Config{
			ListenAddr: tc.addr,
			AllowLAN:   true,
			BasicUser:  "rockpan",
			BasicKey:   tc.key,
			VFS:        v,
		}); err == nil {
			t.Fatalf("期望拒绝不安全的局域网网关配置 %+v，但返回 nil", tc)
		}
	}
	// 校验私有 IP 与 Tailscale CGNAT 地址通过 ValidateLANListenAddr。
	for _, okAddr := range []string{"192.168.1.20:8730", "10.0.0.5:8730", "172.16.8.9:8730", "100.88.12.34:8730"} {
		if _, _, err := ValidateLANListenAddr(okAddr); err != nil {
			t.Fatalf("可信私网地址 %s 不应被拦截: %v", okAddr, err)
		}
	}

	// 2. 启动主回环网关，验证默认回环不暴露 /SOURCE-CODE.txt。
	primary, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		VFS:        v,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := primary.Start(); err != nil {
		t.Fatal(err)
	}
	defer primary.Close(ctx)

	pUser, pKey := primary.Credentials()
	cli := &http.Client{Timeout: 10 * time.Second}
	pSrcReq, _ := http.NewRequest(http.MethodGet, primary.BaseURL()+"/SOURCE-CODE.txt", nil)
	pSrcReq.SetBasicAuth(pUser, pKey)
	pSrcResp, err := cli.Do(pSrcReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = pSrcResp.Body.Close()
	if pSrcResp.StatusCode != http.StatusNotFound {
		t.Fatalf("默认回环模式不应暴露 /SOURCE-CODE.txt，实际 status=%d", pSrcResp.StatusCode)
	}

	// 3. 动态启停局域网监听：拒绝通配地址与弱凭据，使用私网/回环 IP + ≥12 位强口令成功启停。
	if _, err := primary.EnableLAN(ctx, "0.0.0.0:0", "rockpan", "strong_lan_pass_123456"); err == nil {
		t.Fatalf("EnableLAN 必须拒绝通配地址")
	}
	if _, err := primary.EnableLAN(ctx, "127.0.0.1:0", "rockpan", "12345"); err == nil {
		t.Fatalf("EnableLAN 必须拒绝不足 12 位的弱凭据")
	}

	lanKey := "LAN_STRONG_AUTH_KEY_987654"
	st, err := primary.EnableLAN(ctx, "127.0.0.1:0", "rockpan", lanKey)
	if err != nil {
		t.Fatalf("EnableLAN 启动失败: %v", err)
	}
	if !st.Enabled || st.SourceCodePath != "/SOURCE-CODE.txt" || !strings.HasPrefix(st.BaseURL, "http://127.0.0.1:") {
		t.Fatalf("LANStatus 状态异常: %+v", st)
	}

	// 4. 校验 LAN 根 PROPFIND Depth:1 同时列出挂载点 /cloud 与虚拟只读文件 SOURCE-CODE.txt。
	pfReq, _ := http.NewRequest("PROPFIND", st.BaseURL+"/", nil)
	pfReq.SetBasicAuth("rockpan", lanKey)
	pfReq.Header.Set("Depth", "1")
	pfResp, err := cli.Do(pfReq)
	if err != nil {
		t.Fatal(err)
	}
	pfBody, _ := io.ReadAll(pfResp.Body)
	_ = pfResp.Body.Close()
	if pfResp.StatusCode != http.StatusMultiStatus || !strings.Contains(string(pfBody), "SOURCE-CODE.txt") || !strings.Contains(string(pfBody), "cloud") {
		t.Fatalf("LAN 根目录 PROPFIND 应包含 cloud 与 SOURCE-CODE.txt: status=%d body=%s", pfResp.StatusCode, string(pfBody))
	}

	// 5. GET /SOURCE-CODE.txt 返回 AGPL-3.0 声明与仓库链接；PUT/DELETE 必须返回 403 只读拦截。
	srcReq, _ := http.NewRequest(http.MethodGet, st.BaseURL+"/SOURCE-CODE.txt", nil)
	srcReq.SetBasicAuth("rockpan", lanKey)
	srcResp, err := cli.Do(srcReq)
	if err != nil {
		t.Fatal(err)
	}
	srcBody, _ := io.ReadAll(srcResp.Body)
	_ = srcResp.Body.Close()
	srcText := string(srcBody)
	if srcResp.StatusCode != http.StatusOK || !strings.Contains(srcText, "AGPL-3.0") || !strings.Contains(srcText, "github.com/lcq3327/rockpan") || !strings.Contains(srcText, "Version:") {
		t.Fatalf("GET /SOURCE-CODE.txt 内容不符合 AGPL 声明要求: status=%d body=%s", srcResp.StatusCode, srcText)
	}

	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		mutReq, _ := http.NewRequest(method, st.BaseURL+"/SOURCE-CODE.txt", strings.NewReader("tamper"))
		mutReq.SetBasicAuth("rockpan", lanKey)
		mutResp, mErr := cli.Do(mutReq)
		if mErr != nil {
			t.Fatal(mErr)
		}
		_ = mutResp.Body.Close()
		if mutResp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s /SOURCE-CODE.txt 期望 403 只读拦截，实际=%d", method, mutResp.StatusCode)
		}
	}

	// 6. LAN 网关正常读写挂载目录。
	putReq, _ := http.NewRequest(http.MethodPut, st.BaseURL+"/cloud/from_phone.txt", strings.NewReader("from-mobile"))
	putReq.SetBasicAuth("rockpan", lanKey)
	putResp, err := cli.Do(putReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = putResp.Body.Close()
	if putResp.StatusCode >= 300 {
		t.Fatalf("LAN 写入挂载目录失败: status=%d", putResp.StatusCode)
	}

	getReq, _ := http.NewRequest(http.MethodGet, st.BaseURL+"/cloud/from_phone.txt", nil)
	getReq.SetBasicAuth("rockpan", lanKey)
	getResp, err := cli.Do(getReq)
	if err != nil {
		t.Fatal(err)
	}
	gotData, _ := io.ReadAll(getResp.Body)
	_ = getResp.Body.Close()
	if getResp.StatusCode != http.StatusOK || string(gotData) != "from-mobile" {
		t.Fatalf("LAN 回读写入文件失败: status=%d data=%q", getResp.StatusCode, string(gotData))
	}

	// 7. 伪造公网 Host 头必须被 403 拒绝。
	badHostReq, _ := http.NewRequest(http.MethodGet, st.BaseURL+"/SOURCE-CODE.txt", nil)
	badHostReq.Host = "evil.example.com"
	badHostReq.SetBasicAuth("rockpan", lanKey)
	badHostResp, err := cli.Do(badHostReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = badHostResp.Body.Close()
	if badHostResp.StatusCode != http.StatusForbidden {
		t.Fatalf("非法公网 Host 头期望 403，实际=%d", badHostResp.StatusCode)
	}

	// 8. 关闭局域网监听后，LAN 地址断开但主回环网关依然正常。
	if err := primary.DisableLAN(ctx); err != nil {
		t.Fatalf("DisableLAN 失败: %v", err)
	}
	if primary.LANStatus().Enabled {
		t.Fatalf("DisableLAN 后 LANStatus().Enabled 应为 false")
	}
	if _, err := cli.Get(st.BaseURL + "/SOURCE-CODE.txt"); err == nil {
		t.Fatalf("DisableLAN 后局域网端口应已关闭")
	}
	loopGet, _ := http.NewRequest(http.MethodGet, primary.BaseURL()+"/cloud/readme.txt", nil)
	loopGet.SetBasicAuth(pUser, pKey)
	loopResp, err := cli.Do(loopGet)
	if err != nil {
		t.Fatalf("DisableLAN 不应影响主回环网关: %v", err)
	}
	_ = loopResp.Body.Close()
	if loopResp.StatusCode != http.StatusOK {
		t.Fatalf("主回环网关期望 200，实际=%d", loopResp.StatusCode)
	}
}
