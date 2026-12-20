package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"database/sql"

	"zolo-platform-go/cmd/worker"
	"zolo-platform-go/internal/api"
	"zolo-platform-go/internal/config"
	"zolo-platform-go/internal/db"

	_ "github.com/lib/pq"
)

func TestE2E_API_Worker_Pipeline(t *testing.T) {
	dbURL := os.Getenv("TEST_DB_URL")
	if dbURL == "" {
		dbURL = "postgres://postgres:SuperAdmin@127.0.0.1:54321/zolomart?sslmode=disable"
	}

	erpBaseURL := os.Getenv("ERP_BASE_URL")
	if erpBaseURL == "" {
		erpBaseURL = "http://localhost:8080"
	}

	dbConn, err := sql.Open("postgres", dbURL)
	if err != nil {
		t.Skipf("Skipping E2E test: unable to connect to DB at %s: %v", dbURL, err)
	}
	defer dbConn.Close()

	if err := dbConn.Ping(); err != nil {
		t.Skipf("Skipping E2E test: DB ping failed at %s: %v", dbURL, err)
	}

	// Verify mock-erp is reachable (requires running mock-erp)
	erpCheckResp, err := http.Get(erpBaseURL + "/_control/mode")
	if err != nil || erpCheckResp.StatusCode != http.StatusOK {
		t.Skipf("Skipping E2E test: mock-erp is not reachable at %s (requires running mock-erp)", erpBaseURL)
	}
	_ = erpCheckResp.Body.Close()

	repoInstance := db.NewRepository(dbConn)

	// Reset Mock ERP state
	_, _ = http.Post(erpBaseURL+"/_control/reset", "application/json", nil)

	config.InitMockConfig()
	stopWorker := worker.Start()
	defer stopWorker()

	// Initialize API Router with real DB Repository
	router := api.NewRouterWithRepo(repoInstance)

	// ------------------------------------------------------------------
	// Scenario 1: Happy Path (tenant_alpha -> POST -> Worker -> SUCCEEDED)
	// ------------------------------------------------------------------
	t.Run("successful end-to-end sync for tenant_alpha", func(t *testing.T) {
		orderID := "ord_e2e_alpha_1001"
		_, _ = dbConn.Exec("DELETE FROM sync_jobs WHERE order_id = $1", orderID)

		payload := []byte(`{
			"order_id": "ord_e2e_alpha_1001",
			"tenant_id": "tenant_alpha",
			"confirmed_at": "2026-07-22T08:00:00Z",
			"currency": "MYR",
			"customer": { "phone": "+60123456789", "external_ref": "CUST-882" },
			"items": [
				{ "sku": "SKU-MILO-1KG", "qty": 10, "unit_price": 18.5, "discount_percent": 10 }
			]
		}`)

		// POST Order Sync
		postReq := httptest.NewRequest("POST", "/orders/"+orderID+"/sync", bytes.NewReader(payload))
		postReq.Header.Set("Content-Type", "application/json")
		postRec := httptest.NewRecorder()
		router.ServeHTTP(postRec, postReq)

		if postRec.Code != http.StatusAccepted {
			t.Fatalf("POST status = %d; want %d", postRec.Code, http.StatusAccepted)
		}

		var postBody map[string]interface{}
		_ = json.Unmarshal(postRec.Body.Bytes(), &postBody)
		if duplicate, _ := postBody["duplicate"].(bool); duplicate {
			t.Errorf("expected duplicate = false for new order")
		}

		// Poll GET Order Sync until status is SUCCEEDED
		var finalStatus string
		for i := 0; i < 40; i++ {
			getReq := httptest.NewRequest("GET", "/orders/"+orderID+"/sync", nil)
			getRec := httptest.NewRecorder()
			router.ServeHTTP(getRec, getReq)

			if getRec.Code == http.StatusOK {
				var getBody map[string]interface{}
				_ = json.Unmarshal(getRec.Body.Bytes(), &getBody)
				finalStatus, _ = getBody["status"].(string)
				if finalStatus == "SUCCEEDED" {
					break
				}
			}
			time.Sleep(100 * time.Millisecond)
		}

		if finalStatus != "SUCCEEDED" {
			t.Errorf("expected order status SUCCEEDED, got %s", finalStatus)
		}

		// Verify Mock ERP Received Call
		resp, err := http.Get(erpBaseURL + "/_control/received")
		if err == nil && resp.StatusCode == http.StatusOK {
			bodyBytes, _ := io.ReadAll(resp.Body)
			resp.Body.Close()

			if !strings.Contains(string(bodyBytes), orderID) {
				t.Errorf("Mock ERP /_control/received output missing order_id %s. Got: %s", orderID, string(bodyBytes))
			}
		}
	})

	// ------------------------------------------------------------------
	// Scenario 2: Tenant Validation Failure Fast Fails to DEAD_LETTER
	// ------------------------------------------------------------------
	t.Run("validation failure moves straight to DEAD_LETTER", func(t *testing.T) {
		orderID := "ord_e2e_beta_fail"
		_, _ = dbConn.Exec("DELETE FROM sync_jobs WHERE order_id = $1", orderID)

		payload := []byte(`{
			"order_id": "ord_e2e_beta_fail",
			"tenant_id": "tenant_beta",
			"confirmed_at": "2026-07-22T08:00:00Z",
			"currency": "MYR",
			"customer": { "phone": "+60123456789", "external_ref": "INVALID_REF" },
			"items": [
				{ "sku": "SKU-MILO-1KG", "qty": 1, "unit_price": 10.0, "discount_percent": 0 }
			]
		}`)

		postReq := httptest.NewRequest("POST", "/orders/"+orderID+"/sync", bytes.NewReader(payload))
		postReq.Header.Set("Content-Type", "application/json")
		postRec := httptest.NewRecorder()
		router.ServeHTTP(postRec, postReq)

		if postRec.Code != http.StatusAccepted {
			t.Fatalf("POST status = %d; want %d", postRec.Code, http.StatusAccepted)
		}

		// Poll GET Order Sync until status is DEAD_LETTER
		var finalStatus string
		var humanReason string
		for i := 0; i < 40; i++ {
			getReq := httptest.NewRequest("GET", "/orders/"+orderID+"/sync", nil)
			getRec := httptest.NewRecorder()
			router.ServeHTTP(getRec, getReq)

			if getRec.Code == http.StatusOK {
				var getBody map[string]interface{}
				_ = json.Unmarshal(getRec.Body.Bytes(), &getBody)
				finalStatus, _ = getBody["status"].(string)
				if r, ok := getBody["reason"].(string); ok {
					humanReason = r
				}
				if finalStatus == "DEAD_LETTER" {
					break
				}
			}
			time.Sleep(100 * time.Millisecond)
		}

		if finalStatus != "DEAD_LETTER" {
			t.Errorf("expected status DEAD_LETTER for invalid external_ref, got %s", finalStatus)
		}

		if humanReason == "" || !strings.Contains(humanReason, "invalid external_ref format") {
			t.Errorf("expected human readable reason mentioning 'invalid external_ref format', got %q", humanReason)
		}
	})
}
