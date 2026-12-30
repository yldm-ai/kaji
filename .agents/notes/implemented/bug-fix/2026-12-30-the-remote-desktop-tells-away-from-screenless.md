# Agent Note: The remote desktop tells a computer that is away from one without a screen, and names both as the fleet does

Status: implemented

## Problem

A phone showed "Computer" for a Mac, and "8 more are offline or have no screen" for a fleet whose Linux servers were all online. The first came from pairings that knew only an address, and whose repair used what the system calls itself, which can be "Mac" or the ID of a container. The second counted two different things in one line.

The same phone showed remote control off on four Macs. Their daemons ran 0.2.4.103, which was tagged before [the default was changed](../feature/2026-12-30-remote-desktop-is-on-by-default.md), so the migration had never run on them.

## Decision

- **The daemon says its name in the fleet.** `ServerInfoPayload.Name` is the name in its own row of `fleet_members`, empty when it is in no fleet. A pairing offer carries it too. `Hostname` keeps its meaning.
- **A saved computer takes that name when it answers**, on the active and on a background connection (`AppState.nameHost`), if its own name is empty, an address, the ID of a container, or what its system calls it. Any other name was typed by somebody and stays.
- **Every computer in reach is listed.** One without a screen says "Online, no screen or simulator" and stands below those that have something to show. One with simulators says so, also while remote control is off there.
- **Computers out of reach are named in a line of their own.** A linked computer that is `busy` is in reach, since it is on and answers late.
- **The migration of the default is unchanged.** `config.goos` lets its test run as macOS, Windows and Linux on any computer.

## Alternatives considered

- **A second migration that turns remote desktop on again**: it would reach a config whose marker is set and that still says off. Only a user's choice makes one, and it would be undone.
- **`Hostname` carries the name in the fleet**: no new field. The pairing check and the names on the home network need what the system says.
- **Only a better count, "3 offline, 5 without a screen"**: the smallest change, and what [the list](../feature/2026-12-29-the-remote-desktop-lists-the-fleet.md) had decided on, so that servers do not hide the few with a screen. Nobody can tell from a number which computer is away. Their place below the others does what leaving them out was for.

## Consequences

- With an older daemon a computer keeps the name of its system.
- A computer that somebody named exactly as its system does takes the name of the fleet.
- A large fleet of servers makes a long list, whose end is of little use.

## Verification

`TestRemoteDesktopDefaultIsAppliedOnce`, `TestAComputerSaysItsNameInTheFleet`, `TestAComputerIsNamedAsInItsFleet`, `TestServerName`, `TestGivenName`, `TestRemoteComputerState`, `TestOnlySimulators`, and `TestRemoteDesktopPicksComputer` with a server and a computer that is away. Not run: a real phone with the fleet.
