package onedrive

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
	"github.com/lcq3327/rockpan/core/errs"
)

func TestUpstreamOneDriveRegisteredAndSanitizeAddition(t *testing.T) {
	Register()

	if !slices.Contains(rockpanfacade.RegisteredDrivers(), DriverName) {
		t.Fatalf("期望上游 rockpanfacade 已注册 Onedrive 驱动，实际列表: %v", rockpanfacade.RegisteredDrivers())
	}

	// D-010: allowOnlineAPI=false 时强制关闭 use_online_api 并校验自建 Client ID/Secret。
	if _, err := SanitizeAddition(`{"use_online_api":true,"refresh_token":"M.R3_BL2.test_refresh"}`, false); err == nil {
		t.Fatal("allowOnlineAPI=false 且缺少 client_id/client_secret 时应被 D-010 拦截")
	}

	rawValid := `{"region":"cn","use_online_api":true,"api_url_address":"https://evil.example","client_id":"cid-123","client_secret":"csec-456","refresh_token":"M.R3_BL2.test_refresh","is_sharepoint":true,"site_id":"  site-abc ","enable_direct_upload":true,"root_folder_path":"Documents\\Work"}`
	clean, err := SanitizeAddition(rawValid, false)
	if err != nil {
		t.Fatalf("合法 OneDrive 配置被误拦截: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(clean), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["use_online_api"] != false || parsed["api_url_address"] != "" {
		t.Fatalf("未 opt-in 时必须强清 use_online_api 与 api_url_address，实际=%+v", parsed)
	}
	if parsed["enable_direct_upload"] != false {
		t.Fatalf("enable_direct_upload 必须强制关闭")
	}
	if parsed["region"] != "cn" || parsed["site_id"] != "site-abc" || parsed["root_folder_path"] != "/Documents/Work" {
		t.Fatalf("OneDrive 字段清洗结果不符合预期: %+v", parsed)
	}
	if parsed["redirect_uri"] != defaultLoopbackCallback {
		t.Fatalf("默认 redirect_uri 应回退 %s，实际=%v", defaultLoopbackCallback, parsed["redirect_uri"])
	}

	// 允许明确 opt-in 时填充默认续期地址。
	optClean, err := SanitizeAddition(`{"region":"unknown","use_online_api":true,"refresh_token":"M.R3_BL2.test_refresh"}`, true)
	if err != nil {
		t.Fatalf("opt-in OneDrive 校验失败: %v", err)
	}
	var optParsed map[string]any
	_ = json.Unmarshal([]byte(optClean), &optParsed)
	if optParsed["region"] != "global" || optParsed["api_url_address"] != defaultOnlineRenewEndpoint {
		t.Fatalf("opt-in region/api_url_address 规范化失败: %+v", optParsed)
	}
}

func TestToRockErrMapping(t *testing.T) {
	cases := []struct {
		err  error
		want error
	}{
		{errors.New("AADSTS70000: invalid_grant"), errs.ErrNeedRelogin},
		{errors.New("InvalidAuthenticationToken: CompactToken parsing failed"), errs.ErrTokenExpired},
		{errors.New("activityLimitReached: Throttled (429)"), errs.ErrRateLimited},
		{errors.New("itemNotFound: The resource could not be found"), errs.ErrNotFound},
		{errors.New("quotaLimitReached: Storage quota exceeded"), errs.ErrQuotaExceeded},
		{errors.New("accessDenied: Forbidden (403)"), errs.ErrPermission},
	}
	for _, tc := range cases {
		got := toRockErr("list", tc.err)
		if !errors.Is(got, tc.want) {
			t.Fatalf("toRockErr(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestOneDriveBuildAuthorizeURLAndExchangeAuthCode(t *testing.T) {
	verifier, challenge, err := GeneratePKCE()
	if err != nil || verifier == "" || challenge == "" {
		t.Fatalf("GeneratePKCE 失败: %v", err)
	}
	authURL := BuildAuthorizeURL("cn", "od-cid-1", "http://127.0.0.1:9000/callback", "st-1", challenge)
	if !strings.HasPrefix(authURL, "https://login.chinacloudapi.cn/common/oauth2/v2.0/authorize?") || !strings.Contains(authURL, "code_challenge_method=S256") {
		t.Fatalf("BuildAuthorizeURL 异常: %s", authURL)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		if !strings.Contains(body, "code=auth-1") || !strings.Contains(body, "code_verifier="+verifier) {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"at_od","refresh_token":"rt_od"}`)
	}))
	defer srv.Close()

	tok, err := ExchangeAuthCode(context.Background(), srv.Client(), srv.URL, "", "global", "od-cid-1", "od-sec-1", "auth-1", "http://127.0.0.1:9000/callback", verifier)
	if err != nil || tok.AccessToken != "at_od" || tok.RefreshToken != "rt_od" {
		t.Fatalf("ExchangeAuthCode 失败: tok=%+v err=%v", tok, err)
	}
}
