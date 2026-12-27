#!/usr/bin/env bash
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/backend-version.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cd "$dir"
git init -q
git config user.name test
git config user.email test@example.invalid
git config commit.gpgsign false
git config tag.gpgsign false
mkdir -p apps/kaji

commit() {
  printf 'name: Kaji\nversion: %s\n' "$1" > apps/kaji/nsgo.yaml
  git add -A
  git commit -q --allow-empty -m "fix: $1"
}
expect() {
  local got
  got=$("$script" "${3:-HEAD}" 2>/dev/null) || got=error
  if [[ "$got" != "$2" ]]; then
    echo "$1: got \"$got\", want \"$2\"" >&2
    exit 1
  fi
}

commit 0.2.0.0
expect 'no release yet' 0.2.0.0
git tag v0.2.0.100
expect 'released' 0.2.0.100
older=$(git rev-parse HEAD)
commit 0.2.0.0
git tag v0.2.1.99
git tag v0.2.1.102
git tag studio-v0.9.0.100
git tag v0.3.0.0-dev.1
git tag v9.0.0
commit 0.2.0.0
expect 'the newest release before the commit' 0.2.1.102
expect 'a later release does not count' 0.2.0.100 "$older"
commit 0.3.0.0
expect 'raised by hand' 0.3.0.0
commit 0.3.0
expect 'three numbers' error
