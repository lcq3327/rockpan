package wopan

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
	"github.com/lcq3327/rockpan/core/errs"
)

type rewriteHostTransport struct {
	target *url.URL
	base   http.RoundTripper
}

func (t rewriteHostTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	cloned.URL.Scheme = t.target.Scheme
	cloned.URL.Host = t.target.Host
	cloned.Host = t.target.Host
	return t.base.RoundTrip(cloned)
}

func TestWoPanSanitizeAndKickedTokenMapping(t *testing.T) {
	if _, err := SanitizeAddition(`{"access_token":"short"}`, false); !errors.Is(err, errs.ErrNeedRelogin) {
		t.Fatalf("过短的 access_token 应被拦截并返回 ErrNeedRelogin，实际: %v", err)
	}
	if _, err := SanitizeAddition(`{"refresh_token":"valid_refresh_token_1234"}`, false); err != nil {
		t.Fatalf("有效 refresh_token 不应报错: %v", err)
	}

	kickedErr := toRockErr("list", errors.New("request failed with status: 401 Unauthorized"))
	if !errors.Is(kickedErr, errs.ErrNeedRelogin) {
		t.Fatalf("401 应归类为 ErrNeedRelogin，实际: %v", kickedErr)
	}
	var re *errs.RockError
	if !errors.As(kickedErr, &re) || re.Code != "token_kicked_or_invalid" {
		t.Fatalf("期望原因码 token_kicked_or_invalid，实际: %+v", re)
	}

	if got := toRockErr("list", errors.New("failed to list objs: request failed with status: 403 Forbidden")); !errors.Is(got, errs.ErrRateLimited) {
		t.Fatalf("403 边缘拦截应归类为 ErrRateLimited，实际: %v", got)
	}
	if got := toRockErr("stat", rockpanfacade.ErrObjectNotFound); !errors.Is(got, errs.ErrNotFound) {
		t.Fatalf("ObjectNotFound 应归类为 ErrNotFound，实际: %v", got)
	}
}

func TestWoPanSMSLoginFlow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var envelope struct {
			Header struct {
				Key string `json:"key"`
			} `json:"header"`
		}
		_ = json.Unmarshal(raw, &envelope)

		w.Header().Set("Content-Type", "application/json")
		switch envelope.Header.Key {
		case "PcWebLogin":
			_, _ = w.Write([]byte(`{"status":"200","msg":"ok","rsp":{"rsp_code":"0000","rsp_desc":"ok","data":{"needSmsCode":"1"}}}`))
		case "PcLoginVerifyCode":
			_, _ = w.Write([]byte(`{"status":"200","msg":"ok","rsp":{"rsp_code":"0000","rsp_desc":"ok","data":{"access_token":"wo_access_1234567890abcdef","refresh_token":"wo_refresh_9876543210","expires_in":7200}}}`))
		default:
			http.Error(w, "unexpected key: "+envelope.Header.Key, http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	rt := rewriteHostTransport{target: u, base: srv.Client().Transport}

	ctx := context.Background()
	out, err := SendLoginSMS(ctx, "18600001111", "demoPass123", "", rt)
	if err != nil || !out.NeedSMS {
		t.Fatalf("SendLoginSMS 失败: out=%+v err=%v", out, err)
	}

	add, err := VerifyLoginSMS(ctx, "18600001111", "demoPass123", "654321", "", rt)
	if err != nil {
		t.Fatalf("VerifyLoginSMS 失败: %v", err)
	}
	if gotAT, _ := add["access_token"].(string); !strings.HasPrefix(gotAT, "wo_access_") {
		t.Fatalf("未获取到预期 access_token: %+v", add)
	}
}

func TestWoPanSanitizeDefaultRootFolderIDAndResolveRoot(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "missing", raw: `{"refresh_token":"valid_refresh_token_1234"}`, want: "0"},
		{name: "whitespace", raw: `{"refresh_token":"valid_refresh_token_1234","root_folder_id":"  "}`, want: "0"},
		{name: "slash", raw: `{"refresh_token":"valid_refresh_token_1234","root_folder_id":"/"}`, want: "0"},
		{name: "explicit", raw: `{"refresh_token":"valid_refresh_token_1234","root_folder_id":"  dir_abc_123  "}`, want: "dir_abc_123"},
	}

	var defaultClean string
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cleanJSON, err := SanitizeAddition(tc.raw, false)
			if err != nil {
				t.Fatalf("SanitizeAddition(%s) 失败: %v", tc.name, err)
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(cleanJSON), &m); err != nil {
				t.Fatalf("解析清洗结果失败: %v", err)
			}
			if got, _ := m["root_folder_id"].(string); got != tc.want {
				t.Fatalf("root_folder_id 期望 %q，实际 %q (raw=%s)", tc.want, got, cleanJSON)
			}
			if tc.name == "missing" {
				defaultClean = cleanJSON
			}
		})
	}

	d, err := rockpanfacade.NewUninitDriver(DriverName, "acc-wopan-root", defaultClean)
	if err != nil {
		t.Fatalf("NewUninitDriver(%s) 失败: %v", DriverName, err)
	}
	rootObj, err := rockpanfacade.ResolveRootObj(context.Background(), d)
	if err != nil {
		t.Fatalf("ResolveRootObj 失败: %v", err)
	}
	if rootObj.GetID() != "0" {
		t.Fatalf("WoPan 根目录 ID 期望 %q，实际 %q", "0", rootObj.GetID())
	}
}
