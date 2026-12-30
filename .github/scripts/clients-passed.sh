#!/usr/bin/env bash
# Fails unless the tests of the clients passed on GitHub for a commit. A client is released only then.
#
#   clients-passed.sh COMMIT PART...
#
# PART is a part of clients.yml. A client on its own needs its part (ade, studio, or others for every other client) and shared. The jobs of any workflow that calls clients.yml count, and of several results for a part the newest one. A run that was cancelled says nothing. With HEAD as the commit, files that differ from it are refused, because nobody tested those.
set -euo pipefail
name=$1
shift
if [[ "$name" == HEAD ]] && ! git diff --quiet HEAD; then
  echo "There are changes that are not committed, and the tests ran without them." >&2
  exit 1
fi
commit=$(git rev-parse --verify "$name^{commit}")
results=$(gh api --paginate "repos/${GITHUB_REPOSITORY:-yldm-ai/kaji}/commits/$commit/check-runs?per_page=100&filter=all" \
  --jq '.check_runs[] | select(.app.slug == "github-actions" and (.conclusion == "success" or .conclusion == "failure" or .conclusion == "timed_out")) | [.completed_at, .conclusion, .name] | @tsv' | sort)
missing=()
for part; do
  result=$(awk -F '\t' -v name="Clients ($part)" 'substr($3, length($3) - length(name) + 1) == name { result = $2 } END { print result }' <<< "$results")
  if [[ "$result" != success ]]; then missing+=("$part: ${result:-not tested}"); fi
done
if (( ${#missing[@]} )); then
  printf 'The tests of the clients did not pass for %s:\n' "$commit" >&2
  printf '  %s\n' "${missing[@]}" >&2
  echo "Run them on main with: gh workflow run ci.yml --ref main" >&2
  exit 1
fi
echo "The tests of the clients passed for $commit: $*."
