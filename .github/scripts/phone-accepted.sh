#!/usr/bin/env bash
# Fails unless the phone's app of a commit (default HEAD) was tried and accepted in the iOS simulator. A build for TestFlight is made only then: merged is not accepted, and TestFlight is not where a change is tried first.
#
#   phone-accepted.sh [COMMIT]            the gate
#   phone-accepted.sh --pending [COMMIT]  what the next acceptance has to cover, and the hash it has to name
#
# apps/companion/acceptance has the acceptance, which docs/development.md describes: acceptance.json, its pictures, and last-build with the number and the commit of the newest build in TestFlight. Both are read from the commit, never from the working tree.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
pending=
if [[ "${1:-}" == --pending ]]; then pending=1; shift; fi
name=${1:-HEAD}
dir=apps/companion/acceptance
cd "$(git rev-parse --show-toplevel)"

problems=()
refuse() { problems+=("$1"); }
finish() {
  if (( ${#problems[@]} )); then
    printf 'The phone app of %s is not accepted in the iOS simulator, so it does not go to TestFlight:\n' "$commit" >&2
    printf '  - %s\n' "${problems[@]}" >&2
    echo "Run it in the simulator and record what you saw, as docs/development.md says under \"The phone app\"." >&2
    exit 1
  fi
}

commit=$(git rev-parse --verify "$name^{commit}")
if [[ -z "$pending" && "$name" == HEAD ]] && [[ -n "$(git status --porcelain --untracked-files=all | cut -c4- | "$here/phone-ui-files.sh")" ]]; then
  echo "There are changes of the phone app that are not committed, and nobody accepted those." >&2
  exit 1
fi

read -r number last < <(git show "$commit:$dir/last-build")
if ! git merge-base --is-ancestor "$last" "$commit" 2>/dev/null; then
  echo "$dir/last-build: $last, the commit of build $number, is not in the history of $commit: fetch the whole history" >&2
  exit 1
fi

# Every commit since the last build that changed the app, by the number of its pull request, or by its short hash without one.
changes=()
subjects=()
history() { git -c core.quotePath=false log --first-parent -m --reverse --abbrev=9 --name-only "$@" "$last..$commit"; }
ui=$(history --format= | sort -u | "$here/phone-ui-files.sh")
while IFS=$'\t' read -r sha subject; do
  if [[ "$subject" =~ \(#([0-9]+)\)$ ]]; then changes+=("#${BASH_REMATCH[1]}"); else changes+=("$sha"); fi
  subjects+=("$subject")
done < <(history --format='commit:%h%x09%s' | awk 'NR == FNR { ui[$0]; next } /^commit:/ { commit = substr($0, 8); next } commit != "" && $0 != "" && $0 in ui { print commit; commit = "" }' <(printf '%s\n' "$ui") -)
hash=$("$here/phone-ui-files.sh" --hash "$commit")

if [[ -n "$pending" ]]; then
  echo "Since build $number, ${#changes[@]} changes of the phone app:"
  for i in "${!changes[@]}"; do printf '  %s  %s\n' "${changes[$i]}" "${subjects[$i]}"; done
  echo "ui: $hash"
  exit 0
fi

if ! record=$(git show "$commit:$dir/acceptance.json" 2>/dev/null); then
  refuse "$dir/acceptance.json is missing"
  finish
fi
if ! jq -e 'type == "object" and (.checks | type == "array") and ((.unseen // []) | type == "array")' <<< "$record" > /dev/null 2>&1; then
  refuse "$dir/acceptance.json is not an acceptance"
  finish
fi
accepted=$(jq -r '.ui // ""' <<< "$record")
if [[ "$accepted" != "$hash" ]]; then
  refuse "the app changed after it was accepted: the acceptance is for ui ${accepted:-(none)}, and this commit has $hash"
fi
for field in device date; do
  if ! jq -e --arg f "$field" '(.[$f] // "") | tostring | test("\\S")' <<< "$record" > /dev/null; then refuse "the acceptance does not say its $field"; fi
done
if ! jq -e '.checks | length > 0' <<< "$record" > /dev/null; then refuse "the acceptance has no checks"; fi

while IFS=$'\t' read -r what problem; do
  refuse "$what: $problem"
done < <(jq -r '
  (.checks[] | (.what // "a check without a name") as $w
    | (if .result != "PASS" then [$w, "the result is \(.result // "missing"), not PASS"] else empty end),
      (if ([.steps[]? | select(type == "string" and test("\\S"))] | length) == 0 then [$w, "no steps say what was tapped"] else empty end),
      (if ([.screenshots[]?] | length) == 0 then [$w, "no screenshot"] else empty end)),
  (.unseen[]? | select((.why // "") | test("\\S") | not) | [((.changes // []) | join(", ")), "no reason why nothing of it can be seen"])
  | @tsv' <<< "$record")

while IFS= read -r picture; do
  size=$(git cat-file -s "$commit:$dir/$picture" 2>/dev/null || echo 0)
  if (( size < 1000 )); then refuse "the screenshot $picture is not in $dir"; fi
done < <(jq -r '[.checks[].screenshots[]?] | unique[]' <<< "$record")

covered=$(jq -r '[.checks[].changes[]?, (.unseen[]?.changes[]?)] | unique[]' <<< "$record")
for i in "${!changes[@]}"; do
  if ! grep -qxF -- "${changes[$i]}" <<< "$covered"; then refuse "${changes[$i]} was not tried: ${subjects[$i]}"; fi
done
finish
echo "The phone app of $commit was accepted on $(jq -r '"\(.device), \(.date)"' <<< "$record"), with ${#changes[@]} changes since build $number."
