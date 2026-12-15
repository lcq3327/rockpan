package logx

import (
	"bytes"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

// NewLogger 创建统一 JSON 结构化 Logger，并在 ReplaceAttr 中对字符串属性值自动做敏感脱敏兜底。
func NewLogger(w io.Writer, level slog.Level) *slog.Logger {
	if w == nil {
		w = io.Discard
	}
	opts := &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Value.Kind() == slog.KindString {
				a.Value = slog.StringValue(RedactString(a.Value.String()))
			}
			return a
		},
	}
	return slog.New(slog.NewJSONHandler(w, opts))
}

// OpAttrs 构造 AGENTS.md §7 规定的六个固定字段：account_id、driver、op、path、dur_ms、err_class。
func OpAttrs(accountID, driver, op, rawPath string, dur time.Duration, err error) []any {
	return []any{
		slog.String("account_id", accountID),
		slog.String("driver", driver),
		slog.String("op", op),
		slog.String("path", SafePath(rawPath)),
		slog.Int64("dur_ms", dur.Milliseconds()),
		slog.String("err_class", errs.Class(err)),
	}
}

// LogrusBridgeWriter 用于接管上游 OpenList 的 logrus.StandardLogger() 输出，
// 先经 RedactString 脱敏再按行写入 slog.Debug，防止上游驱动将明文 RefreshToken 打入日志。
type LogrusBridgeWriter struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	logger *slog.Logger
}

// NewLogrusBridgeWriter 创建线程安全的上游日志脱敏桥接器。
func NewLogrusBridgeWriter(logger *slog.Logger) *LogrusBridgeWriter {
	return &LogrusBridgeWriter{logger: logger}
}

func (w *LogrusBridgeWriter) Write(p []byte) (int, error) {
	if w == nil || w.logger == nil {
		return len(p), nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	total := len(p)
	w.buf.Write(p)
	for {
		data := w.buf.Bytes()
		idx := bytes.IndexByte(data, '\n')
		if idx < 0 {
			break
		}
		line := string(data[:idx])
		w.buf.Next(idx + 1)
		clean := strings.TrimSpace(RedactString(line))
		if clean != "" {
			w.logger.Debug("upstream_driver_log", slog.String("detail", clean))
		}
	}
	return total, nil
}
