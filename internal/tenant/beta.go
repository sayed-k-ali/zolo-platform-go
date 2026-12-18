package tenant

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
)

func init() {
	Register("tenant_beta", &betaMapper{})
}

type betaMapper struct{}

var custRefRegex = regexp.MustCompile(`^CUST-(\d+)$`)

type odooOrderPayload struct {
	PartnerID int            `json:"partner_id"`
	Currency  string         `json:"currency"`
	TotalSST  int64          `json:"total_with_sst_cents"`
	Lines     []odooLineItem `json:"lines"`
}

type odooLineItem struct {
	SKU           string `json:"sku"`
	Qty           int    `json:"qty"`
	SubtotalCents int64  `json:"subtotal_cents"`
}

func (m *betaMapper) Map(order Order) (MappedRequest, error) {
	matches := custRefRegex.FindStringSubmatch(order.Customer.ExternalRef)
	if len(matches) != 2 {
		return MappedRequest{}, fmt.Errorf("invalid external_ref format for tenant_beta: %q", order.Customer.ExternalRef)
	}

	partnerID, err := strconv.Atoi(matches[1])
	if err != nil {
		return MappedRequest{}, errors.New("partner_id overflow")
	}

	var headerExclCents int64
	lines := make([]odooLineItem, 0, len(order.Items))
	for _, item := range order.Items {
		lineCents := calculateLineCents(item.UnitPrice, item.Qty, item.DiscountPercent)
		headerExclCents += lineCents
		lines = append(lines, odooLineItem{
			SKU:           item.SKU,
			Qty:           item.Qty,
			SubtotalCents: lineCents,
		})
	}

	// Static 8% SST applied to header total; line items stay tax-exclusive
	totalWithSST := int64(math.Round(float64(headerExclCents) * 1.08))

	return MappedRequest{
		Endpoint: "/api/v2/odoo-adapter/sales-order",
		Payload: odooOrderPayload{
			PartnerID: partnerID,
			Currency:  order.Currency,
			TotalSST:  totalWithSST,
			Lines:     lines,
		},
	}, nil
}
