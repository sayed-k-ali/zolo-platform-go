package tenant

import (
	"math"
	"strings"
)

func init() {
	Register("tenant_alpha", &alphaMapper{})
}

type alphaMapper struct{}

type sapOrderPayload struct {
	CustomerID string        `json:"Customer_ID"`
	Currency   string        `json:"Currency"`
	Items      []sapLineItem `json:"Items"`
}

type sapLineItem struct {
	SKU        string `json:"SKU"`
	Quantity   int    `json:"Quantity"`
	TotalCents int64  `json:"Total_Cents"`
}

func (m *alphaMapper) Map(order Order) (MappedRequest, error) {
	custID := strings.TrimSpace(order.Customer.ExternalRef)
	if custID == "" {
		r := strings.NewReplacer("+", "", " ", "")
		custID = r.Replace(order.Customer.Phone)
	}

	items := make([]sapLineItem, 0, len(order.Items))
	for _, item := range order.Items {
		items = append(items, sapLineItem{
			SKU:        item.SKU,
			Quantity:   item.Qty,
			TotalCents: calculateLineCents(item.UnitPrice, item.Qty, item.DiscountPercent),
		})
	}

	return MappedRequest{
		Endpoint: "/api/v1/sap-adapter/orders",
		Payload: sapOrderPayload{
			CustomerID: custID,
			Currency:   order.Currency,
			Items:      items,
		},
	}, nil
}

// calculateLineCents avoids float drift: 18.50 * 0.90 * 10 = 16650 cents.
func calculateLineCents(unitPrice float64, qty int, discountPct float64) int64 {
	unitCents := math.Round(unitPrice * 100)
	// Basis points (e.g., 10% -> 1000 bps out of 10000) to avoid fractional percent drift
	discountBps := math.Round(discountPct * 100)
	netFactorBps := 10000 - discountBps

	total := (unitCents * float64(qty) * netFactorBps) / 10000.0
	return int64(math.Round(total))
}
