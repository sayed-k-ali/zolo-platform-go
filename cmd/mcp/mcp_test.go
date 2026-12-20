package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestHandleRPC_Notifications(t *testing.T) {
	ctx := context.Background()

	// Notification without ID should return nil (no response)
	req1 := jsonRPCRequest{
		JSONRPC: "2.0",
		Method:  "notifications/initialized",
	}
	resp1 := handleRPC(ctx, nil, req1)
	if resp1 != nil {
		t.Fatalf("expected nil response for notification, got %+v", resp1)
	}

	// Notification with method prefix notifications/ even if ID provided (unlikely) should return nil
	req2 := jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "notifications/initialized",
	}
	resp2 := handleRPC(ctx, nil, req2)
	if resp2 != nil {
		t.Fatalf("expected nil response for notifications/ prefix, got %+v", resp2)
	}
}

func TestHandleRPC_Ping(t *testing.T) {
	ctx := context.Background()
	req := jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      42,
		Method:  "ping",
	}
	resp := handleRPC(ctx, nil, req)
	if resp == nil {
		t.Fatal("expected non-nil response for ping")
	}
	if resp.Error != nil {
		t.Fatalf("unexpected error: %+v", resp.Error)
	}
	if resp.ID != 42 {
		t.Fatalf("expected id 42, got %v", resp.ID)
	}
}

func TestHandleRPC_Initialize(t *testing.T) {
	ctx := context.Background()
	req := jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      "init-1",
		Method:  "initialize",
	}
	resp := handleRPC(ctx, nil, req)
	if resp == nil {
		t.Fatal("expected non-nil response for initialize")
	}
	resMap, ok := resp.Result.(map[string]interface{})
	if !ok {
		t.Fatalf("expected map result, got %T", resp.Result)
	}
	if resMap["protocolVersion"] != "2024-11-05" {
		t.Fatalf("unexpected protocol version: %v", resMap["protocolVersion"])
	}
}

func TestHandleRPC_ToolsList(t *testing.T) {
	ctx := context.Background()
	req := jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      "tools-1",
		Method:  "tools/list",
	}
	resp := handleRPC(ctx, nil, req)
	if resp == nil {
		t.Fatal("expected non-nil response for tools/list")
	}
	out, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "queue_stats") {
		t.Fatalf("expected queue_stats in tools/list output, got %s", string(out))
	}
}
