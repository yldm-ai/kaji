#!/bin/sh
# Installs Kaji. finish-desktop.sh puts this part before the script NSGo writes, which installs the app.
#
#   curl -fsSL https://github.com/yldm-ai/kaji/releases/latest/download/install.sh | sh
#
# A Linux computer without a desktop gets only the command kaji-cli, which runs the daemon. KAJI_INSTALL=app or KAJI_INSTALL=cli decides instead. KAJI_VERSION names another release.
set -eu

# has_desktop reports whether somebody can log in to a desktop here, also when the script comes over SSH.
has_desktop() {
  for session in /usr/share/wayland-sessions/*.desktop /usr/share/xsessions/*.desktop /usr/local/share/wayland-sessions/*.desktop /usr/local/share/xsessions/*.desktop /run/current-system/sw/share/wayland-sessions/*.desktop /run/current-system/sw/share/xsessions/*.desktop; do
    [ ! -e "$session" ] || return 0
  done
  # The display of an SSH connection is that of the other computer.
  [ -z "${SSH_CONNECTION:-}" ] && [ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]
}

install_cli() {
  case "$(uname -m)" in
    x86_64 | amd64) file=kaji-cli-linux-amd64 ;;
    aarch64 | arm64) file=kaji-cli-linux-arm64 ;;
    *) echo "Kaji: no command for $(uname -m)" >&2; exit 1 ;;
  esac
  command -v curl > /dev/null 2>&1 || { echo "Kaji: curl is required" >&2; exit 1; }
  # The app of a release may be of an earlier one, but its command never is, so it comes from the latest.
  base=https://github.com/yldm-ai/kaji/releases/latest/download
  [ -z "${KAJI_VERSION:-}" ] || base="https://github.com/yldm-ai/kaji/releases/download/v${KAJI_VERSION#v}"
  base=${KAJI_DOWNLOAD_URL:-$base}
  dir="$HOME/.local/bin"
  mkdir -p "$dir"
  # In the same folder, so that a daemon that runs keeps its file while the new one takes the place.
  part=$(mktemp "$dir/.kaji-cli.XXXXXX")
  trap 'rm -f "$part"' EXIT
  trap 'exit 1' INT TERM
  want=$(curl -fsSL "$base/kaji-backend.yaml" | awk -v file="$file" '$1 == "-" && $2 == "url:" { found = $3 == file } found && $1 == "sha256:" { gsub(/"/, "", $2); print $2; exit }') || want=
  [ -n "$want" ] || { echo "Kaji: could not read the checksum of $file" >&2; exit 1; }
  echo "Downloading $base/$file"
  curl -fL --progress-bar "$base/$file" -o "$part" || { echo "Kaji: could not download $file" >&2; exit 1; }
  got=$(sha256sum "$part" | cut -d' ' -f1)
  [ "$got" = "$want" ] || { echo "Kaji: the checksum of $file does not match" >&2; exit 1; }
  chmod 755 "$part"
  mv -f "$part" "$dir/kaji-cli"
  echo "Installed the command $dir/kaji-cli, as this computer has no desktop. KAJI_INSTALL=app installs the app."
  echo "Next: $dir/kaji-cli daemon service install starts Kaji in the background, and $dir/kaji-cli daemon pair connects your other computers."
}

if [ "$(uname -s)" = Linux ]; then
  case "${KAJI_INSTALL:-}" in
    app) ;;
    cli) install_cli; exit 0 ;;
    "") has_desktop || { install_cli; exit 0; } ;;
    *) echo "Kaji: KAJI_INSTALL is app or cli" >&2; exit 1 ;;
  esac
fi

