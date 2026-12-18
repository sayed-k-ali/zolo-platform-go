package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"zolo-platform-go/internal/db"
	"zolo-platform-go/internal/tenant"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/trace"
)

type handlers struct {
	repo db.Repository
}

func (h *handlers) HealthZ(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status": "alive",
	})
}

func (h *handlers) ReadyZ(c *gin.Context) {

	ctx, cancel := context.WithTimeout(c.Request.Context(), 1*time.Second)
	defer cancel()

	if err := h.repo.PoolCheck(ctx); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"status": "not_ready",
			"reason": err.Error(),
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"status": "ready",
	})

}

func (h *handlers) PostOrderSync(c *gin.Context) {
	orderID := c.Param("id")

	rawBody, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read request body"})
		return
	}

	var order tenant.Order
	if err := json.Unmarshal(rawBody, &order); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "malformed JSON payload"})
		return
	}

	if order.OrderID != "" && order.OrderID != orderID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "order_id in body does not match URL parameter"})
		return
	}
	if order.TenantID == "" || len(order.Items) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id and items are required"})
		return
	}

	traceID := ""
	if spanCtx := trace.SpanContextFromContext(c.Request.Context()); spanCtx.HasTraceID() {
		traceID = spanCtx.TraceID().String()
	}

	res, err := h.repo.EnqueueJob(c.Request.Context(), orderID, order.TenantID, traceID, rawBody)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to enqueue sync job"})
		return
	}

	c.JSON(http.StatusAccepted, gin.H{
		"job_id":    res.Job.ID,
		"order_id":  res.Job.OrderID,
		"status":    res.Job.Status,
		"duplicate": !res.Created,
		"poll_url":  fmt.Sprintf("/orders/%s/sync", res.Job.OrderID),
	})
}

func (h *handlers) GetOrderSync(c *gin.Context) {
	orderID := strings.TrimSpace(c.Param("id"))
	if orderID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "order id is required"})
		return
	}

	job, err := h.repo.GetJobByOrderID(c.Request.Context(), orderID)
	if err != nil {
		slog.Error("failed to get sync job", "order_id", orderID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to query sync status"})
		return
	}
	if job == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "sync job not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"order_id":     job.OrderID,
		"tenant_id":    job.TenantID,
		"status":       job.Status,
		"attempts":     job.Attempts,
		"max_attempts": job.MaxAttempts,
		"last_error":   job.LastError,
		"trace_id":     job.TraceID,
		"created_at":   job.CreatedAt,
		"updated_at":   job.UpdatedAt,
	})
}
