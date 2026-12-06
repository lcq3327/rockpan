package wopan

import (
	"errors"
	"testing"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
	"github.com/lcq3327/rockpan/core/errs"
)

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
