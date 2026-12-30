# Goes ahead of every script that is streamed to a host. Kaji runs only in WSL on a Windows computer, whose sshd starts the shell of Git for Windows, MSYS2 or Cygwin: there the rest of the stream, with the arguments, goes to a shell in the distribution instead. Elsewhere, and on a Windows computer without a distribution, nothing happens and the script runs where it is.
# It is one command, which the shell reads in full before it runs, so that what follows is still on stdin.
case "$(uname -s)" in
MINGW* | MSYS* | CYGWIN*)
	# Neither paths among the arguments nor the answers of wsl.exe are translated.
	export MSYS_NO_PATHCONV=1 MSYS2_ARG_CONV_EXCL='*' WSL_UTF8=1
	# The wsl.exe on the PATH may be an alias of the Store, which does not start over SSH.
	wsl="${PROGRAMFILES:-}/WSL/wsl.exe"
	[ -x "$wsl" ] || wsl=wsl.exe
	# An older wsl.exe answers in UTF-16 all the same.
	distros=$("$wsl" --list --quiet </dev/null 2>/dev/null | tr -d '\000\r\376\377')
	running=$("$wsl" --list --quiet --running </dev/null 2>/dev/null | tr -d '\000\r\376\377')
	# The default distribution comes first. One that runs and has a Kaji home goes before it; those that do not run are not started to look.
	distro='' home=''
	while IFS= read -r name; do
		case "$name" in '' | docker-desktop* | rancher-desktop* | podman-*) continue ;; esac
		[ -n "$distro" ] || distro=$name
		[ -z "$home" ] || continue
		case "
$running
" in *"
$name
"*) "$wsl" --distribution "$name" --exec sh -c '[ -d ~/.kaji ]' </dev/null >/dev/null 2>&1 && home=$name ;; esac
	done <<DISTROS
$distros
DISTROS
	if [ -n "$distro" ]; then
		# The arguments go through stdin as well, since wsl.exe has its own way with quotes and empty ones. cd leaves the Windows folder.
		{
			echo cd
			if [ "$#" -gt 0 ]; then
				printf 'set --'
				printf ' %q' "$@"
				echo
			fi
			cat
		} | "$wsl" --distribution "${home:-$distro}" --exec "$([ "$#" -gt 0 ] && echo bash || echo sh)" -s
		exit $?
	fi
	;;
esac
