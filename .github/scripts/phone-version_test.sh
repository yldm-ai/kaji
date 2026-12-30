#!/usr/bin/env bash
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/phone-version.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cd "$dir"
git init -q
git config user.name test
git config user.email test@example.invalid
git config commit.gpgsign false
git config tag.gpgsign false
mkdir -p apps/companion/acceptance

commit() {
  printf 'name: Kaji\nversion: %s\n' "$1" > apps/companion/nsgo.yaml
  echo '1936 0000000000000000000000000000000000000000' > apps/companion/acceptance/last-build
  git add -A
  git commit -q --allow-empty -m "$1"
}
expect() {
  local got
  got=$("$script" 2>/dev/null) || got=error
  if [[ "$got" != "$2" ]]; then
    echo "$1: got \"$got\", want \"$2\"" >&2
    exit 1
  fi
}

# 1935 commits in one go.
for i in $(seq 1935); do
  printf 'commit refs/heads/history\ncommitter test <test@example.invalid> %s +0000\ndata 1\nx\n' "$((1700000000 + i))"
done | git fast-import --quiet
git reset -q --hard history
git tag v0.2.2.104
commit 0.2.3
expect 'a build that is taken' error
commit 0.2.3
expect 'the first one above' '0.2.3 1937 0.2.2.104'
git tag v0.2.2.105
git tag studio-v0.9.0.100
git tag v0.3.0.100-beta
commit 0.2.3
expect 'a small release raises only the build' '0.2.3 1938 0.2.2.105'
commit 0.3.0
expect 'a big one raises the version, and the build goes on' '0.3.0 1939 0.2.2.105'
commit 0.3.0.0
expect 'four numbers' error
git tag -d v0.2.2.104 v0.2.2.105 > /dev/null
commit 0.3.0
expect 'without the tags' error
