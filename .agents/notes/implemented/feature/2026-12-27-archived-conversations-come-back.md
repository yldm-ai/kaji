# Agent Note: Archived conversations come back

Status: implemented

## Problem

The former one-day default could leave a workspace with only archived conversations. After the five seconds of Undo there was no way back to one in the app: the search left them out unless the query said `archived:any`, one that was opened showed neither that it is archived nor a way to restore it, and the time after which they are archived could only be set in `config.yaml`.

## Decision

- The app's conversation search asks each computer twice: for the conversations that are not archived, and, if there is room left, for the archived ones, which come last and say "Archived". A query with an `archived:` of its own is asked as it is. The daemon marks archived matches (`ChatSearchMatch.Archived`).
- The command center has "Archived conversations", which opens the search with `archived:true`.
- An archived conversation opens as it was, with a bar over it that says so and restores it. Reading one does not restore it. A message sent in it does.
- `mergeSessionSnapshot` keeps the archived conversation on screen, because no list of sessions has it.
- Desktop lists archived conversations in the current workspace's recent history. It requests them for the draft on that host because the live directory omits archived conversations after a restart. Only the opened archive gets a tab, and leaving it keeps it archived.
- Settings > General > Session automation sets `archive_finished_after`: off, 1 (the default), 3, 7 or 30 days, or what `config.yaml` says. Daemons that archive by themselves say so with the feature `archiveFinished`.

## Alternatives considered

- Restoring as soon as one is opened: somebody who only wants to look something up would fill the sidebar again.
- Archived matches in the order of the rank: old conversations would push out the ones being worked on.
- The daemon includes archived sessions in every search: agents and the CLI use the same search and rely on the documented default.

## Consequences

- A search without `archived:` costs each computer a second question whenever the first one leaves room in the list. A computer that has filled the list is not asked again.
- `archived:false` in a query brings back the search as it was before.
- A daemon of an earlier version finds archived conversations too, but its settings do not offer when finished ones are archived, as it does not report `archiveFinished`.

## Verification

- `TestSearchFindsArchivedConversationsLast` and `TestMergeSessionSnapshotKeepsTheArchivedSessionOnScreen` in the app's state, `TestSearchSaysWhichSessionsAreArchived` in the daemon.
- The scenario `TestKajiArchivedConversations`.
