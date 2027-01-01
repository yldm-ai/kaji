# Agent Note: The process list never waits on a Mac

Status: implemented

## Problem

On a MacBook Pro with a load of about 200, `ps`, the resource monitor and the clean-up of the daemon stood still for more than ten minutes. macOS answers `sysctl kern.proc.all`, `kern.proc.uid` and `kern.proc.pid` only after it has taken the lock of every process it lists, and a process that is in the middle of `exec` holds its lock until all its other threads have ended. Threads of the lowest priority got no processor time under that load, so one program that replaced itself held up everybody who asked for the list. SIGKILL does not end such a process earlier.

`ps` and gopsutil's `Processes`, `Pids`, `Children`, `Ppid`, `Name` and `CreateTime` all go through these calls. With several of them waiting in the daemon, readings of the load, the decision to put off work, the search for left-behind processes, and a new daemon that takes over from the old one wait as well.

## Decision

`packages/daemon/internal/proctable` reads the table on macOS with `proc_listpids` and `proc_pidinfo`, which never take that lock. The flavor `PROC_PIDTBSDINFO` gives everything about the processes of the own user, `PROC_PIDT_SHORTBSDINFO` the parent, the group and the name of all others. Both leave out zombies unless they are asked for them, and the clean-up has to know that a zombie is no build that runs. On other systems the package asks gopsutil, which reads `/proc` there and does not have the problem.

Code of the daemon that runs on macOS asks this package for processes. `callers_test.go` refuses calls of gopsutil that list processes or children, and `kern.proc` by name, anywhere else in the daemon.

## Alternatives considered

- A time limit around the calls of gopsutil. Go cannot take back a thread that waits in the kernel, so every reading would leave one more thread behind, and the reading would still be missing.
- Reading less often. A single waiting call is enough to hold up whoever needs the answer.
- Patching gopsutil. It gets the whole `kinfo_proc` from one call on purpose, and the fields of processes of other users are not available without it. The daemon does not need these.

## Consequences

- A process of another user has no start time and no foreground group in the table, unless the daemon runs as root. Its callers only use these for processes of the own user.
- The kernel keeps 31 bytes of a name, and 15 for processes of other users.
- The daemon's own replacement does not wait for such threads either, see [the replacement of the daemon](2027-01-01-no-idle-thread-holds-up-the-replacement.md). Other programs still can.

## Verification

- `go test ./internal/proctable ./system/resources ./system/gc ./release/selfupdate ./workspace/terminal ./release/devrelease` in `packages/daemon` on macOS.
- While a process hung in `exec` on the MacBook Pro, `ps` and `sysctl kern.proc.all` did not answer, and `proc_listpids` with `proc_pidinfo` read the whole table at once.
