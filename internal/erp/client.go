package erp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"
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
	slog.InfoContext(ctx, "hitting endpoint", "endpoint", endpoint)
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("%w: marshal payload: %v", ErrPermanent, err)
	}

	url := c.baseURL + endpoint
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: build request: %v", ErrPermanent, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Order-Id", orderID)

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
		return fmt.Errorf("%w: ERP returned %d: %s", ErrPermanent, resp.StatusCode, string(respBody))
	}

	// 5xx or 429 Too Many Requests -> transient (retryable)
	return fmt.Errorf("ERP returned %d: %s", resp.StatusCode, string(respBody))
}
