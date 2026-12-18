// Mock ERP for the platform engineering exercise.
//
// Zero dependencies: runs directly on Node 24 (native TypeScript type stripping).
// State is in memory and is lost on restart. That is deliberate: restart it, or
// call POST /_control/reset, to start a test from a clean slate.

import { createServer, type IncomingMessage, type ServerResponse } from "node:http";

type Mode = "ok" | "error_500" | "refuse" | "validation_400" | "slow";
const MODES: readonly Mode[] = ["ok", "error_500", "refuse", "validation_400", "slow"];

const TENANT_ROUTES: Record<string, string> = {
  "/api/v1/sap-adapter/orders": "tenant_alpha",
  "/api/v2/odoo-adapter/sales-order": "tenant_beta",
};

interface ModeState {
  mode: Mode;
  delayMs: number; // used by "slow"
  probability: number; // 0..1, chance a request gets the failure mode instead of "ok"
  until: number | null; // epoch ms when we revert to "ok", null = until changed
}

interface ReceivedRequest {
  seq: number;
  received_at: string;
  tenant: string;
  path: string;
  order_id: string | null;
  mode_applied: Mode;
  outcome: "accepted" | "error_500" | "connection_reset" | "validation_400";
  erp_reference: string | null;
  headers: Record<string, string | string[] | undefined>;
  body: unknown;
}

const DEFAULT_SLOW_MS = 30_000;
const MAX_BODY_BYTES = 1_000_000;

let state: ModeState = { mode: "ok", delayMs: DEFAULT_SLOW_MS, probability: 1, until: null };
let received: ReceivedRequest[] = [];
let seq = 0;
let erpSeq = 0;

function log(fields: Record<string, unknown>): void {
  process.stdout.write(JSON.stringify({ ts: new Date().toISOString(), svc: "mock-erp", ...fields }) + "\n");
}

function currentMode(): ModeState {
  if (state.until !== null && Date.now() >= state.until) {
    log({ msg: "mode expired, reverting to ok", previous_mode: state.mode });
    state = { mode: "ok", delayMs: DEFAULT_SLOW_MS, probability: 1, until: null };
  }
  return state;
}

function sendJson(res: ServerResponse, status: number, body: unknown): void {
  const payload = JSON.stringify(body);
  res.writeHead(status, { "content-type": "application/json", "content-length": Buffer.byteLength(payload) });
  res.end(payload);
}

async function readJson(req: IncomingMessage): Promise<{ ok: true; value: unknown } | { ok: false; error: string }> {
  const chunks: Buffer[] = [];
  let size = 0;
  for await (const chunk of req) {
    size += (chunk as Buffer).length;
    if (size > MAX_BODY_BYTES) return { ok: false, error: "body too large" };
    chunks.push(chunk as Buffer);
  }
  const raw = Buffer.concat(chunks).toString("utf8");
  if (raw.trim() === "") return { ok: true, value: null };
  try {
    return { ok: true, value: JSON.parse(raw) };
  } catch {
    return { ok: false, error: "body is not valid JSON" };
  }
}

