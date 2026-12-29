// Package errs 定义全项目统一的错误分类体系（见 AGENTS.md §4 与 DECISIONS.md D-013）。
// 任何上游驱动错误或网关错误最终都必须映射为本包的哨兵错误，禁止裸抛第三方 SDK 错误。
package errs

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// 面向用户提示与账号状态机的四类核心驱动错误（AGENTS.md §4）。
var (
	// ErrTokenExpired 表示访问令牌已过期但可通过 refresh_token 静默刷新后重试一次。
	ErrTokenExpired = errors.New("token expired")
	// ErrRateLimited 表示触发网盘限流，调用方应指数退避并提示稍后重试。
	ErrRateLimited = errors.New("rate limited")
	// ErrNotSupported 表示当前网盘或挂载模式不支持该操作，应降级或明确提示不支持。
	ErrNotSupported = errors.New("operation not supported")
	// ErrNeedRelogin 表示凭据彻底失效（被踢下线、Cookie 失效、需二次短信/验证码），需暂停任务并引导重登。
	ErrNeedRelogin = errors.New("relogin required")
)

// 面向 VFS / WebDAV / WinFsp / Guard 的协议态与运行态哨兵错误（D-013）。
var (
	ErrNotFound        = errors.New("object not found")
	ErrAlreadyExists   = errors.New("object already exists")
	ErrConflict        = errors.New("conflict or precondition failed")
	ErrNotDir          = errors.New("not a directory")
	ErrIsDir           = errors.New("is a directory")
	ErrPermission      = errors.New("permission denied")
	ErrQuotaExceeded   = errors.New("storage quota exceeded")
	ErrNetwork         = errors.New("network or upstream transient failure")
	ErrCircuitOpen     = errors.New("driver circuit breaker open")
	ErrCanceled        = errors.New("operation canceled")
	ErrOutboundBlocked = errors.New("outbound domain blocked by security policy")
	ErrDriverPanic     = errors.New("driver recovered from panic")
)

// Class 返回用于结构化日志 err_class 字段的稳定短标识。
func Class(err error) string {
	if err == nil {
		return ""
	}
	var re *RockError
	if errors.As(err, &re) && re.Kind != nil {
		return kindName(re.Kind)
	}
	return kindName(err)
}

func kindName(err error) string {
	switch {
	case errors.Is(err, ErrTokenExpired):
		return "token_expired"
	case errors.Is(err, ErrRateLimited):
		return "rate_limited"
	case errors.Is(err, ErrNotSupported):
		return "not_supported"
	case errors.Is(err, ErrNeedRelogin):
		return "need_relogin"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrAlreadyExists):
		return "already_exists"
	case errors.Is(err, ErrConflict):
		return "conflict"
	case errors.Is(err, ErrNotDir):
		return "not_dir"
	case errors.Is(err, ErrIsDir):
		return "is_dir"
	case errors.Is(err, ErrPermission):
		return "permission_denied"
	case errors.Is(err, ErrQuotaExceeded):
		return "quota_exceeded"
	case errors.Is(err, ErrNetwork):
		return "network"
	case errors.Is(err, ErrCircuitOpen):
		return "circuit_open"
	case errors.Is(err, ErrCanceled):
		return "canceled"
	case errors.Is(err, ErrOutboundBlocked):
		return "outbound_blocked"
	case errors.Is(err, ErrDriverPanic):
		return "driver_panic"
	default:
		return "unknown"
	}
}

// RockError 携带标准分类哨兵、驱动名、操作名、可选原因码及底层原因，同时兼容 errors.Is / errors.As。
type RockError struct {
	Kind    error  // 必须为本包定义的哨兵错误之一
	Driver  string // 驱动注册名，如 "139Yun"、"BaiduNetdisk"
	Op      string // 操作名，如 "list"、"link"、"put"
	Code    string // 可选细分原因码，如 "sms_required"、"kicked_by_web"
	Message string // 可选面向用户的中文说明（严禁包含凭据）
	Cause   error  // 原始底层错误
}

// Wrap 构造一个绑定标准哨兵分类的 RockError。
func Wrap(kind error, driver, op string, cause error) *RockError {
	if kind == nil {
		kind = ErrNetwork
	}
	return &RockError{
		Kind:   kind,
		Driver: driver,
		Op:     op,
		Cause:  cause,
	}
}

// WrapWithDetail 构造带细分原因码与用户可读中文提示的 RockError。
func WrapWithDetail(kind error, driver, op, code, msg string, cause error) *RockError {
	re := Wrap(kind, driver, op, cause)
	re.Code = code
	re.Message = msg
	return re
}

func (e *RockError) Error() string {
	if e == nil {
		return "<nil>"
	}
	prefix := Class(e.Kind)
	if e.Driver != "" || e.Op != "" {
		prefix = fmt.Sprintf("%s[%s:%s]", prefix, e.Driver, e.Op)
	}
	if e.Code != "" {
		prefix += "(" + e.Code + ")"
	}
	if e.Message != "" && e.Cause != nil {
		causeStr := e.Cause.Error()
		if e.Message == causeStr || strings.Contains(e.Message, causeStr) {
			return fmt.Sprintf("%s: %s", prefix, e.Message)
		}
		return fmt.Sprintf("%s: %s: %v", prefix, e.Message, e.Cause)
	}
	if e.Message != "" {
		return fmt.Sprintf("%s: %s", prefix, e.Message)
	}
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", prefix, e.Cause)
	}
	return prefix
}

// Unwrap 返回底层原因以支持错误链追溯。
func (e *RockError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Is 使 errors.Is(err, errs.ErrNotFound) 能直接命中 Kind。
func (e *RockError) Is(target error) bool {
	if e == nil {
		return target == nil
	}
	return errors.Is(e.Kind, target)
}

// CountsForBreaker 判断某次错误是否应计入熔断器连续失败次数（D-013）。
// 仅网络/上游瞬态故障、限流与驱动 panic 计入；404 NotFound、冲突、不支持、取消等业务常态绝不触发熔断。
func CountsForBreaker(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, ErrNetwork) ||
		errors.Is(err, ErrRateLimited) ||
		errors.Is(err, ErrDriverPanic)
}

// IsRetryable 判断是否适合自动退避重试（不含需先刷新的 ErrTokenExpired）。
func IsRetryable(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, ErrNetwork) || errors.Is(err, ErrRateLimited)
}

// HTTPStatus 将统一错误映射为标准 HTTP / WebDAV 状态码。
func HTTPStatus(err error) int {
	switch {
	case err == nil:
		return http.StatusOK
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrPermission), errors.Is(err, ErrNeedRelogin), errors.Is(err, ErrTokenExpired), errors.Is(err, ErrOutboundBlocked):
		return http.StatusForbidden
	case errors.Is(err, ErrAlreadyExists), errors.Is(err, ErrNotDir), errors.Is(err, ErrIsDir):
		return http.StatusConflict
	case errors.Is(err, ErrConflict):
		return http.StatusPreconditionFailed
	case errors.Is(err, ErrRateLimited):
		return http.StatusTooManyRequests
	case errors.Is(err, ErrNotSupported):
		return http.StatusNotImplemented
	case errors.Is(err, ErrQuotaExceeded):
		return http.StatusInsufficientStorage
	case errors.Is(err, ErrCircuitOpen), errors.Is(err, ErrNetwork):
		return http.StatusServiceUnavailable
	case errors.Is(err, ErrCanceled):
		return 499
	default:
		return http.StatusInternalServerError
	}
}
