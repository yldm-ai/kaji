#!/usr/bin/env bash
# Runs the tests of one part of the clients: ade, studio, shared for what the clients have in common, or others for every other client. clients.yml and release-desktop.sh use it.
#
#   test-clients.sh PART
set -euo pipefail
part=$1
cd "$(dirname "$0")/../.."
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
go build -o "$dir/kaji-cli" ./apps/cli
# The CLI and the tools below apps are modules of their own, which other jobs test.
go list -f '{{if eq .Module.Path "github.com/yldm-ai/kaji/apps"}}{{.ImportPath}}{{end}}' ./apps/... > "$dir/packages"
case "$part" in
  ade | studio) packages=$(grep -E "/apps/$part(/|\$)" "$dir/packages") ;;
  shared) packages=$(grep -E '/apps/internal/' "$dir/packages") ;;
  others) packages=$(grep -vE '/apps/(ade|studio|internal)(/|$)' "$dir/packages") ;;
  *) echo "\"$part\" is no part of the clients." >&2; exit 2 ;;
esac
# The UI tests wait in real time for a real daemon, which a busy computer can exceed: a failed test runs again by itself, and one that fails three times fails the part. nsgotest cannot give all waits more time: https://github.com/nsgo-dev/nsgo/issues/5464
# A failed test is shown at once, because a job that reaches its limit never gets to the summary.
KAJI_CLI_PATH="$dir/kaji-cli" go run gotest.tools/gotestsum@v1.13.0 --format pkgname-and-test-fails --rerun-fails=2 --rerun-fails-max-failures=5 --packages="$packages" -- -timeout 40m
