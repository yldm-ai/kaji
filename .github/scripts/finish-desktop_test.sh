#!/usr/bin/env bash
# Runs the finished install.sh with stand-ins for the system, once for each kind of computer.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
mkdir "$dir/bin" "$dir/built" "$dir/release"
sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }

printf '#!/bin/sh\n# as NSGo wrote it\nset -eu\necho "installs the app"\n' > "$dir/built/install.sh"
echo windows > "$dir/built/install.ps1"
"$here/finish-desktop.sh" "$dir/built"
cp "$dir/built/install.sh" "$dir/once"
"$here/finish-desktop.sh" "$dir/built"
cmp "$dir/once" "$dir/built/install.sh"
[[ ! -e "$dir/built/install.ps1" && -x "$dir/built/install.sh" ]]
sh -n "$dir/built/install.sh"

for arch in amd64 arm64; do echo "command for $arch" > "$dir/release/kaji-cli-linux-$arch"; done
index() { printf 'format: 1\ntargets:\n  linux_arm64:\n    - url: kaji-cli-linux-arm64\n      size: 18\n      sha256: %s\n      kind: binary\n  linux_x64:\n    - url: kaji-cli-linux-amd64\n      size: 18\n      sha256: "%s"\n      kind: binary\n' "$(sha256 "$dir/release/kaji-cli-linux-arm64")" "$1" > "$dir/release/kaji-backend.yaml"; }
index "$(sha256 "$dir/release/kaji-cli-linux-amd64")"
cat > "$dir/bin/uname" <<'UNAME'
#!/bin/sh
case "$1" in -s) echo "$SYSTEM" ;; -m) echo "$MACHINE" ;; esac
UNAME
printf '#!/bin/sh\nif command -v /usr/bin/sha256sum > /dev/null; then exec /usr/bin/sha256sum "$@"; fi\nexec /usr/bin/shasum -a 256 "$@"\n' > "$dir/bin/sha256sum"
chmod +x "$dir/bin/"*

# try NAME WANT VARIABLE...: the script ends with this output and leaves the command there, or not.
try() {
  local name=$1 want=$2 got
  shift 2
  rm -rf "${dir:?}/home"
  mkdir "$dir/home"
  got=$(env -u DISPLAY -u WAYLAND_DISPLAY -u SSH_CONNECTION -u KAJI_VERSION -u KAJI_INSTALL PATH="$dir/bin:$PATH" HOME="$dir/home" SYSTEM=Linux MACHINE=x86_64 KAJI_DOWNLOAD_URL="file://$dir/release" "$@" sh < "$dir/built/install.sh" 2>&1) || true
  [[ "$got" == *"$want"* ]] || { echo "$name: said \"$got\", want \"$want\"" >&2; exit 1; }
  installed=$(cat "$dir/home/.local/bin/kaji-cli" 2>/dev/null || true)
  [[ -z "$(find "$dir/home" -name '.kaji-cli.*')" ]] || { echo "$name: left its download behind" >&2; exit 1; }
}
expect() { [[ "$installed" == "$1" ]] || { echo "installed \"$installed\", want \"$1\"" >&2; exit 1; }; }

try 'a Mac' 'installs the app' SYSTEM=Darwin
expect ''
try 'a desktop' 'installs the app' DISPLAY=:0
expect ''
try 'a choice for the app' 'installs the app' KAJI_INSTALL=app
expect ''
try 'a choice for the command' 'daemon service install' KAJI_INSTALL=cli DISPLAY=:0
expect 'command for amd64'
[[ -x "$dir/home/.local/bin/kaji-cli" ]]
try 'a wrong choice' 'app or cli' KAJI_INSTALL=both
expect ''
# This computer may have a desktop itself, which only the files of its sessions tell.
if ! compgen -G '/usr/share/*sessions/*.desktop' >/dev/null && ! compgen -G '/usr/local/share/*sessions/*.desktop' >/dev/null; then
  try 'a server' 'has no desktop' MACHINE=aarch64
  expect 'command for arm64'
  try 'a server with the display of another computer' 'has no desktop' SSH_CONNECTION='1 2 3 4' DISPLAY=localhost:10
  expect 'command for amd64'
fi
index 0000
try 'a damaged download' 'does not match' KAJI_INSTALL=cli
expect ''
rm "$dir/release/kaji-backend.yaml"
try 'no list' 'could not read the checksum' KAJI_INSTALL=cli
expect ''
try 'another processor' 'no command for riscv64' KAJI_INSTALL=cli MACHINE=riscv64
expect ''
echo ok
