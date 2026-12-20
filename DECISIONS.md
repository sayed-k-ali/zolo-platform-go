# Architectural Decisions

This document summarizes the core technical decisions, trade-offs, and operational design choices for the ZOLO order-sync platform.

---

## 1. Durable Queue on PostgreSQL (`FOR UPDATE SKIP LOCKED`)
- **Decision:** Use PostgreSQL (`sync_jobs` table) as the queue backend instead of an external broker (SQS, RabbitMQ, Redis).
- **Rationale:** 
  - Zero operational overhead locally and in staging; transactional consistency between order data and queue state.
  - Safe multi-worker concurrency using `SELECT ... FOR UPDATE SKIP LOCKED` combined with a `locked_until` lease column (30-second visibility timeout). If a worker crashes mid-flight, the lock expires and another worker reclaims the job without duplicate processing.
  - Strict uniqueness enforced via `UNIQUE (order_id)`.
- **Scaling Limit:** RDBMS polling introduces write amplification at extreme throughput. If sustained throughput exceeds ~5,000 jobs/sec, we would migrate queue mechanics to SQS FIFO while keeping Postgres for final state storage.

## 2. Idempotency & Duplicate Prevention
- **API Level:** `POST /orders/:id/sync` executes an atomic `INSERT INTO sync_jobs ... ON CONFLICT (order_id) DO NOTHING RETURNING ...`. Duplicate submissions return `202 Accepted` with the existing job state immediately.
- **Downstream ERP Level:** Outgoing ERP requests include the `X-Order-Id` header so downstream adapters deduplicate retries if a network timeout occurs after the ERP accepted the order.

## 3. Resilient Timeouts & Crash Safety
- **Context Isolation:** The worker uses decoupled contexts:
  - ERP HTTP requests run with a 10-second timeout.
  - Database status updates (`CompleteJob` / `FailJob`) execute in a dedicated, short 3-second context (`context.WithoutCancel`). Even if an ERP call times out or the process receives a termination signal, the database write always has sufficient deadline to record the final state.

## 4. Retries, Backoff, and Dead-Letter Queue
- **Transient Failures (HTTP 5xx, timeouts, connection drops):** Retried up to 5 times using bounded exponential backoff with full jitter ($base \times 2^{attempt} + jitter$, capped at 30s).
- **Permanent Failures (HTTP 4xx validation errors, corrupt JSON):** Fail fast directly to `DEAD_LETTER` without wasting retry budget.
- **Graceful Drain:** On `SIGTERM`, workers stop claiming new rows and allow in-flight requests up to 15 seconds to complete cleanly.

## 5. Adding a Third Tenant
- Tenant mappings are decoupled from the worker dispatch loop using a registry pattern (`internal/tenant/registry.go`).
- Adding a third tenant requires adding a single mapper file implementing the `TenantMapper` interface and registering its identifier. No changes to API routes, worker polling loops, or database schemas are needed.

## 6. Infrastructure as Code (OpenTofu) & Least Privilege
- **Modular ECS Design:** A single reusable module (`modules/ecs-service/`) provisions both API and worker tasks.
- **Security Boundaries:**
  - API task role has minimal permissions to read/write Postgres and push CloudWatch metrics.
  - Worker task role runs in a private security group with **zero ingress rules** (inaccessible from the ALB) and egress restricted to RDS and external ERP ports.
  - Task execution roles scope secret access by prefix in AWS SSM Parameter Store.

## 7. Health (`/healthz`) vs. Readiness (`/readyz`)
- **`/healthz` (Liveness):** Returns `200 OK` instantly if the HTTP server process is running. Used by ECS container health checks to prevent restart loops during transient database saturation.
- **`/readyz` (Readiness):** Pings Postgres and verifies connection pool availability (`stats.InUse < stats.MaxOpenConnections`). Used by ALB target group health checks to stop routing traffic if an instance loses DB connectivity.

