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
