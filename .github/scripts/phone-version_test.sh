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
mkdir -p apps/kaji

# commit commits the version $1 with the title $2 on day $3.
commit() {
  printf 'name: Kaji\nversion: %s\n' "$1" > apps/kaji/nsgo.yaml
  git add -A
  GIT_COMMITTER_DATE="$((1700000000 + $3 * 86400)) +0000" git commit -q --allow-empty -m "$2"
}
expect() {
  local got
  got=$("$script" "${3:-HEAD}" 2>/dev/null) || got=error
  if [[ "$got" != "$2" ]]; then
    echo "$1: got \"$got\", want \"$2\"" >&2
    exit 1
  fi
}

commit 0.2.0.0 'feat: first' 1
expect 'no release yet' '0.2.0 100'
git tag v0.2.0.100
expect 'the release itself' '0.2.0 100'
first=$(git rev-parse HEAD)
commit 0.2.0.0 'fix: small' 1
expect 'a small release raises only the build' '0.2.0 101'
git tag v0.2.0.101
git tag studio-v0.1.0.100
expect 'released in several' '0.2.0 100' "$first"
commit 0.2.0.0 'feat: bigger' 3
expect 'a bigger release raises the version' '0.2.1 100'
commit 1.0.0.0 'feat: major' 3
expect 'raised by hand' '1.0.0 100'
commit 1.0.0 'fix: three numbers' 3
expect 'three numbers' error