## 8. Online Migration Under Load (Part 3b)
We applied two schema changes (`erp_reference NOT NULL` and index on `(tenant_id, status)`) without taking blocking table locks:
1. **Connection-Level `lock_timeout`:** Configured as `lock_timeout=2s` in `Makefile` and migration connection strings. If a lock cannot be acquired within 2 seconds, the migration fails fast rather than queueing up behind active worker queries.
2. **Adding `erp_reference NOT NULL` Safely:**
   - Add column as nullable (`ALTER TABLE sync_jobs ADD COLUMN erp_reference TEXT;` — catalog update, $<10$ms).
   - Set column default (`DEFAULT 'PROCESSED'`).
   - Backfill existing rows via standard row-level updates.
   - Add check constraint as non-validating (`CHECK (erp_reference IS NOT NULL) NOT VALID` — $<10$ms).
   - Validate constraint asynchronously (`VALIDATE CONSTRAINT` — takes `SHARE UPDATE EXCLUSIVE`, allowing concurrent reads and writes).
   - Convert to formal `NOT NULL` instantly in Postgres 12+.
3. **Index Creation:** Executed via `CREATE INDEX CONCURRENTLY` in a standalone non-transactional migration file (`000002_create_idx_tenant_status.up.sql`), taking only `SHARE UPDATE EXCLUSIVE` so worker claim queries continue uninterrupted.
4. **Load Testing Tooling:** We provide **`scripts/zolomart.jmx`** (an Apache JMeter test plan configured with concurrent threads and randomized tenant payloads) to simulate large datasets and verify zero-downtime performance under heavy concurrent worker claiming.

## 9. Postgres EXPLAIN Analysis & Autovacuum Notes (Part 3c)

### Claim Query Execution Plan (100k Rows, Mostly Finished)
```text
Update on sync_jobs j  (cost=3048.64..3056.69 rows=1) (actual time=66.813..66.822 rows=1 loops=1)
  CTE next_job
    -> Limit  (cost=3048.21..3048.22 rows=1) (actual time=66.467..66.470 rows=1 loops=1)
         -> LockRows  (cost=3048.21..3048.69 rows=39) (actual time=66.465..66.467 rows=1 loops=1)
              -> Sort  (cost=3048.21..3048.30 rows=39) (Sort Key: sync_jobs.created_at)
                   -> Bitmap Heap Scan on sync_jobs  (cost=2209.72..3048.01 rows=39)
                        Recheck Cond: ((status = ANY ('{PENDING,FAILED,PROCESSING}')))
                        Filter: ((attempts < max_attempts) AND next_run_at <= now())
```
- **Why the index fits:** The partial index filters out ~99% of historical finished rows (`SUCCEEDED`/`DEAD_LETTER`). The query only evaluates active candidate rows, avoiding a full table scan.
- **UUID vs. Auto-Incrementing BIGINT:** While UUIDv4 was selected for distributed generation without central sequence coordination, using monotonic `BIGINT` IDs (or UUIDv7) would eliminate the `Sort` node entirely by allowing natural FIFO `ORDER BY id ASC`.

### Bloat and Autovacuum Tuning
Updating job statuses generates 2–3 dead tuples per order. Under default settings (`autovacuum_vacuum_scale_factor = 0.2`), autovacuum would not trigger until 20,000 dead rows accumulate on a 100k-row table.
- **Tuned Table Parameters:**
  ```sql
  ALTER TABLE sync_jobs SET (
      autovacuum_vacuum_scale_factor = 0.01,
      autovacuum_vacuum_threshold = 500,
      autovacuum_vacuum_cost_limit = 2000
  );
  ```
- **At 100× Scale:** We would implement date-based range partitioning (e.g. daily partitions) so finished jobs can be archived instantly via `DROP TABLE` without generating vacuum churn.

