# AI Usage Summary

During this exercise, I used AI as an interactive engineering pair-programmer. It helped accelerate development across the codebase while requiring careful scrutiny on concurrency invariants, database locking, and edge-case handling.

---

## What I Used It For

1. **Scaffolding & Boilerplate:** Rapidly setting up project structure, Gin HTTP routing, Docker multi-stage configuration, and OpenTelemetry SDK initialization.
2. **Writing Concurrency Tests:** Drafting unit and integration test suites, including mocking the ERP HTTP responses and simulating subprocess crashes.
3. **Infrastructure as Code (OpenTofu):** Writing the reusable ECS Fargate HCL module and structuring OpenTofu tests using `mock_provider` blocks.

---

## Where It Helped Most

- **Time-to-First-Working-Prototype:** Generating repetitive Go structs, JSON tags, and SQL table schemas took minutes instead of hours.
- **OpenTofu Test Syntax:** OpenTofu's native `tofu test` command with mock providers has updated syntax compared to older Terraform patterns; the AI quickly produced the mock provider syntax for AWS resources.
- **Code Refactoring:** When transitioning database queries from the operational service into the clean repository layer, AI helped quickly refactor signatures across mock implementations in unit test suites.

---

## Where It Was Wrong (And How I Caught It)

1. **Floating-Point Arithmetic Drift on Line Item Cents:**
   - *The AI's Mistake:* In the `tenant_alpha` mapper, the initial code computed line totals using raw float multiplication: `int64(item.UnitPrice * (1.0 - discount/100.0) * float64(item.Qty) * 100)`.
   - *How I Caught It:* Testing the example from the specification (`18.50 × 0.90 × 10 = 166.50 → 16650 cents`) yielded `16649` cents due to IEEE-754 floating-point precision loss.
   - *The Fix:* Implemented `math.Round` before integer casting to guarantee exact financial cent conversions without drift.

2. **`CREATE INDEX CONCURRENTLY` Inside a Transaction Block:**
   - *The AI's Mistake:* When drafting the migration files, the AI placed the concurrent index creation statement inside the same transaction block as the `NOT NULL` column additions.
   - *How I Caught It:* Running `make migrate-under-load` immediately failed in PostgreSQL with:  
     `ERROR: CREATE INDEX CONCURRENTLY cannot run inside a transaction block`.
   - *The Fix:* Separated the migration into two distinct migration steps: Step 1 (`000001_add_erp_reference.up.sql`) handles table constraints, while Step 2 (`000002_create_idx_tenant_status.up.sql`) executes `CREATE INDEX CONCURRENTLY` as a standalone non-transactional statement.

3. **Replay Logic Creating Duplicate ERP Orders:**
   - *The AI's Mistake:* The initial draft of `ops replay` simply executed an unconditional `UPDATE sync_jobs SET status = 'PENDING', attempts = 0`.
   - *How I Caught It:* I realized that if a job failed due to an HTTP client timeout *after* the ERP had already accepted the order, blindly resetting status to `PENDING` would cause the worker to dispatch the order a second time, resulting in duplicate bookings in the ERP.
   - *The Fix:* Relied on downstream `X-Order-Id` idempotency headers and enforced human-in-the-loop operational guardrails (dry-run preview by default requiring explicit `--confirm` to execute).
