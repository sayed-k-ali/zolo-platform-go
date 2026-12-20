package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"zolo-platform-go/internal/components"
	"zolo-platform-go/internal/config"
	"zolo-platform-go/internal/db"
	opsService "zolo-platform-go/internal/ops"
)

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      interface{}     `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      interface{} `json:"id,omitempty"`
	Result  interface{} `json:"result,omitempty"`
	Error   interface{} `json:"error,omitempty"`
}

func Start() (func(), <-chan struct{}) {
	cfg := config.Get().Database
	fmt.Fprintf(os.Stderr, "[MCP Server] Connecting to Postgres at %s:%d (user: %s, db: %s)\n",
		cfg.Host, cfg.Port, cfg.User, cfg.Name)

	dbConn := components.LoadDatabase(config.Get())
	repo := db.NewRepository(dbConn)
	service := opsService.NewService(repo)
	ctx, cancel := context.WithCancel(context.Background())

	go func() {
		reader := bufio.NewReader(os.Stdin)
		for {
			line, err := reader.ReadBytes('\n')
			if len(line) > 0 {
				var req jsonRPCRequest
				if parseErr := json.Unmarshal(line, &req); parseErr == nil {
					if req.Method == "exit" {
						cancel()
						return
					}

					resp := handleRPC(ctx, service, req)
					if resp != nil {
						outBytes, _ := json.Marshal(resp)
						fmt.Println(string(outBytes))
					}
				}
			}

			if err != nil {
				if err != io.EOF {
					fmt.Fprintf(os.Stderr, "[MCP Server] Read error: %v\n", err)
				}
				cancel()
				return
			}
		}
	}()

	var stopOnce sync.Once
	stopFunc := func() {
		stopOnce.Do(func() {
			cancel()
			if dbConn != nil {
				_ = dbConn.Close()
			}
			fmt.Fprintln(os.Stderr, "[MCP Server] Gracefully shut down DB connection.")
		})
	}

	return stopFunc, ctx.Done()
}

func handleRPC(ctx context.Context, service *opsService.Service, req jsonRPCRequest) *jsonRPCResponse {
	// JSON-RPC notifications (requests without an ID or notifications/*) MUST NOT receive any response.
	if req.ID == nil || strings.HasPrefix(req.Method, "notifications/") {
		return nil
	}

	switch req.Method {
	case "ping":
		return &jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]interface{}{},
		}

	case "initialize":
		return &jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]interface{}{
				"protocolVersion": "2024-11-05",
				"serverInfo": map[string]string{
					"name":    "zolo-ops-mcp",
					"version": "1.0.0",
				},
				"capabilities": map[string]interface{}{
					"tools": map[string]bool{"listChanged": false},
				},
			},
		}

	case "shutdown":
		return &jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  nil,
		}

	case "tools/list":
		return &jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]interface{}{
				"tools": []map[string]interface{}{
					{
						"name":        "queue_stats",
						"description": "Read-only: Get queue metrics, backlog status breakdown, and age of oldest pending job.",
						"inputSchema": map[string]interface{}{
							"type":       "object",
							"properties": map[string]interface{}{},
						},
					},
					{
						"name":        "inspect_order",
						"description": "Read-only: Inspect job status, attempts, last error, and OpenTelemetry trace_id for an order.",
						"inputSchema": map[string]interface{}{
							"type": "object",
							"properties": map[string]interface{}{
								"order_id": map[string]string{"type": "string", "description": "Order ID to inspect"},
							},
							"required": []string{"order_id"},
						},
					},
					{
						"name":        "propose_replay",
						"description": "Read-only Proposal: Simulate a dry-run replay for a dead-lettered order. Returns preview. AI agents CANNOT execute live replays.",
						"inputSchema": map[string]interface{}{
							"type": "object",
							"properties": map[string]interface{}{
								"order_id": map[string]string{"type": "string", "description": "Dead-lettered order ID to propose replaying"},
							},
							"required": []string{"order_id"},
						},
					},
				},
			},
		}

	case "tools/call":
		var params struct {
			Name      string                 `json:"name"`
			Arguments map[string]interface{} `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return &jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   map[string]interface{}{"code": -32602, "message": "Invalid params"},
			}
		}

		switch params.Name {
		case "queue_stats":
			res, err := service.GetQueueStats(ctx)
			if err != nil {
				return errorResult(req.ID, err.Error())
			}
			return textResult(req.ID, res)

		case "inspect_order":
			orderID, _ := params.Arguments["order_id"].(string)
			if orderID == "" {
				return errorResult(req.ID, "order_id argument is required")
			}
			res, err := service.InspectOrder(ctx, orderID)
			if err != nil {
				return errorResult(req.ID, err.Error())
			}
			return textResult(req.ID, res)

		case "propose_replay":
			orderID, _ := params.Arguments["order_id"].(string)
			if orderID == "" {
				return errorResult(req.ID, "order_id argument is required")
			}
			res, err := service.ReplayOrder(ctx, orderID, false) // Always dryRun = false (confirm = false)
			if err != nil {
				return errorResult(req.ID, err.Error())
			}
			return textResult(req.ID, map[string]interface{}{
				"proposal":         res,
				"guardrail_notice": "AI Agent Warning: State mutation blocked by policy. A human operator must execute 'zoloapp replay " + orderID + " --confirm' to perform live replay.",
			})

		default:
			return &jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   map[string]interface{}{"code": -32601, "message": "Method or tool not found"},
			}
		}

	default:
		return &jsonRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   map[string]interface{}{"code": -32601, "message": "Method not found"},
		}
	}
}

func textResult(id interface{}, val interface{}) *jsonRPCResponse {
	jsonBytes, _ := json.MarshalIndent(val, "", "  ")
	return &jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: map[string]interface{}{
			"content": []map[string]string{
				{
					"type": "text",
					"text": string(jsonBytes),
				},
			},
		},
	}
}

func errorResult(id interface{}, msg string) *jsonRPCResponse {
	return &jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: map[string]interface{}{
			"isError": true,
			"content": []map[string]string{
				{
					"type": "text",
					"text": "Error: " + msg,
				},
			},
		},
	}
}