## 10. CI/CD Pipeline & Rollback Strategy (Part 3d)
- **Pipeline Performance:** The complete GitHub Actions pipeline runs in under 2 minutes. We build and vulnerability-scan the container image **once** tagged by Git commit SHA, and promote that identical immutable image digest across staging and production environments.
- **Manual Approval Gate in GitHub Actions:** GitHub Free personal accounts only support Environment Deployment Protection Rules ("Required reviewers" manual approval) on **Public** repositories; private repos require GitHub Pro/Enterprise licensing. To satisfy the prompt's requirement for a real manual approval promotion gate, the repository was switched to public so production deployments pause until reviewed and approved in the GitHub UI.
- **Testing Scope & Theoretical Rollback:** We deliberately did not automate live database migrations or destructive rollback drills inside the CI/CD runner itself. Migrations are executed operationally via `make migrate-under-load` (with connection-level `lock_timeout=2s` and load tested via `scripts/zolomart.jmx`). Therefore, the rollback strategy is analyzed and defined theoretically:
  - **What You Can Roll Back:** Stateless application containers (reverting the ECS task definition to the previous immutable image digest in `<60s`).
  - **What You Cannot Roll Back:** Mutated or deleted data (requires PITR restore) and downstream ERP bookings already acknowledged by external systems.
  - **Why Additive Migrations Make Rollbacks Safe:** Because migrations are strictly non-breaking (adding nullable columns with defaults, backfilling without table locks, creating indexes concurrently), and application queries strictly project column names (`SELECT id, order_id...` rather than `SELECT *`), rolling back code to the previous container image requires **zero database rollback**. The previous application binary continues running smoothly against the migrated schema.

## 11. Service Level Objective (SLO) & Alerting (Part 3e)
- **Chosen SLO:** **99.5% of valid orders synchronize to the downstream ERP within 60 seconds over a rolling 30-day window.**
- **Alerting as Code (`infrastructure/monitoring/alerts.yml`):**
  - Uses multi-window multi-burn-rate alerting (Google SRE standard) rather than noisy static thresholds.
  - **Critical Page:** 14.4× burn rate (burns 2% of budget in 1 hour) over 1h/5m windows.
  - **Warning Ticket:** 6× burn rate (burns 5% of budget in 6 hours) over 6h/30m windows.
  - **Queue Stalled Alert:** `zolo_oldest_pending_job_age_seconds > 60` for 2 minutes.
  - All alerts link directly to diagnostic steps in `RUNBOOK.md`.

## 12. Ops CLI & AI MCP Integration (Part 3g)
- Built into the same single binary under `-mode=ops` and `-mode=mcp`.
- **Replay Guardrails:** Replaying dead-lettered orders defaults to a dry-run preview. State mutation in the DB requires an explicit `--confirm` flag.
- **AI Agent MCP Isolation:** The stdio MCP server exposes read-only inspection tools (`queue_stats`, `inspect_order`) and a `propose_replay` proposal tool. The MCP tool enforces policy boundaries: agents can simulate a replay proposal, but human operators must execute the confirmed command.

## 13. AWS Infrastructure Cost & Right-Sizing
- **Estimated Baseline AWS Cost:** ~$60–$80/month
  - ECS Fargate (2 API tasks, 2 Worker tasks at 0.25 vCPU / 0.5 GB RAM): ~$35/month
  - RDS Postgres (`db.t4g.micro`, Multi-AZ): ~$25/month
  - Application Load Balancer: ~$16/month
- **Right-Sizing Strategy:** Workers spend most of their cycle waiting on network I/O from downstream ERPs. We can comfortably run workers on minimal CPU allocations (256 CPU units) while keeping concurrency high.

## 14. Secret Rotation Without Redeployment
- Application containers fetch database credentials and API secrets from AWS Systems Manager (SSM) Parameter Store at startup.
- Rotating credentials does not require rebuilding or redeploying application code; triggering an ECS service update with `force-new-deployment` rotates tasks and loads the newly updated secrets cleanly.

## 15. What We Chose NOT to Do (And Why)
1. **No External Message Broker (SQS/RabbitMQ):** Postgres `SKIP LOCKED` fully satisfies the durability and concurrency requirements for this workload without introducing an extra managed dependency.
2. **No Custom Bash Load Script for Migrations:** We provide a standard **JMeter test plan (`scripts/zolomart.jmx`)** for realistic, parameterized load testing under concurrency rather than maintaining bespoke bash loops.
3. **No In-Memory Secret Hot-Reloading:** Restarting stateless ECS tasks via rolling deployments is far simpler and less error-prone than managing dynamic DB connection pool re-initialization in application code.
4. **No Automated Migration/Rollback Pipeline in CI:** Online schema migrations are high-stakes operational events executed independently of code deployment pipelines. We chose not to automate database rollback scripts in CI, relying instead on backward-compatible, additive-only DDL that allows the previous application version to run safely without rolling back the database.
