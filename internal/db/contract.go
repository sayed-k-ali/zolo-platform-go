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
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Payload     []byte
}

type EnqueueResult struct {
	Job     SyncJob
	Created bool
}

var (
	ErrDatabaseUnreachable   = errors.New("database unreachable")
	ErrDatabasePoolExhausted = errors.New("database connection pool exhausted")
	ErrRecordNotFound        = errors.New("record not found")
)

type Repository interface {
	EnqueueJob(ctx context.Context, orderID, tenantID, traceID string, payload []byte) (EnqueueResult, error)
	GetJobByOrderID(ctx context.Context, orderID string) (*SyncJob, error)
	FailJob(ctx context.Context, job *SyncJob, errMsg string, retryAfter time.Duration) error
	CompleteJob(ctx context.Context, id string) error
	ClaimJob(ctx context.Context) (*SyncJob, error)
	PoolCheck(ctx context.Context) error
}
