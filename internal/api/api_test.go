package api_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"zolo-platform-go/internal/api"
	"zolo-platform-go/internal/db"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

type mockRepo struct {
	mu           sync.Mutex
	jobs         map[string]db.SyncJob
	poolErr      error
	enqueueCount int
}

func newMockRepo() *mockRepo {
	return &mockRepo{
		jobs: make(map[string]db.SyncJob),
	}
}

func (m *mockRepo) EnqueueJob(ctx context.Context, orderID, tenantID, traceID, traceParent string, payload []byte) (db.EnqueueResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.enqueueCount++

	if existing, found := m.jobs[orderID]; found {
		return db.EnqueueResult{
			Job:     existing,
			Created: false,
		}, nil
	}

	job := db.SyncJob{
		ID:          "job_" + orderID,
		OrderID:     orderID,
		TenantID:    tenantID,
		Status:      "PENDING",
		Attempts:    0,
		MaxAttempts: 3,
		TraceID:     sql.NullString{String: traceID, Valid: traceID != ""},
		TraceParent: sql.NullString{String: traceParent, Valid: traceParent != ""},
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
		Payload:     payload,
	}

	m.jobs[orderID] = job
	return db.EnqueueResult{
		Job:     job,
		Created: true,
	}, nil
}

func (m *mockRepo) GetJobByOrderID(ctx context.Context, orderID string) (*db.SyncJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	job, found := m.jobs[orderID]
	if !found {
		return nil, nil
	}
	return &job, nil
}

func (m *mockRepo) FailJob(ctx context.Context, job *db.SyncJob, errMsg string, retryAfter time.Duration) error {
	return nil
}

func (m *mockRepo) CompleteJob(ctx context.Context, id string) error {
	return nil
}

func (m *mockRepo) ClaimJob(ctx context.Context) (*db.SyncJob, error) {
	return nil, nil
}

func (m *mockRepo) PoolCheck(ctx context.Context) error {
	return m.poolErr
}

func (m *mockRepo) GetQueueMetrics(ctx context.Context) (db.QueueMetrics, error) {
	return db.QueueMetrics{}, nil
}

func (m *mockRepo) GetQueueStats(ctx context.Context) (*db.QueueStats, error) {
	return &db.QueueStats{}, nil
}

func (m *mockRepo) ReplayJob(ctx context.Context, orderID string) error {
	return nil
}

func TestPostOrderSync_IdempotentConcurrentRequests(t *testing.T) {
	repo := newMockRepo()
	router := api.NewRouterWithRepo(repo)

	orderID := "ord_concurrent_123"
	payload := []byte(`{
		"order_id": "ord_concurrent_123",
		"tenant_id": "tenant_alpha",
		"confirmed_at": "2026-07-22T08:00:00Z",
		"currency": "MYR",
		"customer": { "phone": "+60123456789", "external_ref": "CUST-882" },
		"items": [
			{ "sku": "SKU-MILO-1KG", "qty": 10, "unit_price": 18.5, "discount_percent": 10 }
		]
	}`)

	const numRequests = 50
	var wg sync.WaitGroup
	responses := make([]*httptest.ResponseRecorder, numRequests)

	for i := 0; i < numRequests; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()

			req := httptest.NewRequest("POST", "/orders/"+orderID+"/sync", bytes.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()

			router.ServeHTTP(w, req)
			responses[index] = w
		}(i)
	}

	wg.Wait()

	var createdCount int
	var duplicateCount int

	for i, w := range responses {
		if w.Code != http.StatusAccepted {
			t.Errorf("request %d returned status %d; want %d", i, w.Code, http.StatusAccepted)
			continue
		}

		var body map[string]interface{}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Errorf("request %d failed to parse JSON: %v", i, err)
			continue
		}

		if duplicate, ok := body["duplicate"].(bool); ok {
			if duplicate {
				duplicateCount++
			} else {
				createdCount++
			}
		} else {
			t.Errorf("request %d missing 'duplicate' boolean in body", i)
		}
	}

	if createdCount != 1 {
		t.Errorf("expected exactly 1 response with duplicate=false, got %d", createdCount)
	}

	if duplicateCount != numRequests-1 {
		t.Errorf("expected %d responses with duplicate=true, got %d", numRequests-1, duplicateCount)
	}

	if repo.enqueueCount != numRequests {
		t.Errorf("expected %d calls to EnqueueJob, got %d", numRequests, repo.enqueueCount)
	}
}

func TestPostOrderSync_ValidationFailures(t *testing.T) {
	repo := newMockRepo()
	router := api.NewRouterWithRepo(repo)

	t.Run("mismatched order ID", func(t *testing.T) {
		payload := []byte(`{"order_id":"ord_AAA","tenant_id":"tenant_alpha","items":[{"sku":"A","qty":1}]}`)
		req := httptest.NewRequest("POST", "/orders/ord_BBB/sync", bytes.NewReader(payload))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("status = %d; want 400", w.Code)
		}
	})

	t.Run("missing items", func(t *testing.T) {
		payload := []byte(`{"order_id":"ord_AAA","tenant_id":"tenant_alpha","items":[]}`)
		req := httptest.NewRequest("POST", "/orders/ord_AAA/sync", bytes.NewReader(payload))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("status = %d; want 400", w.Code)
		}
	})

	t.Run("malformed json", func(t *testing.T) {
		payload := []byte(`invalid json`)
		req := httptest.NewRequest("POST", "/orders/ord_AAA/sync", bytes.NewReader(payload))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusBadRequest {
			t.Errorf("status = %d; want 400", w.Code)
		}
	})
}

func TestHealthZ_And_ReadyZ(t *testing.T) {
	repo := newMockRepo()
	router := api.NewRouterWithRepo(repo)

	t.Run("healthz returns 200", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/healthz", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Errorf("healthz status = %d; want 200", w.Code)
		}
	})

	t.Run("readyz returns 200 when healthy", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/readyz", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Errorf("readyz status = %d; want 200", w.Code)
		}
	})

	t.Run("readyz returns 503 when pool exhausted", func(t *testing.T) {
		repo.poolErr = db.ErrDatabasePoolExhausted
		req := httptest.NewRequest("GET", "/readyz", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("readyz status = %d; want 503", w.Code)
		}
	})
}
