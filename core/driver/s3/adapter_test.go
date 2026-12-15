package s3

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

func TestSanitizeAdditionSecurityAndDefaults(t *testing.T) {
	Register()

	validCases := []string{
		`{"bucket":"my-bucket","endpoint":"https://s3.us-east-1.amazonaws.com/","access_key_id":"AKIA_TEST_KEY","secret_access_key":"test_secret_val_123"}`,
		`{"bucket":"media","endpoint":"http://127.0.0.1:9000/?foo=1","access_key_id":"minioadmin","secret_access_key":"minioadmin_secret_123","force_path_style":true,"enable_direct_upload":true}`,
		`{"bucket":"r2-docs","endpoint":"https://123456.r2.cloudflarestorage.com","region":"auto","access_key_id":"r2_key","secret_access_key":"r2_secret_123","list_object_version":"v1","sign_url_expire":99,"root_folder_path":"work\\2026"}`,
	}
	for _, raw := range validCases {
		clean, err := SanitizeAddition(raw, false)
		if err != nil {
			t.Fatalf("合法 S3 配置被误拒绝 (%s): %v", raw, err)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(clean), &out); err != nil {
			t.Fatal(err)
		}
		if out["enable_direct_upload"] != false {
			t.Fatalf("enable_direct_upload 必须强制关闭，实际=%v", out["enable_direct_upload"])
		}
		if ep, _ := out["endpoint"].(string); ep == "" || ep[len(ep)-1] == '/' {
			t.Fatalf("endpoint 规范化异常: %q", ep)
		}
		if region, _ := out["region"].(string); region == "" {
			t.Fatalf("region 不应为空: %+v", out)
		}
		if exp, ok := out["sign_url_expire"].(float64); !ok || exp < 1 || exp > 24 {
			t.Fatalf("sign_url_expire 超出 1..24 安全范围: %v", out["sign_url_expire"])
		}
	}

	invalidCases := []string{
		`{"bucket":"","endpoint":"https://s3.amazonaws.com","access_key_id":"a","secret_access_key":"b"}`,
		`{"bucket":"bad/bucket","endpoint":"https://s3.amazonaws.com","access_key_id":"a","secret_access_key":"b"}`,
		`{"bucket":"ok","endpoint":"http://s3.example.com","access_key_id":"a","secret_access_key":"b"}`,
		`{"bucket":"ok","endpoint":"http://169.254.169.254/latest","access_key_id":"a","secret_access_key":"b"}`,
		`{"bucket":"ok","endpoint":"https://ak:sk@s3.amazonaws.com","access_key_id":"a","secret_access_key":"b"}`,
		`{"bucket":"ok","endpoint":"https://s3.amazonaws.com","access_key_id":"","secret_access_key":"b"}`,
		`{"bucket":"ok","endpoint":"https://s3.amazonaws.com","access_key_id":"a","secret_access_key":"b","root_folder_path":"/../etc"}`,
	}
	for _, raw := range invalidCases {
		if _, err := SanitizeAddition(raw, false); err == nil {
			t.Fatalf("非法或不安全的 S3 配置期望被拦截: %s", raw)
		}
	}
}

