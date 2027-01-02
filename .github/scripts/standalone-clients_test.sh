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

expect '' 'no client has a release, and the desktop app has no feed'
git tag v0.2.0.100
expect '' 'a release of the daemon is none of a client'
git tag muse-v0.1.0.100
git tag studio-v0.1.0.100
expect '' 'this commit is released as Muse, and nobody has released Ops'
git commit -q --allow-empty -m 'fix: something'
expect 'muse others' 'a newer commit, and Studio is paused'
grep -q 'studio is paused' "$dir/err"
git tag muse-v0.1.0.101
git tag ops-v0.1.0.100
git checkout -q HEAD~1
expect '' 'a release of a later commit'
git checkout -q -
git commit -q --allow-empty -m 'fix: something else'
expect 'muse others,ops others' 'a client goes on after its first release'
git tag muse-v0.1.0.102
protocol 2
sed -i.bak 's/^version: .*/version: 0.2.0.0/' apps/ops/nsgo.yaml && rm apps/ops/nsgo.yaml.bak
git commit -qam 'fix: protocol'
expect 'ops others' 'versions that somebody has to raise keep back no other client'
grep -q '::warning::muse' "$dir/err"
