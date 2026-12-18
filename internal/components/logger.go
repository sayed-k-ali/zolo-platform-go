package components

import (
	"log/slog"
	"os"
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
