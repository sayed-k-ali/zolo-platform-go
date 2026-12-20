package api

import (
	"net/http"
	"time"
	"zolo-platform-go/internal/components/logger"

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

		if ctx.Writer.Status() > http.StatusBadRequest {
			logger.Error(ctx, "request error!",
				"http_request",
				"method", ctx.Request.Method,
				"path", path,
				"status", ctx.Writer.Status(),
				"latency", time.Since(start).Milliseconds(),
			)
		} else {
			logger.Info(ctx, "request completed!",
				"http_request",
				"method", ctx.Request.Method,
				"path", path,
				"status", ctx.Writer.Status(),
				"latency", time.Since(start).Milliseconds(),
			)
		}

	}
}
