# Agent Note: The daemon's word decides who is online

Status: implemented

## Problem

On 2026-12-30 a phone counted two computers of a fleet as online and called the others offline, while `kaji host ls` on the control computer had all but two of them online.

The phone learns about another computer in two ways: from the list of hosts of the daemon it entered by, whose status that daemon keeps, and from its own requests for sessions, which that daemon passes on. The second one had the last word. A request that was refused for longer than `remoteSessionsStaleAfter` made the host `RemoteOffline`, although the daemon still listed it as online.

Such a refusal is normal. A worker that cannot sign in to the others lists them as the control computer sees them ([Every computer opens the fleet](../architecture/2026-12-27-every-computer-opens-the-fleet.md)), and it has no link of its own to pass a request on. A phone that entered by one saw itself and little else. The Hosts tab and the count beside it also went by different rules, and a computer that is paired with the phone was offline in both when only the daemon reached it.

## Decision

- **Whether a linked computer is there is for the daemon to say that lists it.** `remoteHostStatus` is `RemoteOnline` or `RemoteStale`, never `RemoteOffline`. A computer goes offline when the daemon reports its link as down for `regainGrace`, as in [A lost connection is not offline yet](2026-12-29-a-lost-connection-is-not-offline-yet.md).
- **`RemoteHost.Linked` is that word**, and what names a state asks it: `hostview.StateOf` and the settings say "online" for a linked computer whose lists do not arrive.
- **A paired computer that the app cannot dial, and that the daemon reaches, is online.** `Nodes.List` shows it once, as the computer that the daemon links to, since requests go that way.
- **The better word of two daemons counts.** Where the active computer calls one away that the entry has online, `linkedHosts` takes the entry's, and with it the way through the entry. A host that is switched off on the active computer stays off.

## Alternatives considered

- **Ask the control computer from the phone**: it has the best view, but a phone away from home may only reach a worker, and that worker's list already is the control computer's view.
- **A longer wait before a refusal counts**: the refusal lasts as long as the worker has no link, so the same phone would be wrong a little later.
- **Tell refusals apart by their text or code**: a daemon that is older, or has another reason, would bring the fault back.

## Consequences

- A computer can be online while the phone cannot list its sessions. Its card then says what failed, and its sessions are the last ones known.
- A daemon that is wrong about a link is believed.

## Verification

`TestAnEntryThatPassesNothingOnShowsTheWholeFleetOnline` has ten computers whose lists are all refused, and two that are away, and counts the header and the list. `TestAPairedComputerOnlyTheEntryReachesIsOnline`, `TestTheEntrysWordCountsForAComputerTheActiveOneLost`, `TestRemoteHostStatus` and `TestLinked` cover the rest.