func TestToRockErrMapping(t *testing.T) {
	cases := []struct {
		err  error
		want error
	}{
		{errors.New("InvalidAccessKeyId: The AWS Access Key Id you provided does not exist"), errs.ErrNeedRelogin},
		{errors.New("ExpiredToken: The provided token has expired"), errs.ErrTokenExpired},
		{errors.New("AccessDenied: Access Denied (403)"), errs.ErrPermission},
		{errors.New("NoSuchBucket: The specified bucket does not exist"), errs.ErrNotFound},
		{errors.New("SlowDown: Please reduce your request rate (503)"), errs.ErrRateLimited},
	}
	for _, tc := range cases {
		got := toRockErr("list", tc.err)
		if !errors.Is(got, tc.want) {
			t.Fatalf("toRockErr(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestS3CustomDriverEndToEndWithMockServer(t *testing.T) {
	Register()

	var (
		mu      sync.Mutex
		objects = make(map[string][]byte)
		authHdr string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ah := r.Header.Get("Authorization")
		if !strings.HasPrefix(ah, "AWS4-HMAC-SHA256 Credential=") || r.Header.Get("x-amz-date") == "" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`<Error><Code>AccessDenied</Code><Message>missing SigV4 header</Message></Error>`))
			return
		}
		mu.Lock()
		authHdr = ah
		mu.Unlock()

		trimPath := strings.TrimPrefix(r.URL.Path, "/my-bucket")
		key := strings.TrimPrefix(trimPath, "/")

		switch r.Method {
		case http.MethodGet:
			if key == "" && r.URL.RawQuery != "" {
				prefix := r.URL.Query().Get("prefix")
				delim := r.URL.Query().Get("delimiter")
				mu.Lock()
				var allKeys []string
				for k := range objects {
					if strings.HasPrefix(k, prefix) {
						allKeys = append(allKeys, k)
					}
				}
				sort.Strings(allKeys)
				dirSeen := map[string]bool{}
				var contentsXML strings.Builder
				var cpXML strings.Builder
				for _, k := range allKeys {
					rem := strings.TrimPrefix(k, prefix)
					if delim != "" {
						if idx := strings.Index(rem, delim); idx >= 0 {
							sub := prefix + rem[:idx+1]
							if !dirSeen[sub] {
								dirSeen[sub] = true
								cpXML.WriteString(fmt.Sprintf(`<CommonPrefixes><Prefix>%s</Prefix></CommonPrefixes>`, sub))
							}
							continue
						}
					}
					if k == prefix || strings.HasSuffix(k, "/") {
						continue
					}
					data := objects[k]
					contentsXML.WriteString(fmt.Sprintf(
						`<Contents><Key>%s</Key><LastModified>2026-12-15T10:00:00Z</LastModified><ETag>"d41d8cd98f00b204e9800998ecf8427e"</ETag><Size>%d</Size></Contents>`,
						k, len(data),
					))
				}
				mu.Unlock()
				w.Header().Set("Content-Type", "application/xml")
				_, _ = w.Write([]byte(`<ListBucketResult><IsTruncated>false</IsTruncated>` + contentsXML.String() + cpXML.String() + `</ListBucketResult>`))
				return
			}

			mu.Lock()
			data, ok := objects[key]
			mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`<Error><Code>NoSuchKey</Code><Message>not found</Message></Error>`))
				return
			}
			rng := r.Header.Get("Range")
			if strings.HasPrefix(rng, "bytes=") {
				var start, end int
				_, _ = fmt.Sscanf(rng, "bytes=%d-%d", &start, &end)
				if end >= len(data) || end < start {
					end = len(data) - 1
				}
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(data[start : end+1])
				return
			}
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
			_, _ = w.Write(data)

		case http.MethodHead:
			mu.Lock()
			data, ok := objects[key]
			mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
			w.Header().Set("Last-Modified", "Tue, 15 Dec 2026 10:00:00 GMT")
			w.Header().Set("ETag", `"0123456789abcdef0123456789abcdef"`)
			w.WriteHeader(http.StatusOK)

		case http.MethodPut:
			if copySrc := r.Header.Get("x-amz-copy-source"); copySrc != "" {
				srcKey := strings.TrimPrefix(strings.TrimPrefix(copySrc, "/"), "my-bucket/")
				mu.Lock()
				srcData, ok := objects[srcKey]
				if ok {
					cp := make([]byte, len(srcData))
					copy(cp, srcData)
					objects[key] = cp
				}
				mu.Unlock()
				if !ok {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				_, _ = w.Write([]byte(`<CopyObjectResult><LastModified>2026-12-15T10:00:00Z</LastModified></CopyObjectResult>`))
				return
			}
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			objects[key] = body
			mu.Unlock()
			w.WriteHeader(http.StatusOK)

		case http.MethodDelete:
			mu.Lock()
			delete(objects, key)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	mgr, err := driver.NewManager(driver.ManagerConfig{DataDir: tmp, TempDir: tmp})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	addJSON, _ := json.Marshal(map[string]any{
		"bucket":            "my-bucket",
		"endpoint":          srv.URL,
		"region":            "us-east-1",
		"access_key_id":     "AKIA_MOCK",
		"secret_access_key": "mock_secret_value_123",
		"force_path_style":  true,
		"root_folder_path":  "/base",
	})
	drv, err := mgr.InstantiateRaw(ctx, store.Account{
		ID:            "acc-s3-1",
		Driver:        DriverName,
		PrimaryDriver: DriverName,
	}, string(addJSON))
	if err != nil {
		t.Fatalf("InstantiateRaw S3 失败: %v", err)
	}
	defer drv.Close(ctx)

	if err := drv.MakeDir(ctx, "/", "docs"); err != nil {
		t.Fatalf("MakeDir 失败: %v", err)
	}
	payload := []byte("hello-s3-sigv4-world")
	if err := drv.Put(ctx, "/docs", "readme.txt", bytes.NewReader(payload), int64(len(payload)), time.Now()); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}

	rootItems, err := drv.List(ctx, "/")
	if err != nil || len(rootItems) != 1 || !rootItems[0].IsDir || rootItems[0].Name != "docs" {
		t.Fatalf("List(/) 异常: items=%+v err=%v", rootItems, err)
	}

	stEnt, err := drv.Stat(ctx, "/docs/readme.txt")
	if err != nil || stEnt.Size != int64(len(payload)) {
		t.Fatalf("Stat 异常: ent=%+v err=%v", stEnt, err)
	}

	lk, err := drv.ResolveLink(ctx, "/docs/readme.txt", nil)
	if err != nil || lk.Policy != driver.LinkMustProxy {
		t.Fatalf("ResolveLink 异常: lk=%+v err=%v", lk, err)
	}
	rc, err := lk.OpenRange(ctx, 6, 8)
	if err != nil {
		t.Fatalf("OpenRange 失败: %v", err)
	}
	gotSlice, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(gotSlice) != "s3-sigv4" {
		t.Fatalf("OpenRange 读取片断不符: got=%q want=%q", string(gotSlice), "s3-sigv4")
	}

	if copier, ok := drv.(driver.Copier); !ok {
		t.Fatal("s3Driver 应实现 driver.Copier")
	} else if err := copier.Copy(ctx, "/docs/readme.txt", "/"); err != nil {
		t.Fatalf("Copy 失败: %v", err)
	}
	if err := drv.Rename(ctx, "/readme.txt", "renamed.txt"); err != nil {
		t.Fatalf("Rename 失败: %v", err)
	}
	if _, err := drv.Stat(ctx, "/renamed.txt"); err != nil {
		t.Fatalf("Rename 后文件不存在: %v", err)
	}
	if err := drv.Remove(ctx, "/renamed.txt"); err != nil {
		t.Fatalf("Remove 失败: %v", err)
	}
	if _, err := drv.Stat(ctx, "/renamed.txt"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("Remove 后期望 ErrNotFound，实际=%v", err)
	}

	mu.Lock()
	gotAuth := authHdr
	mu.Unlock()
	if !strings.Contains(gotAuth, "Credential=AKIA_MOCK/") || !strings.Contains(gotAuth, "/us-east-1/s3/aws4_request") {
		t.Fatalf("SigV4 Authorization 头格式不符合预期: %q", gotAuth)
	}
	_ = xml.Header
}
