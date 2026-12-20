package logger

import (
	"context"
	"log/slog"
	"os"

	"go.opentelemetry.io/otel/trace"
)

var logger *slog.Logger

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

	logger = slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slogLeveler,
	}))
}

func log(ctx context.Context, level slog.Level, msg string, args ...any) {
	l := logger
	if l == nil {
		l = slog.Default()
	}
	sc := trace.SpanFromContext(ctx).SpanContext()
	if sc.IsValid() {
		l.With(
			"trace_id", sc.TraceID().String(),
			"span_id", sc.SpanID().String(),
		).Log(ctx, level, msg, args...)
		return
	}
	l.Log(ctx, level, msg, args...)
}

func Info(ctx context.Context, msg string, args ...any) {
	log(ctx, slog.LevelInfo, msg, args...)
}
func Error(ctx context.Context, msg string, args ...any) {
	log(ctx, slog.LevelError, msg, args...)
}
func Debug(ctx context.Context, msg string, args ...any) {
	log(ctx, slog.LevelDebug, msg, args...)
}
func Warn(ctx context.Context, msg string, args ...any) {
	log(ctx, slog.LevelWarn, msg, args...)
}
