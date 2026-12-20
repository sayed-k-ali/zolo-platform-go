package worker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"zolo-platform-go/internal/db"
	"zolo-platform-go/internal/erp"
)

type mockWorkerRepo struct {
	mu           sync.Mutex
	completed    map[string]bool
	failed       map[string]struct {
		errMsg     string
		retryAfter time.Duration
		attempts   int
		status     string
	}
}

func newMockWorkerRepo() *mockWorkerRepo {
	return &mockWorkerRepo{
		completed: make(map[string]bool),
		failed: make(map[string]struct {
			errMsg     string
			retryAfter time.Duration
			attempts   int
			status     string
		}),
	}
}

func (m *mockWorkerRepo) EnqueueJob(ctx context.Context, orderID, tenantID, traceID, traceParent string, payload []byte) (db.EnqueueResult, error) {
	return db.EnqueueResult{}, nil
}

func (m *mockWorkerRepo) GetJobByOrderID(ctx context.Context, orderID string) (*db.SyncJob, error) {
	return nil, nil
}

func (m *mockWorkerRepo) FailJob(ctx context.Context, job *db.SyncJob, errMsg string, retryAfter time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	status := job.Status
	if job.Attempts >= job.MaxAttempts {
		status = "DEAD_LETTER"
	} else {
		status = "FAILED"
	}

	m.failed[job.OrderID] = struct {
		errMsg     string
		retryAfter time.Duration
		attempts   int
		status     string
	}{
		errMsg:     errMsg,
		retryAfter: retryAfter,
		attempts:   job.Attempts,
		status:     status,
	}
	return nil
}

func (m *mockWorkerRepo) CompleteJob(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.completed[id] = true
	return nil
}

func (m *mockWorkerRepo) ClaimJob(ctx context.Context) (*db.SyncJob, error) {
	return nil, nil
}

func (m *mockWorkerRepo) PoolCheck(ctx context.Context) error {
	return nil
}

func (m *mockWorkerRepo) GetQueueMetrics(ctx context.Context) (db.QueueMetrics, error) {
	return db.QueueMetrics{}, nil
}

func (m *mockWorkerRepo) GetQueueStats(ctx context.Context) (*db.QueueStats, error) {
	return &db.QueueStats{}, nil
}

func (m *mockWorkerRepo) ReplayJob(ctx context.Context, orderID string) error {
	return nil
}

func TestCalcBackoff(t *testing.T) {
	t.Run("bounded exponential growth", func(t *testing.T) {
		for attempt := 1; attempt <= 5; attempt++ {
			b := calcBackoff(attempt)
			base := min(time.Second<<(attempt-1), 30*time.Second)
			maxAllowed := base + (base / 2)

			if b < base || b > maxAllowed {
				t.Errorf("attempt %d backoff %v outside expected range [%v, %v]", attempt, b, base, maxAllowed)
			}
		}
	})

	t.Run("capped at 30s max base", func(t *testing.T) {
		b := calcBackoff(10)
		if b < 30*time.Second || b > 45*time.Second {
			t.Errorf("attempt 10 backoff %v out of capped range [30s, 45s]", b)
		}
	})
}

