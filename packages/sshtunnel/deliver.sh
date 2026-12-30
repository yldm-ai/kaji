# Installs a kaji build beside the others of a host's Kaji home and runs it, streamed over `ssh <host> bash -s -- <args>`. The running daemon is left to that build.
# Arguments: <name> <size> <sha256> <source> <home> <kaji arguments...>
#   source "stdin":           the binary follows this script on stdin from byte 0.
#   source "resume:<offset>": the remaining bytes after <offset> follow this script on stdin and append to the partial file.
#   source "url":             a line with the address to download the binary from follows this script on stdin. It is a line and not an argument because it may be signed, and other users of the host can see arguments.
#   source "installed":       it was delivered before; prints MISSING (or "MISSING <offset> <sha256>" when a partial transfer exists) when it is not there or differs.
#   home:                     the Kaji home to install to and to run the build for; empty for the default one.
# Prints "ERROR <code> <detail>" when it cannot install the build, and otherwise what the build prints.
# Everything runs inside main, which bash parses in full before it reads the streamed binary.
set -u
umask 077

main() {
	name=$1 size=$2 want=$3 source=$4 home=$5
	shift 5
	# The daemon of this host is meant, whichever one the user's shell points kaji at.
	unset KAJI_HOST
	home="${home:-${KAJI_HOME:-$HOME/.kaji}}"
	builds="$home/daemon-builds"
	dir="$builds/versions/$name"
	bin="$dir/kaji-cli"
	partial="$builds/.partial-$want"

	if [ "$source" = "installed" ]; then
		if [ ! -x "$bin" ] || [ "$(sha256 "$bin")" != "$want" ]; then
			if [ -f "$partial" ]; then
				psize=$(file_size "$partial")
				if [ "$psize" = "$size" ] && [ "$(sha256 "$partial")" = "$want" ]; then
					mkdir -p "$dir" && chmod 700 "$partial" && mv -f "$partial" "$bin" || fail install_failed "cannot move $partial"
					clean_partials "$builds" ""
				elif [ "$psize" -gt 0 ] 2>/dev/null && [ "$psize" -lt "$size" ] 2>/dev/null; then
					printf 'MISSING %s %s\n' "$psize" "$(sha256 "$partial")"
					return 0
				else
					rm -f "$partial"
					echo MISSING
					return 0
				fi
			else
				echo MISSING
				return 0
			fi
		fi
	elif [ "$source" = "url" ]; then
		mkdir -p "$dir" || fail install_failed "cannot create $dir"
		tmp="$builds/.receiving.$$"
		trap 'rm -f "$tmp"' EXIT
		IFS= read -r url || fail download_failed "no address"
		configure_proxy
		if [ -n "${rollout_proxy:-}" ]; then
			echo "PROGRESS downloading build via host proxy"
		else
			echo "PROGRESS downloading build directly from signed URL"
		fi
		download
		have=$(sha256 "$tmp")
		[ "$have" = "$want" ] || fail checksum_mismatch "got $have, want $want"
		# A daemon that cleans up during a long transfer may have removed the empty directory.
		mkdir -p "$dir" && chmod 700 "$tmp" && mv -f "$tmp" "$bin" || fail install_failed "cannot move $tmp"
		clean_partials "$builds" ""
	else
		mkdir -p "$dir" || fail install_failed "cannot create $dir"
		clean_partials "$builds" "$partial"
		case "$source" in
		resume:*)
			offset=${source#resume:}
			psize=$(file_size "$partial")
			if [ "$psize" != "$offset" ]; then
				fail install_failed "partial size $psize does not match offset $offset"
			fi
			rem=$((size - offset))
			head -c "$rem" >>"$partial" || fail install_failed "cannot write $partial"
			;;
		*)
			head -c "$size" >"$partial" || fail install_failed "cannot write $partial"
			;;
		esac
		got=$(file_size "$partial")
		if [ "$got" -ge 0 ] 2>/dev/null && [ "$got" -lt "$size" ] 2>/dev/null; then
			[ "$got" -eq 0 ] && rm -f "$partial"
			fail transfer_incomplete "received $got of $size bytes; partial kept for resume"
		fi
		have=$(sha256 "$partial")
		if [ "$have" != "$want" ]; then
			rm -f "$partial"
			fail checksum_mismatch "got $have, want $want"
		fi
		# A daemon that cleans up during a long transfer may have removed the empty directory.
		mkdir -p "$dir" && chmod 700 "$partial" && mv -f "$partial" "$bin" || fail install_failed "cannot move $partial"
		clean_partials "$builds" ""
	fi
	# Cleanup leaves recent builds alone.
	touch "$bin" "$dir"
	# A lost connection must not end the build while the daemon changes to it.
	trap : HUP PIPE TERM
	"$bin" --home "$home" "$@" </dev/null
}

