package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
	"zolo-platform-go/internal/components/logger"
)

type repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) Repository {
	return &repository{db}
}

func (r *repository) EnqueueJob(ctx context.Context, orderID, tenantID, traceID, traceParent string, payload []byte) (EnqueueResult, error) {
	const query = `
		WITH inserted AS (
			INSERT INTO sync_jobs (order_id, tenant_id, payload, status, trace_id, traceparent)
			VALUES ($1, $2, $3, 'PENDING', $4, $5)
			ON CONFLICT (order_id) DO NOTHING
			RETURNING id, order_id, tenant_id, status, attempts, max_attempts, last_error, trace_id, traceparent, created_at, updated_at, TRUE AS created
		)
		SELECT id, order_id, tenant_id, status, attempts, max_attempts, last_error, trace_id, traceparent, created_at, updated_at, created
		FROM inserted
		UNION ALL
		SELECT id, order_id, tenant_id, status, attempts, max_attempts, last_error, trace_id, traceparent, created_at, updated_at, FALSE AS created
		FROM sync_jobs
		WHERE order_id = $1
		  AND NOT EXISTS (SELECT 1 FROM inserted);
	`

	var res EnqueueResult
	err := r.db.QueryRowContext(ctx, query, orderID, tenantID, payload, traceID, traceParent).Scan(
		&res.Job.ID,
		&res.Job.OrderID,
		&res.Job.TenantID,
		&res.Job.Status,
		&res.Job.Attempts,
		&res.Job.MaxAttempts,
		&res.Job.LastError,
		&res.Job.TraceID,
		&res.Job.TraceParent,
		&res.Job.CreatedAt,
		&res.Job.UpdatedAt,
		&res.Created,
	)

	if errors.Is(err, sql.ErrNoRows) {
		logger.Warn(ctx, "duplicate order skipped",
			"order_id", orderID,
			"tenant_id", tenantID,
		)
		job, err := r.GetJobByOrderID(ctx, orderID)
		return EnqueueResult{Job: *job, Created: true}, err
	}

	return res, err
}

func (r *repository) GetJobByOrderID(ctx context.Context, orderID string) (*SyncJob, error) {
	const query = `
		SELECT id, order_id, tenant_id, status, attempts, max_attempts, last_error, trace_id, traceparent, created_at, updated_at
		FROM sync_jobs
		WHERE order_id = $1;
	`

	var job = &SyncJob{}
	err := r.db.QueryRowContext(ctx, query, orderID).Scan(
		&job.ID,
		&job.OrderID,
		&job.TenantID,
		&job.Status,
		&job.Attempts,
		&job.MaxAttempts,
		&job.LastError,
		&job.TraceID,
		&job.TraceParent,
		&job.CreatedAt,
		&job.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRecordNotFound
	}
	return job, err
}

func (r *repository) PoolCheck(ctx context.Context) error {
	stats := r.db.Stats()

	if stats.MaxOpenConnections > 0 && stats.OpenConnections >= stats.MaxOpenConnections && stats.Idle == 0 {
		return ErrDatabasePoolExhausted
	}

	if err := r.db.PingContext(ctx); err != nil {
		return ErrDatabaseUnreachable
	}

	return nil
}

