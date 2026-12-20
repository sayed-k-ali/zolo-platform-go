#!/usr/bin/env bash
set -euo pipefail

API_URL="${API_URL:-http://localhost:8081}"
ERP_CONTROL_URL="${ERP_CONTROL_URL:-http://localhost:8080/_control}"
TOTAL_ORDERS=30
RUN_ID=$(date +%s)

echo "========================================================"
echo "⚡ Starting Game Day Chaos Script (Run ID: ${RUN_ID})"
echo "========================================================"

# 1. Reset Mock ERP state
echo "1. Resetting Mock ERP..."
curl -s -X POST "${ERP_CONTROL_URL}/reset" > /dev/null

# 2. Start background order generator with unique order IDs for this run
echo "2. Dispatching ${TOTAL_ORDERS} unique orders under load..."
(
  for i in $(seq 1 "${TOTAL_ORDERS}"); do
    ORDER_ID="ord_chaos_${RUN_ID}_${i}"
    PAYLOAD=$(cat <<EOF
{
  "order_id": "${ORDER_ID}",
  "tenant_id": "tenant_alpha",
  "confirmed_at": "2026-07-22T08:00:00Z",
  "currency": "MYR",
  "customer": { "phone": "+60123456789", "external_ref": "CUST-882" },
  "items": [
    { "sku": "SKU-MILO-1KG", "qty": 10, "unit_price": 18.5, "discount_percent": 10 }
  ]
}
EOF
)
    curl -s -X POST "${API_URL}/orders/${ORDER_ID}/sync" \
      -H "Content-Type: application/json" \
      -d "${PAYLOAD}" > /dev/null &
    sleep 0.05
  done
  wait
) &
GEN_PID=$!

sleep 1

# 3. Inject ERP 500 Failure Mode for 10 seconds
echo "3. Injecting ERP 500 error mode for 10 seconds..."
curl -s -X POST "${ERP_CONTROL_URL}/mode" \
  -H "Content-Type: application/json" \
  -d '{"mode": "error_500", "for_seconds": 10}' > /dev/null

sleep 2

# 4. SIGKILL (-9) one worker replica mid-dispatch
echo "4. Executing kill -9 on worker-1 mid-dispatch..."
if docker ps --format '{{.Names}}' | grep -q 'worker-1'; then
  WORKER_CONTAINER=$(docker ps --format '{{.Names}}' | grep 'worker-1' | head -n 1)
  docker kill -s 9 "${WORKER_CONTAINER}" || true
else
  WORKER_PID=$(pgrep -f "mode=worker" | head -n 1 || true)
  if [ -n "${WORKER_PID}" ]; then
    kill -9 "${WORKER_PID}" || true
  fi
fi

sleep 3

# 5. Rolling restart of workers (simulating rolling deploy)
echo "5. Performing rolling restart of workers (simulating deployment)..."
if command -v docker &>/dev/null && docker ps | grep -q worker; then
  docker compose restart worker || docker restart "${WORKER_CONTAINER}" || true
fi

# Wait for order generator to finish
wait "${GEN_PID}"
echo "6. All orders enqueued. Waiting for worker queue processing to complete..."

# 6. Poll metrics/queue depth until pipeline clears
for i in {1..30}; do
  METRICS=$(curl -s "${API_URL}/metrics" || true)
  PENDING=$(echo "${METRICS}" | grep '^zolo_queue_depth' | awk '{print $2}' || echo "1")
  if [ "${PENDING}" = "0" ] || [ "${PENDING}" = "0.00" ]; then
    echo "Queue depth reached 0."
    break
  fi
  sleep 1
done

# 7. Assert exactly-once delivery and zero duplicate orders in Mock ERP
echo "7. Verifying Mock ERP received state..."
RECEIVED=$(curl -s "${ERP_CONTROL_URL}/received")
DUPLICATES=$(echo "${RECEIVED}" | grep -o '"duplicates":\[[^]]*\]' || echo '"duplicates":[]')
ACCEPTED_COUNT=$(echo "${RECEIVED}" | grep -o '"accepted_orders":[0-9]*' | cut -d: -f2 || echo "0")

echo "--------------------------------------------------------"
echo "Chaos Run Results:"
echo "${RECEIVED}"
echo "--------------------------------------------------------"

if [[ "${DUPLICATES}" == '"duplicates":[]' ]] && [ "${ACCEPTED_COUNT}" -eq "${TOTAL_ORDERS}" ]; then
  echo "✅ SUCCESS: All ${TOTAL_ORDERS} orders delivered exactly once! Zero duplicates detected under SIGKILL and ERP downtime."
  exit 0
else
  echo "❌ FAIL: Expected ${TOTAL_ORDERS} accepted orders and 0 duplicates, got accepted_orders=${ACCEPTED_COUNT}, duplicates=${DUPLICATES}"
  exit 1
fi
