#!/usr/bin/env bash
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/clients-passed.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
mkdir "$dir/bin" "$dir/repo"
export RUNS="$dir/runs.json" PATH="$dir/bin:$PATH" GITHUB_REPOSITORY=yldm-ai/kaji

# Stands in for "gh api --paginate URL --jq FILTER", with the check runs in $RUNS.
cat > "$dir/bin/gh" <<'GH'
#!/usr/bin/env bash
set -euo pipefail
[[ "$1 $2 $4" == 'api --paginate --jq' && "$3" == "repos/yldm-ai/kaji/commits/$COMMIT/check-runs?per_page=100&filter=all" ]]
jq -r "$5" "$RUNS"
GH
chmod +x "$dir/bin/gh"

cd "$dir/repo"
git init -q
echo a > file
git add file
git -c user.name=t -c user.email=t@example.invalid commit -qm a
COMMIT=$(git rev-parse HEAD)
export COMMIT

# runs reads one check run from each line: TIME|CONCLUSION|NAME, and |APP when it is not of GitHub Actions.
runs() { jq -R -s '{check_runs: [split("\n")[] | select(. != "") | split("|") | {completed_at: .[0], conclusion: (if .[1] == "" then null else .[1] end), name: .[2], app: {slug: (.[3] // "github-actions")}}]}' > "$RUNS"; }
expect() {
  local want=$1 got=passed what=$2
  shift 2
  "$script" "$@" > "$dir/out" 2>&1 || got=refused
  if [[ "$got" != "$want" ]]; then echo "$what: $got, want $want" >&2; cat "$dir/out" >&2; exit 1; fi
}

runs <<< ''
expect refused 'a commit without any run' HEAD ade shared

runs <<'R'
2026-12-30T07:00:00Z|success|Test / Clients (ade)
2026-12-30T07:05:00Z|success|Test / Clients (shared)
2026-12-30T07:06:00Z|failure|Test / Clients (others)
R
expect passed 'both parts passed' HEAD ade shared
expect passed 'the commit by its name' "$COMMIT" ade shared
expect refused 'a part that failed' HEAD others shared
expect refused 'a part that never ran' HEAD studio shared

runs <<'R'
2026-12-30T07:00:00Z|failure|Test / Clients (ade)
2026-12-30T09:00:00Z|success|Test / Clients (ade)
2026-12-30T10:00:00Z|cancelled|Test / Clients (ade)
R
expect passed 'a failure that passed later, and a cancelled run' HEAD ade

runs <<'R'
2026-12-30T09:00:00Z|failure|Test / Clients (ade)
2026-12-30T07:00:00Z|success|Test / Clients (ade)
R
expect refused 'a newer failure' HEAD ade

runs <<'R'
2026-12-30T07:00:00Z|success|Test / Clients (ade)|another-app
2026-12-30T07:00:00Z||Test / Clients (ade)
R
expect refused 'a check of another app, and one that still runs' HEAD ade

runs <<< '2026-12-30T07:00:00Z|success|Test / Clients (ade)'
echo b > file
expect refused 'files that differ from the commit' HEAD ade
