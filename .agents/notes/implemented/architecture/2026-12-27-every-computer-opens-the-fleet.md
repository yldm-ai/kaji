# Agent Note: Every computer opens the whole fleet

Status: implemented

## Problem

A phone that was paired with one computer of a fleet of six showed 3 of 15 running sessions. Three things kept the rest away. Passing a request on to another host needed the permission to manage the daemon, which a phone does not get. A daemon without the control center answered questions about sessions for itself only. And the app dialed another host by the address in the daemon's list, which is one for daemons: an `ssh://` target or a network that the phone is not in. Which computer a person had paired with decided what they saw.

## Decision

Every daemon is an entry to the fleet (`packages/daemon/server/fleet_entry.go`). It passes requests (`hub.route.call.request`) and whole sessions (`hub.route.open.request`) on to any host.

- **Rights travel along**: a device has on every host the rights that it has on its entry. The host that does the work checks them, because many depend on what a request holds. The entry puts them into the hello as `Envelope.Permissions`. That field only takes rights away, and no later hello on the connection gives them back. When they change on the entry, the sessions passed on end and open again.
- **The way there**: the entry goes directly, or through the [control computer](2026-12-27-one-control-computer.md) when the host does not answer it. One detour at most, so two daemons that disagree about the role cannot send a device in a circle.
- **Passing on waits for no exchange of the fleet**: every session that is passed on asks which computer is the control computer, under the lock of `hub.Fleet`. Nothing that leaves the process, such as `ssh -G` for the address of a host, runs under that lock. On a busy laptop those took seconds for each host, and it opened no session on any other computer although all were online.
- **Same answers everywhere**: the control computer names the hosts that only it reaches, and every entry lists them. A daemon without a control center to ask asks the hosts for their sessions itself, so the list stays whole while the control computer is away.
- **The app** opens a linked computer through the one that it entered by, as a session of its own (`HostEntry.Via`). It never dials an address from the list. Going on from there leads through the same entry again, not through a chain.
- **`ServerFeatures.FleetEntry`** says that a daemon follows the limit. A device with less than the owner's rights is not passed on to one without it, which would give it all.
- **A session ID names its computer**: new IDs are `<host>-se-<random>` (`protocol.SessionIDPrefix`), such as `pve3-se-1a2b3c4d`. IDs end up in Git refs, paths and shells, so only ASCII letters, digits and dashes of the name stay, and a name without any leaves the plain `se-`. Code must use `IsSessionID`, `ShortSessionID` and `SessionIDMatches` of `packages/protocol/session_id.go` instead of comparing with `se-`.
- **Reading a session and writing to it need no `--on`**: when an entry does not have the session of a full ID, it asks the host that the ID names, and then all others at once. The name is only a hint, because hosts get renamed and older IDs have none. A request that came over a host link is never searched for further, or it could go round in a circle. Titles and beginnings of IDs stay a matter of one computer.
- **The command line moves to the host**: the daemon says in `SessionSnapshot.ServerID` which host answered, and `cmdutil.DialClient` then opens a session with that host, as `--on` does. Most commands ask more than one thing about a session, such as `inspect` for its worker and `send` for the end of the turn. Passing on single requests would have to know all of them.

## Alternatives considered

- **Send every app to the control computer**: one view with little code. An app that is paired with one computer often cannot reach another, and the fleet would be out of sight whenever the control computer is.
- **Copy the sessions of all hosts to every daemon**: lists would be quick and complete without a request. Fifteen sessions stream constantly, every host would do the work of all, and approvals would still have to travel.
- **Check the rights on the entry**: hosts would need no change. The entry would need to know what each request of a newer host does, and paths are judged by the projects of the host that has them.
- **Allow devices only a list of harmless requests on other hosts**: a small change. Approving, starting work and reading files all belong to what a phone does, so the list would be nearly everything and wrong with each new request.
- **Keep dialing the address when it works**: one hop less on a desktop. The same press would then work or fail with the network, and the app would need credentials of other hosts, which daemons otherwise keep to themselves.
- **Put the server ID into session IDs**: it never changes, so the hint would never be wrong. People read and type these IDs, and a server ID does not tell them which computer it is.
- **Give old sessions new IDs**: one format everywhere. Worktrees, links, notes and the sessions of other hosts refer to the old ones.

## Consequences

- To give a device rights on one computer is to give it these on the fleet. A device for one computer only is not possible while that computer is in a fleet.
- Traffic of a session on another host crosses the entry, as Base64 within its connection. Large files take a third more.
- When the entry is offline, an app that is paired with nothing else has no way in. [Other entries](2026-12-27-the-fleet-outlives-its-entry.md) are a decision of their own.
- An operator of the fleet cannot be passed on to a host with an earlier version until that is updated.
- An ID keeps the name that its computer had. After a rename the search still finds the session, with one more round of questions.
- An ID that no host has is answered only after all hosts said so or 10 seconds passed (`entrySearchTimeout`).

## Verification

`packages/daemon/server/fleet_entry_test.go` connects a phone to each of three hosts and compares sessions and hosts, answers a permission on a third host, closes the control computer, and tries what a viewer and an operator may not do. It also cuts the direct way to a host, and offers hellos that ask for more rights. `any_entry_test.go` is the acceptance test: from every computer to every other one and a cloud node, as the owner and as a paired device, also while the `ssh` of an exchange hangs. `apps/internal/state/via_host_test.go` pairs the phone app with one of three computers and opens the sessions of the others from there and back.
