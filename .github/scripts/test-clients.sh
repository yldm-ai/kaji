#!/usr/bin/env bash
# Runs the tests of one part of the clients: ade, studio, shared for what the clients have in common, or others for every other client. clients.yml, release-desktop.sh and `kaji rollout` use it.
#
#   test-clients.sh [--own-home] PART
#
# With --own-home the tests get an empty home and only what they need of the environment, so that they cannot reach the Kaji, the keys and the sign-ins of the person at this computer.
set -euo pipefail
own=
if [[ "$1" == --own-home ]]; then own=1; shift; fi
part=$1
cd "$(dirname "$0")/../.."
dir=$(mktemp -d)
trap 'chmod -R u+w "$dir"; rm -rf "$dir"' EXIT
go build -o "$dir/kaji-cli" ./apps/cli
# The tests need the generated functions of the texts, which are not in Git.
make catalog
# The CLI and the tools below apps are modules of their own, which other jobs test.
go list -f '{{if eq .Module.Path "github.com/yldm-ai/kaji/apps"}}{{.ImportPath}}{{end}}' ./apps/... > "$dir/packages"
case "$part" in
  ade | studio) packages=$(grep -E "/apps/$part(/|\$)" "$dir/packages") ;;
  # The package apps looks at every client, such as whether NSGo accepts its nsgo.yaml, without which none can be built.
  shared) packages=$(grep -E '/apps(/internal/|$)' "$dir/packages") ;;
  others) packages=$(grep -vE '/apps(/(ade|studio|internal)(/|$)|$)' "$dir/packages") ;;
  *) echo "\"$part\" is no part of the clients." >&2; exit 2 ;;
esac
GOBIN="$dir" go install gotest.tools/gotestsum@v1.13.0
run=(env)
if [[ -n "$own" ]]; then
  # The private modules are fetched with the sign-in of this computer, before the tests lose sight of it.
  xargs go list -deps -test <<< "$packages" > /dev/null
  mkdir "$dir/home"
  run=(env -i HOME="$dir/home" PATH="$PATH" TMPDIR="${TMPDIR:-/tmp}" USER="${USER:-kaji}" LANG="${LANG:-en_US.UTF-8}" SHELL=/bin/bash)
  for name in GOCACHE GOENV GOMODCACHE GOPATH; do run+=("$name=$(go env "$name")"); done
  for name in GOMAXPROCS DEVELOPER_DIR; do if [[ -n "${!name:-}" ]]; then run+=("$name=${!name}"); fi; done
  "${run[@]}" git config --global user.name 'Kaji CI'
  "${run[@]}" git config --global user.email 'ci@example.invalid'
fi
# The UI tests wait in real time for a real daemon, which a busy computer can exceed: a failed test runs again by itself, and one that fails three times fails the part. nsgotest cannot give all waits more time: https://github.com/nsgo-dev/nsgo/issues/5464
# A failed test is shown at once, because a job that reaches its limit never gets to the summary.
"${run[@]}" KAJI_CLI_PATH="$dir/kaji-cli" "$dir/gotestsum" --format pkgname-and-test-fails --rerun-fails=2 --rerun-fails-max-failures=5 --packages="$packages" -- -timeout 40m
