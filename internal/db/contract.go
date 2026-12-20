package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type SyncJob struct {
	ID          string
	OrderID     string
	TenantID    string
	Status      string
	Attempts    int
	MaxAttempts int
	LastError   sql.NullString
	TraceID     sql.NullString
	TraceParent sql.NullString
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Payload     []byte
}

type EnqueueResult struct {
	Job     SyncJob
	Created bool
}

type QueueMetrics struct {
	QueueDepth       float64
	OldestPendingAge float64
	Enqueued         float64
	Dispatched       float64
	Failed           float64
	DeadLettered     float64
	Retries          float64
}

type QueueStats struct {
	TotalJobs           int
	Pending             int
	Processing          int
	Succeeded           int
	Failed              int
	DeadLetter          int
	OldestPendingAgeSec float64
}

var (
	ErrDatabaseUnreachable   = errors.New("database unreachable")
	ErrDatabasePoolExhausted = errors.New("database connection pool exhausted")
	ErrRecordNotFound        = errors.New("record not found")
)

type Repository interface {
	EnqueueJob(ctx context.Context, orderID, tenantID, traceID, traceParent string, payload []byte) (EnqueueResult, error)
	GetJobByOrderID(ctx context.Context, orderID string) (*SyncJob, error)
	FailJob(ctx context.Context, job *SyncJob, errMsg string, retryAfter time.Duration) error
	CompleteJob(ctx context.Context, id string) error
	ClaimJob(ctx context.Context) (*SyncJob, error)
	PoolCheck(ctx context.Context) error
	GetQueueMetrics(ctx context.Context) (QueueMetrics, error)
	GetQueueStats(ctx context.Context) (*QueueStats, error)
	ReplayJob(ctx context.Context, orderID string) error
}
