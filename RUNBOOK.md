# On-Call Runbook: ZOLO Order Sync Pipeline

**Service**: `zolo-sync` (`api` / `worker`)  
**Alert Severity**: Critical (P1) for Stalled Queue / Warning (P2) for Elevated Error Burn Rate

---

## 1. Orders Piling Up in PENDING (Stalled Queue)

If `zolo_oldest_pending_job_age_seconds > 60s` or queue depth is continuously climbing:

### Step 1: Check High-Level Queue Metrics
```bash
# Via Prometheus metrics endpoint:
curl -s http://localhost:8081/metrics | grep zolo_

# Or using the compiled binary directly:
./zolo-platform-go queue-stats
```
Look for:
- `queue_depth`: How many jobs are waiting or processing.
- `oldest_pending_age_seconds`: Age of the oldest unprocessed job.
- `failed` vs `dead_letter`: Whether failures are retrying or permanently blocked.

### Step 2: Verify Worker Process & Container Health
Check if worker containers are alive and polling Postgres:
```bash
# Check Docker container status:
docker compose ps worker

# Inspect worker logs for database connection errors or panics:
docker compose logs --tail=50 worker
```

### Step 3: Check Upstream ERP Availability
Verify whether the downstream ERP adapter is responding:
```bash
# Test Mock ERP health endpoint:
curl -i http://localhost:8080/healthz

# Check if workers are encountering HTTP 5xx errors or timeouts:
docker compose logs worker | grep -E "transient ERP error|connection refused"
```

---

## 2. Investigating Specific Failed Orders

### Step 1: Inspect Job State via Ops CLI
Get full details (status, attempts, last error, and OpenTelemetry `trace_id`):
```bash
./zolo-platform-go inspect <order_id>
```

Example Output:
```json
{
  "job_id": "5ea5676d-ad74-4af4-8e8f-1072fcc4a48b",
  "order_id": "ord_2099",
  "tenant_id": "tenant_alpha",
  "status": "DEAD_LETTER",
  "attempts": 5,
  "last_error": "ERP returned 500: simulated ERP failure",
  "trace_id": "2ec45fe705ccda5174b91882efb04e64"
}
```

### Step 2: Trace the Request in Jaeger
Open Jaeger UI at `http://localhost:16686` and paste the `trace_id` from the inspection output.
- Follow the lifecycle: `POST /orders/:id/sync` $\to$ Postgres enqueue $\to$ Worker claim attempts $\to$ Downstream HTTP calls.
- Inspect HTTP status codes and error payloads returned by the ERP adapter.

---

## 3. Replaying Dead-Lettered Orders (With Guardrails)

### Step 1: Safe Dry-Run Preview (Default)
By default, the `replay` command performs a preview without modifying the database:
```bash
./zolo-platform-go replay <order_id>
```
*Returns confirmation of eligibility and previews state transition (`DEAD_LETTER` $\to$ `PENDING`, `attempts` $\to$ 0).*

### Step 2: Confirmed Live Execution
Once the root cause (e.g. ERP outage or bad mapping) has been resolved, execute replay with `--confirm`:
```bash
./zolo-platform-go replay <order_id> --confirm
```

*Note on Idempotency:* Every worker dispatch passes the `X-Order-Id` header to the ERP. If the order was already recorded by the ERP before a timeout, the ERP will acknowledge the existing booking rather than creating a duplicate.

---

## 4. AI Agent Triage via MCP

For AI agents triaging incidents via MCP:
- The MCP server runs over standard I/O:
  ```bash
  go run . -mode=mcp
  # or using the compiled binary:
  ./zolo-platform-go -mode=mcp
  ```
- **Policy Isolation:** AI agents are restricted to read-only inspection tools (`queue_stats`, `inspect_order`) and dry-run proposals (`propose_replay`). State mutation requires a human operator to run the CLI with `--confirm`.
