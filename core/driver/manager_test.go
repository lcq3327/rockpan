package driver_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

func TestManagerCredentialHookPersistsToVaultAndBlocksOnlineAPI(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()

	st, err := store.Open(ctx, filepath.Join(tmpDir, "test.db"))
	if err != nil {
		t.Fatalf("store.Open 失败: %v", err)
	}
	defer st.Close()

	memSeal, _ := vault.NewMemorySealer()
	v := vault.New(memSeal)
	if _, err := v.InitNew("master-pass-s1-07"); err != nil {
		t.Fatalf("vault.InitNew 失败: %v", err)
	}

	mgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: tmpDir,
		Store:   st,
		Vault:   v,
	})
	if err != nil {
		t.Fatalf("NewManager 失败: %v", err)
	}

	initPlain := []byte(`{"refresh_token":"rt_old_11111111"}`)
	c, n, err := v.SealCredential("acc-bd-01", initPlain)
	if err != nil {
		t.Fatalf("SealCredential 失败: %v", err)
	}
	err = st.SaveAccountWithCredential(ctx,
		store.Account{ID: "acc-bd-01", Driver: "BaiduNetdisk", Label: "百度测试"},
		store.Credential{AccountID: "acc-bd-01", Cipher: c, Nonce: n},
	)
	if err != nil {
		t.Fatalf("SaveAccountWithCredential 失败: %v", err)
	}

	// 1. 模拟上游驱动旋转 token 并调用 MustSaveDriverStorage -> 自动经 vault 加密落入 SQLite。
	rawDrv, err := rockpanfacade.NewUninitDriver("BaiduNetdisk", "acc-bd-01", `{"refresh_token":"rt_rotated_99999999"}`)
	if err != nil {
		t.Fatalf("NewUninitDriver 失败: %v", err)
	}
	rockpanfacade.TriggerSaveDriverStorage(rawDrv)

	updatedCred, err := st.GetCredential(ctx, "acc-bd-01")
	if err != nil {
		t.Fatalf("GetCredential 失败: %v", err)
	}
	if bytes.Contains(updatedCred.Cipher, []byte("rt_rotated")) {
		t.Fatalf("SQLite 凭据表密文中不应出现明文旋转 token")
	}
	decrypted, err := v.OpenCredential("acc-bd-01", updatedCred.Cipher, updatedCred.Nonce)
	if err != nil || !strings.Contains(string(decrypted), "rt_rotated_99999999") {
		t.Fatalf("期望解密还原出旋转后的新 token，实际: %q err=%v", string(decrypted), err)
	}

	// 2. 验证 D-010：未授权在线 API 的请求以及 api.extscreen.com / 169.254.169.254 均被拦截。
	pt := mgr.Transport()
	for _, blockedURL := range []string{
		"https://api.oplist.org/baiduyun/renewapi",
		"http://api.extscreen.com/quarkdrive/token",
		"http://169.254.169.254/latest/meta-data/",
	} {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, blockedURL, nil)
		_, rtErr := pt.RoundTrip(req)
		if !errors.Is(rtErr, errs.ErrOutboundBlocked) {
			t.Fatalf("URL %s 应返回 ErrOutboundBlocked，实际: %v", blockedURL, rtErr)
		}
	}

	// 3. 验证 D-012：带代理路由的账号走 HTTP 代理，无代理国内账号直连目标站。
	var proxyHits, directHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxyHits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxySrv.Close()

	domesticSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		directHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer domesticSrv.Close()

	gCtx := driver.WithAccountRoute(ctx, driver.AccountRoute{
		AccountID:  "acc-gd",
		DriverName: "GoogleDrive",
		ProxyURL:   proxySrv.URL,
	})
	gReq, _ := http.NewRequestWithContext(gCtx, http.MethodGet, "http://example.com/drive/v3/files", nil)
	if resp, err := pt.RoundTrip(gReq); err != nil {
		t.Fatalf("代理请求失败: %v", err)
	} else {
		_ = resp.Body.Close()
	}

	dCtx := driver.WithAccountRoute(ctx, driver.AccountRoute{
		AccountID:  "acc-139",
		DriverName: "139Yun",
		ProxyURL:   "",
	})
	dReq, _ := http.NewRequestWithContext(dCtx, http.MethodGet, domesticSrv.URL+"/list", nil)
	if resp, err := pt.RoundTrip(dReq); err != nil {
		t.Fatalf("国内直连请求失败: %v", err)
	} else {
		_ = resp.Body.Close()
	}

	if proxyHits.Load() != 1 || directHits.Load() != 1 {
		t.Fatalf("代理隔离异常: proxyHits=%d directHits=%d", proxyHits.Load(), directHits.Load())
	}
}

func TestFakeDriverCRUDAndRangeRead(t *testing.T) {
	ctx := context.Background()
	fd := fakedriver.New("acc-fake", "FakeDrive", nil)

	if err := fd.MakeDir(ctx, "/", "videos"); err != nil {
		t.Fatalf("MakeDir 失败: %v", err)
	}
	payload := []byte("0123456789ABCDEF")
	if err := fd.Put(ctx, "/videos", "demo.mp4", bytes.NewReader(payload), int64(len(payload)), time.Now()); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}

	lk, err := fd.ResolveLink(ctx, "/videos/demo.mp4", nil)
	if err != nil {
		t.Fatalf("ResolveLink 失败: %v", err)
	}
	rc, err := lk.OpenRange(ctx, 4, 6)
	if err != nil {
		t.Fatalf("OpenRange 失败: %v", err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if string(got) != "456789" {
		t.Fatalf("Range 读取期望 456789，实际: %q", string(got))
	}
}
