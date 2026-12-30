#!/usr/bin/env bash
# Starts the run RUN_ID again when all that failed in it is that GitHub had no runner for a job. See .github/workflows/retry-unassigned.yml.
set -euo pipefail
api="repos/$GITHUB_REPOSITORY/actions"
# A release that starts this is still finishing.
for _ in {1..20}; do
  run=$(gh api "$api/runs/$RUN_ID")
  status=$(jq -r .status <<<"$run")
  [[ "$status" != completed ]] || break
  sleep "${RETRY_PAUSE:-6}"
done
read -r conclusion attempt workflow event path branch < <(jq -r '[.conclusion, .run_attempt, .workflow_id, .event, .path, .head_branch] | join(" ")' <<<"$run")
if [[ "$status" != completed || "$conclusion" != failure || "$attempt" -ge 10 ]]; then
  echo "Run $RUN_ID is $status ($conclusion) after $attempt attempts."
  exit 0
fi
failed=$(gh api --paginate "$api/runs/$RUN_ID/attempts/$attempt/jobs" --jq '.jobs[] | select(.conclusion == "failure" or .conclusion == "cancelled") | .id')
[[ -n "$failed" ]] || exit 0
for job in $failed; do
  unassigned=$(gh api "repos/$GITHUB_REPOSITORY/check-runs/$job/annotations" --jq '[.[] | select(.message | contains("was not acquired by Runner"))] | length')
  if [[ "$unassigned" -eq 0 ]]; then
    echo "Job $job failed by itself."
    exit 0
  fi
done
# A newer run contains this one, and starting this one again would take the newer one's place in the queue. Releases queue across tags. studio-release.yml has one queue for each client, which its runs are named after.
query=(-f per_page=1)
of='.workflow_runs[0].id'
case "$path" in
  .github/workflows/backend-release.yml* | .github/workflows/desktop-update.yml*) ;;
  .github/workflows/studio-release.yml*)
    query=(-f per_page=100)
    of=$(jq -r '"first(.workflow_runs[] | select(.display_title == \(.display_title | tojson))) | .id"' <<<"$run")
    ;;
  *) query+=(-f "branch=$branch" -f "event=$event") ;;
esac
newest=$(gh api --method GET "$api/workflows/$workflow/runs" "${query[@]}" --jq "$of")
if [[ "$newest" != "$RUN_ID" ]]; then
  echo "Run $newest is newer."
  exit 0
fi
gh api --method POST "$api/runs/$RUN_ID/rerun-failed-jobs" --silent
echo "Started attempt $((attempt + 1))."
