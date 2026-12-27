#!/bin/sh
# Installs Kaji. finish-desktop.sh puts this part before the script NSGo writes, which installs the app from the disk image or the .deb.
#
#   curl -fsSL https://github.com/yldm-ai/kaji/releases/latest/download/install.sh | sh
#
# A Linux computer without a desktop gets only the command kaji-cli, which runs the daemon. KAJI_INSTALL=app or KAJI_INSTALL=cli decides instead. One with a desktop that does not use Debian packages gets the AppImage, in ~/Applications and in the menu. KAJI_VERSION names another release.
set -eu

stop() {
  echo "Kaji: $*" >&2
  exit 1
}

# has_desktop reports whether somebody can log in to a desktop here, also when the script comes over SSH.
has_desktop() {
  for session in /usr/share/wayland-sessions/*.desktop /usr/share/xsessions/*.desktop /usr/local/share/wayland-sessions/*.desktop /usr/local/share/xsessions/*.desktop /run/current-system/sw/share/wayland-sessions/*.desktop /run/current-system/sw/share/xsessions/*.desktop; do
    [ ! -e "$session" ] || return 0
  done
  # The display of an SSH connection is that of the other computer.
  [ -z "${SSH_CONNECTION:-}" ] && [ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]
}

# fetch LIST ENDING FILE: downloads the file whose name ends so in a signed list of the release and puts it at FILE, with the SHA-256 given there.
fetch() {
  command -v curl > /dev/null 2>&1 || stop "curl is required"
  # The app of a release may be of an earlier one, but its command never is. Both are in the latest.
  base=https://github.com/yldm-ai/kaji/releases/latest/download
  [ -z "${KAJI_VERSION:-}" ] || base="https://github.com/yldm-ai/kaji/releases/download/v${KAJI_VERSION#v}"
  base=${KAJI_DOWNLOAD_URL:-$base}
  found=$(curl -fsSL "$base/$1" | awk -v ending="$2" '{ gsub(/"/, "") } $1 == "-" && $2 == "url:" { name = $3 } $1 == "sha256:" && length(name) >= length(ending) && substr(name, length(name) - length(ending) + 1) == ending { print name, $2; exit }') || found=
  [ -n "$found" ] || stop "could not read the checksum of $2 in $1"
  mkdir -p "${3%/*}"
  # In the same folder, so that a program that runs keeps its file while the new one takes the place.
  part=$(mktemp "${3%/*}/.kaji.XXXXXX")
  trap 'rm -f "$part"' EXIT
  trap 'exit 1' INT TERM
  echo "Downloading $base/${found% *}"
  curl -fL --progress-bar "$base/${found% *}" -o "$part" || stop "could not download ${found% *}"
  got=$(sha256sum "$part" | cut -d' ' -f1)
  [ "$got" = "${found##* }" ] || stop "the checksum of ${found% *} does not match"
  chmod 755 "$part"
  mv -f "$part" "$3"
}

install_cli() {
  case "$(uname -m)" in
    x86_64 | amd64) file=kaji-cli-linux-amd64 ;;
    aarch64 | arm64) file=kaji-cli-linux-arm64 ;;
    *) stop "no command for $(uname -m)" ;;
  esac
  dir="$HOME/.local/bin"
  fetch kaji-backend.yaml "$file" "$dir/kaji-cli"
  echo "Installed the command $dir/kaji-cli, as this computer has no desktop. KAJI_INSTALL=app installs the app."
  echo "Next: $dir/kaji-cli daemon service install starts Kaji in the background, and $dir/kaji-cli daemon pair connects your other computers."
}

install_appimage() {
  case "$(uname -m)" in
    x86_64 | amd64) ending=-linux-x64.AppImage ;;
    aarch64 | arm64) ending=-linux-arm64.AppImage ;;
    *) stop "no app for $(uname -m)" ;;
  esac
  image="$HOME/Applications/Kaji.AppImage"
  fetch nsgo-update.yaml "$ending" "$image"
  # The image holds its menu entry and its icon.
  data=${XDG_DATA_HOME:-$HOME/.local/share}
  inside=$(mktemp -d)
  trap 'rm -rf "$inside"' EXIT
  (cd "$inside" && "$image" --appimage-extract '*.desktop' && "$image" --appimage-extract '*.png') > /dev/null || stop "could not read $image"
  mkdir -p "$data/applications" "$data/icons/hicolor/512x512/apps"
  for entry in "$inside"/squashfs-root/*.desktop; do
    awk -v image="$image" '/^Exec=/ { print "Exec=\"" image "\" %U"; next } { print }' "$entry" > "$data/applications/${entry##*/}"
  done
  cp "$inside"/squashfs-root/*.png "$data/icons/hicolor/512x512/apps/"
  # Links to kaji:// open the app once the menu's index has them.
  ! command -v update-desktop-database > /dev/null 2>&1 || update-desktop-database "$data/applications" > /dev/null 2>&1 || true
  echo "Installed $image and its entry in the menu. It needs GTK 4.14 or newer, and WebKitGTK 6 for its browser."
}

if [ "$(uname -s)" = Linux ]; then
  case "${KAJI_INSTALL:-}" in
    app) ;;
    cli) install_cli; exit 0 ;;
    "") has_desktop || { install_cli; exit 0; } ;;
    *) stop "KAJI_INSTALL is app or cli" ;;
  esac
  # Arch may have dpkg as a tool, but does not install from it.
  if command -v pacman > /dev/null 2>&1 || ! command -v dpkg > /dev/null 2>&1; then
    install_appimage
    exit 0
  fi
fi

