# Agent Note: Agents stay within the user's memory

Status: implemented

## Problem

A host of the fleet answered late or not at all for over an hour while two agents built, and two rollouts gave up on it after 20 minutes each. It was looked at while that happened, on 2026-12-30:

- It is a Debian 13 server with 64 GB that also runs CI and virtual machines. The administrator gave the user of Kaji `MemoryHigh=7G` and `MemoryMax=8G` on `user-1001.slice`.
- Three builds held 6.6 GB of anonymous memory. The kernel took the pages of programs back and read them again, at 8 GB/s, with half of all time lost to waiting for the disk. One compiler had used 11 minutes of CPU in 28. Nothing was ended, because the use stayed between `MemoryHigh` and `MemoryMax`.
- The daemon was in the same cgroup as the builds, although [agents have a slice of their own](../architecture/2026-12-27-agents-have-a-slice-of-their-own.md). The server has no `dbus-user-session`, so there is no message bus of the user, and Kaji took that for a system without systemd. The log said nothing.
- Placement saw a computer with 29 GB available and gave it the second build.

## Decision

- **Without a message bus Kaji talks to systemd directly**, over `$XDG_RUNTIME_DIR/systemd/private`, as `systemctl --user` does (`userConn` in `packages/daemon/agents/agentworker/slice_linux.go`). The limits for the CPU use the same connection.
- **A limit that agents and daemon share gives the agents a lower one**: `capMemory` sets `MemoryMax` of `kaji-agents.slice` to seven eighths of the lowest `memory.high` or `memory.max` above it. It is set at run time and follows the limit above. What the administrator set for the slice stays, and so does a slice with a `MemoryHigh`. Without a limit above, it is seven eighths of the computer's memory since [the daemon keeps its memory](2027-01-02-the-daemon-keeps-its-memory.md).
- **It is `MemoryMax`, not `MemoryHigh`**: above it the kernel ends a build, and the conversation says so. Above `MemoryHigh` it would only slow all of them down, which is what happened here.
- **The memory of a computer is what its limits allow**: `readMemory` in `packages/daemon/system/resources` returns the lowest limit as the total, and what the limits leave as available. Placement, the warning about low memory and the status of a host all use it.
- **One reader for the limits**: `packages/daemon/internal/memlimit`, which the budget of a rollout used before under another name.

## Alternatives considered

- **Ask for `dbus-user-session` in the install guide**: it needs root, and a host without it would go on failing silently.
- **`MemoryLow` or `MemoryMin` for the daemon**: a protection counts only as far as every cgroup above has it too, and the slice of the user belongs to root. [The daemon keeps its memory](2027-01-02-the-daemon-keeps-its-memory.md) does it after all, and asks root for the rest.
- **Move the daemon out of the user's slice**: it would leave the limit that the administrator chose.
- **Limit the agents to a share of the computer everywhere** (done since 2027-01-02): without a limit above, the kernel's own handling is what the administrator asked for, and [the note on the slice](../architecture/2026-12-27-agents-have-a-slice-of-their-own.md) decided against it.

## Consequences

- A host with a limit shows that limit as its memory, and takes fewer sessions than before.
- A limit on `kaji-agents.slice` alone is not counted by placement: the daemon is not below it.
- Terminals and scripts of the user are not in the slice and can still fill the shared limit.

## Verification

`TestOwnSliceHoldsAWorkerAndItsPrograms` and `TestLimitSliceFollowsTheLimitAboveIt` run with a real systemd, once over the message bus and once with only its own socket. `TestRoomAndLimit` reads made-up limits.
