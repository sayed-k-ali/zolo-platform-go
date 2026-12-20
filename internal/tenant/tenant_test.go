package tenant

import (
	"testing"
)

func TestCalculateLineCents(t *testing.T) {
	tests := []struct {
		name        string
		unitPrice   float64
		qty         int
		discountPct float64
		wantCents   int64
	}{
		{
			name:        "18.50 * 0.90 * 10 = 166.50 -> 16650 cents",
			unitPrice:   18.50,
			qty:         10,
			discountPct: 10.0,
			wantCents:   16650,
		},
		{
			name:        "12.00 * 1.00 * 5 = 60.00 -> 6000 cents",
			unitPrice:   12.00,
			qty:         5,
			discountPct: 0.0,
			wantCents:   6000,
		},
		{
			name:        "19.99 * 0.85 * 7 = 118.9405 -> 11894 cents",
			unitPrice:   19.99,
			qty:         7,
			discountPct: 15.0,
			wantCents:   11894,
		},
		{
			name:        "100.00 * 0.50 * 1 = 50.00 -> 5000 cents",
			unitPrice:   100.00,
			qty:         1,
			discountPct: 50.0,
			wantCents:   5000,
		},
		{
			name:        "0.01 * 1.00 * 100 = 1.00 -> 100 cents",
			unitPrice:   0.01,
			qty:         100,
			discountPct: 0.0,
			wantCents:   100,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := calculateLineCents(tt.unitPrice, tt.qty, tt.discountPct)
			if got != tt.wantCents {
				t.Errorf("calculateLineCents(%v, %v, %v) = %d; want %d",
					tt.unitPrice, tt.qty, tt.discountPct, got, tt.wantCents)
			}
		})
	}
}

func TestTenantAlpha_Map(t *testing.T) {
	mapper, err := Resolve("tenant_alpha")
	if err != nil {
		t.Fatalf("expected tenant_alpha registered, got error: %v", err)
	}

	t.Run("with external_ref present", func(t *testing.T) {
		order := Order{
			OrderID:     "ord_998123",
			TenantID:    "tenant_alpha",
			ConfirmedAt: "2026-07-22T08:00:00Z",
			Currency:    "MYR",
			Customer: struct {
				Phone       string `json:"phone"`
				ExternalRef string `json:"external_ref"`
			}{
				Phone:       "+60123456789",
				ExternalRef: "CUST-882",
			},
			Items: []OrderItem{
				{SKU: "SKU-MILO-1KG", Qty: 10, UnitPrice: 18.50, DiscountPercent: 10},
				{SKU: "SKU-NESTUM-500G", Qty: 5, UnitPrice: 12.00, DiscountPercent: 0},
			},
		}

		req, err := mapper.Map(order)
		if err != nil {
			t.Fatalf("unexpected error mapping order: %v", err)
		}

		if req.Endpoint != "/api/v1/sap-adapter/orders" {
			t.Errorf("expected endpoint '/api/v1/sap-adapter/orders', got %q", req.Endpoint)
		}

		payload, ok := req.Payload.(sapOrderPayload)
		if !ok {
			t.Fatalf("expected sapOrderPayload type, got %T", req.Payload)
		}

		if payload.CustomerID != "CUST-882" {
			t.Errorf("expected CustomerID 'CUST-882', got %q", payload.CustomerID)
		}

		if payload.Currency != "MYR" {
			t.Errorf("expected Currency 'MYR', got %q", payload.Currency)
		}

		if len(payload.Items) != 2 {
			t.Fatalf("expected 2 items, got %d", len(payload.Items))
		}

		if payload.Items[0].TotalCents != 16650 {
			t.Errorf("item 0 TotalCents = %d; want 16650", payload.Items[0].TotalCents)
		}
		if payload.Items[1].TotalCents != 6000 {
			t.Errorf("item 1 TotalCents = %d; want 6000", payload.Items[1].TotalCents)
		}
	})

	t.Run("fallback to phone when external_ref missing", func(t *testing.T) {
		order := Order{
			OrderID:  "ord_998124",
			TenantID: "tenant_alpha",
			Currency: "MYR",
			Customer: struct {
				Phone       string `json:"phone"`
				ExternalRef string `json:"external_ref"`
			}{
				Phone:       "+6012 3456 789",
				ExternalRef: "  ",
			},
		}

		req, err := mapper.Map(order)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		payload := req.Payload.(sapOrderPayload)
		if payload.CustomerID != "60123456789" {
			t.Errorf("expected CustomerID fallback to '60123456789', got %q", payload.CustomerID)
		}
	})
}

