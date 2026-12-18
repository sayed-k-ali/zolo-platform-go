package api

import (
	"log/slog"
	"net/http"
	"time"
	"zolo-platform-go/internal/components"

	"github.com/gin-gonic/gin"
)

func JSONLoggingMiddleware() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		start := time.Now()
		path := ctx.Request.URL.Path

		ctx.Next()

		if path == "/healthz" || path == "/readyz" || path == "/metrics" {
			return
		}

		logLevel := slog.LevelInfo
		if ctx.Writer.Status() > http.StatusBadRequest {
			logLevel = slog.LevelError
		}

		components.LogWithTrace(ctx.Request.Context()).Log(ctx, logLevel,
			"http_request",
			"method", ctx.Request.Method,
			"path", path,
			"status", ctx.Writer.Status(),
			"latency", time.Since(start).Milliseconds(),
		)
	}
}
