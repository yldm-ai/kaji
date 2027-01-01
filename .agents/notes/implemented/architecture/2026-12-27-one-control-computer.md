# Agent Note: A fleet has one control computer

Status: implemented

## Problem

Every daemon of a fleet did the work of a control plane. Each kept a link to every other one, 30 in a fleet of six, asked all of them for their load every three seconds, chose hosts for new work with a view of its own, and copied the task records of all others. Two daemons that placed work at the same moment did not know of each other. The control center was a setting that any number of daemons could have, and the issuer of credentials another. Nobody could say which computer was in charge, and `kaji cluster load` had as many answers as there were computers.

## Decision

One daemon of a fleet is the control computer (`hub.Fleet.Control`). The others run sessions, report to it and ask it.

- **Only there**: the placement engine that follows other hosts, the control center with its digest and rollout events, the copies of the task ledger, the issuing of credentials, and a standing link to every host.
- **On every daemon**: its own sessions, terminals, scripts, schedules, boards and event webhook, its own load and reservations, and the list of hosts.
- **Which one it is** travels with the fleet, as a third time beside those of joining and removal in `fleet_members` (`control_at`). The highest wins, so all agree in whatever order they hear of it, and a former control computer that comes back steps down. The first daemon on which a user adds a host takes the role, or the one where `control_center.enabled` is set. Promotion turns that setting on as well, which is no choice of its own: the latest promotion counts.
- **A worker keeps one link**, to the control computer. Another host gets one when it is used, for a session move, a mirror or a route, and loses it after five minutes without use. What the control computer sees of the hosts comes with the fleet exchange, so host lists are the same everywhere.
- **New work** that can run anywhere goes to the control computer as `placement.place.request`. It chooses, reserves and creates the workspace there, or answers `here`, and the asking daemon creates it from its own request. Both keep a receipt, the asking one before it sends, so a repeated request finds the same workspace.
- **Questions about the fleet** (load, status page, tasks, control status and sessions, issued credentials) are passed on by a worker, which replaces the host IDs by its own. A daemon never passes on what came over a link, so two that disagree about the role cannot ask each other in a circle.

### When the control computer is gone

Nothing that runs depends on it, and [work that waits there](../bug-fix/2027-01-01-waiting-work-follows-the-control-computer.md) goes on without it. A worker starts new work itself and says so in `placedBecause`, drops the last report and links to the other hosts directly. It does the same when another daemon answers at the address of the control computer, such as after an installation from scratch, and shows that link as refused with the reason, whatever the last report said (`TestARefusedControlComputerIsNotOnline`). `kaji control promote` on any other computer moves the role, except on one with the [role `worker`](../feature/2026-12-27-hosts-have-a-role.md). The settings that belong to one computer do not move: the webhook, node credentials, cloud pools and `kaji rollout watch`. A former control computer therefore tells its own webhook once, with `control.moved`, which computer it is now, as soon as it hears of it. A receiver that only stops getting events looks like a quiet fleet: after a move, the old receiver got nothing more and nobody was told. A report of events that were 25 hours late most likely came from its file, which is not proven. Readers no longer depend on that: [they follow the control computer](../bug-fix/2026-12-29-readers-follow-the-control-computer.md). A node accepts credentials from the new control computer in place of those of the former issuer, which then issues no more and lets what it issued expire.

### A standby

A user can name a standby (`placement.standby`). It promotes itself when it has not reached the control computer for 3 minutes, more than half of the fleet has lost it too, and no computer that answers still reaches it. It asks each one with `control.seen.request`; a daemon too old for that does not count as a vote. This answers what speaks against an election: only a computer that a person prepared takes the role, and a laptop that sleeps or a cut network does not form a majority. A fleet of two has none, so there a person decides. The role does not go back by itself.

## Alternatives considered

- **Elect a new control computer among all**: no command after a failure. A partition or a laptop that sleeps would move the role, and with it the webhook and the right to issue credentials, to a computer that is not set up for them. Avoiding two at once takes a quorum, which a fleet of two does not have. Work goes on without the role, so waiting for a person costs little.
- **A list of hosts on the control computer only**: no merging of members. Workers could not find each other, or a new control computer, once it is gone. The list is small and rarely changes, so [every daemon keeps it](../feature/2026-12-26-joining-once-meshes-the-fleet.md).
- **Let workers refuse new work while the control computer is away**: every placement would have one author. A restart of one computer would then stop all others.
- **Route all traffic between hosts through the control computer**: workers would need no other link at all. Mirrors and moves carry whole repositories, which would cross its network twice.
- **Pass the webhook on to the new control computer**: readers would notice nothing. The address is often one of the old computer itself (`127.0.0.1`), where the new one has another program or none.
- **Have `kaji control follow` warn about a file that nobody feeds**: it needs no event. In the file, a quiet fleet and a receiver that was left behind look the same.
- **A separate control program**: a clear border. It needs its own service, updates and storage on a computer that has a daemon with all of that already.

## Consequences

- A host that the control computer cannot reach gets no work from others. A worker that reaches it still lists it as online, keeps its own link and can move sessions there.
- Work goes only to hosts that the asking daemon can reach too, because whoever asked follows it from there. It reaches cloud nodes, and hosts whose password only the control computer has, through that one ([every computer opens the whole fleet](2026-12-27-every-computer-opens-the-fleet.md)). A new cloud node is only created for work that was asked for on the control computer, as it costs money.
- A host with a password known to one worker only gets no automatic work.
- Placement of work that a worker was asked for takes one more round trip.
- During a cut network, the part with the majority gets a new control computer while the old one goes on in the other part. It steps down when they meet again, as after a promotion by hand.
- A daemon of an earlier version never has the role and places work as before. While a fleet is updated, `control_center.enabled` gives the role to its computer as soon as that one has the new version, also when another took it a moment earlier.

## Verification

`TestTheFormerControlComputerTellsItsReceiver` moves the role while the former control computer runs and while it is away.

`packages/daemon/server/control_role_test.go` runs three hosts: work asked for on a worker that goes to a third host, to the control computer and back to the worker, repeated requests, the loss of the control computer, promotion, two promotions in a row, and the return of the former one. `TestAStandbyTakesOver` and `TestAStandbyOfTwoWaitsForAPerson` cover the standby, and `TestTheControlComputerReplacesAnotherIssuer` covers credentials.
