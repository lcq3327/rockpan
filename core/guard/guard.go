package guard

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/logx"
	"golang.org/x/time/rate"
)

// Config 控制单个账号驱动实例的超时、熔断与 QPS 限流参数。
type Config struct {
	AccountID        string
	DriverName       string
	MetaTimeout      time.Duration // 默认 30s
	ListTimeout      time.Duration // 默认 60s
	IdleTimeout      time.Duration // 默认 30s
	FailureThreshold int           // 默认 3 次
	Cooldown         time.Duration // 默认 5m
	QPS              rate.Limit    // 默认 15 req/s
	Burst            int           // 默认 30
	Now              func() time.Time
	Logger           *slog.Logger
}

// Runner 封装面向任意驱动方法的统一隔离执行器（超时 + 限流 + 熔断 + 同协程 panic 捕获 + 结构化日志）。
// 注意：Go 的 recover() 仅能捕获当前 goroutine 内的 panic；若上游驱动内部自行拉起未受保护的子协程发生 panic，无法在此拦截。
type Runner struct {
	cfg     Config
	breaker *Breaker
	limiter *rate.Limiter
	logger  *slog.Logger
}

// NewRunner 创建绑定单个账号的守护执行器。
func NewRunner(cfg Config) *Runner {
	if cfg.MetaTimeout <= 0 {
		cfg.MetaTimeout = 30 * time.Second
	}
	if cfg.ListTimeout <= 0 {
		cfg.ListTimeout = 60 * time.Second
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = 30 * time.Second
	}
	if cfg.QPS <= 0 {
		cfg.QPS = 15
	}
	if cfg.Burst <= 0 {
		cfg.Burst = 30
	}
	logger := cfg.Logger
	if logger == nil {
		logger = logx.NewLogger(nil, slog.LevelInfo)
	}
	return &Runner{
		cfg:     cfg,
		breaker: NewBreaker(cfg.FailureThreshold, cfg.Cooldown, cfg.Now),
		limiter: rate.NewLimiter(cfg.QPS, cfg.Burst),
		logger:  logger,
	}
}

// Breaker 返回底层熔断器供健康检查或手动重置使用。
func (r *Runner) Breaker() *Breaker {
	return r.breaker
}

// IdleTimeout 返回配置的数据流空闲超时时长。
func (r *Runner) IdleTimeout() time.Duration {
	return r.cfg.IdleTimeout
}

// DoMeta 执行带固定总超时的元数据调用（如 get/link/mkdir/rename/move/remove）。
func (r *Runner) DoMeta(ctx context.Context, op, rawPath string, fn func(callCtx context.Context) error) error {
	timeout := r.cfg.MetaTimeout
	if op == "list" {
		timeout = r.cfg.ListTimeout
	}
	return r.execute(ctx, op, rawPath, timeout, fn)
}

// DoStreamSetup 执行数据流建立或上传调用（不套短总超时，仅由调用方 ctx 与流式 IdleTimeout 控制）。
func (r *Runner) DoStreamSetup(ctx context.Context, op, rawPath string, fn func(callCtx context.Context) error) error {
	return r.execute(ctx, op, rawPath, 0, fn)
}

func (r *Runner) execute(ctx context.Context, op, rawPath string, timeout time.Duration, fn func(callCtx context.Context) error) (retErr error) {
	if ctx == nil {
		return errs.WrapWithDetail(errs.ErrCanceled, r.cfg.DriverName, op, "nil_ctx", "禁止传入 nil context", nil)
	}
	start := time.Now()
	defer func() {
		dur := time.Since(start)
		attrs := logx.OpAttrs(r.cfg.AccountID, r.cfg.DriverName, op, rawPath, dur, retErr)
		if retErr != nil && errs.CountsForBreaker(retErr) {
			r.logger.Warn("driver_op_failed", attrs...)
		} else {
			r.logger.Debug("driver_op", attrs...)
		}
	}()

	if !r.breaker.Allow() {
		return errs.WrapWithDetail(errs.ErrCircuitOpen, r.cfg.DriverName, op, "circuit_open", "该网盘连续故障已暂时熔断冷却", nil)
	}

	if err := r.limiter.Wait(ctx); err != nil {
		if errors.Is(err, context.Canceled) {
			return errs.Wrap(errs.ErrCanceled, r.cfg.DriverName, op, err)
		}
		return errs.Wrap(errs.ErrRateLimited, r.cfg.DriverName, op, err)
	}

	callCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		callCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	defer func() {
		if rec := recover(); rec != nil {
			stack := logx.RedactString(string(debug.Stack()))
			panicErr := errs.WrapWithDetail(
				errs.ErrDriverPanic,
				r.cfg.DriverName,
				op,
				"panic",
				fmt.Sprintf("驱动内部发生未预期异常: %v", rec),
				nil,
			)
			r.breaker.Record(panicErr)
			r.logger.Error("driver_panic_recovered",
				slog.String("account_id", r.cfg.AccountID),
				slog.String("driver", r.cfg.DriverName),
				slog.String("op", op),
				slog.String("stack", stack),
			)
			retErr = panicErr
		}
	}()

	err := fn(callCtx)
	if err != nil {
		if errors.Is(err, context.Canceled) && ctx.Err() != nil {
			err = errs.Wrap(errs.ErrCanceled, r.cfg.DriverName, op, err)
		} else if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			err = errs.WrapWithDetail(errs.ErrNetwork, r.cfg.DriverName, op, "timeout", "网盘接口请求超时", err)
		}
	}
	r.breaker.Record(err)
	return err
}
