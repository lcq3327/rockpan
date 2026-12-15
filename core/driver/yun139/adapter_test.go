package yun139

import (
	"errors"
	"strings"
	"testing"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
	"github.com/lcq3327/rockpan/core/errs"
)

func TestSanitizeAdditionAndErrorMapping(t *testing.T) {
	if _, err := SanitizeAddition(`{}`, false); !errors.Is(err, errs.ErrNeedRelogin) {
		t.Fatalf("空凭据应返回 ErrNeedRelogin，实际: %v", err)
	}

	cleaned, err := SanitizeAddition(`{"authorization":"Basic abcdef1234567890","type":"personal"}`, false)
	if err != nil || !strings.Contains(cleaned, `"personal_new"`) {
		t.Fatalf("SanitizeAddition 期望自动补全 personal_new，实际: %s err=%v", cleaned, err)
	}
	if strings.Contains(strings.ToLower(cleaned), "basic ") {
		t.Fatalf("SanitizeAddition 应自动剥离 Basic 前缀，实际: %s", cleaned)
	}

	cases := []struct {
		in       error
		wantKind error
		wantCode string
	}{
		{errors.New("139 Mail SMS verification code sent; fill sms_code and save the storage again"), errs.ErrNeedRelogin, "sms_required"},
		{errors.New("authorization is invalid, splits < 3"), errs.ErrNeedRelogin, "invalid_authorization"},
		{errors.New("authorization has expired"), errs.ErrTokenExpired, "token_expired"},
		{errors.New("429 too frequent"), errs.ErrRateLimited, "rate_limited"},
		{rockpanfacade.ErrObjectNotFound, errs.ErrNotFound, ""},
		{rockpanfacade.ErrNotImplement, errs.ErrNotSupported, ""},
	}
	for _, tc := range cases {
		got := toRockErr("list", tc.in)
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
