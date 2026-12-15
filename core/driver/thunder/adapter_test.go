package thunder

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
)

func TestThunderSanitizeAndErrorMapping(t *testing.T) {
	Register()

	if _, err := SanitizeStandardAddition(`{}`, false); !errors.Is(err, errs.ErrNeedRelogin) {
		t.Fatalf("空凭据期望返回 ErrNeedRelogin，实际: %v", err)
	}
	stdClean, err := SanitizeStandardAddition(`{"username":"13800138000","password":"demoPwd","device_id":"wdi10.0123456789abcdef0123456789abcdefxyz"}`, false)
	if err != nil || !strings.Contains(stdClean, `"0123456789abcdef0123456789abcdef"`) {
		t.Fatalf("期望提取 32 位十六进制设备 ID，实际: %s err=%v", stdClean, err)
	}

	expClean, err := SanitizeExpertAddition(`{"refresh_token":"xl_rt_demo_123"}`, false)
	if err != nil || !strings.Contains(expClean, `"login_type":"refresh_token"`) {
		t.Fatalf("SanitizeExpertAddition 异常: %s err=%v", expClean, err)
	}

	if Spec().DefaultLinkPolicy != driver.LinkPreferProxy || ExpertSpec().DefaultLinkPolicy != driver.LinkPreferProxy {
		t.Fatalf("迅雷直链需补齐下载 UA，应设为 LinkPreferProxy")
	}

	cases := []struct {
		in   error
		want error
	}{
		{errors.New(`need verify: <a target="_blank" href="https://verify">Click Here</a>`), errs.ErrNeedRelogin},
		{errors.New("ErrorCode: 4126 ,Error: invalid_grant ,ErrorDescription: invalidate refresh token bad uuid"), errs.ErrNeedRelogin},
		{errors.New("ErrorCode: 4122 ,Error: invalid_grant"), errs.ErrNeedRelogin},
		{errors.New("ErrorCode: 9 ,Error: captcha_expired"), errs.ErrTokenExpired},
		{errors.New("429 too frequent"), errs.ErrRateLimited},
		{rockpanfacade.ErrObjectNotFound, errs.ErrNotFound},
		{rockpanfacade.ErrNotSupport, errs.ErrNotSupported},
	}
	for _, tc := range cases {
		got := toRockErr("list", tc.in)
		if !errors.Is(got, tc.want) {
			t.Fatalf("toRockErr(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestThunderFacadeRegistrationAndAdditionBinding(t *testing.T) {
	if err := rockpanfacade.InitRuntime(rockpanfacade.RuntimeConfig{DataDir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	reg := rockpanfacade.RegisteredDrivers()
	if !slices.Contains(reg, DriverName) || !slices.Contains(reg, ExpertDriverName) {
		t.Fatalf("期望注册 Thunder 与 ThunderExpert，实际已注册: %v", reg)
	}

	stdJSON, err := SanitizeStandardAddition(`{"username":"13900001111","password":"demoPwd123"}`, false)
	if err != nil {
		t.Fatal(err)
	}
	dStd, err := rockpanfacade.NewUninitDriver(DriverName, "acc-xl-std", stdJSON)
	if err != nil {
		t.Fatalf("NewUninitDriver(Thunder) 失败: %v", err)
	}
	rawStd, _ := json.Marshal(dStd.GetAddition())
	if !strings.Contains(string(rawStd), `"username":"13900001111"`) {
		t.Fatalf("Thunder Addition 反序列化不匹配: %s", string(rawStd))
	}

	expJSON, err := SanitizeExpertAddition(`{"refresh_token":"xl_rt_value_abc","device_id":"wdi10.fedcba9876543210fedcba9876543210"}`, false)
	if err != nil {
		t.Fatal(err)
	}
	dExp, err := rockpanfacade.NewUninitDriver(ExpertDriverName, "acc-xl-exp", expJSON)
	if err != nil {
		t.Fatalf("NewUninitDriver(ThunderExpert) 失败: %v", err)
	}
	rawExp, _ := json.Marshal(dExp.GetAddition())
	if !strings.Contains(string(rawExp), `"refresh_token":"xl_rt_value_abc"`) ||
		!strings.Contains(string(rawExp), `"fedcba9876543210fedcba9876543210"`) {
		t.Fatalf("ThunderExpert Addition 反序列化不匹配: %s", string(rawExp))
	}
}
