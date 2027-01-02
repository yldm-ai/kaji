# Agent Note: Agents of a system service have the slice

Status: implemented

## Problem

A Windows computer whose daemon runs in WSL2 went offline on 2027-01-01 for ten minutes, while SSH to Windows worked: `failed to WebSocket dial: … Get "http://127.0.0.1:6767/ws": EOF`. The port was forwarded into a virtual machine that was gone.

- Four sessions compiled and tested at once. The last lines of the kernel show 12 GB of anonymous memory of 16 GB, 12 MB of 4 GB of swap free, and failed allocations for new channels to Windows. Seconds later the journal ends without a shutdown. That the lack of memory ended the machine follows from this; no line says it.
- The daemon is a service of the system that runs as root. Such a service has no `XDG_RUNTIME_DIR` and no message bus of a user, so `userSystemd` found nothing, and [the slice of the agents](../architecture/2026-12-27-agents-have-a-slice-of-their-own.md) did not exist. All builds were in the cgroup of `kaji.service`, and the log said nothing.
- Nothing above it had a limit, so [the limit for agents](2026-12-30-agents-stay-within-the-users-memory.md) would not have applied either.
- Three sessions lost their turn with the machine and stayed at `waiting_input`.

## Decision

- **A daemon of root without a systemd of the user asks that of the system**, over `/run/systemd/private` (`systemdConn` in `packages/daemon/agents/agentworker/slice_linux.go`). Slice, scopes, CPU and memory work as they do for a user.
- **In WSL the memory of the virtual machine is a limit that agents and daemon share**: `capMemory` gives `kaji-agents.slice` seven eighths of it. The kernel then ends one build, and the conversation says so.

## Alternatives considered

- **Set `XDG_RUNTIME_DIR=/run/user/0` for the service**: the systemd of root's user runs only while root has a session or lingers, and each computer would have to be set up by hand.
- **Give every computer the limit**: the earlier notes decided against it. Elsewhere the kernel ends one program and the computer goes on. A day later it turned out that it goes on only after minutes without an answer, and [every computer has the limit](2027-01-02-the-daemon-keeps-its-memory.md).
- **Fewer sessions on such a host**: placement looks at the memory before a build begins, not at what it takes later.

## Consequences

- A limit on `kaji.service` no longer holds the agents of such a daemon. It belongs on `kaji-agents.slice`, without `--user`.
- The limit does not count swap, which agents can still fill.
- WSL stops a distribution without a `wsl.exe` after 15 seconds, and does not start it again after a crash. That is set up in Windows, and `docs/install.md` says how.
- The file cache can still leave no 512 KB in one piece for the channel that a new `wsl.exe` needs, which then ends with `WSAETIMEDOUT`. `vm.min_free_kbytes=524288` helped on the computer of the report. Kaji does not set it.

## Verification

- `TestOwnSliceHoldsAWorkerAndItsPrograms` and `TestLimitSliceFollowsTheLimitAboveIt` run as a service of the system too. They skip that part unless root runs them. They passed as root in the WSL2 of the report.
- There a daemon with this change, started as a system service with a home of its own, put its worker into `/kaji.slice/kaji-agents.slice` with a `MemoryMax` of seven eighths of the memory.
- Not run: filling the memory of that virtual machine again.
