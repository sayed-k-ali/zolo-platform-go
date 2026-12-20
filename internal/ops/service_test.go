package ops_test

import (
	"context"
	"database/sql"
	"os"
	"testing"

	_ "github.com/lib/pq"
	"zolo-platform-go/internal/db"
	opsService "zolo-platform-go/internal/ops"
)

func TestOpsService_QueueStats_Inspect_Replay(t *testing.T) {
	dbURL := os.Getenv("TEST_DB_URL")
	if dbURL == "" {
		dbURL = "postgres://postgres:SuperAdmin@127.0.0.1:54321/zolomart?sslmode=disable"
	}

	dbConn, err := sql.Open("postgres", dbURL)
	if err != nil {
		t.Skipf("Skipping Ops test: unable to connect to DB at %s: %v", dbURL, err)
	}
	defer dbConn.Close()

	if err := dbConn.Ping(); err != nil {
		t.Skipf("Skipping Ops test: DB ping failed at %s: %v", dbURL, err)
	}

	repo := db.NewRepository(dbConn)
	svc := opsService.NewService(repo)
	ctx := context.Background()

	// 1. Seed Dead Letter Job
	orderID := "ord_ops_test_100"
	_, _ = dbConn.Exec("DELETE FROM sync_jobs WHERE order_id = $1", orderID)

	payload := []byte(`{"order_id":"ord_ops_test_100","tenant_id":"tenant_alpha","items":[{"sku":"A","qty":1}]}`)
	res, err := repo.EnqueueJob(ctx, orderID, "tenant_alpha", "trace-ops-123", "", payload)
	if err != nil {
		t.Fatalf("failed to enqueue job: %v", err)
	}

	// Move job to DEAD_LETTER directly for testing
	res.Job.Attempts = 5
	_ = repo.FailJob(ctx, &res.Job, "permanent ERP error: simulated failure", 0)

	// 2. Test GetQueueStats
	t.Run("GetQueueStats", func(t *testing.T) {
		stats, err := svc.GetQueueStats(ctx)
		if err != nil {
			t.Fatalf("GetQueueStats error: %v", err)
		}
		if stats.TotalJobs < 1 {
			t.Errorf("expected total_jobs >= 1, got %d", stats.TotalJobs)
		}
		if stats.DeadLetter < 1 {
			t.Errorf("expected dead_letter >= 1, got %d", stats.DeadLetter)
		}
	})

	// 3. Test InspectOrder
	t.Run("InspectOrder", func(t *testing.T) {
		inspect, err := svc.InspectOrder(ctx, orderID)
		if err != nil {
			t.Fatalf("InspectOrder error: %v", err)
		}
		if inspect.OrderID != orderID {
			t.Errorf("expected order_id %s, got %s", orderID, inspect.OrderID)
		}
		if inspect.Status != "DEAD_LETTER" {
			t.Errorf("expected status DEAD_LETTER, got %s", inspect.Status)
		}
		if inspect.TraceID != "trace-ops-123" {
			t.Errorf("expected trace_id trace-ops-123, got %s", inspect.TraceID)
		}
	})

	// 4. Test ReplayOrder (Dry Run - confirm = false)
	t.Run("ReplayOrder Dry Run Guardrail", func(t *testing.T) {
		replay, err := svc.ReplayOrder(ctx, orderID, false)
		if err != nil {
			t.Fatalf("ReplayOrder dry run error: %v", err)
		}
		if !replay.DryRun {
			t.Error("expected DryRun = true when confirm = false")
		}
		if replay.Status != "DRY_RUN_PREVIEW" {
			t.Errorf("expected status DRY_RUN_PREVIEW, got %s", replay.Status)
		}

		// Confirm DB status remains DEAD_LETTER
		inspect, _ := svc.InspectOrder(ctx, orderID)
		if inspect.Status != "DEAD_LETTER" {
			t.Errorf("dry run modified DB status to %s; want DEAD_LETTER", inspect.Status)
		}
	})

	// 5. Test ReplayOrder (Confirmed - confirm = true)
	t.Run("ReplayOrder Confirmed Execution", func(t *testing.T) {
		replay, err := svc.ReplayOrder(ctx, orderID, true)
		if err != nil {
			t.Fatalf("ReplayOrder confirm error: %v", err)
		}
		if replay.DryRun {
			t.Error("expected DryRun = false when confirm = true")
		}
		if replay.Status != "REPLAYED" {
			t.Errorf("expected status REPLAYED, got %s", replay.Status)
		}

		// Confirm DB status reset to PENDING and attempts reset to 0
		inspect, _ := svc.InspectOrder(ctx, orderID)
		if inspect.Status != "PENDING" {
			t.Errorf("confirmed replay expected DB status PENDING, got %s", inspect.Status)
		}
		if inspect.Attempts != 0 {
			t.Errorf("confirmed replay expected attempts = 0, got %d", inspect.Attempts)
		}
	})
}
