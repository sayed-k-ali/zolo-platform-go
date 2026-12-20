package worker

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"zolo-platform-go/internal/db"
)

func TestWorker_Kill9_SubprocessRecovery(t *testing.T) {
	// ------------------------------------------------------------------
	// Subprocess Worker Mode: Executes when spawned as a child process
	// ------------------------------------------------------------------
	if os.Getenv("RUN_WORKER_SUBPROCESS") == "1" {
		dbURL := os.Getenv("TEST_DB_URL")
		if dbURL == "" {
			dbURL = "postgres://postgres:SuperAdmin@localhost:54321/zolomart?sslmode=disable"
		}
		dbConn, err := sql.Open("postgres", dbURL)
		if err != nil {
			os.Exit(1)
		}
		defer dbConn.Close()

		repoInstance := db.NewRepository(dbConn)
		ctx := context.Background()

		targetOrder := os.Getenv("TARGET_ORDER_ID")
		if targetOrder != "" {
			// Activate target job immediately for this subprocess worker
			_, _ = dbConn.ExecContext(ctx, "UPDATE sync_jobs SET next_run_at = NOW() WHERE order_id = $1", targetOrder)
		}

		// Worker 1 claims the job (status -> PROCESSING, locked_until -> NOW() + 30s)
		job, err := repoInstance.ClaimJob(ctx)
		if err != nil || job == nil {
			os.Exit(1)
		}

		// Block process mid-dispatch until SIGKILL is received from parent
		select {}
	}

	// ------------------------------------------------------------------
	// Main Test Runner Mode
	// ------------------------------------------------------------------
	dbURL := os.Getenv("TEST_DB_URL")
	if dbURL == "" {
		dbURL = "postgres://postgres:SuperAdmin@localhost:54321/zolomart?sslmode=disable"
	}

	dbConn, err := sql.Open("postgres", dbURL)
	if err != nil {
		t.Skipf("Skipping integration test: unable to connect to DB at %s: %v", dbURL, err)
	}
	defer dbConn.Close()

	if err := dbConn.Ping(); err != nil {
		t.Skipf("Skipping integration test: DB ping failed at %s: %v", dbURL, err)
	}

	repoInstance := db.NewRepository(dbConn)
	ctx := context.Background()

	// 1. Clean & Seed Job (scheduled 10s in future to prevent ambient background workers from stealing it)
	orderID := "ord_kill9_crash_test"
	_, _ = dbConn.ExecContext(ctx, "DELETE FROM sync_jobs WHERE order_id = $1 OR status = 'PENDING'", orderID)

	payload := []byte(`{"order_id":"ord_kill9_crash_test","tenant_id":"tenant_alpha","items":[{"sku":"A","qty":1}]}`)
	res, err := repoInstance.EnqueueJob(ctx, orderID, "tenant_alpha", "trace-kill9", "", payload)
	if err != nil {
		t.Fatalf("failed to enqueue test job: %v", err)
	}

	// Delay initial visibility by 10s so only the dedicated subprocess worker claims it
	_, err = dbConn.ExecContext(ctx, "UPDATE sync_jobs SET next_run_at = NOW() + INTERVAL '10 seconds' WHERE id = $1", res.Job.ID)
	if err != nil {
		t.Fatalf("failed to stage test job: %v", err)
	}

	// 2. Spawn Subprocess Worker
	cmd := exec.Command(os.Args[0], "-test.run=^TestWorker_Kill9_SubprocessRecovery$")
	cmd.Env = append(os.Environ(), "RUN_WORKER_SUBPROCESS=1", "TARGET_ORDER_ID="+orderID, "TEST_DB_URL="+dbURL)
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start worker subprocess: %v", err)
	}

	// 3. Poll DB until Subprocess Worker claims the job (status = PROCESSING)
	var claimedByWorker1 bool
	for i := 0; i < 30; i++ {
		job, err := repoInstance.GetJobByOrderID(ctx, orderID)
		if err == nil && job != nil && job.Status == "PROCESSING" {
			claimedByWorker1 = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	if !claimedByWorker1 {
		_ = cmd.Process.Kill()
		t.Fatalf("subprocess worker failed to claim job %s within timeout", orderID)
	}

	// 4. Forcefully KILL worker process with SIGKILL (kill -9) mid-dispatch
	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("failed to send SIGKILL to subprocess worker: %v", err)
	}
	_ = cmd.Wait() // Reclaim OS process handle

	// 5. Expire the visibility lock timeout (simulate locked_until < NOW())
	_, err = dbConn.ExecContext(ctx, "UPDATE sync_jobs SET locked_until = NOW() - INTERVAL '1 second' WHERE id = $1", res.Job.ID)
	if err != nil {
		t.Fatalf("failed to expire lock timeout in DB: %v", err)
	}

	// 6. Worker #2 polls queue and re-claims orphaned job via FOR UPDATE SKIP LOCKED
	reclaimedJob, err := repoInstance.ClaimJob(ctx)
	if err != nil {
		t.Fatalf("Worker 2 failed to claim job: %v", err)
	}
	if reclaimedJob == nil {
		t.Fatal("Worker 2 received nil job, expected to reclaim orphaned job")
	}

	if reclaimedJob.OrderID != orderID {
		t.Errorf("Worker 2 reclaimed order %s; want %s", reclaimedJob.OrderID, orderID)
	}

	if reclaimedJob.Attempts != 2 {
		t.Errorf("expected attempts = 2 after reclaim, got %d", reclaimedJob.Attempts)
	}

	// Clean up after test
	_ = repoInstance.CompleteJob(ctx, reclaimedJob.ID)
	_, _ = dbConn.ExecContext(ctx, "DELETE FROM sync_jobs WHERE order_id = $1", orderID)
}
