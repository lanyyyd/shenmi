#!/usr/bin/env bash
# Run from a source-only checkout. Requires Go 1.26, Chromium, Playwright for Python + Node.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
: "${CHROMIUM:?Set CHROMIUM to a working Chromium executable}"
export CHAT_CHROMIUM="$CHROMIUM" PYTHONDONTWRITEBYTECODE=1
TMP_RUN="$(mktemp -d)"
trap 'rm -rf -- "$TMP_RUN"' EXIT
export GATEWAY="$TMP_RUN/gateway"
(cd "$ROOT/server-go"; go test -count=1 ./...; go vet ./...; go build -buildvcs=false -o "$GATEWAY" .)
cd "$ROOT"
while IFS= read -r -d '' f; do node --check "$f"; done < <(find web -type f -name '*.js' -print0)
node tests/admin_state_test.cjs
node tests/unread_batch_test.cjs
node tests/wheel_weight_math.cjs
node tests/eat_events_test.js
node tests/web-chat-regression.cjs
python3 tests/admin_ui_offline.py
python3 tests/eat_ui_test.py
python3 tests/eat_drink_browser.py
python3 tests/gateway_browser_smoke.py
python3 tests/ux_followup_browser.py
python3 tests/shared_wheel_browser.py
python3 tests/weighted_wheel_browser.py
# Additional real-gateway user journeys from the independent 2026-12-29 QA pass.
export WEBROOT="$ROOT/web" QA_EVIDENCE_DIR="$TMP_RUN/qa-static-evidence"
python3 tests/qa_chat_journeys.py
python3 tests/eat_review_journeys.py
python3 tests/qa_admin_journeys.py
python3 tests/qa_service_browser.py
python3 tests/qa_static_browser.py
python3 tests/qa_session_polling.py

python3 tests/invite_web_ui.py
