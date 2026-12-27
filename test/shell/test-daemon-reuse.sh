#!/usr/bin/env bash

set -e

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"

PORT="${1:-3198}"
BINARY="$ROOT/hunkyard"

if [ ! -f "$BINARY" ]; then
  echo "Binary not found — building..."
  (cd "$ROOT" && go build -o hunkyard ./cmd/hunkyard)
fi

STALE_PID=$(lsof -ti ":$PORT" 2>/dev/null || true)
if [ -n "$STALE_PID" ]; then
  echo "Killing stale process on port $PORT (PID $STALE_PID)..."
  kill $STALE_PID 2>/dev/null || true
  sleep 0.5
fi

WORKDIR=$(mktemp -d)
trap 'kill $(jobs -p) 2>/dev/null || true; rm -rf "$WORKDIR"' EXIT INT TERM

git -C "$WORKDIR" init -q
git -C "$WORKDIR" config user.email "test@test.com"
git -C "$WORKDIR" config user.name "Test"

cat > "$WORKDIR/plan.md" << 'EOF'
# Notification System Plan

## Overview

Build a notification pipeline that supports email, SMS, and push notifications.

## Requirements

1. Multi-channel delivery (email, SMS, push)
2. Template system for message formatting
3. Rate limiting per user
4. Delivery status tracking
5. Retry with exponential backoff

## Architecture

The system uses a message queue (SQS) to decouple producers from consumers.
Each channel has its own consumer worker pool.

## Database Schema

- `notifications` table: id, user_id, channel, template_id, status, metadata
- `templates` table: id, name, subject, body, channel
- `delivery_log` table: id, notification_id, attempt, status, error
EOF

git -C "$WORKDIR" add -A
git -C "$WORKDIR" commit -q -m "initial plan"

git -C "$WORKDIR" checkout -q -b feature/notifications

PLAN_FILE="plan.md"

wait_for_server() {
  local port=$1
  for i in $(seq 1 30); do
    if curl -sf "http://127.0.0.1:$port/api/health" > /dev/null 2>&1; then
      return 0
    fi
    sleep 0.3
  done
  echo "FAIL: server did not start on port $port"
  exit 1
}

wait_for_port_free() {
  local port=$1
  for i in $(seq 1 30); do
    if ! curl -sf "http://127.0.0.1:$port/api/health" > /dev/null 2>&1; then
      return 0
    fi
    sleep 0.3
  done
  echo "FAIL: port $port did not free up"
  exit 1
}

api() {
  curl -sf "$@"
}

PASS=0
FAIL=0

check() {
  local desc="$1"
  local result="$2"
  if [ "$result" = "true" ]; then
    echo "  PASS: $desc"
    PASS=$((PASS + 1))
  else
    echo "  FAIL: $desc"
    FAIL=$((FAIL + 1))
  fi
}

echo ""
echo "=== Phase 1: File-mode review with hunkyard $PLAN_FILE ==="
echo ""

(cd "$WORKDIR" && "$BINARY" _serve --no-open --port "$PORT" "$PLAN_FILE") &
DAEMON_PID=$!
wait_for_server "$PORT"
echo "  Daemon started (PID $DAEMON_PID, port $PORT)"

