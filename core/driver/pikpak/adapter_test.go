package pikpak

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
	"github.com/lcq3327/rockpan/core/errs"
)

func TestUpstreamPikPakRegisteredAndSanitizeAddition(t *testing.T) {
	Register()

	if !slices.Contains(rockpanfacade.RegisteredDrivers(), DriverName) {
		t.Fatalf("期望上游 rockpanfacade 已注册 PikPak 驱动，实际列表: %v", rockpanfacade.RegisteredDrivers())
	}

	validCases := []string{
		`{"username":"user@example.com","password":"strong_password_val","platform":"web","skip_verification":true}`,
		`{"refresh_token":"pk_rt_valid_token_value","platform":"unknown","disable_media_link":false,"root_folder_id":" VMyFolder "}`,
	}
	for _, raw := range validCases {
		clean, err := SanitizeAddition(raw, false)
		if err != nil {
			t.Fatalf("合法 PikPak 配置被误拒绝 (%s): %v", raw, err)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(clean), &out); err != nil {
			t.Fatal(err)
		}
		if out["skip_verification"] != false {
			t.Fatalf("skip_verification 必须无条件锁死为 false，实际=%v", out["skip_verification"])
		}
		p, _ := out["platform"].(string)
		if p != "web" && p != "android" && p != "pc" {
			t.Fatalf("platform 未正确归一化: %q", p)
		}
	}

	if _, err := SanitizeAddition(`{"username":"onlyuser"}`, false); err == nil {
		t.Fatal("仅传 username 未传 password 或 refresh_token 应被拒绝")
	}
}

func TestToRockErrMapping(t *testing.T) {
	cases := []struct {
		err  error
		want error
	}{
		{errors.New("captcha token invalid or verification required"), errs.ErrNeedRelogin},
		{errors.New("unauthenticated: invalid_grant"), errs.ErrNeedRelogin},
		{errors.New("file_space_not_enough"), errs.ErrQuotaExceeded},
		{errors.New("too_many_requests (429)"), errs.ErrRateLimited},
		{errors.New("not_found: 404"), errs.ErrNotFound},
	}
	for _, tc := range cases {
		got := toRockErr("list", tc.err)
		if !errors.Is(got, tc.want) {
			t.Fatalf("toRockErr(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