clean_partials() {
	for p in "$1"/.partial-*; do
		[ -e "$p" ] || continue
		[ "$p" = "$2" ] && continue
		rm -f "$p"
	done
}

file_size() {
	if [ ! -f "$1" ]; then
		echo 0
	elif command -v wc >/dev/null 2>&1; then
		wc -c <"$1" | tr -d '[:space:]'
	elif command -v stat >/dev/null 2>&1; then
		stat -c%s "$1" 2>/dev/null || stat -f%z "$1" 2>/dev/null || echo 0
	elif command -v perl >/dev/null 2>&1; then
		perl -e 'print((-s $ARGV[0]) // 0)' "$1"
	else
		echo -1
	fi
}

# download fetches $url to $tmp. Its messages leave the address out.
download() {
	if command -v curl >/dev/null 2>&1; then
		# --continue-at makes a retry resume a partial signed asset instead of starting over.
		# With --retry, curl 8.14 of macOS ends with status 0 when the server refuses.
		err=$(printf 'url = "%s"\n' "$url" | curl -fsSL --globoff --retry 5 --retry-all-errors --continue-at - --connect-timeout 15 --speed-limit 1000 --speed-time 30 --max-filesize "$size" -o "$tmp" --config - 2>&1) && [ -s "$tmp" ] || fail download_failed "$(printf '%s' "$err" | tr '\n' ' ')"
	elif wget --version >/dev/null 2>&1; then
		printf '%s\n' "$url" | wget -q -T 30 -O "$tmp" -i - 2>/dev/null || fail download_failed "wget ended with status $?"
	else
		# The wget of BusyBox takes an address only as an argument.
		fail no_downloader "neither curl nor GNU wget is installed"
	fi
}

# The SSH login shell does not inherit the daemon service environment. Read the
# non-secret proxy address from the daemon config so rollout downloads follow
# the same route as self-update and agents. Passwords are kept out of config by
# the daemon; an environment-provided proxy remains available when no setting
# exists there.
configure_proxy() {
	config="${home}/config.yaml"
	rollout_proxy=""
	rollout_bypass=""
	configured_proxy=0
	if [ -r "$config" ]; then
	rollout_proxy=$(awk '
		/^proxy:[[:space:]]*$/ { in_proxy=1; next }
		in_proxy && /^[^[:space:]]/ { in_proxy=0 }
		in_proxy && /^[[:space:]]+url:[[:space:]]*/ { sub(/^[[:space:]]+url:[[:space:]]*/, ""); gsub(/[[:space:]]+$/, ""); gsub(/^['"'"']|['"'"']$/, ""); print; exit }
	' "$config")
	rollout_bypass=$(awk '
		/^proxy:[[:space:]]*$/ { in_proxy=1; next }
		in_proxy && /^[^[:space:]]/ { in_proxy=0 }
		in_proxy && /^[[:space:]]+bypass:[[:space:]]*/ { sub(/^[[:space:]]+bypass:[[:space:]]*/, ""); gsub(/[[:space:]]+$/, ""); gsub(/^['"'"']|['"'"']$/, ""); print; exit }
	' "$config")
	[ -n "$rollout_proxy" ] && configured_proxy=1
	fi
	# If the daemon has no explicit setting, preserve the proxy inherited from
	# the host service or login environment and report that route as well.
	if [ -z "$rollout_proxy" ]; then
		rollout_proxy="${HTTPS_PROXY:-${https_proxy:-${ALL_PROXY:-${all_proxy:-}}}}"
	fi
	if [ "$configured_proxy" -eq 1 ]; then
		export HTTP_PROXY="$rollout_proxy" HTTPS_PROXY="$rollout_proxy" ALL_PROXY="$rollout_proxy"
		export http_proxy="$rollout_proxy" https_proxy="$rollout_proxy" all_proxy="$rollout_proxy"
		if [ -n "$rollout_bypass" ]; then
			export NO_PROXY="$rollout_bypass" no_proxy="$rollout_bypass"
		fi
	fi
}

fail() {
	printf 'ERROR %s %s\n' "$1" "$2"
	exit 1
}

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{print $1}'
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | awk '{print $1}'
	else
		openssl dgst -sha256 -r "$1" | awk '{print $1}'
	fi
}

# Keep this the last line: bash reads it whole before main runs, so the streamed binary starts right after it.
main "$@"; exit $?
