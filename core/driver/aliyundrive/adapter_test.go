package aliyundrive

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/logx"
)

type rewriteAliyunTransport struct {
	target *url.URL
	base   http.RoundTripper
}

func (t rewriteAliyunTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	cloned.URL.Scheme = t.target.Scheme
	cloned.URL.Host = t.target.Host
	cloned.Host = t.target.Host
	return t.base.RoundTrip(cloned)
}

func makeDemoJWT(sub, nonce string) string {
	hdr := base64.RawStdEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	body := base64.RawStdEncoding.EncodeToString([]byte(fmt.Sprintf(`{"sub":%q,"jti":%q}`, sub, nonce)))
	sig := base64.RawStdEncoding.EncodeToString([]byte("demo_signature_bytes_123456"))
	return hdr + "." + body + "." + sig
}

func TestAliyunSanitizeD010AndErrorMapping(t *testing.T) {
	Register()

	// 1. D-010：allowOnlineAPI=false 时即使传入 use_online_api=true 也必须被清洗阻断并要求自建密钥
	_, err := SanitizeAddition(`{"use_online_api":true,"refresh_token":"rt_demo_12345"}`, false)
	if !errors.Is(err, errs.ErrNeedRelogin) {
		t.Fatalf("未勾选在线通道且无 client_id 时应拒绝并返回 ErrNeedRelogin，实际: %v", err)
	}

	// 2. 用户显式知情同意（allowOnlineAPI=true）时允许启用公共续期端点
	optInJSON, err := SanitizeAddition(`{"use_online_api":true,"refresh_token":"rt_demo_12345"}`, true)
	if err != nil || !strings.Contains(optInJSON, defaultAliyunOnlineEndpoint) {
		t.Fatalf("显式 opt-in 期望自动补齐续期端点，实际: %s err=%v", optInJSON, err)
	}

	// 3. 错误四分类断言
	cases := []struct {
		in   error
		want error
	}{
		{errors.New("AccessTokenExpired:token expired"), errs.ErrTokenExpired},
		{errors.New("RefreshTokenInvalid:invalid refresh"), errs.ErrNeedRelogin},
		{errors.New("TooManyRequests:flow limit"), errs.ErrRateLimited},
		{errors.New("AlreadyExist.File:conflict"), errs.ErrAlreadyExists},
		{rockpanfacade.ErrNotSupport, errs.ErrNotSupported},
	}
	for _, tc := range cases {
		got := toRockErr("list", tc.in)
		if !errors.Is(got, tc.want) {
			t.Fatalf("toRockErr(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestAliyunListPaginationAndLogRedaction(t *testing.T) {
	oldRT := makeDemoJWT("user-ali-001", "SECRET_OLD_REFRESH_MARKER_111")
	newRT := makeDemoJWT("user-ali-001", "SECRET_NEW_REFRESH_MARKER_222")

	var driveInfoCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/adrive/v1.0/user/getDriveInfo":
			if driveInfoCalls.Add(1) == 1 {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"code":"AccessTokenInvalid","message":"token invalid"}`))
				return
			}
			_, _ = w.Write([]byte(`{"user_id":"u_ali_1","default_drive_id":"drv_100"}`))

		case "/oauth/access_token":
			_, _ = w.Write([]byte(fmt.Sprintf(`{"access_token":"at_fresh_999","refresh_token":%q}`, newRT)))

		case "/adrive/v1.0/openFile/list":
			var body struct {
				Marker string `json:"marker"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			type item struct {
				FileID    string `json:"file_id"`
				Name      string `json:"name"`
				Type      string `json:"type"`
				Size      int64  `json:"size"`
				CreatedAt string `json:"created_at"`
				UpdatedAt string `json:"updated_at"`
			}
			items := make([]item, 0, 120)
			nextMarker := ""
			if body.Marker == "" {
				for i := 1; i <= 100; i++ {
					items = append(items, item{
						FileID:    fmt.Sprintf("f-%d", i),
						Name:      fmt.Sprintf("阿里云测试文档_%03d📘.pdf", i),
						Type:      "file",
						Size:      4096,
						CreatedAt: "2026-12-06T10:00:00.000Z",
						UpdatedAt: "2026-12-06T10:00:00.000Z",
					})
				}
				nextMarker = "page_2_cursor"
			} else {
				for i := 101; i <= 135; i++ {
					items = append(items, item{
						FileID:    fmt.Sprintf("f-%d", i),
						Name:      fmt.Sprintf("阿里云测试文档_%03d📘.pdf", i),
						Type:      "file",
						Size:      4096,
						CreatedAt: "2026-12-06T10:00:00.000Z",
						UpdatedAt: "2026-12-06T10:00:00.000Z",
					})
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items":       items,
				"next_marker": nextMarker,
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var logBuf bytes.Buffer
	logger := logx.NewLogger(&logBuf, slog.LevelDebug)

	targetURL, _ := url.Parse(srv.URL)
	var savedRotated atomic.Value
	err := rockpanfacade.InitRuntime(rockpanfacade.RuntimeConfig{
		DataDir:   t.TempDir(),
		LogWriter: logx.NewLogrusBridgeWriter(logger),
		RoundTripperWrap: func(_ http.RoundTripper) http.RoundTripper {
			return rewriteAliyunTransport{target: targetURL, base: srv.Client().Transport}
		},
		OnSaveAddition: func(_ string, _ rockpanfacade.Driver, additionJSON string) error {
			savedRotated.Store(additionJSON)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	cleanJSON, err := SanitizeAddition(fmt.Sprintf(`{
		"client_id": "ali_cid",
		"client_secret": "ali_csec",
		"refresh_token": %q
	}`, oldRT), false)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	d, err := rockpanfacade.NewDriver(ctx, DriverName, "acc-ali-1", cleanJSON)
	if err != nil {
		t.Fatalf("NewDriver(AliyundriveOpen) 失败: %v", err)
	}
	defer d.Drop(ctx)

	rootObj, err := rockpanfacade.ResolveRootObj(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	objs, err := d.List(ctx, rootObj, rockpanfacade.ListArgs{})
	if err != nil {
		t.Fatalf("List 失败: %v", err)
	}
	if len(objs) != 135 {
		t.Fatalf("跨页枚举期望 135 项，实际 %d 项", len(objs))
	}

	// 验证旋转后的令牌已通过钩子保存，且日志绝无泄漏明文 JWT refresh_token（D-010 关键门禁）
	savedStr, _ := savedRotated.Load().(string)
	if !strings.Contains(savedStr, newRT) {
		t.Fatalf("旋转后的新 refresh_token 未触发钩子写回")
	}
	logged := logBuf.String()
	if strings.Contains(logged, oldRT) || strings.Contains(logged, newRT) {
		t.Fatalf("严重违规：日志中泄漏了阿里云盘明文 refresh_token: %s", logged)
	}
}
