#!/usr/bin/env bash
set -euo pipefail
scripts=$(cd "$(dirname "$0")" && pwd)
script=$scripts/phone-accepted.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cd "$dir"
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
git init -q -b main
git config user.name test
git config user.email test@example.invalid
page=apps/internal/ui/phone/pages/team.go
folder=apps/companion/acceptance
mkdir -p "$(dirname "$page")" "$folder" packages
mkdir -p packages/client packages/protocol packages/relay packages/sshtunnel

commit() { git add -A && git commit -q --allow-empty -m "$1"; }
expect() {
  local want=$1 what=$2 got=passed
  "$script" > "$dir/.git/out" 2>&1 || got=refused
  if [[ "$got" != "$want" ]]; then echo "$what: $got, want $want" >&2; cat "$dir/.git/out" >&2; exit 1; fi
}
# says TEXT fails unless the last refusal has it, so that a refusal for another reason is no pass.
says() { grep -qF -- "$1" "$dir/.git/out" || { echo "no \"$1\" in:" >&2; cat "$dir/.git/out" >&2; exit 1; }; }
# accept FILTER writes an acceptance of the commit, changed by the jq filter.
accept() {
  jq -n --arg ui "$("$scripts/phone-ui-files.sh" --hash HEAD)" '{ui: $ui, device: "iPhone 18 Pro, iOS 27.0", date: "2026-12-30", checks: [{what: "Team", changes: ["#2"], steps: ["Opened Team"], result: "PASS", screenshots: ["team.webp"]}], unseen: [{changes: ["#3"], why: "a comment"}]} | '"${1:-.}" > "$folder/acceptance.json"
}

echo a > "$page"
commit 'feat: a page (#1)'
echo "10 $(git rev-parse HEAD)" > "$folder/last-build"
head -c 2000 /dev/zero | tr '\0' x > "$folder/team.webp"
commit 'chore: build 10'
echo b > "$page"
commit 'fix(phone): the page (#2)'
echo c > apps/internal/shared.go
commit 'docs: a comment (#3)'
echo d > packages/daemon.go
commit 'fix(daemon): nothing of the phone (#4)'

expect refused 'no acceptance'
says 'acceptance.json is missing'
accept && commit 'test: accept (#5)'
expect passed 'every change was tried'
echo e > packages/daemon.go
commit 'fix(daemon): after it (#6)'
expect passed 'a later change of the daemon only'

echo changed > packages/client/client.go
commit 'fix(client): phone transport behavior (#8)'
expect refused 'a local client package change is not accepted'
says 'the app changed after it was accepted'

accept '.checks[0].changes += ["#8"]' && commit 'test: accept client package change'
expect passed 'the local client package change was accepted'

"$script" --pending > .git/pending
diff - .git/pending <<PENDING
Since build 10, 3 changes of the phone app:
  #2  fix(phone): the page (#2)
  #3  docs: a comment (#3)
  #8  fix(client): phone transport behavior (#8)
ui: $("$scripts/phone-ui-files.sh" --hash HEAD)
PENDING

accept '.checks[0].changes = []' && commit 'one left out'
expect refused 'a change that was not tried'
says '#2 was not tried'
accept '.checks[0].result = "FAIL"' && commit 'a failure'
expect refused 'a failure'
says 'the result is FAIL'
accept '.checks[0].screenshots = []' && commit 'without a picture'
expect refused 'no picture'
says 'no screenshot'
accept '.checks[0].screenshots = ["gone.webp"]' && commit 'a picture that is not there'
expect refused 'a picture that is not there'
says 'gone.webp is not in'
accept '.checks[0].steps = []' && commit 'without steps'
expect refused 'no steps'
says 'no steps say'
accept '.unseen[0].why = ""' && commit 'without a reason'
expect refused 'no reason'
says 'no reason why'
accept 'del(.device)' && commit 'without a device'
expect refused 'no device'
says 'does not say its device'
echo '{' > "$folder/acceptance.json" && commit 'not JSON'
expect refused 'a file that is no JSON'
says 'is not an acceptance'

accept '.checks[0].changes += ["#8"]' && commit 'test: accept again'
expect passed 'accepted again'
echo x > "$page"
expect refused 'a page that is not committed'
git checkout -q "$page"
mkdir -p apps/companion/internal
echo x > apps/companion/internal/new.go
expect refused 'a new file that is not committed'
rm -r apps/companion/internal
echo f > "$page"
commit 'fix(phone): after the acceptance'
expect refused 'a change after the acceptance'
says 'the app changed after it was accepted'
says "$(git rev-parse --short=9 HEAD) was not tried"

# A squashed copy of an accepted branch is the same app.
git checkout -q -b fix
echo g > "$page"
commit 'fix(phone): on a branch'
accept '.checks[0].changes += ["#7", "#8", "'"$(git rev-parse --short=9 main)"'"]' && commit 'test: accept the branch'
git checkout -q main
git merge -q --squash fix
git commit -q -m 'fix(phone): on a branch (#7)'
expect passed 'the squashed branch'

echo "11 $(git rev-parse HEAD)" > "$folder/last-build"
commit 'chore: build 11'
expect passed 'nothing since the last build'
echo '11 1234567890123456789012345678901234567890' > "$folder/last-build"
commit 'chore: a build of nowhere'
expect refused 'a last build that is not in the history'
says 'is not in the history'
