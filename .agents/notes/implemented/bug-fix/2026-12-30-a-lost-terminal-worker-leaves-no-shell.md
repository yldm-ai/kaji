# Agent Note: A lost terminal worker leaves no shell

Status: implemented

## Problem

A worker owns the PTY of a terminal. When it dies, the kernel hangs up the PTY and most shells end by themselves. A shell that ignores SIGHUP stays behind, without a terminal that shows it. Its number is in the terminal's record, but the record also outlives a restart of the computer, after which that number can belong to any program. A daemon that hands its terminals to the next one closes the same connection that a dying worker closes.

## Decision

`reclaimDetachedShell` in `packages/daemon/workspace/terminal/worker_unix.go` ends the shell of a lost worker, under these conditions:

- The daemon did not detach on purpose, and the worker process is known to be gone. A live worker keeps its shell, whoever closed the connection, and a process that cannot be looked at counts as alive.
- The process is still the recorded shell: same boot, start time, session leader, executable, command line and terminal environment. When one of them cannot be read, nothing is killed.
- The shell had `shellHangupGrace` to end after the hangup. Only then it gets SIGKILL, so its own clean-up on SIGHUP runs. On Linux the signal goes to a handle opened before the checks, so a number given away in between does not redirect it.

Only the shell is killed, never its process group or session, so jobs started with `nohup` or `disown` go on. After `exec nohup program` the shell's process is that program, and it goes on too. Its executable can be the shell's own, as with `exec nohup bash job.sh` or where BusyBox is every command, but its command line differs from the recorded one. A shell that itself ignores SIGHUP, as with `trap '' HUP`, is ended.

The recorded executable is the path the shell was started from. Reading it from the new process can still give the worker's own path, which would make every later check fail. On macOS `/bin/sh` replaces itself with the shell that `/private/var/select/sh` names, so a shell recorded as `/bin/sh` is compared with that one.

The start time and the state of a process come from `proctable`, as [the process list never waits on a Mac](2026-12-31-the-process-list-never-waits-on-a-mac.md) asks for: a daemon that starts checks each record before it goes on.

A daemon that starts does not wait for the shells it reclaims, as each may take `shellHangupGrace`; a record stays until its shell has ended. A daemon that loses a worker while it runs removes the record in the same way, but only when the worker recorded its process and that is gone: otherwise another daemon may have taken the terminal over. It also keeps the record of a live worker whose socket is missing, because the worker opens the socket again and the next daemon needs the record. In a home that was moved the worker looks at the old path and cannot do so, therefore that record goes and the worker ends.

This adds to [a terminal that no daemon can find ends](2026-12-30-a-terminal-no-daemon-can-find-ends.md), where the worker is alive and ends its shell itself.

## Alternatives considered

- **Rely on SIGHUP alone.** It needs no code and is right for ordinary shells, but a shell that ignores it stays for good.
- **SIGKILL at once.** It is simpler, but cuts off a shell that is cleaning up on SIGHUP.

## Consequences

A shell that ignores SIGHUP lives up to two seconds longer than its worker, and its terminal shows its end that much later. Records of older workers have no start time or command line, so their shells are never killed. Neither is a shell whose executable was replaced by an update of the system, or one that was replaced with `exec bash`. A program that takes the shell's place with exactly its command line cannot be told from it.

## Verification

`TestOnlyTheRecordedShellIsEnded` starts from a process that fits its record and is ended, and changes one recorded thing at a time. `TestLostWorkerKeepsWhatIsToGoOn` kills real workers with jobs behind them. A test for a shell that ignores SIGHUP needs `set +m`: with job control the shell ends by itself without its terminal, and the test passes without any reclaim.
