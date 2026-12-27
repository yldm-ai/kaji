#!/bin/sh
# Runs a tool of the Go toolchain (go build -toolexec) once one of the build slots of this host is free. The tool keeps the slot through the lock on descriptor 9, which ends with it. Whatever is wrong with the slots, the tool runs.
case "${1##*/}" in
compile | link | vet | cgo) ;;
*) exec "$@" ;;
esac
# The go command asks for the version of a tool before it builds anything.
[ "$2" = "-V=full" ] && exec "$@"
command -v flock >/dev/null 2>&1 || exec "$@"
dir=${0%/*}
while :; do
	n=
	[ -r "$dir/jobs" ] && read -r n <"$dir/jobs"
	case "$n" in
	'' | *[!0-9]*) exec "$@" ;;
	esac
	i=1
	while [ "$i" -le "$n" ]; do
		[ -r "$dir/$i" ] || exec "$@"
		exec 9<"$dir/$i"
		flock -n 9
		case $? in
		1) ;;
		*) exec "$@" ;;
		esac
		i=$((i + 1))
	done
	exec 9<&-
	sleep 0.1
done
