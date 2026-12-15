package webdav

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

func TestSanitizeAdditionSecurityAndTLSLock(t *testing.T) {
	// 1. 允许私网 HTTP、Tailscale CGNAT HTTP、回环 HTTP 与公网 HTTPS，且强制锁死 tls_insecure_skip_verify = false。
	validCases := []string{
		`{"address":"http://192.168.10.2:8730/","username":"rockpan","password":"strong_key_value_123","tls_insecure_skip_verify":true}`,
		`{"address":"http://100.88.12.34:8730","username":"rockpan","password":"strong_key_value_123","tls_insecure_skip_verify":true}`,
		`{"address":"http://127.0.0.1:8730/","username":"rockpan","password":"strong_key_value_123"}`,
		`{"address":"https://dav.example.com/root?foo=bar","username":"rockpan","password":"strong_key_value_123","tls_insecure_skip_verify":true}`,
	}
	for _, raw := range validCases {
		clean, err := SanitizeAddition(raw, false)
		if err != nil {
			t.Fatalf("合法 WebDAV 配置被误拦截 (%s): %v", raw, err)
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(clean), &parsed); err != nil {
			t.Fatal(err)
		}
		if skip, ok := parsed["tls_insecure_skip_verify"].(bool); !ok || skip {
			t.Fatalf("tls_insecure_skip_verify 必须被无条件锁死为 false，实际=%v", parsed["tls_insecure_skip_verify"])
		}
		if addr, _ := parsed["address"].(string); strings.Contains(addr, "?") {
			t.Fatalf("清洗后的 address 不应残留 query 参数: %s", addr)
		}
	}

	// 2. 拒绝公网 HTTP、公网域名 HTTP、URL 内嵌账号密码、通配地址及缺凭据。
	invalidCases := []string{
		`{"address":"http://8.8.8.8:8730/","username":"rockpan","password":"strong_key_value_123"}`,
		`{"address":"http://nas.example.com:8730/","username":"rockpan","password":"strong_key_value_123"}`,
		`{"address":"http://rockpan:secret123@192.168.1.5:8730/","username":"rockpan","password":"strong_key_value_123"}`,
		`{"address":"http://0.0.0.0:8730/","username":"rockpan","password":"strong_key_value_123"}`,
		`{"address":"http://192.168.1.5:8730/","username":"","password":"strong_key_value_123"}`,
		`{"address":"ftp://192.168.1.5:21/","username":"rockpan","password":"strong_key_value_123"}`,
	}
	for _, raw := range invalidCases {
		if _, err := SanitizeAddition(raw, false); err == nil {
			t.Fatalf("不安全或非法 WebDAV 配置期望被拒绝: %s", raw)
		}
	}
}

func TestToRockErrMapping(t *testing.T) {
	cases := []struct {
		err  error
		want error
	}{
		{errors.New("401 Unauthorized"), errs.ErrNeedRelogin},
		{errors.New("403 Forbidden"), errs.ErrTokenExpired},
		{errors.New("429 Too Many Requests"), errs.ErrRateLimited},
		{errors.New("405 Method Not Allowed"), errs.ErrNotSupported},
		{errors.New("501 Not Implemented"), errs.ErrNotSupported},
		{errors.New("404 Not Found"), errs.ErrNotFound},
		{errors.New("412 Precondition Failed"), errs.ErrConflict},
		{errors.New("x509: certificate signed by unknown authority"), errs.ErrNetwork},
	}
	for _, tc := range cases {
		got := toRockErr("stat", tc.err)
		if !errors.Is(got, tc.want) {
			t.Fatalf("toRockErr(%v) = %v, want errors.Is(_, %v)", tc.err, got, tc.want)
		}
	}
}

