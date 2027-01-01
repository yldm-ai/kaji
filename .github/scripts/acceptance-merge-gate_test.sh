#!/usr/bin/env bash
set -euo pipefail

script=$(cd "$(dirname "$0")" && pwd)/acceptance-merge-gate.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

pr='{"number":7,"title":"fix: button","head":{"sha":"abc"},"labels":[{"name":"live-accepted"}]}'
comments='[{"body":"<!-- live-acceptance:abc -->\nreal device: pass"}]'
expect_pass() { PR_JSON="$pr" COMMENTS_JSON="$comments" REVIEW_COUNT=19 "$script" >/dev/null; }
expect_fail() { if PR_JSON="$1" COMMENTS_JSON="${2:-$comments}" REVIEW_COUNT="${3:-19}" "$script" >"$tmp/out" 2>&1; then return 1; fi; }

expect_pass
expect_fail '{"number":7,"title":"fix: button","head":{"sha":"def"},"labels":[{"name":"live-accepted"}]}'
expect_fail '{"number":7,"title":"feat: button","head":{"sha":"abc"},"labels":[{"name":"live-accepted"}]}' "$comments" 20
expect_fail '{"number":1835,"title":"fix","head":{"sha":"abc"},"labels":[{"name":"live-accepted"}]}'
echo 'acceptance merge gate tests passed'
