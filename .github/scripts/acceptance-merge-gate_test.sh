#!/usr/bin/env bash
set -euo pipefail

script=$(cd "$(dirname "$0")" && pwd)/acceptance-merge-gate.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

pr='{"number":7,"title":"fix: button","head":{"sha":"abc"},"labels":[{"name":"live-accepted"}]}'
comments='[{"user":{"login":"github-actions[bot]"},"body":"<!-- live-acceptance:abc -->\nreal device: pass"}]'
printf '%s' "$pr" > "$tmp/pr.json"
printf '%s' "$comments" > "$tmp/comments.json"
expect_pass() { PR_JSON_FILE="$tmp/pr.json" COMMENTS_JSON_FILE="$tmp/comments.json" REVIEW_COUNT=19 "$script" >/dev/null; }
expect_code() { set +e; PR_JSON_FILE="$tmp/pr.json" COMMENTS_JSON_FILE="$tmp/comments.json" REVIEW_COUNT=19 "$script" >"$tmp/out" 2>&1; code=$?; set -e; [[ "$code" == "$1" ]]; }
expect_fail() { printf '%s' "$1" > "$tmp/pr.json"; expect_code 1; }
expect_policy_fail() { printf '%s' "$1" > "$tmp/pr.json"; expect_code 3; }
expect_pending() { printf '%s' "$1" > "$tmp/pr.json"; expect_code 2; }

expect_pass
expect_pending '{"number":7,"title":"fix: button","head":{"sha":"abc"},"labels":[]}'
printf '%s' '[{"user":{"login":"github-actions[bot]"},"body":"<!-- live-acceptance:abc -->"},{"user":{"login":"github-actions[bot]"},"body":"<!-- live-acceptance-failed:abc -->"}]' > "$tmp/comments.json"
expect_fail '{"number":7,"title":"fix: button","head":{"sha":"abc"},"labels":[{"name":"acceptance-failed"}]}'
# A push after a failed acceptance waits for a new one instead of staying failed.
expect_pending '{"number":7,"title":"fix: button","head":{"sha":"def"},"labels":[{"name":"acceptance-failed"}]}'
expect_pending '{"number":7,"title":"fix: button","head":{"sha":"def"},"labels":[{"name":"live-accepted"}]}'
expect_policy_fail '{"number":1835,"title":"fix","head":{"sha":"abc"},"labels":[{"name":"live-accepted"}]}'
printf '%s' '{"number":7,"title":"fix: button","head":{"sha":"abc"},"labels":[{"name":"live-accepted"}]}' > "$tmp/pr.json"
printf '%s' '[{"user":{"login":"someone"},"body":"<!-- live-acceptance:abc -->"}]' > "$tmp/comments.json"
expect_code 2
printf '%s' '{"number":7,"title":"feat: button","head":{"sha":"abc"},"labels":[{"name":"live-accepted"}]}' > "$tmp/pr.json"
printf '%s' "$comments" > "$tmp/comments.json"
if REVIEW_COUNT=20 PR_JSON_FILE="$tmp/pr.json" COMMENTS_JSON_FILE="$tmp/comments.json" "$script" >"$tmp/out" 2>&1; then exit 1; fi
grep -Fq 'feature freeze' "$tmp/out"
echo 'acceptance merge gate tests passed'
