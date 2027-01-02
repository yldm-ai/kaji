# Agent Note: Agents have a slice of their own

Status: implemented

## Problem

A daemon that runs as a systemd service has its agent workers, their agents and the builds those start in its own cgroup. On a computer that also runs virtual machines, the builds of two agents used all memory. Three things followed from the shared cgroup:

- `MemoryHigh=10G` on `kaji.service` slowed the daemon down together with the builds. It did not answer for 14 minutes, and a rollout waited for it.
- When the kernel ends one program of a service for its memory, systemd stops the whole service by default, so one build could end the daemon.
- A turn whose agent the kernel had ended said only `signal: killed`, or that the worker ended unexpectedly.

The builds also wrote their temporary files to `/tmp`, which is in memory on many Linux systems and counts as memory of the cgroup.

## Decision

- **One slice for all agents, one scope for each worker**: `ownSlice` in `packages/daemon/agents/agentworker/slice_linux.go` asks the user's systemd for a transient scope `kaji-agent-….scope` in `kaji-agents.slice` and moves the worker there, before it gets its first turn. The process stays the same child of the daemon with the same PID and socket, so a later daemon joins it as before.
- **A worker from before the update** is moved with everything it started when the new daemon attaches to it.
- **Kaji limits the memory to seven eighths of what [the agents share with the daemon](../bug-fix/2026-12-30-agents-stay-within-the-users-memory.md)**, which is [the computer's where nothing else is set](../bug-fix/2027-01-02-the-daemon-keeps-its-memory.md), and [one for the CPU](../bug-fix/2026-12-29-a-busy-computer-stays-online.md). The administrator gives the slice one, with `systemctl --user set-property kaji-agents.slice MemoryHigh=12G MemoryMax=16G`, and systemd keeps it.
- **The agent outlives its build**: the scope has `OOMPolicy=continue`, and so has the unit of `kaji daemon service install`.
- **The reason is in the conversation**: `memory.events` of the scope counts what the kernel ended. A turn that fails after that number grew says so, also when the worker itself was ended.
- **`TMPDIR=/var/tmp`** for a worker when it has no `TMPDIR`, `/tmp` is in memory and `/var/tmp` is not.
- **Without a user systemd**, as on macOS, on Windows and in most containers, nothing changes. When systemd refuses, the worker stays beside the daemon and the log says why.

## Alternatives considered

- **`systemd-run --user --scope` in front of the worker**: when it fails, the worker does not start at all, and it cannot move a worker that runs already.
- **`Delegate=yes` and cgroups made by the daemon**: that needs a new unit on every computer, and the daemon would have to do what systemd does.
- **A setting for the limit in `config.yaml`**: systemd has one already, with a file that survives restarts and shows in `systemctl status`.
- **Terminals and scripts in the slice too**: they are the user's own programs, and a limit for agents should not end them.

## Consequences

- `systemd-cgls --user` and `systemd-cgtop` show what each agent uses.
- The agents get less of the CPU than the daemon and never all of it, see [a busy computer stays online](../bug-fix/2026-12-29-a-busy-computer-stays-online.md).
- A unit installed before this change has no `OOMPolicy=continue` until `kaji daemon service install` runs again.
- The daemon module uses `github.com/coreos/go-systemd/v22`.

## Verification

`TestOwnSliceHoldsAWorkerAndItsPrograms` moves a program with its child to a scope with a real systemd, has the kernel end another child at a limit of 64 MB, and checks that the first one goes on and that the kill is counted. `TestCgroupCountsOnlyItsOwnKills` reads made-up files. An agent that works on Kaji and runs these tests has a scope already, in which the program would stay: the first test skips itself there, because its limit would end that agent and every build it runs.
