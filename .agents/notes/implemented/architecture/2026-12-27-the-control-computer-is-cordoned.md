# Agent Note: The control computer is cordoned

Status: implemented

## Problem

The control computer of a fleet reached a load average of 175 on 20 cores and 97% of its memory, from dozens of compilers, linkers and vet runs of sessions that had gone on there, although its owner wanted no tasks on it. Three gaps allowed it:

- Nothing made the control computer different from other hosts. Taints existed, but only those that somebody had configured, and it competed for placed work like every host.
- The caps were asked for new placed work only. After a restart of the daemon every session that it had cut or held went on at the same moment, whatever the load, and so did a session whose usage limit reset. An agent that created a session without naming a host got it on its own computer.
- The caps count sessions. One `go build` starts as many tools as there are cores, so a few sessions fill a machine that is far below its cap, before any reading shows it.

## Decision

**The control computer has the taint `control`** (`protocol.ControlTaint`) without being configured, as long as it has another enabled host. It is part of the caps that a host reports, so placement, reservations, swarms and the status page treat it like any other taint. `placement.control_work: true` lifts it.

What the cordon holds back is what nobody chose this computer for:

| Start | On a cordoned computer |
| --- | --- |
| work with `--on auto`, swarm tasks | only with the toleration `control` |
| `create_session` of an agent without `server_id` | refused, with the way to go on |
| a session that goes on after a restart or a usage limit | waits, unless it tolerates `control` |
| a paused or failed swarm worker | waits, unless its task tolerates `control` or names the host |
| a prompt sent to a session, a session created on a host by name | starts |
| schedules, boards, workflows and bots set up there | start |
| a turn that runs, its queue and its goal | goes on |

A session keeps its tolerations in the label `kaji.tolerations`. Placement and swarms write it, naming the host in `create_session` counts as tolerating it, and subagents take it over.

**A session that goes on by itself needs a slot, on every host** (`session.Admission`). It takes a reservation of the gauge, as new work does, for the 30 seconds until its work shows in the readings. One without room keeps its mark or its place in the queue and asks again every 5 seconds. A prompt takes the place of the continuation. A person's own queued prompt needs a slot after a restart, but no toleration.

**The Go build tools of all sessions share the build slots of the host** (`packages/daemon/buildslots`). `GOFLAGS` of an agent gets `-p` and a `-toolexec` script that waits for the lock on one of N files. N is `placement.build_jobs`, or what fits below the caps at two cores and 2 GB per tool. It is halved while the load average is above 1.5 per core and is 1 while the memory is at its cap. The script runs the tool whenever anything about the slots is wrong, and the build cache is the same with and without it.

**A swarm respects the caps for CPU, memory and load also for its only worker**, which used to start in any case.

**The digest says why** in `hosts[].why`: the taint or the cap with its numbers, and how many sessions wait to go on. Placement is no longer part of what makes a digest news, as it holds the load.

## Alternatives considered

- **Let the owner set a taint**: no new default. That was possible, and the computer was overloaded all the same, because taints did not concern sessions that go on. A default also follows the role when `kaji control promote` moves it.
- **`placement.disabled` on the control computer**: exists already. No work could tolerate it, and it says nothing about sessions that go on.
- **Hold back every turn on a cordoned computer**: the strictest reading. It would silence the session that manages the fleet from there and refuse people who chose the computer.
- **Move the sessions away**: they would go on elsewhere. A move takes commits, credentials and a checkout along and can fail half-way, so it stays a decision of a person or an agent.
- **A cgroup with a CPU quota**: bounds every program. It needs rights that a daemon of a user does not always have, and too little memory would kill tools instead of making them wait.
- **`GOMAXPROCS` or `-p` for each session**: no script. Each session would get its share of the worst case and build slowly on an idle host, and the sum would still grow with the sessions.
- **The `kaji` program in place of the script**: works on every system. It takes 0.15 s of CPU to start, once per package.

## Consequences

- A fleet whose control computer is also somebody's workstation gets no automatic work there any more, and sessions on it that a restart cut wait for a prompt. `placement.control_work: true` brings the former behavior back.
- A session that manages the fleet from the control computer needs the label `kaji.tolerations=control` to go on by itself after a restart.
- A host that something else keeps busy does not take up its sessions until the load falls. The digest shows how many wait.
- The slots are shared on Linux with `flock` only. Elsewhere, and for a home with spaces in its path, each go command is bounded by itself. Compilers of other languages and test programs are not bounded, except that `-p` limits the packages that `go test` runs at once.
- An agent process that runs while the daemon is updated keeps its former environment until it starts again.

## Verification

`packages/daemon/server/cordon_test.go` covers placement, tolerations, `create_session` and admission, `packages/daemon/session/admission_test.go` the wait of a cut session, and `packages/daemon/buildslots` the shared slots. The control role itself is in [a fleet has one control computer](2026-12-27-one-control-computer.md), and the caps are in [placement counts the load now](../bug-fix/2026-12-26-placement-counts-the-load-now.md).