func TestTenantBeta_Map(t *testing.T) {
	mapper, err := Resolve("tenant_beta")
	if err != nil {
		t.Fatalf("expected tenant_beta registered, got error: %v", err)
	}

	t.Run("valid external_ref CUST-882 and 8% SST calculation", func(t *testing.T) {
		order := Order{
			OrderID:     "ord_998125",
			TenantID:    "tenant_beta",
			ConfirmedAt: "2026-07-22T08:00:00Z",
			Currency:    "MYR",
			Customer: struct {
				Phone       string `json:"phone"`
				ExternalRef string `json:"external_ref"`
			}{
				Phone:       "+60123456789",
				ExternalRef: "CUST-882",
			},
			Items: []OrderItem{
				{SKU: "SKU-MILO-1KG", Qty: 10, UnitPrice: 18.50, DiscountPercent: 10},  // 16650
				{SKU: "SKU-NESTUM-500G", Qty: 5, UnitPrice: 12.00, DiscountPercent: 0}, // 6000
			},
		}

		req, err := mapper.Map(order)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if req.Endpoint != "/api/v2/odoo-adapter/sales-order" {
			t.Errorf("expected endpoint '/api/v2/odoo-adapter/sales-order', got %q", req.Endpoint)
		}

		payload, ok := req.Payload.(odooOrderPayload)
		if !ok {
			t.Fatalf("expected odooOrderPayload type, got %T", req.Payload)
		}

		if payload.PartnerID != 882 {
			t.Errorf("expected PartnerID 882, got %d", payload.PartnerID)
		}

		// Header sum before SST: 16650 + 6000 = 22650 cents.
		// Total with 8% SST: round(22650 * 1.08) = round(24462) = 24462
		expectedTotalSST := int64(24462)
		if payload.TotalSST != expectedTotalSST {
			t.Errorf("TotalSST = %d; want %d", payload.TotalSST, expectedTotalSST)
		}

		if len(payload.Lines) != 2 {
			t.Fatalf("expected 2 lines, got %d", len(payload.Lines))
		}
		if payload.Lines[0].SubtotalCents != 16650 {
			t.Errorf("line 0 SubtotalCents = %d; want 16650", payload.Lines[0].SubtotalCents)
		}
		if payload.Lines[1].SubtotalCents != 6000 {
			t.Errorf("line 1 SubtotalCents = %d; want 6000", payload.Lines[1].SubtotalCents)
		}
	})

	t.Run("invalid external_ref fails fast", func(t *testing.T) {
		invalidRefs := []string{"INVALID", "CUST-ABC", "882", ""}
		for _, ref := range invalidRefs {
			order := Order{
				Customer: struct {
					Phone       string `json:"phone"`
					ExternalRef string `json:"external_ref"`
				}{
					ExternalRef: ref,
				},
			}

			_, err := mapper.Map(order)
			if err == nil {
				t.Errorf("expected error for invalid external_ref %q, got nil", ref)
			}
		}
	})
}

func TestResolve_UnknownTenant(t *testing.T) {
	_, err := Resolve("tenant_unknown")
	if err == nil {
		t.Error("expected error for tenant_unknown, got nil")
	}
}
