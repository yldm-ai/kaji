#!/usr/bin/env bash
# Builds the phone's app of the commit that is checked out for the web and prints the folder, for `kaji daemon phone-ui publish`. `make phone-ui` and `kaji rollout` run it.
#
#   build-phone-ui.sh VERSION
set -euo pipefail
version=$1
cd "$(dirname "$0")/../.."
server=github.com/yldm-ai/kaji/packages/daemon/server
out=$PWD/.dev/phone-ui
rm -rf "$out"
go tool nsgo build -target web -output "$out" -version "$version" -ldflags "-X $server.Version=$version -X $server.Commit=$(git rev-parse HEAD)" apps/companion >&2
echo "$out"/*-web