// ClaimJob atomically locks and picks one PENDING/FAILED job ready to run.
// Safe for multiple worker replicas polling simultaneously.
func (r *repository) ClaimJob(ctx context.Context) (*SyncJob, error) {
	const query = `
		WITH next_job AS (
			SELECT id
			FROM sync_jobs
			WHERE (
				(status IN ('PENDING', 'FAILED') AND next_run_at <= NOW())
				OR
				(status = 'PROCESSING' AND locked_until < NOW())
			)
			  AND attempts < max_attempts
			ORDER BY created_at ASC
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE sync_jobs j
		SET status = 'PROCESSING',
		    attempts = j.attempts + 1,
		    locked_until = NOW() + INTERVAL '30 seconds',
		    updated_at = NOW()
		FROM next_job
		WHERE j.id = next_job.id
		RETURNING j.id, j.order_id, j.tenant_id, j.payload, j.status,
		          j.attempts, j.max_attempts, j.last_error, j.trace_id, j.traceparent,
		          j.created_at, j.updated_at;
	`

	var job SyncJob
	err := r.db.QueryRowContext(ctx, query).Scan(
		&job.ID,
		&job.OrderID,
		&job.TenantID,
		&job.Payload,
		&job.Status,
		&job.Attempts,
		&job.MaxAttempts,
		&job.LastError,
		&job.TraceID,
		&job.TraceParent,
		&job.CreatedAt,
		&job.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &job, nil
}

func (r *repository) CompleteJob(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE sync_jobs
		SET status = 'SUCCEEDED',
		    locked_until = NULL,
		    last_error = NULL,
		    updated_at = NOW()
		WHERE id = $1
	`, id)
	return err
}

func (r *repository) FailJob(ctx context.Context, job *SyncJob, errMsg string, retryAfter time.Duration) error {
	newStatus := "FAILED"
	if job.Attempts >= job.MaxAttempts {
		newStatus = "DEAD_LETTER"
	}

	_, err := r.db.ExecContext(ctx, `
		UPDATE sync_jobs
		SET status = $2,
		    last_error = $3,
		    next_run_at = NOW() + ($4 * INTERVAL '1 millisecond'),
		    locked_until = NULL,
		    updated_at = NOW()
		WHERE id = $1
	`, job.ID, newStatus, errMsg, retryAfter.Milliseconds())
	return err
}

func (r *repository) GetQueueMetrics(ctx context.Context) (QueueMetrics, error) {
	var m QueueMetrics
	err := r.db.QueryRowContext(ctx, `
		SELECT
			COUNT(*) AS enqueued,
			COUNT(*) FILTER (WHERE status = 'SYNCED') AS dispatched,
			COUNT(*) FILTER (WHERE status = 'FAILED') AS failed,
			COUNT(*) FILTER (WHERE status = 'DEAD_LETTER') AS dead_lettered,
			COALESCE(SUM(GREATEST(attempts - 1, 0)), 0) AS retries,
			COUNT(*) FILTER (WHERE status IN ('PENDING', 'FAILED')) AS queue_depth,
			COALESCE(EXTRACT(EPOCH FROM (NOW() - MIN(created_at) FILTER (WHERE status = 'PENDING'))), 0) AS oldest_pending_age
		FROM sync_jobs
	`).Scan(
		&m.Enqueued,
		&m.Dispatched,
		&m.Failed,
		&m.DeadLettered,
		&m.Retries,
		&m.QueueDepth,
		&m.OldestPendingAge,
	)
	return m, err
}

func (r *repository) GetQueueStats(ctx context.Context) (*QueueStats, error) {
	var s QueueStats
	query := `
		SELECT 
			COUNT(*),
			COUNT(*) FILTER (WHERE status = 'PENDING'),
			COUNT(*) FILTER (WHERE status = 'PROCESSING'),
			COUNT(*) FILTER (WHERE status = 'SUCCEEDED'),
			COUNT(*) FILTER (WHERE status = 'FAILED'),
			COUNT(*) FILTER (WHERE status = 'DEAD_LETTER'),
			COALESCE(EXTRACT(EPOCH FROM (NOW() - MIN(created_at) FILTER (WHERE status = 'PENDING'))), 0)
		FROM sync_jobs;
	`
	err := r.db.QueryRowContext(ctx, query).Scan(
		&s.TotalJobs,
		&s.Pending,
		&s.Processing,
		&s.Succeeded,
		&s.Failed,
		&s.DeadLetter,
		&s.OldestPendingAgeSec,
	)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *repository) ReplayJob(ctx context.Context, orderID string) error {
	res, err := r.db.ExecContext(ctx, `
		UPDATE sync_jobs 
		SET status = 'PENDING', attempts = 0, next_run_at = NOW(), updated_at = NOW() 
		WHERE order_id = $1 AND status IN ('DEAD_LETTER', 'FAILED')
	`, orderID)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrRecordNotFound
	}
	return nil
}

