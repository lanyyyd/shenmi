#!/usr/bin/env bash
# Isolated fixtures only. Requires Go 1.26, Python Playwright, and CHROMIUM.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
: "${CHROMIUM:?Set CHROMIUM to the Chrome or Chromium executable}"
tmp="$(mktemp -d)"
trap 'rm -rf -- "$tmp"' EXIT
export GATEWAY="$tmp/gateway" PYTHONDONTWRITEBYTECODE=1
(cd "$root/server-go" && go test -count=1 ./... && go vet ./... && go build -buildvcs=false -o "$GATEWAY" .)
python3 "$root/tests/thinking_web_browser.py"
python3 "$root/tests/thinking_live_journeys.py"
