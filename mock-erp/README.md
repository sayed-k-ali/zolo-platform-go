# Mock ERP

A stand-in for the customer ERPs your worker sends orders to. You don't need to change it, but you may. If you do, say what you changed in `DECISIONS.md`.

It has no dependencies. Node 24 runs `server.ts` directly.

## Add it to your compose stack

Copy this directory into your repo (for example as `mock-erp/`) and add:

```yaml
services:
  mock-erp:
    build: ./mock-erp
    ports:
      - "8080:8080"   # optional: lets you drive the control API from your machine
```

The image has a `HEALTHCHECK`, so other services can wait for it with `depends_on: { mock-erp: { condition: service_healthy } }`.

To run it without Docker: `node server.ts` (needs Node ≥ 24.2). Set `PORT` to change the port (default `8080`).

## Order endpoints

| Tenant | Endpoint |
|---|---|
| `tenant_alpha` | `POST /api/v1/sap-adapter/orders` |
| `tenant_beta` | `POST /api/v2/odoo-adapter/sales-order` |

The mock accepts any JSON body. You design the payload shape from the mapping rules in the exercise README. The mock does not check the mapping.

**It does need the order id**, because that's how it detects duplicates. Send either:
- the header `X-Order-Id: <order_id>`, or
- a body field named `order_id`, `Order_ID`, or `client_order_ref`.

Without one, it returns `400 VALIDATION_ERROR` and doesn't record the request.

On success it returns `201`:

```json
{ "status": "CREATED", "order_id": "ord_998123", "erp_reference": "ERP-000001" }
```

## Control API

### `POST /_control/mode`

```json
{ "mode": "error_500", "for_seconds": 600, "probability": 1 }
```

| Field | Meaning |
|---|---|
| `mode` | One of the modes below. Required. |
| `for_seconds` | Optional. Revert to `ok` after this many seconds. Omit to keep the mode until you change it. |
| `probability` | Optional, `0`–`1`, default `1`. The chance that each request gets the failure mode; the rest succeed. Useful for flaky-ERP scenarios. |
| `delay_ms` | Optional, for `slow` only. Default `30000`. |

| Mode | Behaviour | Should your worker retry? |
|---|---|---|
| `ok` | `201 CREATED` | — |
| `error_500` | `500 INTERNAL_ERROR` | Yes |
| `refuse` | Drops the TCP connection with no response (your client sees `ECONNRESET` / socket hang up) | Yes |
| `validation_400` | `400 VALIDATION_ERROR` | No |
| `slow` | Books the order **immediately**, then waits `delay_ms` before responding | See below |

**About `slow`:** the ERP books the order as soon as it arrives. If your client times out and retries, the ERP now has the order twice, and `/_control/received` will show it. A timeout does not mean the request failed. How you handle this is a design decision worth writing about.

`GET /_control/mode` returns the current mode.

### `GET /_control/received`

Every order request the mock has received, including failed attempts. Add `?order_id=ord_123` to filter.

```json
{
  "total_requests": 3,
  "accepted_orders": 1,
  "duplicates": [],
  "orders": [{ "order_id": "ord_123", "accepted_count": 1 }],
  "requests": [{ "seq": 1, "tenant": "tenant_alpha", "order_id": "ord_123", "outcome": "error_500", "...": "..." }]
}
```

- `orders` counts only **accepted** requests (`ok` and `slow`). Failed attempts don't count as bookings.
- `duplicates` lists every order accepted more than once. **In a correct system it is always empty.** Assert on it in your tests.
- `requests` includes the headers and body of every request, so you can check your tenant mapping too.

### `POST /_control/reset`

Clears recorded requests and returns to `ok` mode. State is in memory, so restarting the container also resets it.

## Logs

One JSON line per event on stdout. Accepted duplicates are logged with `"msg": "order accepted (DUPLICATE)"`.

## Tests

`node --test server.test.ts`
