#!/usr/bin/env bash
# Validate the merge gate without checking out or executing pull-request code.
# PR_JSON_FILE, COMMENTS_JSON_FILE and REVIEW_COUNT are supplied by the workflow.
set -euo pipefail

pr_json=$(<"${PR_JSON_FILE:?PR_JSON_FILE is required}")
comments_json=$(<"${COMMENTS_JSON_FILE:?COMMENTS_JSON_FILE is required}")
review_count=${REVIEW_COUNT:-0}

number=$(jq -r '.number' <<<"$pr_json")
head_sha=$(jq -r '.head.sha' <<<"$pr_json")
labels=$(jq -r '[.labels[].name] | .[]' <<<"$pr_json")

if [[ "$number" == "1835" ]]; then
  echo "PR #1835 is explicitly excluded from this merge train." >&2
  exit 3
fi

# A marker counts only for the head it names, so that a push after either result asks for a new acceptance.
has_marker() {
  jq -e --arg marker "<!-- $1:$head_sha -->" '
    any(.[]; .user.login == "github-actions[bot]" and ((.body // "") | contains($marker)))
  ' <<<"$comments_json" >/dev/null
}

if grep -Fxq acceptance-failed <<<"$labels" && has_marker live-acceptance-failed; then
  echo "recorded live acceptance failed; repair is required" >&2
  exit 1
fi

if ! grep -Fxq live-accepted <<<"$labels"; then
  echo "live acceptance is pending: roll this head on a real machine and record the result" >&2
  exit 2
fi

if ! has_marker live-acceptance; then
  echo "live acceptance is pending: no bot evidence is bound to head $head_sha" >&2
  exit 2
fi

if (( review_count >= 20 )) && jq -e '
  any(.labels[]; .name == "enhancement" or .name == "feature") or
  (.title | test("^(feat|feature)(\\(|:|$)"; "i"))
' <<<"$pr_json" >/dev/null; then
  echo "feature freeze: $review_count pull requests are In Review (limit 20)" >&2
  exit 3
fi

echo "live acceptance passed for PR #$number at $head_sha"
