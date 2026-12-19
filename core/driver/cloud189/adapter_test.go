package cloud189

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
)

func TestCloud189SanitizeAndErrorMapping(t *testing.T) {
	cleaned, err := SanitizePrimary(`{"username":"18900001111","password":"secret_password_test"}`, false)
	if err != nil || !strings.Contains(cleaned, `"no_use_ocr":true`) {
		t.Fatalf("期望默认注入 no_use_ocr=true，实际: %s err=%v", cleaned, err)
	}

	cases := []struct {
		in       error
		wantKind error
		wantCode string
	}{
		{errors.New("second device verification is required, an SMS code has been sent, please fill it into `sms_code` and save again"), errs.ErrNeedRelogin, "second_device_sms"},
		{errors.New(`need img validate code: <img src="data:image/png;base64,AAA"/>`), errs.ErrNeedRelogin, "captcha_required"},
		{errors.New("QR code session has expired, please re-scan the code to log in"), errs.ErrNeedRelogin, "qrcode_verify"},
		{errors.New("there is a conflict with the target object"), errs.ErrAlreadyExists, ""},
		{errors.New("refresh token failed after maximum retries"), errs.ErrTokenExpired, "refresh_failed"},
		{errors.New("http status 429 too many requests"), errs.ErrRateLimited, ""},
		{errors.New("object not found"), errs.ErrNotFound, ""},
	}
	for _, tc := range cases {
		got := toRockErr(PrimaryDriverName, "init", tc.in)
		if !errors.Is(got, tc.wantKind) {
			t.Fatalf("toRockErr(%v) = %v, want %v", tc.in, got, tc.wantKind)
		}
		if tc.wantCode != "" {
			var re *errs.RockError
			if !errors.As(got, &re) || re.Code != tc.wantCode {
				t.Fatalf("期望原因码 %q，实际 %+v", tc.wantCode, re)
			}
		}
	}
}

func TestFallbackDriverSwitchesToBackupAndRecovers(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	pCfg := &guard.Config{
		FailureThreshold: 3,
		Cooldown:         5 * time.Minute,
		Now:              func() time.Time { return now },
	}
	primary := fakedriver.New("acc-189", PrimaryDriverName, pCfg)
	backup := fakedriver.New("acc-189", BackupDriverName, nil)

	_ = primary.Put(ctx, "/", "doc.txt", bytes.NewReader([]byte("from-primary")), 12, now)
	_ = backup.Put(ctx, "/", "doc.txt", bytes.NewReader([]byte("from-backup")), 11, now)

	var stateChanges []bool
	fb := NewFallbackDriver(primary, backup, func(deg bool) {
		stateChanges = append(stateChanges, deg)
	})

	// 1. 注入主驱动网络故障，自动切到备驱动返回列表且标记 degraded=true。
	primary.SetFaultHook(func(_, _ string) error {
		return errs.Wrap(errs.ErrNetwork, PrimaryDriverName, "list", nil)
	})
	for i := 0; i < 4; i++ {
		entries, err := fb.List(ctx, "/")
		if err != nil || len(entries) != 1 || entries[0].Name != "doc.txt" {
			t.Fatalf("第 %d 次降级读取失败: entries=%v err=%v", i+1, entries, err)
		}
	}
	if !fb.IsDegraded() || fb.DriverName() != BackupDriverName {
		t.Fatalf("期望处于备驱动降级状态，实际: degraded=%v drv=%s", fb.IsDegraded(), fb.DriverName())
	}
	if primary.Runner().Breaker().State() != guard.StateOpen {
		t.Fatalf("主驱动连续 3 次故障后熔断器应为 Open")
	}

	// 2. 冷却时间过后解除主驱动故障，半开探测成功即自动切回主驱动且 degraded=false。
	primary.SetFaultHook(nil)
	now = now.Add(6 * time.Minute)
	entries, err := fb.List(ctx, "/")
	if err != nil || len(entries) != 1 {
		t.Fatalf("恢复后读取失败: %v", err)
	}
	if fb.IsDegraded() || fb.DriverName() != PrimaryDriverName {
		t.Fatalf("主驱动恢复后应退出降级状态，实际: degraded=%v drv=%s", fb.IsDegraded(), fb.DriverName())
	}
	if len(stateChanges) != 2 || stateChanges[0] != true || stateChanges[1] != false {
		t.Fatalf("降级状态回调序列不符合预期: %v", stateChanges)
	}
}