FILE_PATH=$(api "http://127.0.0.1:$PORT/api/session" | python3 -c "
import json, sys
s = json.load(sys.stdin)
print(s['files'][0]['path'])
")
ENCODED_PATH=$(python3 -c "import urllib.parse; print(urllib.parse.quote('$FILE_PATH'))")

SESSION_MODE=$(api "http://127.0.0.1:$PORT/api/session" | python3 -c "import json,sys; print(json.load(sys.stdin)['mode'])")
check "Session is file mode" "$([ "$SESSION_MODE" = "files" ] && echo true || echo false)"

ROUND=$(api "http://127.0.0.1:$PORT/api/session" | python3 -c "import json,sys; print(json.load(sys.stdin)['review_round'])")
check "Round is 1" "$([ "$ROUND" = "1" ] && echo true || echo false)"

api -X POST "http://127.0.0.1:$PORT/api/file/comments?path=$ENCODED_PATH" \
  -H 'Content-Type: application/json' \
  -d '{"start_line": 7, "end_line": 7, "body": "Should we add webhook support as a channel too?"}' > /dev/null

api -X POST "http://127.0.0.1:$PORT/api/file/comments?path=$ENCODED_PATH" \
  -H 'Content-Type: application/json' \
  -d '{"start_line": 19, "end_line": 19, "body": "metadata column needs a size constraint — suggest 64KB CHECK."}' > /dev/null

FINISH_RESP=$(api -X POST "http://127.0.0.1:$PORT/api/finish")
PROMPT=$(echo "$FINISH_RESP" | python3 -c "import json,sys; print(json.load(sys.stdin)['prompt'])")

check "Prompt says 'hunkyard $PLAN_FILE' (not bare 'hunkyard')" \
  "$(echo "$PROMPT" | grep -q "hunkyard $PLAN_FILE" && echo true || echo false)"

echo ""
echo "=== Phase 2: Agent edits file, re-runs hunkyard $PLAN_FILE (same port) ==="
echo ""

cat > "$WORKDIR/plan.md" << 'EOF'
# Notification System Plan

## Overview

Build a notification pipeline that supports email, SMS, push, and webhook notifications.

## Requirements

1. Multi-channel delivery (email, SMS, push, webhooks)
2. Template system for message formatting
3. Rate limiting per user
4. Delivery status tracking
5. Retry with exponential backoff

## Architecture

The system uses a message queue (SQS) to decouple producers from consumers.
Each channel has its own consumer worker pool.

## Database Schema

- `notifications` table: id, user_id, channel, template_id, status, metadata JSONB (max 64KB, CHECK constraint)
- `templates` table: id, name, subject, body, channel
- `delivery_log` table: id, notification_id, attempt, status, error
EOF

sleep 1.5

REINVOKE_CMD=$(echo "$PROMPT" | python3 -c "
import sys, re
m = re.search(r'When done run: \x60(.+?)\x60', sys.stdin.read())
print(m.group(1) if m else 'hunkyard')
")
echo "  Prompt says to run: $REINVOKE_CMD"

REINVOKE_ARGS="${REINVOKE_CMD#hunkyard}"
REINVOKE_LOG="$WORKDIR/reinvoke.log"
(cd "$WORKDIR" && $BINARY --no-open --port "$PORT" $REINVOKE_ARGS > "$REINVOKE_LOG" 2>&1) &
REINVOKE_PID=$!

sleep 3

if ! kill -0 $REINVOKE_PID 2>/dev/null; then
  REINVOKE_OUTPUT=$(cat "$REINVOKE_LOG" 2>/dev/null || true)
  if echo "$REINVOKE_OUTPUT" | grep -q "address already in use"; then
    check "Reinvoke did not hit port conflict" "false"
  else
    check "Reinvoke did not hit port conflict" "true"
  fi
else
  check "Reinvoke did not hit port conflict" "true"
  kill $REINVOKE_PID 2>/dev/null || true
  wait $REINVOKE_PID 2>/dev/null || true
fi

check "Same daemon still running on port $PORT" \
  "$(curl -sf "http://127.0.0.1:$PORT/api/health" > /dev/null 2>&1 && echo true || echo false)"

check "Same daemon PID ($DAEMON_PID)" \
  "$(kill -0 $DAEMON_PID 2>/dev/null && echo true || echo false)"

echo ""
echo "=== Phase 3: Approve (no unresolved comments) — daemon should shut down ==="
echo ""

api -X DELETE "http://127.0.0.1:$PORT/api/comments" > /dev/null

APPROVE_LOG="$WORKDIR/approve.log"
(cd "$WORKDIR" && "$BINARY" --no-open --port "$PORT" "$PLAN_FILE" > "$APPROVE_LOG" 2>&1) &
APPROVE_PID=$!
sleep 1

api -X POST "http://127.0.0.1:$PORT/api/finish" > /dev/null

wait_for_port_free "$PORT"

check "Daemon shut down after approve" \
  "$(! curl -sf "http://127.0.0.1:$PORT/api/health" > /dev/null 2>&1 && echo true || echo false)"

check "Daemon process exited" \
  "$(! kill -0 $DAEMON_PID 2>/dev/null && echo true || echo false)"

kill $APPROVE_PID 2>/dev/null || true
wait $APPROVE_PID 2>/dev/null || true

echo ""
echo "=== Phase 4: Start bare 'hunkyard' in git mode on same port ==="
echo ""

cat >> "$WORKDIR/plan.md" << 'EOF'

## Monitoring

- Datadog dashboards for queue depth, delivery latency, and failure rates
- PagerDuty alerts for sustained queue backlog (> 1000 messages for 5 min)
EOF

git -C "$WORKDIR" add -A
git -C "$WORKDIR" commit -q -m "add monitoring section"

(cd "$WORKDIR" && "$BINARY" _serve --no-open --port "$PORT") &
GIT_DAEMON_PID=$!
wait_for_server "$PORT"
echo "  Git-mode daemon started (PID $GIT_DAEMON_PID, port $PORT)"

GIT_MODE=$(api "http://127.0.0.1:$PORT/api/session" | python3 -c "import json,sys; print(json.load(sys.stdin)['mode'])")
check "Session is git mode" "$([ "$GIT_MODE" = "git" ] && echo true || echo false)"

FILE_COUNT=$(api "http://127.0.0.1:$PORT/api/session" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['files']))")
check "Git mode found changed files" "$([ "$FILE_COUNT" -gt 0 ] && echo true || echo false)"

kill $GIT_DAEMON_PID 2>/dev/null || true
wait $GIT_DAEMON_PID 2>/dev/null || true

echo ""
echo "==============================="
echo "Results: $PASS passed, $FAIL failed"
echo "==============================="
echo ""

if [ "$FAIL" -gt 0 ]; then
  exit 1
fi
