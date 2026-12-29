package errs

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestRockErrorIsAndUnwrap(t *testing.T) {
	raw := io.ErrUnexpectedEOF
	err := WrapWithDetail(ErrNetwork, "BaiduNetdisk", "link", "eof", "上游连接意外断开", raw)

	if !errors.Is(err, ErrNetwork) {
		t.Fatalf("期望命中 ErrNetwork")
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("期望 Unwrap 保留底层 io.ErrUnexpectedEOF")
	}
	if got := Class(err); got != "network" {
		t.Fatalf("期望 Class=network，实际=%q", got)
	}
}

func TestCountsForBreaker(t *testing.T) {
	shouldNotTrip := []error{
		nil,
		Wrap(ErrNotFound, "139Yun", "get", nil),
		Wrap(ErrAlreadyExists, "139Yun", "mkdir", nil),
		Wrap(ErrConflict, "139Yun", "put", nil),
		Wrap(ErrNotSupported, "GoogleDrive", "put", nil),
		Wrap(ErrCanceled, "WoPan", "list", nil),
		Wrap(ErrNeedRelogin, "WoPan", "list", nil),
		Wrap(ErrTokenExpired, "BaiduNetdisk", "list", nil),
	}
	for _, e := range shouldNotTrip {
		if CountsForBreaker(e) {
			t.Fatalf("错误 %v 不应计入熔断器失败次数", e)
		}
	}

	shouldTrip := []error{
		Wrap(ErrNetwork, "189CloudPC", "list", nil),
		Wrap(ErrRateLimited, "BaiduNetdisk", "link", nil),
		Wrap(ErrDriverPanic, "189CloudPC", "list", nil),
	}
	for _, e := range shouldTrip {
		if !CountsForBreaker(e) {
			t.Fatalf("错误 %v 应当计入熔断器失败次数", e)
		}
	}
}

func TestHTTPStatusMapping(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{nil, http.StatusOK},
		{ErrNotFound, http.StatusNotFound},
		{ErrAlreadyExists, http.StatusConflict},
		{ErrConflict, http.StatusPreconditionFailed},
		{ErrRateLimited, http.StatusTooManyRequests},
		{ErrNotSupported, http.StatusNotImplemented},
		{ErrQuotaExceeded, http.StatusInsufficientStorage},
		{ErrCircuitOpen, http.StatusServiceUnavailable},
		{ErrNeedRelogin, http.StatusForbidden},
	}
	for _, tc := range cases {
		if got := HTTPStatus(tc.err); got != tc.want {
			t.Fatalf("HTTPStatus(%v) = %d, want %d", tc.err, got, tc.want)
		}
	}
}

func TestRockErrorDeduplicatesIdenticalMessageAndCause(t *testing.T) {
	raw := errors.New(`Get "https://pan.baidu.com/api/quota": wsarecv: An existing connection was forcibly closed by the remote host.`)
	got := WrapWithDetail(ErrNetwork, "BaiduNetdisk", "quota", "http_error", raw.Error(), raw).Error()
	if strings.Count(got, raw.Error()) != 1 {
		t.Fatalf("expected raw error text exactly once, got: %s", got)
	}
	sub := errors.New("wsarecv: reset")
	gotSub := WrapWithDetail(ErrNetwork, "BaiduNetdisk", "quota", "http_error", "wrap: wsarecv: reset", sub).Error()
	if strings.Count(gotSub, sub.Error()) != 1 {
		t.Fatalf("expected substring cause deduplicated, got: %s", gotSub)
	}
}
