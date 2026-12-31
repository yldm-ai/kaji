# Agent Note: Spaces on the phone lists the whole fleet

Status: implemented

## Problem

Four sessions were running, two on a Mac Studio and two on a cloud node, and the Spaces page of a phone showed the two of the Mac Studio. The phone had only the Mac Studio saved and was connected to a laptop of the same fleet. That laptop named all computers and answered for the sessions of each, so nothing was missing on the way.

The page listed the workspaces of the current computer and `OtherHosts`, which are the saved ones. A computer that the app reaches only through the link of another one was left out. That was decided when [each computer got a group](../feature/2026-12-26-sidebar-group-per-computer.md), because the app had no entry to switch to. Since [every computer opens the fleet](../architecture/2026-12-27-every-computer-opens-the-fleet.md) it has one.

## Decision

- The phone's page lists `FleetHosts`: `OtherHosts` and the linked computers, each once by `serverId`. The count beside the Workspaces title includes them. It counts the rows that the list has: grouped by status, archived workspaces are under Done and count as well, as they do in the filter "All".
- A computer that is saved twice, by its pairing and by its address, is once in `OtherHosts` too, and not at all while it is the current one (`savedAgain`). The entry that stands for it is the one that `RemoteHosts` shows, so Workspaces, Activity and the badge count the same work.
- `AppState.Computers` keeps both entries of a computer that is saved twice, since pages find a computer by the ID of its entry. A list to choose from joins them itself, as `RemoteComputersState.List` does for the remote desktop and the simulators: by the daemon's ID, with the entry in use first and then one that answers.
- A press on a workspace there, and the + beside the name, go to the linked computer through the one that leads to it, as Control does.
- With more than two other computers, a group starts open where a session works, waits for the user or has news, and folded elsewhere. What the user folded or opened stays so.

- Workspaces opens on the project list. A row resumes work. Its Sessions button opens the list of conversations and the files for that workspace. Both screens use the same task title for generated checkout names and keep names chosen by the user. See also [concrete phone Workspaces screen](../feature/2026-12-30-concrete-phone-workspaces-screen.md) for the status-at-a-glance strip, project cards, recent tasks card, and card-wrapped rows added on top of this layout.
- The More sheet opens Board, Compare and Archived as pages with a back button. Grouping and filtering affect the list. Activity still brings together decisions and updates across computers.
- The board follows the project in its header. Its cards already did, but a workspace without a card could appear under a different project. A column with neither work nor an action to add a card shows an empty state.

## Alternatives considered

- **Extend `OtherHosts`**: one list for both layouts. It would add a group for each computer to the desktop sidebar as well, which nobody asked for and which has the fleet elsewhere.
- **Fold all groups of a large fleet, as the desktop does**: the shortest list. The running sessions would be as hidden as before, behind the names of eight computers.
- **Save every computer of the fleet on the phone**: `OtherHosts` would find them. The phone has no address and no credential of its own for them.

- Keeping All, Board, Compare and Archived in a permanent row made switching between tools faster. It also put three other destinations above the first project and made them look like filters of the same list.

## Consequences

- A group opens by itself when work starts there, and folds once the work is done and read, unless the user chose.
- The ID of a linked computer comes from the daemon that lists it, so a fold that the user chose counts for the way they entered by.
- The lists of linked computers are read every 12 seconds, as those in Control are.

## Verification

- The phone list tests cover generated and explicit titles, opening Sessions without changing the selected conversation, and returning from Board, Compare and Archived.

- `TestFleetHostsListsLinkedComputersOnce`: a computer that is saved and linked, one that is only linked, one without workspaces and one that is away.
- `TestAComputerSavedTwiceHasOneGroup`: both entries answer, one does not, and the computer is the current one.
- `TestKajiLinkedHostsPhone` and `TestKajiLinkedHostNewSessionPhone` use real daemons: the groups, the count, folding, opening a workspace and starting a session on a linked computer. Both fail with the former list.
