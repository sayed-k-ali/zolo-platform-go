package tenant

import (
	"fmt"
)

type OrderItem struct {
	SKU             string  `json:"sku"`
	Qty             int     `json:"qty"`
	UnitPrice       float64 `json:"unit_price"`
	DiscountPercent float64 `json:"discount_percent"`
}

type Order struct {
	OrderID     string `json:"order_id"`
	TenantID    string `json:"tenant_id"`
	ConfirmedAt string `json:"confirmed_at"`
	Currency    string `json:"currency"`
	Customer    struct {
		Phone       string `json:"phone"`
		ExternalRef string `json:"external_ref"`
	} `json:"customer"`
	Items []OrderItem `json:"items"`
}

type MappedRequest struct {
	Endpoint string
	Payload  interface{}
}

type Mapper interface {
	Map(order Order) (MappedRequest, error)
}

var registry = map[string]Mapper{}

// Register is called by each tenant file's init() function.
func Register(tenantID string, m Mapper) {
	if _, exists := registry[tenantID]; exists {
		panic(fmt.Sprintf("duplicate tenant mapper registered: %s", tenantID))
	}
	registry[tenantID] = m
}

func Resolve(tenantID string) (Mapper, error) {
	m, ok := registry[tenantID]
	if !ok {
		return nil, fmt.Errorf("unsupported tenant: %s", tenantID)
	}
	return m, nil
}
