package api

import (
	"zolo-platform-go/internal/components"
	"zolo-platform-go/internal/config"
	"zolo-platform-go/internal/db"

	"github.com/gin-gonic/gin"
)

func NewRouter() *gin.Engine {

	dbInstance := components.LoadDatabase(config.Get())
	repo := db.NewRepository(dbInstance)

	h := handlers{repo}

	r := gin.New()

	r.Use(gin.Recovery())

	r.GET("/healthz", h.HealthZ)
	r.GET("/readyz", h.ReadyZ)

	r.POST("/orders/:id/sync", h.PostOrderSync)
	r.GET("/orders/:id/sync", h.GetOrderSync)

	return r
}
