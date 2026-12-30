#!/usr/bin/env bash
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/standalone-clients.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cd "$dir"
git init -q
git config user.name test
git config user.email test@example.invalid
git config commit.gpgsign false
git config tag.gpgsign false
mkdir -p apps/{ade,studio,muse,ops} packages/protocol
printf 'name: Kaji\nversion: 0.2.0.0\n' > apps/ade/nsgo.yaml
for client in studio muse ops; do
  printf 'version: 0.1.0.0\nupdates:\n  feed: https://github.com/yldm-ai/kaji/releases/download/%s-feed/\n' "$client" > "apps/$client/nsgo.yaml"
done
protocol() { printf 'package protocol\n\nconst (\n\tMinProtocolVersion = %s\n)\n' "$1" > packages/protocol/version.go; }
protocol 1
git add -A
git commit -qm 'feat: clients'
expect() {
  local got
  got=$("$script" HEAD 2>"$dir/err" | paste -sd, -)
  if [[ "$got" != "$1" ]]; then echo "$2: got \"$got\", want \"$1\"" >&2; cat "$dir/err" >&2; exit 1; fi
}

expect 'muse others,ops others,studio studio' 'no client has a release, and the desktop app has no feed'
git tag v0.2.0.100
expect 'muse others,ops others,studio studio' 'a release of the daemon is none of a client'
git tag studio-v0.1.0.100
expect 'muse others,ops others' 'this commit is released as Studio'
git commit -q --allow-empty -m 'fix: something'
expect 'muse others,ops others,studio studio' 'a newer commit'
git tag studio-v0.1.0.101
git tag muse-v0.1.0.100
git checkout -q HEAD~1
expect 'ops others' 'a release of a later commit'
git checkout -q -
protocol 2
git commit -qam 'fix: protocol'
expect 'ops others' 'versions that somebody has to raise keep back no other client'
grep -q '::warning::studio' "$dir/err"
