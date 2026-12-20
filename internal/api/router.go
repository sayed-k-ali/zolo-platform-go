package api

import (
	"zolo-platform-go/internal/components"
	"zolo-platform-go/internal/config"
	"zolo-platform-go/internal/db"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
)

func NewRouter() *gin.Engine {
	dbInstance := components.LoadDatabase(config.Get())
	repo := db.NewRepository(dbInstance)
	return NewRouterWithRepo(repo)
}

func NewRouterWithRepo(repo db.Repository) *gin.Engine {
	h := handlers{repo}

	r := gin.New()

	r.Use(gin.Recovery())
	r.Use(otelgin.Middleware("zolo-api"))
	r.Use(JSONLoggingMiddleware())

	r.GET("/healthz", h.HealthZ)
	r.GET("/readyz", h.ReadyZ)

	r.POST("/orders/:id/sync", h.PostOrderSync)
	r.GET("/orders/:id/sync", h.GetOrderSync)
	r.GET("/metrics", h.GetMetrics)

	return r
}
