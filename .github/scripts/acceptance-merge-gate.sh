#!/usr/bin/env bash
# Validate the merge gate without checking out or executing pull-request code.
# PR_JSON, COMMENTS_JSON and REVIEW_COUNT are supplied by acceptance-merge-gate.yml.
set -euo pipefail

pr_json=${PR_JSON:?PR_JSON is required}
comments_json=${COMMENTS_JSON:-[]}
review_count=${REVIEW_COUNT:-0}

number=$(jq -r '.number' <<<"$pr_json")
head_sha=$(jq -r '.head.sha' <<<"$pr_json")
labels=$(jq -r '[.labels[].name] | .[]' <<<"$pr_json")

if [[ "$number" == "1835" ]]; then
  echo "PR #1835 is explicitly excluded from this merge train." >&2
  exit 1
fi

if ! grep -Fxq live-accepted <<<"$labels"; then
  echo "live acceptance is missing: roll this head on a real machine and record the result" >&2
  exit 1
fi

if ! jq -e --arg sha "$head_sha" '
  any(.[]; (.body // "") | contains("<!-- live-acceptance:" + $sha + " -->"))
' <<<"$comments_json" >/dev/null; then
  echo "live-accepted is stale: no evidence is bound to head $head_sha" >&2
  exit 1
fi

if (( review_count >= 20 )) && jq -e '
  any(.labels[]; .name == "enhancement" or .name == "feature") or
  (.title | test("^(feat|feature)(\\(|:|$)"; "i"))
' <<<"$pr_json" >/dev/null; then
  echo "feature freeze: $review_count pull requests are In Review (limit 20)" >&2
  exit 1
fi

echo "live acceptance passed for PR #$number at $head_sha"
