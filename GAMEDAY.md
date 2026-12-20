# Game Day Blameless Postmortem

**Date**: December 20, 2026  
**Simulation**: Pipeline Chaos Drill (`make chaos`)  
**Components**: `zolo-worker`, `zolo-api`, `mock-erp`, PostgreSQL  
**Outcome**: Zero lost orders, zero duplicate ERP bookings (`duplicates: []`). Pipeline self-healed once upstream ERP recovered.

---

## What Happened

We ran a chaos test under an active stream of 30 concurrent orders:
1. Put Mock ERP into HTTP 500 error mode for 10 seconds.
2. Killed worker replica 1 mid-dispatch (`kill -9`).
3. Triggered a rolling restart of worker containers.

The queue absorbed the failure cleanly:
- HTTP 500s were caught as transient errors and rescheduled with exponential backoff.
- The killed worker's in-flight job was protected by PostgreSQL visibility locks (`locked_until`). Once the 30-second lease expired, the surviving worker safely reclaimed the job via `FOR UPDATE SKIP LOCKED`.
- Final state: All 30 orders succeeded in the ERP with zero duplicates reported by Mock ERP's `/_control/received`.

---

## Timeline

| Time (UTC) | Event | Observability & System Response |
|---|---|---|
| **09:50:37** | 30 orders dispatched via `POST /orders/:id/sync`. | `zolo_jobs_enqueued_total` +30. API returned 202 Accepted. |
| **09:50:38** | Injected ERP 500 mode for 10s. | `zolo_jobs_failed_total` increased. Jobs scheduled for backoff. |
| **09:50:40** | `kill -9` on worker 1 mid-dispatch. | Worker died instantly. In-flight job remained in `PROCESSING` (`locked_until = NOW() + 30s`). |
| **09:50:43** | Rolling restart of workers. | Worker 2 continued polling without interruption. |
| **09:50:48** | Mock ERP recovered to OK mode. | Retries started succeeding; `zolo_jobs_dispatched_total` rose. |
| **09:50:50** | 30s visibility lock expired on orphaned job. | Worker 2 claimed and completed the orphaned job. |
| **09:51:00** | Queue cleared to 0. | Mock ERP verified 30 accepted orders, 0 duplicates. |

---

## Metrics & Alert Evaluation

- **Metrics Observed:**
  - `zolo_queue_depth` rose to 30 during the ERP outage and drained back to 0 within 23 seconds of ERP recovery.
  - `zolo_oldest_pending_job_age_seconds` peaked at ~23s while waiting for backoff timers and the visibility lease.
- **Alert Behavior:**
  - The multi-window burn rate alert entered `PENDING` state but did not page on-call because the outage recovered in under 2 minutes. This is the desired behavior to prevent alert fatigue on self-healing transient spikes.

---

## What We Learned & What We'd Improve Next

1. **Visibility Timeout vs. Crash Recovery Latency:**  
   The 30-second `locked_until` lease ensures safety against dual execution, but causes a ~30s delay before an orphaned job is reclaimed after a hard crash.  
   *Next step:* Implement heartbeat renewals (`UPDATE sync_jobs SET locked_until = NOW() + INTERVAL '10s'`) during long-running tasks, allowing the base lease to be reduced to 10 seconds.
2. **Idempotency Collisions in Test Scripts:**  
   Early test runs reused static order IDs, which the database correctly deduplicated (`ON CONFLICT DO NOTHING`). Updating the script to use dynamic run IDs ensured every chaos run tests fresh queue lifecycles.
