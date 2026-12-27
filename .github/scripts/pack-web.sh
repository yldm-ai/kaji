#!/usr/bin/env bash
# Packs the build of the app for the browser for a release and signs its list. A daemon whose user turns the web app on downloads it, see packages/daemon/backendrelease/web.go.
#
#   pack-web.sh NSGO VERSION PROTOCOL BUILD FOLDER
#
# BUILD is the Kaji-VERSION-web directory "nsgo build -target web" writes. FOLDER then holds kaji-web-VERSION.zip and kaji-web.yaml, which names the archive and, in its app, the PROTOCOL it speaks. NSGO is the nsgo command, which signs with NSGO_UPDATES_KEY.
# NSGo writes a large file four times: as it is, as .br, as .gz and as .gzip, the last two with the same bytes. The archive holds only the .gzip one, from which the daemon serves the others.
set -euo pipefail
nsgo=$1
version=$2
protocol=$3
build=$(cd "$4" && pwd)
folder=$(cd "$5" && pwd)
[[ "$protocol" =~ ^[0-9]+$ ]] || { echo "\"$protocol\" is no protocol version." >&2; exit 1; }
[[ -f "$build/index.html" ]] || { echo "$build is no web build: it has no index.html." >&2; exit 1; }
archive="$folder/kaji-web-$version.zip"
rm -f "$archive"
files() {
  local file
  while IFS= read -r file; do
    case "$file" in *.br | *.gz) continue ;; esac
    if [[ ! -f "$file.gzip" ]]; then echo "${file#./}"; fi
  done < <(find . -type f | LC_ALL=C sort)
}
cd "$build"
[[ -n "$(find . -name '*.gzip')" ]] || { echo "$build has no compressed module." >&2; exit 1; }
files | zip -q -X -9 -n .gzip "$archive" -@
# The archive is the same for every computer, and the list has to name a target, so it names one for all.
cd "$folder"
"$nsgo" sign updates -o kaji-web.yaml -app "dev.yldm.kaji.web.p$protocol" -version "$version" "linux_x64:binary=${archive##*/}"
