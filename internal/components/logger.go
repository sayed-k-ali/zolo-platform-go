package components

import (
	"context"
	"log/slog"
	"os"

	"go.opentelemetry.io/otel/trace"
)

func InitLogger(logLevel string) {

	var slogLeveler slog.Level
	switch logLevel {
	case "debug":
		slogLeveler = slog.LevelDebug
	case "info":
		slogLeveler = slog.LevelInfo
	case "warn":
		slogLeveler = slog.LevelWarn
	case "error":
		slogLeveler = slog.LevelError
	default:
		slogLeveler = slog.LevelInfo
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slogLeveler,
	}))

	slog.SetDefault(logger)
}

// LogWithTrace returns the default JSON logger with trace_id (and span_id) attached.
func LogWithTrace(ctx context.Context) *slog.Logger {
	sc := trace.SpanFromContext(ctx).SpanContext()
	if sc.IsValid() {
		return slog.Default().With(
			"trace_id", sc.TraceID().String(),
			"span_id", sc.SpanID().String(),
		)
	}
	return slog.Default()
}
