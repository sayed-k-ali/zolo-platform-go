package ops

import (
	"context"
	"errors"
	"fmt"
	"time"

	"zolo-platform-go/internal/db"
)

type Service struct {
	repo db.Repository
}

func NewService(repo db.Repository) *Service {
	return &Service{
		repo: repo,
	}
}

type QueueStatsResult struct {
	TotalJobs           int     `json:"total_jobs"`
	Pending             int     `json:"pending"`
	Processing          int     `json:"processing"`
	Succeeded           int     `json:"succeeded"`
	Failed              int     `json:"failed"`
	DeadLetter          int     `json:"dead_letter"`
	OldestPendingAgeSec float64 `json:"oldest_pending_age_seconds"`
}

type OrderInspectResult struct {
	JobID       string    `json:"job_id"`
	OrderID     string    `json:"order_id"`
	TenantID    string    `json:"tenant_id"`
	Status      string    `json:"status"`
	Attempts    int       `json:"attempts"`
	MaxAttempts int       `json:"max_attempts"`
	LastError   string    `json:"last_error,omitempty"`
	TraceID     string    `json:"trace_id,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type ReplayResult struct {
	OrderID    string `json:"order_id"`
	DryRun     bool   `json:"dry_run"`
	Status     string `json:"status"`
	Message    string `json:"message"`
	PrevStatus string `json:"prev_status,omitempty"`
	NewStatus  string `json:"new_status,omitempty"`
}

func (s *Service) GetQueueStats(ctx context.Context) (*QueueStatsResult, error) {
	stats, err := s.repo.GetQueueStats(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch queue stats: %w", err)
	}

	return &QueueStatsResult{
		TotalJobs:           stats.TotalJobs,
		Pending:             stats.Pending,
		Processing:          stats.Processing,
		Succeeded:           stats.Succeeded,
		Failed:              stats.Failed,
		DeadLetter:          stats.DeadLetter,
		OldestPendingAgeSec: stats.OldestPendingAgeSec,
	}, nil
}

func (s *Service) InspectOrder(ctx context.Context, orderID string) (*OrderInspectResult, error) {
	job, err := s.repo.GetJobByOrderID(ctx, orderID)
	if err != nil {
		return nil, fmt.Errorf("failed to query job for order %s: %w", orderID, err)
	}
	if job == nil {
		return nil, fmt.Errorf("order sync job not found for order_id: %s", orderID)
	}

	res := &OrderInspectResult{
		JobID:       job.ID,
		OrderID:     job.OrderID,
		TenantID:    job.TenantID,
		Status:      job.Status,
		Attempts:    job.Attempts,
		MaxAttempts: job.MaxAttempts,
		CreatedAt:   job.CreatedAt,
		UpdatedAt:   job.UpdatedAt,
	}

	if job.LastError.Valid {
		res.LastError = job.LastError.String
	}
	if job.TraceID.Valid {
		res.TraceID = job.TraceID.String
	}

	return res, nil
}

func (s *Service) ReplayOrder(ctx context.Context, orderID string, confirm bool) (*ReplayResult, error) {
	job, err := s.repo.GetJobByOrderID(ctx, orderID)
	if err != nil {
		return nil, fmt.Errorf("failed to query job: %w", err)
	}
	if job == nil {
		return nil, fmt.Errorf("order sync job not found: %s", orderID)
	}

	if job.Status != "DEAD_LETTER" && job.Status != "FAILED" {
		return nil, fmt.Errorf("cannot replay job %s: current status is %s (must be DEAD_LETTER or FAILED)", orderID, job.Status)
	}

	if !confirm {
		// Dry Run Mode
		return &ReplayResult{
			OrderID:    orderID,
			DryRun:     true,
			Status:     "DRY_RUN_PREVIEW",
			PrevStatus: job.Status,
			NewStatus:  "PENDING",
			Message:    fmt.Sprintf("DRY RUN: Order %s is eligible for replay. Replay would reset status from %s to PENDING and attempts to 0. Run with --confirm to execute.", orderID, job.Status),
		}, nil
	}

	// Executed Mode via repository
	if err := s.repo.ReplayJob(ctx, orderID); err != nil {
		if errors.Is(err, db.ErrRecordNotFound) {
			return nil, fmt.Errorf("no rows updated during replay for order %s", orderID)
		}
		return nil, fmt.Errorf("failed to execute replay query: %w", err)
	}

	return &ReplayResult{
		OrderID:    orderID,
		DryRun:     false,
		Status:     "REPLAYED",
		PrevStatus: job.Status,
		NewStatus:  "PENDING",
		Message:    fmt.Sprintf("SUCCESS: Order %s replayed successfully. Status reset to PENDING.", orderID),
	}, nil
}
