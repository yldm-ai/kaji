# Agent Note: Work leaves an overloaded host

Status: implemented

## Problem

Placement looks at a host once, when work starts. Builds, other programs or several sessions that begin to compile can overload it afterwards. The work then stayed there while other hosts were idle, and a new cloud node did not help it either. Only `kaji cluster drain --move` moved sessions, by hand and only idle ones.

## Decision

- **The control computer watches and the overloaded host acts.** The control computer reads all loads [every few seconds anyway](../bug-fix/2026-12-26-placement-counts-the-load-now.md). It asks a host (`placement.relieve`) with the list of hosts that have room, and that host chooses the session, since only it knows what a session is tied to.
- **Overloaded means at the CPU or memory cap for 3 minutes** (`placement.Strain`). The load average counts only where the CPU reading is missing, as for new work. A full disk does not count, because a moved session leaves its worktree behind. The destination has a free slot, uses at most 75% of its caps, and nothing may be queued, as queued work gets the room first.
- **One session moves at a time, each at most once, and a host rests for 5 minutes after one.** The session that continues another lacks `kaji.placed` and has `kaji.continued-from`, so it is no candidate. Sessions cannot go back and forth.
- **Only work whose host was chosen automatically and freely moves** (`kaji.placed`). A session is left alone when it has a label that is not known to be harmless, someone waits for the end of its turn, it waits for somebody, or it has a parent, children, subagents, background commands, a goal, limits or a queue (`relocatableLocked`). The rule lists what may leave, so that a new kind of tie keeps a session until somebody thinks about it.
- **The turn is cut, and the idle session moves as any other (`handlers_move.go`).** The session with the youngest turn goes first, as it loses least. Both sides get a message that says what happened.
- **In between the session reads as waiting** (`WaitingOn` without content), so no parent, board or notification takes the cut for the end. The mark of a restart (`resume_on_startup`) is set before the cut, so a daemon that ends during the move goes on with the work. `kaji.go-on-there` stays on the moved session until the other host has the message, and the next daemon sends it again under the same message ID.
- **A session with full access moves only to a host that gives it full access** (`SessionImportPreflightResponse.fullAccess`). Unattended work would otherwise stop at its first question.
- **A session moves through the control computer where its host does not reach the destination** (`peer` in `fleet_entry.go`), on [the way that devices take to the whole fleet](../architecture/2026-12-27-every-computer-opens-the-fleet.md). Only the control computer is linked to cloud nodes, which often have most of the room. At first only direct links counted, and in one day 21 of 40 attempts on the live fleet ended with `connected host "…" not found` and none moved a session.
- **`placement.keep_sessions` turns it off for a host.**

## Alternatives considered

- **Move idle sessions only**: nothing is cut. An idle session takes no CPU, so it relieves nothing.
- **Wait for the end of the turn**: nothing is lost. Turns of unattended work last for hours, and the overload is now.
- **Move the process with its memory**: the turn would go on in place. Agents are processes of third parties with open connections, and the hosts have different systems.
- **Pause sessions on the host instead**: no transfer. The work would wait beside idle hosts.
- **Let each host decide by itself**: no control computer needed. Two overloaded hosts would choose the same destination, and a worker does not know the load of the others.

## Consequences

- A cloud node does not know the rest of the fleet, so its own sessions still cannot leave it.
- A command that ran at the moment of the cut is lost, and files outside the worktree or ignored by Git stay behind. The agent is told to look at the state first.
- A wait for the session through the daemon, as `kaji run` has one, goes on at the other host (`followMoved`) and gets the end of the work there. The live output of the command stops at the move. A session that something inside its daemon waits for, such as a parent session or a bot, does not move.
- A daemon that predates the request answers that it does not know it, and is left alone. One that predates `fullAccess` gets no session with full access.
- A host overloaded by something other than Kaji gives its sessions away one by one and stays overloaded.

## Verification

`TestWorkLeavesAnOverloadedHost`, `TestWorkGoesOnHereWhenItCannotLeave` and `TestOnlyWorkThatMayLeaveIsMoved` in `packages/daemon/server` use two real daemons with a linked repository, and `TestWorkLeavesForAHostThatOnlyTheControlComputerReaches` a third one as the control computer between them. `TestOverloaded` and `TestStrainHasToLast` in `packages/daemon/fleet/placement` cover the decision. On 2026-12-30 two daemons of this build ran on one Mac, each with a home of its own, and a real agent (`everyapi-claude`) appended a number to an uncommitted file every 15 seconds. The CPU cap of its host was set to 1%. After 3 minutes the session moved within 3 seconds with 13 lines in the file, and went on by itself. The file ended with 1 to 24 in order, without a gap or a repeat, and the `kaji run` that had started the session ended with the result from the other host. That build was the one before `main` with #1797 was merged in. Both daemons shared one machine, so a move over a slow network was not measured.