func TestWebDavAdapterAgainstLANGateway(t *testing.T) {
	Register()

	ctx := context.Background()
	tmp := t.TempDir()

	// 1. 拉起真实局域网模式 gw.Server 承载一个测试挂载点。
	remoteVFS := vfs.New(vfs.Config{StagingDir: tmp})
	remoteFake := fakedriver.New("acc-remote", "139Yun", nil)
	wantText := "hello-from-desktop-webdav-peer"
	if err := remoteFake.Put(ctx, "/", "doc.txt", bytes.NewReader([]byte(wantText)), int64(len(wantText)), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := remoteVFS.Mount(store.Mount{
		ID:        "m-remote",
		AccountID: "acc-remote",
		VFSPath:   "/cloud",
		Profile:   vfs.ProfileDocs,
	}, remoteFake); err != nil {
		t.Fatal(err)
	}

	lanKey := "LAN_ADAPTER_TEST_STRONG_KEY_123"
	gwSrv, err := gw.NewServer(gw.Config{
		ListenAddr: "127.0.0.1:0",
		AllowLAN:   true,
		BasicUser:  "rockpan",
		BasicKey:   lanKey,
		VFS:        remoteVFS,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := gwSrv.Start(); err != nil {
		t.Fatal(err)
	}
	defer gwSrv.Close(ctx)

	// 2. 通过 driver.Manager + WebDav 适配器挂载对端局域网网关。
	mgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: tmp,
		TempDir: tmp,
	})
	if err != nil {
		t.Fatal(err)
	}

	addBytes, _ := json.Marshal(map[string]any{
		"vendor":                   "other",
		"address":                  gwSrv.BaseURL() + "/",
		"username":                 "rockpan",
		"password":                 lanKey,
		"root_folder_path":         "/",
		"tls_insecure_skip_verify": true, // 验证适配层强制覆写为 false
	})
	drv, err := mgr.InstantiateRaw(ctx, store.Account{
		ID:            "peer-test",
		Driver:        DriverName,
		Label:         "对端桌面核心",
		PrimaryDriver: DriverName,
	}, string(addBytes))
	if err != nil {
		t.Fatalf("实例化 WebDav 驱动失败: %v", err)
	}
	defer drv.Close(ctx)

	// 3. List("/") 应看到 /cloud 与虚拟只读 AGPL 声明文件 SOURCE-CODE.txt。
	rootEntries, err := drv.List(ctx, "/")
	if err != nil {
		t.Fatalf("WebDav List(/) 失败: %v", err)
	}
	var foundCloud, foundSource bool
	for _, ent := range rootEntries {
		switch ent.Name {
		case "cloud":
			foundCloud = ent.IsDir
		case "SOURCE-CODE.txt":
			foundSource = !ent.IsDir && ent.Size > 0
		}
	}
	if !foundCloud || !foundSource {
		t.Fatalf("WebDav List(/) 缺少 cloud 或 SOURCE-CODE.txt: %+v", rootEntries)
	}

	// 4. Stat 与 ResolveLink + OpenRange 读取 /cloud/doc.txt 内容，验证 LinkMustProxy 保护 BasicAuth。
	stEnt, err := drv.Stat(ctx, "/cloud/doc.txt")
	if err != nil || stEnt.Size != int64(len(wantText)) {
		t.Fatalf("WebDav Stat(/cloud/doc.txt) 异常: ent=%+v err=%v", stEnt, err)
	}
	lk, err := drv.ResolveLink(ctx, "/cloud/doc.txt", nil)
	if err != nil {
		t.Fatalf("WebDav ResolveLink(/cloud/doc.txt) 失败: %v", err)
	}
	if lk.Policy != driver.LinkMustProxy {
		t.Fatalf("WebDav 必须强制 LinkMustProxy 防凭据泄漏，实际=%v", lk.Policy)
	}
	rc, err := lk.OpenRange(ctx, 0, -1)
	if err != nil {
		t.Fatalf("WebDav OpenRange 失败: %v", err)
	}
	gotBytes, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(gotBytes) != wantText {
		t.Fatalf("WebDav 读取远端文件内容不符: got=%q want=%q", string(gotBytes), wantText)
	}
}