func TestCloud189QRLoginLifecycle(t *testing.T) {
	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/portal/unifyLoginForPC.action"):
			http.Redirect(w, r, "/logbox?lt=lt-demo&reqId=req-demo", http.StatusFound)
		case r.URL.Path == "/logbox":
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/api/logbox/oauth2/appConf.do":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"result":0,"data":{"paramId":"pid-demo"}}`))
		case r.URL.Path == "/api/logbox/oauth2/getUUID.do":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"uuid":"https://cloud.189.cn/qr/demo-123","encryuuid":"enc-123"}`))
		case r.URL.Path == "/api/logbox/oauth2/qrcodeLoginState.do":
			n := polls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				_, _ = w.Write([]byte(`{"status":-106}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":0,"redirectUrl":"https://cloud.189.cn/cb?ticket=ok"}`))
		case r.URL.Path == "/getSessionForPC.action":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"res_code":0,"loginName":"189****8888","accessToken":"at-189-val","refreshToken":"rt-189-val"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sess, err := StartQRLogin(context.Background(), &QREndpoints{
		WebBaseURL:  srv.URL,
		AuthBaseURL: srv.URL,
		APIBaseURL:  srv.URL,
	})
	if err != nil {
		t.Fatalf("StartQRLogin 失败: %v", err)
	}
	if !strings.HasPrefix(sess.QRDataURL, "data:image/png;base64,") {
		t.Fatalf("未生成合法 PNG DataURL 二维码: %s", sess.QRDataURL)
	}

	p1, err := sess.Poll(context.Background())
	if err != nil || p1.State != "waiting" {
		t.Fatalf("第 1 次轮询期望 waiting，实际=%+v err=%v", p1, err)
	}
	p2, err := sess.Poll(context.Background())
	if err != nil || p2.State != "confirmed" || p2.Addition["access_token"] != "at-189-val" {
		t.Fatalf("第 2 次轮询期望 confirmed 并返回令牌，实际=%+v err=%v", p2, err)
	}
}

func TestCloud189BackupSanitizeDefaultRootFolderIDAndResolveRoot(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "missing", raw: `{"cookie":"COOKIE_LOGIN_USER=demo"}`, want: "-11"},
		{name: "whitespace", raw: `{"cookie":"COOKIE_LOGIN_USER=demo","root_folder_id":"  "}`, want: "-11"},
		{name: "slash", raw: `{"cookie":"COOKIE_LOGIN_USER=demo","root_folder_id":"/"}`, want: "-11"},
		{name: "explicit", raw: `{"cookie":"COOKIE_LOGIN_USER=demo","root_folder_id":"  123456789  "}`, want: "123456789"},
	}

	var defaultClean string
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cleanJSON, err := SanitizeBackup(tc.raw, false)
			if err != nil {
				t.Fatalf("SanitizeBackup(%s) 失败: %v", tc.name, err)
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

	d, err := rockpanfacade.NewUninitDriver(BackupDriverName, "acc-189-backup", defaultClean)
	if err != nil {
		t.Fatalf("NewUninitDriver(%s) 失败: %v", BackupDriverName, err)
	}
	rootObj, err := rockpanfacade.ResolveRootObj(context.Background(), d)
	if err != nil {
		t.Fatalf("ResolveRootObj 失败: %v", err)
	}
	if rootObj.GetID() != "-11" {
		t.Fatalf("189Cloud 根目录 ID 期望 %q，实际 %q", "-11", rootObj.GetID())
	}
}
