package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"sync"
	"time"

	"zolo-platform-go/internal/components"
	"zolo-platform-go/internal/components/logger"
	"zolo-platform-go/internal/config"
	"zolo-platform-go/internal/db"
	"zolo-platform-go/internal/erp"
	"zolo-platform-go/internal/tenant"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
)

var (
	cancelFunc context.CancelFunc
	wg         sync.WaitGroup
	repo       db.Repository
	erpClient  *erp.Client
)

func Start() (stopFunc func()) {
	cfg := config.Get()
	dbInstance := components.LoadDatabase(cfg)
	repo = db.NewRepository(dbInstance)
	erpClient = erp.NewClient(cfg.ERP.BaseURL)

	var ctx context.Context
	ctx, cancelFunc = context.WithCancel(context.Background())

	wg.Add(1)
	go runLoop(ctx)

	slog.Info("Worker started, polling Postgres sync_jobs")

	return func() {
		GracefulShutdown()
	}
}

func GracefulShutdown() {
	slog.Info("Worker shutting down, waiting for in-flight job to finish...")
	if cancelFunc != nil {
		cancelFunc()
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		slog.Info("Worker stopped cleanly")
	case <-time.After(10 * time.Second):
		slog.Warn("Worker shutdown timed out waiting for in-flight job")
	}
}

func runLoop(ctx context.Context) {
	defer wg.Done()

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			fmt.Println("Closing the listener")
			return
		case <-ticker.C:
			job, err := repo.ClaimJob(ctx)
			if err != nil {
				if ctx.Err() == nil {
					slog.Error("failed to claim job", "error", err)
				}
				continue
			}
			if job == nil {
				continue
			}

			processJob(ctx, job)
		}
	}
}

func processJob(ctx context.Context, job *db.SyncJob) {
	carrier := propagation.MapCarrier{"traceparent": job.TraceParent.String}
	parentCtx := otel.GetTextMapPropagator().Extract(ctx, carrier)

	spanCtx, span := otel.Tracer("zolo-worker").Start(parentCtx, "process_order")
	span.SetAttributes(
		attribute.String("order.id", job.OrderID),
		attribute.String("tenant.id", job.TenantID),
		attribute.Int("job.attempt", job.Attempts),
	)
	defer span.End()

	// Detached timeout for the ERP HTTP call so SIGTERM lets the in-flight job finish cleanly.
	erpCtx, erpCancel := context.WithTimeout(context.WithoutCancel(spanCtx), 10*time.Second)
	defer erpCancel()

	// Fresh short timeout for Postgres status writes so a slow ERP call never causes
	// "context deadline exceeded" when recording SUCCEEDED / FAILED / DEAD_LETTER.
	writeStatus := func(fn func(dbCtx context.Context) error) {
		dbCtx, dbCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer dbCancel()
		if err := fn(dbCtx); err != nil {
			logger.Error(ctx, "failed to update job status", "order_id", job.OrderID, "error", err)
		}
	}

	logger.Info(ctx, "processing order", "order_id", job.OrderID, "tenant_id", job.TenantID, "attempt", job.Attempts)

	// 1. Validate & resolve tenant mapper (permanent failure if unknown)
	mapper, err := tenant.Resolve(job.TenantID)
	if err != nil {
		logger.Error(ctx, "unknown tenant, dead-lettering", "order_id", job.OrderID, "tenant_id", job.TenantID, "error", err)

		writeStatus(func(dbCtx context.Context) error {
			return markDeadLetter(dbCtx, job, err.Error())
		})
		return
	}

	// 2. Unmarshal stored order payload (permanent failure if corrupt)
	var order tenant.Order
	if err := json.Unmarshal(job.Payload, &order); err != nil {
		logger.Error(spanCtx, "invalid order payload JSON, dead-lettering", "order_id", job.OrderID, "error", err)
		writeStatus(func(dbCtx context.Context) error {
			return markDeadLetter(dbCtx, job, "invalid stored order JSON: "+err.Error())
		})
		return
	}

	// 3. Map payload to tenant ERP schema (permanent failure if validation fails)
	mapped, err := mapper.Map(order)
	if err != nil {
		logger.Error(spanCtx, "tenant mapping failed, dead-lettering", "order_id", job.OrderID, "error", err)
		writeStatus(func(dbCtx context.Context) error {
			return markDeadLetter(dbCtx, job, "tenant mapping failed: "+err.Error())
		})
		return
	}

	// 4. Submit order to mock-erp (sends X-Order-Id header for ERP idempotency)
	if err := erpClient.PostOrder(erpCtx, job.OrderID, mapped.Endpoint, mapped.Payload); err != nil {
		if errors.Is(err, erp.ErrPermanent) {
			// 4xx validation error -> fail fast to DEAD_LETTER
			logger.Error(spanCtx, "permanent ERP rejection, dead-lettering", "order_id", job.OrderID, "error", err)
			writeStatus(func(dbCtx context.Context) error {
				return markDeadLetter(dbCtx, job, err.Error())
			})
			return
		}

		// 5xx, timeout, or connection error -> retry with exponential backoff + jitter
		backoff := calcBackoff(job.Attempts)
		logger.Warn(spanCtx, "transient ERP error, scheduling retry",
			"order_id", job.OrderID,
			"attempt", job.Attempts,
			"max_attempts", job.MaxAttempts,
			"retry_in", backoff,
			"error", err,
		)
		writeStatus(func(dbCtx context.Context) error {
			return repo.FailJob(dbCtx, job, err.Error(), backoff)
		})
		return
	}

	// 5. Mark SUCCEEDED
	writeStatus(func(dbCtx context.Context) error {
		return repo.CompleteJob(dbCtx, job.ID)
	})
	logger.Info(spanCtx, "order synced successfully", "order_id", job.OrderID, "tenant_id", job.TenantID, "endpoint", mapped.Endpoint)
}

func markDeadLetter(ctx context.Context, job *db.SyncJob, reason string) error {
	job.Attempts = job.MaxAttempts
	return repo.FailJob(ctx, job, reason, 0)
}

func calcBackoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	base := min(time.Second<<(attempt-1), 30*time.Second)
	jitter := time.Duration(rand.Int63n(int64(base / 2)))
	return base + jitter
}