func TestProcessJob_Scenarios(t *testing.T) {
	// Set up mock ERP server
	var erpStatus int
	var erpCalls int
	var erpMu sync.Mutex

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		erpMu.Lock()
		erpCalls++
		status := erpStatus
		erpMu.Unlock()

		w.WriteHeader(status)
		if status == http.StatusOK {
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
		} else if status == http.StatusBadRequest {
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid partner ID"})
		} else {
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "internal server error"})
		}
	}))
	defer ts.Close()

	// Initialize package level worker globals for test
	wRepo := newMockWorkerRepo()
	repo = wRepo
	erpClient = erp.NewClient(ts.URL)

	ctx := context.Background()

	validAlphaPayload := []byte(`{
		"order_id": "ord_101",
		"tenant_id": "tenant_alpha",
		"confirmed_at": "2026-07-22T08:00:00Z",
		"currency": "MYR",
		"customer": { "phone": "+60123456789", "external_ref": "CUST-882" },
		"items": [{ "sku": "MILO", "qty": 2, "unit_price": 10.0, "discount_percent": 0 }]
	}`)

	t.Run("successful order sync", func(t *testing.T) {
		erpMu.Lock()
		erpStatus = http.StatusOK
		erpCalls = 0
		erpMu.Unlock()

		job := &db.SyncJob{
			ID:          "job_101",
			OrderID:     "ord_101",
			TenantID:    "tenant_alpha",
			Status:      "PROCESSING",
			Attempts:    1,
			MaxAttempts: 3,
			Payload:     validAlphaPayload,
		}

		processJob(ctx, job)

		wRepo.mu.Lock()
		isCompleted := wRepo.completed["job_101"]
		wRepo.mu.Unlock()

		if !isCompleted {
			t.Error("expected job_101 to be completed, but was not")
		}
	})

	t.Run("transient 500 error triggers retry backoff", func(t *testing.T) {
		erpMu.Lock()
		erpStatus = http.StatusInternalServerError
		erpCalls = 0
		erpMu.Unlock()

		job := &db.SyncJob{
			ID:          "job_102",
			OrderID:     "ord_102",
			TenantID:    "tenant_alpha",
			Status:      "PROCESSING",
			Attempts:    1,
			MaxAttempts: 3,
			Payload:     validAlphaPayload,
		}

		processJob(ctx, job)

		wRepo.mu.Lock()
		record, found := wRepo.failed["ord_102"]
		wRepo.mu.Unlock()

		if !found {
			t.Fatal("expected fail record for ord_102")
		}

		if record.status != "FAILED" {
			t.Errorf("expected status FAILED for transient attempt 1, got %s", record.status)
		}
		if record.retryAfter <= 0 {
			t.Errorf("expected positive backoff duration, got %v", record.retryAfter)
		}
	})

	t.Run("permanent 400 rejection fails fast to dead-letter", func(t *testing.T) {
		erpMu.Lock()
		erpStatus = http.StatusBadRequest
		erpCalls = 0
		erpMu.Unlock()

		job := &db.SyncJob{
			ID:          "job_103",
			OrderID:     "ord_103",
			TenantID:    "tenant_alpha",
			Status:      "PROCESSING",
			Attempts:    1,
			MaxAttempts: 3,
			Payload:     validAlphaPayload,
		}

		processJob(ctx, job)

		wRepo.mu.Lock()
		record, found := wRepo.failed["ord_103"]
		wRepo.mu.Unlock()

		if !found {
			t.Fatal("expected fail record for ord_103")
		}

		if record.status != "DEAD_LETTER" {
			t.Errorf("expected status DEAD_LETTER for permanent error, got %s", record.status)
		}
		if record.attempts != job.MaxAttempts {
			t.Errorf("expected attempts to equal max_attempts %d, got %d", job.MaxAttempts, record.attempts)
		}
	})

	t.Run("poison job corrupt payload dead-letters without calling ERP", func(t *testing.T) {
		erpMu.Lock()
		erpCalls = 0
		erpMu.Unlock()

		job := &db.SyncJob{
			ID:          "job_104",
			OrderID:     "ord_104",
			TenantID:    "tenant_alpha",
			Status:      "PROCESSING",
			Attempts:    1,
			MaxAttempts: 3,
			Payload:     []byte(`corrupted json`),
		}

		processJob(ctx, job)

		erpMu.Lock()
		calls := erpCalls
		erpMu.Unlock()

		if calls != 0 {
			t.Errorf("expected 0 ERP calls for corrupt payload, got %d", calls)
		}

		wRepo.mu.Lock()
		record, found := wRepo.failed["ord_104"]
		wRepo.mu.Unlock()

		if !found || record.status != "DEAD_LETTER" {
			t.Errorf("expected DEAD_LETTER for corrupt payload, got record: %+v", record)
		}
	})

	t.Run("tenant validation failure dead-letters without calling ERP", func(t *testing.T) {
		erpMu.Lock()
		erpCalls = 0
		erpMu.Unlock()

		invalidBetaPayload := []byte(`{
			"order_id": "ord_105",
			"tenant_id": "tenant_beta",
			"confirmed_at": "2026-07-22T08:00:00Z",
			"currency": "MYR",
			"customer": { "phone": "+60123456789", "external_ref": "INVALID_REF" },
			"items": [{ "sku": "MILO", "qty": 2, "unit_price": 10.0, "discount_percent": 0 }]
		}`)

		job := &db.SyncJob{
			ID:          "job_105",
			OrderID:     "ord_105",
			TenantID:    "tenant_beta",
			Status:      "PROCESSING",
			Attempts:    1,
			MaxAttempts: 3,
			Payload:     invalidBetaPayload,
		}

		processJob(ctx, job)

		erpMu.Lock()
		calls := erpCalls
		erpMu.Unlock()

		if calls != 0 {
			t.Errorf("expected 0 ERP calls for tenant validation failure, got %d", calls)
		}

		wRepo.mu.Lock()
		record, found := wRepo.failed["ord_105"]
		wRepo.mu.Unlock()

		if !found || record.status != "DEAD_LETTER" {
			t.Errorf("expected DEAD_LETTER for tenant validation error, got record: %+v", record)
		}
	})
}
