package baidu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/store"
)

func TestSanitizeAdditionWebCookieForcesOfficialAndNoOnline(t *testing.T) {
	t.Parallel()

	raw := `{
		"auth_mode": "web_cookie",
		"bduss": "bduss_val_abc",
		"stoken": "stoken_val_xyz",
		"download_api": "crack_video",
		"use_online_api": true,
		"api_url_address": "https://api.oplist.org/baiduyun/renewapi"
	}`
	cleaned, err := SanitizeAddition(raw, true)
	if err != nil {
		t.Fatalf("web_cookie SanitizeAddition 失败: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(cleaned), &got); err != nil {
		t.Fatal(err)
	}
	if got["download_api"] != "official" || got["use_online_api"] != false || got["api_url_address"] != "" {
		t.Fatalf("web_cookie 模式也必须锁死 official 且禁用 online api: %+v", got)
	}
	if _, err := SanitizeAddition(`{"auth_mode":"web_cookie","bduss":""}`, false); !errors.Is(err, errs.ErrNeedRelogin) {
		t.Fatalf("缺少 bduss 应返回 ErrNeedRelogin，实际=%v", err)
	}
}

func TestWebSessionDriverOperationsOffline(t *testing.T) {
	t.Parallel()

	var invalidSession atomic.Bool
	var lastOpera, lastCreatePath, lastSuperfileSeq string
	var searchHit atomic.Bool

	var mock *httptest.Server
	mock = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ck := r.Header.Get("Cookie"); !strings.Contains(ck, "BDUSS=bd_u1") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if invalidSession.Load() && r.URL.Path == "/api/quota" {
			_, _ = w.Write([]byte(`{"errno":-6,"errmsg":"not login"}`))
			return
		}
		switch r.URL.Path {
		case "/api/quota":
			_, _ = w.Write([]byte(`{"errno":0,"total":2199023255552,"used":1024}`))
		case "/api/list":
			dir := r.URL.Query().Get("dir")
			if dir == "/work" {
				_, _ = w.Write([]byte(`{"errno":0,"list":[{"fs_id":101,"path":"/work/sub","server_filename":"sub","size":0,"isdir":1,"server_mtime":1700000000},{"fs_id":102,"path":"/work/hello.txt","server_filename":"hello.txt","size":12,"isdir":0,"server_mtime":1700000100,"md5":"abcd1234"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"errno":0,"list":[]}`))
		case "/api/create":
			_ = r.ParseForm()
			lastCreatePath = r.Form.Get("path")
			_, _ = w.Write([]byte(`{"errno":0}`))
		case "/api/filemanager":
			_ = r.ParseForm()
			lastOpera = r.URL.Query().Get("opera")
			_, _ = w.Write([]byte(`{"errno":0,"info":[{"path":"/work/hello.txt","errno":0}]}`))
		case "/api/search":
			searchHit.Store(true)
			_, _ = w.Write([]byte(`{"errno":0,"list":[{"fs_id":102,"path":"/work/hello.txt","server_filename":"hello.txt","size":12,"isdir":0,"server_mtime":1700000100}]}`))
		case "/rest/2.0/pcs/file":
			if gotUA := r.Header.Get("User-Agent"); gotUA != baiduPCSStreamUA {
				t.Fatalf("PCS 下载期望官方 UA %q，实际=%q", baiduPCSStreamUA, gotUA)
			}
			method := r.URL.Query().Get("method")
			if method == "locatedownload" {
				_, _ = w.Write([]byte(`{"urls":[{"url":"` + mock.URL + `/cdn/hello.txt"}]}`))
				return
			}
			_, _ = w.Write([]byte("hello-baidu!"))
		case "/cdn/hello.txt":
			if r.Header.Get("Range") == "bytes=6-11" {
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write([]byte("baidu!"))
				return
			}
			_, _ = w.Write([]byte("hello-baidu!"))
		case "/api/precreate":
			_, _ = w.Write([]byte(`{"errno":0,"uploadid":"up-bd-1","return_type":1}`))
		case "/rest/2.0/pcs/superfile2":
			lastSuperfileSeq = r.URL.Query().Get("partseq")
			_, _ = w.Write([]byte(`{"md5":"1234"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	Register()
	spec, _ := driver.LookupAdapter(DriverName)
	addMap := map[string]any{
		"auth_mode":             "web_cookie",
		"bduss":                 "bd_u1",
		"stoken":                "st_u1",
		"bdstoken":              "bds_u1",
		"root_folder_path":      "/work",
		"pan_base_url":          mock.URL,
		"pcs_download_base_url": mock.URL,
		"pcs_upload_base_url":   mock.URL,
	}
	rawJSON, _ := json.Marshal(addMap)
	cleanJSON, err := spec.SanitizeAddition(string(rawJSON), false)
	if err != nil {
		t.Fatal(err)
	}

	drv, handled, err := spec.InstantiateCustom(context.Background(), driver.CustomDriverDeps{
		Account:               store.Account{ID: "acc-bd-web", Driver: DriverName},
		SanitizedAdditionJSON: cleanJSON,
		HTTPClient:            mock.Client(),
		Runner:                guard.NewRunner(guard.Config{AccountID: "acc-bd-web", DriverName: DriverName}),
		IdleTimeout:           5 * time.Second,
	})
	if !handled || err != nil {
		t.Fatalf("InstantiateCustom 失败: handled=%v err=%v", handled, err)
	}
	defer drv.Close(context.Background())

	if rep, ok := drv.(driver.CapabilityReporter); !ok || !rep.Capabilities().NoZeroByteUpload || !rep.Capabilities().CanNativeCopy {
		t.Fatalf("Capabilities 检查失败: ok=%v", ok)
	}

	ctx := context.Background()
	entries, err := drv.List(ctx, "/")
	if err != nil || len(entries) != 2 || entries[1].Path != "/hello.txt" || entries[1].Hash != "md5:abcd1234" {
		t.Fatalf("List 结果异常: entries=%+v err=%v", entries, err)
	}

	if err := drv.MakeDir(ctx, "/", "docs"); err != nil || lastCreatePath != "/work/docs" {
		t.Fatalf("MakeDir 失败: path=%q err=%v", lastCreatePath, err)
	}
	if err := drv.Rename(ctx, "/hello.txt", "hi.txt"); err != nil || lastOpera != "rename" {
		t.Fatalf("Rename 失败: opera=%q err=%v", lastOpera, err)
	}
	if err := drv.Move(ctx, "/hello.txt", "/sub"); err != nil || lastOpera != "move" {
		t.Fatalf("Move 失败: opera=%q err=%v", lastOpera, err)
	}
	if cp, ok := drv.(driver.Copier); !ok {
		t.Fatalf("应实现 driver.Copier")
	} else {
		if err := cp.Copy(ctx, "/sub", "/sub/child"); !errors.Is(err, errs.ErrNotSupported) {
			t.Fatalf("复制到自身子目录应拦截: err=%v", err)
		}
		if err := cp.Copy(ctx, "/hello.txt", "/sub"); err != nil || lastOpera != "copy" {
			t.Fatalf("Copy 失败: opera=%q err=%v", lastOpera, err)
		}
	}
	if sr, ok := drv.(driver.Searcher); !ok {
		t.Fatalf("应实现 driver.Searcher")
	} else {
		hits, sErr := sr.Search(ctx, "/", "hello", 20)
		if sErr != nil || !searchHit.Load() || len(hits) != 1 || hits[0].Path != "/hello.txt" {
			t.Fatalf("Search 失败: hits=%+v err=%v", hits, sErr)
		}
	}

	lk, err := drv.ResolveLink(ctx, "/hello.txt", nil)
	if err != nil || lk.Policy != driver.LinkMustProxy {
		t.Fatalf("ResolveLink 失败: lk=%+v err=%v", lk, err)
	}
	rc, err := lk.OpenRange(ctx, 6, 6)
	if err != nil {
		t.Fatal(err)
	}
	part, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(part) != "baidu!" {
		t.Fatalf("OpenRange 内容不符: %q", string(part))
	}

	if zeroErr := drv.Put(ctx, "/", "empty.txt", bytes.NewReader(nil), 0, time.Now()); !errors.Is(zeroErr, errs.ErrNotSupported) {
		t.Fatalf("0 字节文件应返回 ErrNotSupported: %v", zeroErr)
	}
	if putErr := drv.Put(ctx, "/", "up.bin", strings.NewReader("payload-123"), 11, time.Now()); putErr != nil || lastSuperfileSeq != "0" || lastCreatePath != "/work/up.bin" {
		t.Fatalf("Put 分片上传失败: seq=%q path=%q err=%v", lastSuperfileSeq, lastCreatePath, putErr)
	}

	if err := drv.Remove(ctx, "/hello.txt"); err != nil || lastOpera != "delete" {
		t.Fatalf("Remove 失败: opera=%q err=%v", lastOpera, err)
	}

	invalidSession.Store(true)
	if _, qErr := drv.Quota(ctx); !errors.Is(qErr, errs.ErrNeedRelogin) {
		t.Fatalf("errno=-6 应映射为 ErrNeedRelogin，实际=%v", qErr)
	}
}
