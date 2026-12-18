import { test, before, after, beforeEach } from "node:test";
import assert from "node:assert/strict";
import type { AddressInfo } from "node:net";
import { createMockErp } from "./server.ts";

const server = createMockErp();
let base = "";

before(async () => {
  await new Promise<void>((r) => server.listen(0, r));
  base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
});
after(() => {
  server.closeAllConnections();
  server.close();
});
beforeEach(async () => {
  await fetch(`${base}/_control/reset`, { method: "POST" });
});

const post = (path: string, body: unknown, headers: Record<string, string> = {}) =>
  fetch(`${base}${path}`, {
    method: "POST",
    headers: { "content-type": "application/json", ...headers },
    body: JSON.stringify(body),
  });
const setMode = (body: unknown) => post("/_control/mode", body);
const received = async () => (await fetch(`${base}/_control/received`)).json();

const ALPHA = "/api/v1/sap-adapter/orders";
const BETA = "/api/v2/odoo-adapter/sales-order";

test("ok mode accepts and returns an erp_reference", async () => {
  const res = await post(ALPHA, { order_id: "ord_1" });
  assert.equal(res.status, 201);
  const body = await res.json();
  assert.equal(body.order_id, "ord_1");
  assert.match(body.erp_reference, /^ERP-\d{6}$/);
});

test("order id can come from the X-Order-Id header", async () => {
  const res = await post(BETA, { anything: true }, { "x-order-id": "ord_h" });
  assert.equal(res.status, 201);
  const r = await received();
  assert.equal(r.requests[0].tenant, "tenant_beta");
  assert.equal(r.requests[0].order_id, "ord_h");
});

test("missing order id is a real 400 and is not recorded", async () => {
  const res = await post(ALPHA, { foo: 1 });
  assert.equal(res.status, 400);
  assert.equal((await received()).total_requests, 0);
});

test("duplicates are reported", async () => {
  await post(ALPHA, { order_id: "ord_d" });
  await post(ALPHA, { order_id: "ord_d" });
  await post(ALPHA, { order_id: "ord_x" });
  const r = await received();
  assert.deepEqual(r.duplicates, [{ order_id: "ord_d", accepted_count: 2 }]);
  assert.equal(r.accepted_orders, 2);
});

test("failed attempts do not count as accepted", async () => {
  await setMode({ mode: "error_500" });
  assert.equal((await post(ALPHA, { order_id: "ord_r" })).status, 500);
  await setMode({ mode: "ok" });
  assert.equal((await post(ALPHA, { order_id: "ord_r" })).status, 201);
  const r = await received();
  assert.equal(r.total_requests, 2);
  assert.deepEqual(r.duplicates, []);
});

test("validation_400 mode", async () => {
  await setMode({ mode: "validation_400" });
  const res = await post(ALPHA, { order_id: "ord_v" });
  assert.equal(res.status, 400);
  assert.equal((await res.json()).error, "VALIDATION_ERROR");
});

test("refuse mode drops the connection", async () => {
  await setMode({ mode: "refuse" });
  await assert.rejects(post(ALPHA, { order_id: "ord_c" }));
  assert.equal((await received()).requests[0].outcome, "connection_reset");
});

test("slow mode books the order even if the caller times out", async () => {
  await setMode({ mode: "slow", delay_ms: 500 });
  await assert.rejects(
    fetch(`${base}${ALPHA}`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ order_id: "ord_s" }),
      signal: AbortSignal.timeout(100),
    }),
  );
  const r = await received();
  assert.deepEqual(r.orders, [{ order_id: "ord_s", accepted_count: 1 }]);
});

test("for_seconds reverts to ok", async () => {
  await setMode({ mode: "error_500", for_seconds: 0.2 });
  assert.equal((await post(ALPHA, { order_id: "ord_t" })).status, 500);
  await new Promise((r) => setTimeout(r, 250));
  assert.equal((await post(ALPHA, { order_id: "ord_t" })).status, 201);
});

test("bad control input is rejected", async () => {
  assert.equal((await setMode({ mode: "nope" })).status, 400);
  assert.equal((await setMode({ mode: "error_500", probability: 2 })).status, 400);
});
