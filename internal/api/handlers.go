package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"zolo-platform-go/internal/components"
	"zolo-platform-go/internal/components/logger"
	"zolo-platform-go/internal/db"
	"zolo-platform-go/internal/tenant"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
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

	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(c.Request.Context(), carrier)
	traceParent := carrier.Get("traceparent")
	traceID := trace.SpanFromContext(c.Request.Context()).SpanContext().TraceID().String()
	if spanCtx := trace.SpanContextFromContext(c.Request.Context()); spanCtx.HasTraceID() {
		traceID = spanCtx.TraceID().String()
	}

	res, err := h.repo.EnqueueJob(c.Request.Context(), orderID, order.TenantID, traceID, traceParent, rawBody)
	if err != nil {
		logger.Error(c.Request.Context(), "error while adding the queue job", "err", err)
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
		logger.Error(c.Request.Context(), "failed to get sync job", "order_id", orderID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to query sync status"})
		return
	}
	if job == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "sync job not found"})
		return
	}

	var lastErr *string
	var reason *string
	if job.LastError.Valid && job.LastError.String != "" {
		cleaned := cleanReason(job.LastError.String)
		lastErr = &cleaned
		reason = &cleaned
	}

	var traceID *string
	if job.TraceID.Valid && job.TraceID.String != "" {
		s := job.TraceID.String
		traceID = &s
	}

	c.JSON(http.StatusOK, gin.H{
		"order_id":     job.OrderID,
		"tenant_id":    job.TenantID,
		"status":       job.Status,
		"reason":       reason,
		"attempts":     job.Attempts,
		"max_attempts": job.MaxAttempts,
		"last_error":   lastErr,
		"trace_id":     traceID,
		"created_at":   job.CreatedAt,
		"updated_at":   job.UpdatedAt,
	})
}

func cleanReason(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "permanent ERP error: ")
	s = strings.TrimPrefix(s, "tenant mapping failed: ")
	s = strings.TrimPrefix(s, "invalid order payload JSON: ")

	// If there's an ERP returned status code prefix, strip it
	if idx := strings.Index(s, "ERP returned "); idx != -1 {
		colonIdx := strings.Index(s[idx:], ": ")
		if colonIdx != -1 {
			s = strings.TrimSpace(s[idx+colonIdx+2:])
		}
	}

	// If the string is a JSON object like {"error":"...","message":"..."}, parse message or error
	if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
		var parse struct {
			Message string `json:"message"`
			Error   string `json:"error"`
		}
		if err := json.Unmarshal([]byte(s), &parse); err == nil {
			if parse.Message != "" {
				return parse.Message
			}
			if parse.Error != "" {
				return parse.Error
			}
		}
	}

	return s
}

func (h *handlers) GetMetrics(c *gin.Context) {

	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()

	if m, err := h.repo.GetQueueMetrics(ctx); err == nil {
		components.QueueDepth.Set(m.QueueDepth)
		components.OldestPendingJobAge.Set(m.OldestPendingAge)
		components.JobRetries.Set(m.Retries)
		components.JobsDeadLettered.Set(m.DeadLettered)
		components.JobsDispatched.Set(m.Dispatched)
		components.JobsEnqueued.Set(m.Enqueued)
		components.JobsFailed.Set(m.Failed)
	}

	promhttp.Handler().ServeHTTP(c.Writer, c.Request)
}