// The order id is how duplicates are detected. Candidates choose their own ERP
// payload shape, so we accept the id from a header or a few common body fields.
function extractOrderId(req: IncomingMessage, body: unknown): string | null {
  const header = req.headers["x-order-id"];
  if (typeof header === "string" && header !== "") return header;
  if (body && typeof body === "object") {
    const b = body as Record<string, unknown>;
    for (const key of ["order_id", "Order_ID", "client_order_ref"]) {
      if (typeof b[key] === "string" && b[key] !== "") return b[key] as string;
    }
  }
  return null;
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

async function handleOrder(req: IncomingMessage, res: ServerResponse, tenant: string, path: string): Promise<void> {
  const parsed = await readJson(req);
  if (!parsed.ok) {
    return sendJson(res, 400, { error: "VALIDATION_ERROR", message: parsed.error });
  }
  const orderId = extractOrderId(req, parsed.value);
  if (orderId === null) {
    // Real validation feedback, not a simulated failure. Not recorded.
    return sendJson(res, 400, {
      error: "VALIDATION_ERROR",
      message: "missing order id: send header X-Order-Id or body field order_id / Order_ID / client_order_ref",
    });
  }

  const m = currentMode();
  const failing = m.mode !== "ok" && Math.random() < m.probability;
  const applied: Mode = failing ? m.mode : "ok";

  const record: ReceivedRequest = {
    seq: ++seq,
    received_at: new Date().toISOString(),
    tenant,
    path,
    order_id: orderId,
    mode_applied: applied,
    outcome: "accepted",
    erp_reference: null,
    headers: req.headers,
    body: parsed.value,
  };

  switch (applied) {
    case "error_500":
      record.outcome = "error_500";
      received.push(record);
      log({ msg: "simulated 500", order_id: orderId, tenant });
      return sendJson(res, 500, { error: "INTERNAL_ERROR", message: "simulated ERP failure" });

    case "refuse":
      // Drop the TCP connection without a response. Clients see ECONNRESET /
      // "socket hang up", which they should treat like connection refused.
      record.outcome = "connection_reset";
      received.push(record);
      log({ msg: "simulated connection drop", order_id: orderId, tenant });
      req.socket.destroy();
      return;

    case "validation_400":
      record.outcome = "validation_400";
      received.push(record);
      log({ msg: "simulated 400", order_id: orderId, tenant });
      return sendJson(res, 400, { error: "VALIDATION_ERROR", message: "simulated ERP validation failure" });

    case "slow":
    case "ok": {
      // The order is booked as soon as it arrives, even in "slow" mode. If the
      // caller times out and retries, the ERP has the order twice. That is the
      // point: a timeout does not mean the request failed.
      record.erp_reference = `ERP-${String(++erpSeq).padStart(6, "0")}`;
      received.push(record);
      const dupCount = received.filter((r) => r.order_id === orderId && r.outcome === "accepted").length;
      log({
        msg: dupCount > 1 ? "order accepted (DUPLICATE)" : "order accepted",
        order_id: orderId,
        tenant,
        erp_reference: record.erp_reference,
        accepted_count: dupCount,
        delay_ms: applied === "slow" ? m.delayMs : 0,
      });
      if (applied === "slow") await sleep(m.delayMs);
      if (res.destroyed) return; // caller gave up; order is still booked
      return sendJson(res, 201, { status: "CREATED", order_id: orderId, erp_reference: record.erp_reference });
    }
  }
}

async function handleSetMode(req: IncomingMessage, res: ServerResponse): Promise<void> {
  const parsed = await readJson(req);
  if (!parsed.ok || !parsed.value || typeof parsed.value !== "object") {
    return sendJson(res, 400, { error: "expected JSON object" });
  }
  const b = parsed.value as Record<string, unknown>;
  if (!MODES.includes(b.mode as Mode)) {
    return sendJson(res, 400, { error: `mode must be one of ${MODES.join(", ")}` });
  }
  const delayMs = b.delay_ms ?? DEFAULT_SLOW_MS;
  const probability = b.probability ?? 1;
  const forSeconds = b.for_seconds ?? null;
  if (typeof delayMs !== "number" || delayMs < 0) return sendJson(res, 400, { error: "delay_ms must be a number >= 0" });
  if (typeof probability !== "number" || probability < 0 || probability > 1) {
    return sendJson(res, 400, { error: "probability must be a number between 0 and 1" });
  }
  if (forSeconds !== null && (typeof forSeconds !== "number" || forSeconds <= 0)) {
    return sendJson(res, 400, { error: "for_seconds must be a number > 0" });
  }
  state = {
    mode: b.mode as Mode,
    delayMs,
    probability,
    until: forSeconds === null ? null : Date.now() + forSeconds * 1000,
  };
  log({ msg: "mode changed", ...describeMode() });
  return sendJson(res, 200, describeMode());
}

function describeMode() {
  const m = currentMode();
  return {
    mode: m.mode,
    delay_ms: m.delayMs,
    probability: m.probability,
    until: m.until === null ? null : new Date(m.until).toISOString(),
  };
}

function handleReceived(url: URL, res: ServerResponse): void {
  const orderFilter = url.searchParams.get("order_id");
  const rows = orderFilter ? received.filter((r) => r.order_id === orderFilter) : received;

  const acceptedByOrder = new Map<string, number>();
  for (const r of rows) {
    if (r.outcome === "accepted" && r.order_id) {
      acceptedByOrder.set(r.order_id, (acceptedByOrder.get(r.order_id) ?? 0) + 1);
    }
  }
  const orders = [...acceptedByOrder.entries()].map(([order_id, accepted_count]) => ({ order_id, accepted_count }));

  sendJson(res, 200, {
    total_requests: rows.length,
    accepted_orders: orders.length,
    // Any entry here means the ERP booked the same order more than once.
    duplicates: orders.filter((o) => o.accepted_count > 1),
    orders,
    requests: rows,
  });
}

export function createMockErp() {
  return createServer(async (req, res) => {
    const url = new URL(req.url ?? "/", "http://localhost");
    const path = url.pathname;
    try {
      if (req.method === "GET" && path === "/healthz") return sendJson(res, 200, { status: "ok" });

      if (path.startsWith("/_control/")) {
        if (req.method === "GET" && path === "/_control/mode") return sendJson(res, 200, describeMode());
        if (req.method === "POST" && path === "/_control/mode") return await handleSetMode(req, res);
        if (req.method === "GET" && path === "/_control/received") return handleReceived(url, res);
        if (req.method === "POST" && path === "/_control/reset") {
          state = { mode: "ok", delayMs: DEFAULT_SLOW_MS, probability: 1, until: null };
          received = [];
          seq = 0;
          erpSeq = 0;
          log({ msg: "reset" });
          return sendJson(res, 200, { status: "reset" });
        }
      }

      const tenant = TENANT_ROUTES[path];
      if (req.method === "POST" && tenant) return await handleOrder(req, res, tenant, path);

      return sendJson(res, 404, { error: "NOT_FOUND", path });
    } catch (err) {
      log({ msg: "unhandled error", error: String(err) });
      if (!res.headersSent && !res.destroyed) sendJson(res, 500, { error: "MOCK_BUG", message: String(err) });
    }
  });
}

if (import.meta.main) {
  const port = Number(process.env.PORT ?? 8080);
  const server = createMockErp();
  server.listen(port, () => log({ msg: "listening", port }));
  const shutdown = () => server.close(() => process.exit(0));
  process.on("SIGTERM", shutdown);
  process.on("SIGINT", shutdown);
}
