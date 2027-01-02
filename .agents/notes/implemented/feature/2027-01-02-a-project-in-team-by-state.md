# Agent Note: A project in Team lists its sessions by state, on every computer

Status: implemented

## Problem

The page of a project in Team had one line with an icon for each workspace. With 28 sessions nobody could see which one ran, waited or was finished, nor on which computer it was, and a title of one line was cut. Workspaces, tasks, the group and operations each kept a heading and a sentence while they had nothing in them, which filled the rest of the screen.

## Decision

- **A row is a session and stands under its `SessionCategory`**, in the order of `state.SessionGroups`, as on [All sessions](2026-12-27-a-phone-lists-every-session.md). A session has the same state on both pages. `sessionLine` in `apps/internal/ui/phone/pages/sessions.go` draws the row for both.
- **The page has the sessions of every computer that has the repository.** `AppState.ProjectSessions` takes those of the active computer by project ID and those of the others by `sameRepo`, as their project IDs differ. A project without a remote has those of the active computer only.
- **The card in Team counts the same sessions**, through `ProjectSessionCounts`, so that the number on the card is the number on the page.
- **The computer leads the second line**, with a dot for whether it answers. The state is added only where it says more than the group, such as waiting for a limit.
- **Done and Failed show five at first.** What runs or waits is never folded.
- **A part without content is not there.** One empty state with New task stands for a project that has nothing at all.

## Alternatives considered

- **Open All sessions with a filter by project**: one page less. The tasks, the group and the schedules of the project would need another place, and All sessions asks every computer for its archive each minute, which this page does not show.
- **Group by computer and say the state in the row**: what waits for the user would be spread over as many groups as there are computers.
- **Keep one row for each workspace**: a workspace can have several sessions in different states, and the number on the card counts sessions.
- **Keep the headings of empty parts as a hint that they exist**: the plus starts a task, and groups and operations are reached from Team.

## Consequences

- The number on a card in Team grows by the sessions of other computers in clones of that repository.
- The sessions of a computer that only a control center reaches are missing here, as on Activity. All sessions has them.
- The path of the project is on its card in Team and no longer on its page.

## Verification

`project_test.go` in `apps/internal/ui/phone/pages` covers the groups, a clone on a computer that is away, another project and the archive, a long title at 320 points in three languages, the fold and the parts that are empty. `TestProjectPageWithManySessions` in `apps/companion` photographs a project with 28 sessions on three computers in the iOS simulator.
