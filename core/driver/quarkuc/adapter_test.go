package quarkuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

type rewriteQuarkTransport struct {
	target *url.URL
	base   http.RoundTripper
}

func (t rewriteQuarkTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	cloned.URL.Scheme = t.target.Scheme
	cloned.URL.Host = t.target.Host
	cloned.Host = t.target.Host
	return t.base.RoundTrip(cloned)
}

func TestToRockErrAndSanitize(t *testing.T) {
	Register()

	if _, err := SanitizeAdditionFor(QuarkDriverName, `{}`); !errors.Is(err, errs.ErrNeedRelogin) {
		t.Fatalf("空凭据期望返回 ErrNeedRelogin，实际: %v", err)
	}

	cleaned, err := SanitizeAdditionFor(QuarkDriverName, `{"cookie":"Cookie: __pus=abc; __puus=xyz"}`)
	if err != nil {
		t.Fatalf("合法 Cookie 清洗失败: %v", err)
	}
	if strings.Contains(strings.ToLower(cleaned), "cookie: ") {
		t.Fatalf("应自动剥离 Cookie: 前缀，实际: %s", cleaned)
	}
	if QuarkSpec().DefaultLinkPolicy != driver.LinkMustProxy || UCSpec().DefaultLinkPolicy != driver.LinkMustProxy {
		t.Fatalf("夸克与 UC 下载直链携带 Cookie，必须强制 LinkMustProxy")
	}

	cases := []struct {
		in   error
		want error
	}{
		{errors.New("401 unauthorized"), errs.ErrNeedRelogin},
		{errors.New("require login [未登录]"), errs.ErrNeedRelogin},
		{errors.New("429 too many requests"), errs.ErrRateLimited},
		{errors.New("403 link expired"), errs.ErrTokenExpired},
		{errors.New("file is doloading[同名冲突]"), errs.ErrAlreadyExists},
		{rockpanfacade.ErrNotSupport, errs.ErrNotSupported},
	}
	for _, tc := range cases {
		got := toRockErr(QuarkDriverName, "list", tc.in)
		if !errors.Is(got, tc.want) {
			t.Fatalf("toRockErr(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestList_Root_Pagination_And_LinkHeader(t *testing.T) {
	const totalItems = 125
	var rotatedSaved atomic.Value

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/1/clouddrive/config":
			http.SetCookie(w, &http.Cookie{Name: "__puus", Value: "rotated_puus_val", Path: "/", HttpOnly: true})
			_, _ = w.Write([]byte(`{"status":200,"code":0,"message":"ok","data":{}}`))

		case "/1/clouddrive/file/sort":
			page, _ := strconv.Atoi(r.URL.Query().Get("_page"))
			if page < 1 {
				page = 1
			}
			size, _ := strconv.Atoi(r.URL.Query().Get("_size"))
			if size < 1 {
				size = 100
			}
			start := (page - 1) * size
			end := start + size
			if end > totalItems {
				end = totalItems
			}
			type item struct {
				Fid       string `json:"fid"`
				FileName  string `json:"file_name"`
				Size      int64  `json:"size"`
				File      bool   `json:"file"`
				UpdatedAt int64  `json:"updated_at"`
				CreatedAt int64  `json:"created_at"`
			}
			list := make([]item, 0, end-start)
			for i := start; i < end; i++ {
				name := fmt.Sprintf("第%03d集_测试视频🎬&amp;字幕.mp4", i+1)
				list = append(list, item{
					Fid:       fmt.Sprintf("fid-%d", i+1),
					FileName:  name,
					Size:      1024 * 1024,
					File:      true,
					UpdatedAt: 1730000000000,
					CreatedAt: 1730000000000,
				})
			}
			resp := map[string]any{
				"status":  200,
				"code":    0,
				"message": "ok",
				"data":    map[string]any{"list": list},
				"metadata": map[string]any{
					"_size":  size,
					"_page":  page,
					"_count": len(list),
					"_total": totalItems,
				},
			}
			_ = json.NewEncoder(w).Encode(resp)

		case "/1/clouddrive/file/download":
			resp := map[string]any{
				"status":  200,
				"code":    0,
				"message": "ok",
				"data": []map[string]any{
					{"download_url": "https://dl.quark.example/file.mp4?exp=1800000000"},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	targetURL, _ := url.Parse(srv.URL)
	err := rockpanfacade.InitRuntime(rockpanfacade.RuntimeConfig{
		DataDir: t.TempDir(),
		RoundTripperWrap: func(_ http.RoundTripper) http.RoundTripper {
			return rewriteQuarkTransport{target: targetURL, base: srv.Client().Transport}
		},
		OnSaveAddition: func(_ string, _ rockpanfacade.Driver, additionJSON string) error {
			rotatedSaved.Store(additionJSON)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	cleanJSON, err := SanitizeAdditionFor(QuarkDriverName, `{"cookie":"__pus=init_pus"}`)
	if err != nil {
		t.Fatal(err)
	}

	d, err := rockpanfacade.NewDriver(ctx, QuarkDriverName, "acc-quark-1", cleanJSON)
	if err != nil {
		t.Fatalf("NewDriver(Quark) 失败: %v", err)
	}
	defer d.Drop(ctx)

	// 验证 __puus 旋转自动触发持久化钩子
	savedStr, _ := rotatedSaved.Load().(string)
	if !strings.Contains(savedStr, "rotated_puus_val") {
		t.Fatalf("期望捕获旋转后的 __puus，实际保存: %s", savedStr)
	}

	rootObj, err := rockpanfacade.ResolveRootObj(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	objs, err := d.List(ctx, rootObj, rockpanfacade.ListArgs{})
	if err != nil {
		t.Fatalf("List 失败: %v", err)
	}
	if len(objs) != totalItems {
		t.Fatalf("跨页枚举期望 %d 项，实际 %d 项", totalItems, len(objs))
	}
	if gotName := objs[0].GetName(); gotName != "第001集_测试视频🎬&字幕.mp4" {
		t.Fatalf("中文/emoji/HTML 实体解码结果不符: %q", gotName)
	}

	linkGetter, ok := d.(interface {
		Link(context.Context, rockpanfacade.Obj, rockpanfacade.LinkArgs) (*rockpanfacade.Link, error)
	})
	if !ok {
		t.Fatal("Quark 驱动未实现 Link 接口")
	}
	lk, err := linkGetter.Link(ctx, objs[0], rockpanfacade.LinkArgs{})
	if err != nil {
		t.Fatalf("Link 失败: %v", err)
	}
	if lk.Header.Get("Cookie") == "" || lk.Header.Get("Referer") == "" || lk.Header.Get("User-Agent") == "" {
		t.Fatalf("下载链接缺少必需安全中继请求头: %+v", lk.Header)
	}
}

func TestQuarkAndUCQRLoginFlow(t *testing.T) {
	var pollStep atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/cas/ajax/getTokenForQrcodeLogin":
			_, _ = w.Write([]byte(`{"status":2000000,"message":"ok","data":{"members":{"token":"qr_tok_demo_123"}}}`))
		case "/cas/ajax/getServiceTicketByQrcodeToken":
			step := pollStep.Add(1)
			if step == 1 {
				_, _ = w.Write([]byte(`{"status":50004001,"message":"waiting"}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":2000000,"message":"ok","data":{"members":{"service_ticket":"st_demo_999"}}}`))
		case "/account/info":
			http.SetCookie(w, &http.Cookie{Name: "__pus", Value: "pus_val_abc", Path: "/", HttpOnly: true})
			_, _ = w.Write([]byte(`{"status":200,"data":{"nickname":"夸克测试员"}}`))
		case "/1/clouddrive/config":
			http.SetCookie(w, &http.Cookie{Name: "__puus", Value: "puus_val_xyz", Path: "/", HttpOnly: true})
			_, _ = w.Write([]byte(`{"status":200,"code":0}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ep := &QREndpoints{
		AuthBaseURL: srv.URL,
		PanBaseURL:  srv.URL,
		APIBaseURL:  srv.URL,
	}
	ctx := context.Background()
	sess, err := StartQRLogin(ctx, QuarkDriverName, ep)
	if err != nil {
		t.Fatalf("StartQRLogin 失败: %v", err)
	}
	if !strings.HasPrefix(sess.QRDataURL, "data:image/png;base64,") {
		t.Fatalf("二维码图片 DataURL 异常: %s", sess.QRDataURL)
	}

	p1, err := sess.Poll(ctx)
	if err != nil || p1.State != "waiting" {
		t.Fatalf("首次轮询期望 waiting，实际: %+v err=%v", p1, err)
	}

	p2, err := sess.Poll(ctx)
	if err != nil || p2.State != "confirmed" {
		t.Fatalf("二次轮询期望 confirmed，实际: %+v err=%v", p2, err)
	}
	gotCookie, _ := p2.Addition["cookie"].(string)
	if !strings.Contains(gotCookie, "__pus=pus_val_abc") || !strings.Contains(gotCookie, "__puus=puus_val_xyz") {
		t.Fatalf("未能完整捕获 HttpOnly __pus 与 __puus: %q", gotCookie)
	}
}
