#!/usr/bin/env bash
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/retry-unassigned.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
mkdir "$dir/bin"
export DATA="$dir" PATH="$dir/bin:$PATH" GITHUB_REPOSITORY=yldm-ai/kaji RETRY_PAUSE=0

# Stands in for "gh api": run.json is the run, runs.json the list of its workflow, and message what GitHub says about the failed job.
cat > "$dir/bin/gh" <<'GH'
#!/usr/bin/env bash
set -euo pipefail
filter=. url=
echo "$*" >> "$DATA/calls"
while (( $# )); do
  case "$1" in
    --jq) filter=$2; shift ;;
    repos/*) url=$1 ;;
  esac
  shift
done
case "$url" in
  */rerun-failed-jobs) touch "$DATA/again" ;;
  */jobs) echo '{"jobs":[{"id":5,"conclusion":"cancelled"},{"id":6,"conclusion":"success"}]}' | jq -r "$filter" ;;
  */check-runs/5/annotations) jq -n --arg m "$(cat "$DATA/message")" '[{message: $m}]' | jq -r "$filter" ;;
  */workflows/7/runs) jq -r "$filter" "$DATA/runs.json" ;;
  */actions/runs/1) jq -r "$filter" "$DATA/run.json" ;;
  *) echo "unexpected: $url" >&2; exit 1 ;;
esac
GH
chmod +x "$dir/bin/gh"

run() { jq -n --arg path ".github/workflows/$1" --arg title "$2" --argjson attempt "${3:-1}" '{status: "completed", conclusion: "failure", run_attempt: $attempt, workflow_id: 7, event: "workflow_dispatch", path: $path, head_branch: "v0.2.4.113", display_title: $title}' > "$dir/run.json"; }
# runs reads the runs of the workflow, the newest first: ID TITLE.
runs() { jq -Rn '{workflow_runs: [inputs | capture("^(?<id>[0-9]+) (?<display_title>.*)$") | .id |= tonumber]}' > "$dir/runs.json"; }
expect() {
  local got=left
  rm -f "$dir/again" "$dir/calls"
  RUN_ID=1 "$script" > "$dir/out" 2>&1 || got=failed
  if [[ -f "$dir/again" ]]; then got=again; fi
  if [[ "$got" != "$1" ]]; then echo "$2: $got, want $1" >&2; cat "$dir/out" "$dir/calls" >&2; exit 1; fi
}

echo 'The job was not acquired by Runner of type hosted even after multiple attempts' > "$dir/message"
run studio-release.yml 'Publish studio'
runs <<'R'
3 Publish ops
2 Publish muse
1 Publish studio
R
expect again 'Muse and Ops were started after Studio'
runs <<'R'
4 Publish studio
3 Publish ops
1 Publish studio
R
expect left 'a newer release of Studio'

run desktop-update.yml v0.2.4.113
runs <<< '1 v0.2.4.113'
expect again 'the newest update of the desktop app'
runs <<'R'
2 v0.2.4.114
1 v0.2.4.113
R
expect left 'a newer update of the desktop app'

run ci.yml CI
runs <<< '1 CI'
expect again 'another workflow'
grep -q 'branch=v0.2.4.113' "$dir/calls"

run studio-release.yml 'Publish studio' 10
runs <<< '1 Publish studio'
expect left 'the last attempt'
run studio-release.yml 'Publish studio'
echo 'Process completed with exit code 1.' > "$dir/message"
expect left 'a test that failed'
