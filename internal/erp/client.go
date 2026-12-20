package erp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

// ErrPermanent marks non-retryable errors (e.g., 4xx validation rejections)
// that the worker should send straight to DEAD_LETTER without retrying.
var ErrPermanent = errors.New("permanent ERP error")

type Client struct {
	baseURL    string
	httpClient *http.Client
}

func NewClient(baseURL string) *Client {
	return &Client{
		baseURL: baseURL,
		httpClient: &http.Client{
			Timeout: 5 * time.Second,
		},
	}
}

func (c *Client) PostOrder(ctx context.Context, orderID, endpoint string, payload any) error {
	httpCtx, httpSpan := otel.Tracer("zolo-worker").Start(ctx, "erp.post_order")
	defer httpSpan.End()

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("%w: marshal payload: %v", ErrPermanent, err)
	}

	url := c.baseURL + endpoint
	req, err := http.NewRequestWithContext(httpCtx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: build request: %v", ErrPermanent, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Order-Id", orderID)

	otel.GetTextMapPropagator().Inject(httpCtx, propagation.HeaderCarrier(req.Header))

	resp, err := c.httpClient.Do(req)
	if err != nil {
		// Timeout or connection error -> transient (retryable)
		return fmt.Errorf("ERP request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
		var erpErr struct {
			Message string `json:"message"`
			Error   string `json:"error"`
		}
		if err := json.Unmarshal(respBody, &erpErr); err == nil {
			if erpErr.Message != "" {
				return fmt.Errorf("%w: %s", ErrPermanent, erpErr.Message)
			}
			if erpErr.Error != "" {
				return fmt.Errorf("%w: %s", ErrPermanent, erpErr.Error)
			}
		}
		return fmt.Errorf("%w: ERP returned %d: %s", ErrPermanent, resp.StatusCode, string(respBody))
	}

	// 5xx or 429 Too Many Requests -> transient (retryable)
	return fmt.Errorf("ERP returned %d: %s", resp.StatusCode, string(respBody))
}
