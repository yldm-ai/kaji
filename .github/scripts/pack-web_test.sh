#!/usr/bin/env bash
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/pack-web.sh
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
mkdir -p "$dir/build/assets" "$dir/out"
# Stands in for nsgo and writes down what it was asked for.
printf '#!/bin/sh\necho "$PWD $*" > "%s/asked"\n' "$dir" > "$dir/nsgo"
chmod +x "$dir/nsgo"
echo page > "$dir/build/index.html"
echo small > "$dir/build/assets/icon.png"
echo small > "$dir/build/assets/icon.png.br"
for file in app.wasm app.wasm.br app.wasm.gz app.wasm.gzip; do echo "$file" > "$dir/build/$file"; done

"$script" "$dir/nsgo" 1.2.3.4 2 "$dir/build" "$dir/out"
got=$(unzip -Z1 "$dir/out/kaji-web-1.2.3.4.zip" | LC_ALL=C sort)
[[ "$got" == $'app.wasm.gzip\nassets/icon.png\nindex.html' ]] || { echo "packed $got" >&2; exit 1; }
[[ "$(unzip -p "$dir/out/kaji-web-1.2.3.4.zip" app.wasm.gzip)" == app.wasm.gzip ]]
want="$(cd "$dir/out" && pwd) sign updates -o kaji-web.yaml -app dev.yldm.kaji.web.p2 -version 1.2.3.4 linux_x64:binary=kaji-web-1.2.3.4.zip"
[[ "$(cat "$dir/asked")" == "$want" ]] || { echo "asked $(cat "$dir/asked")" >&2; exit 1; }

# refuse NAME ARGUMENT...: the script stops.
refuse() {
  local name=$1
  shift
  if "$script" "$dir/nsgo" "$@" >/dev/null 2>&1; then echo "$name: accepted" >&2; exit 1; fi
}
refuse 'no protocol' 1.2.3.4 '' "$dir/build" "$dir/out"
rm "$dir/build/app.wasm.gzip"
refuse 'no compressed module' 1.2.3.4 2 "$dir/build" "$dir/out"
rm "$dir/build/index.html"
refuse 'no web build' 1.2.3.4 2 "$dir/build" "$dir/out"
echo ok
