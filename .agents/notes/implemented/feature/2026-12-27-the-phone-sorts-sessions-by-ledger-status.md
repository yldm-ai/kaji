# Agent Note: The phone sorts its sessions by the status in the task ledger

Status: implemented

## Problem

The filters of the phone's Control tab came from what needs the user: "Needs you", "Running", "New", "Failed". A session that was finished and read, one with a paused goal and one whose failure was read were in none of them, and a filter without rows did not show. With quiet sessions the page had "All" and "Running" only, and nobody could tell what the rest were. Archived sessions were not on the page, because the lists that the app keeps leave them out.

## Decision

- The phone keeps the handle next to a bot's name when its conversation has the default title “Name (@handle)”. Group names, tasks and separately named employees keep their full context. `TestRowWorkKeepsTheHandleBesideTheBotName` checks these cases.

- **Activity opens on Active.** The default filter (`ControlActive`) shows running and needs-input conversations and carries their combined count, matching [All sessions](2026-12-27-a-phone-lists-every-session.md). Active stays selectable when its count is 0. Done, failed and archived conversations remain under their status filters, All and search. A new conversation that could not be started is the exception: it has no session and no workspace, so it shows and counts under Active too, where it waits to be tried again or discarded.
- **Workspaces keeps the checkout as its identity.** The clock opens a session list scoped to that workspace on the active computer. A local brief request includes archived sessions. Only the global session list queries linked computers. Reading a local archived session missing from the live directory fetches it by ID and keeps it archived.

- **Every row has one status of the [task ledger](../architecture/2026-12-26-task-ledger.md)** (`ControlRow.Status`): running, needs input, done, failed or archived. Where the row's `AttentionKind` says something, the status follows it, so that the badge and the status never differ. A row that is settled and read has the status `protocol.TaskStatusOf(protocol.SessionHookState(...))` of the session it shows.
- **The numbers of the five filters by status add up to that of "All".** `ControlState.Counts` counts the rows, the archive and the new conversations whose workspace is still being made. The five always show, with 0 too, and one with 0 cannot be chosen.
- **A filter that is no status has no number.** "To send" has rows that a status counts already, and "Snoozed" has rows that are not in "All". A number beside the others would not add up.
- **The archive comes from the ledger** (`task.list` with the status `archived`), of the active daemon for all hosts it is linked to, and of each other host the app is connected to. It is read again a second after the number of live sessions changes, and when the list is pulled down. A host that does not answer keeps what it said last.
- **`ControlState.Archive` is not part of `Rows`.** The readers of `Rows` (the tab's dot, contacts, the deck) mean work that goes on.
- **A row of a host that is away keeps its last known status**, and says "Offline" beside the host.
- **Each row shows its host, time and session ID, and draws its status word only where nothing else on the row or filter already says it.** Running and done rows, unread failures, pending requests and deck cards omit the redundant status word (and running rows omit the generic "Working" fallback when no specific activity is known), while quiet states such as paused goals, read failures and archived rows keep their status word under Active, All and search. Assistive labels still announce every row's status, host and session ID.

A row still is a conversation, as a workspace, an order or a bot is, and shows the session that is most urgent in it. Each archived session has a row of its own. [All sessions](2026-12-27-a-phone-lists-every-session.md) has a row for every session. Its categories come from `protocol.SessionHookState` too, and in the same way, so a session has the same status on both pages.

## Alternatives considered

- **Open on a mixed "Now" / "Focus" view (waiting, failed, unread, running, plus three recent done rows).** The label ("Now" / "重点" / "注目") was ambiguous, had no count, and did not match "Active" in All sessions. Narrowing the default to running plus needs-input makes the filter name, count and contents agree across both phone lists.
- **Open on All.** Old read results and archives can fill the first screen and turn Activity into another project directory. Removing those rows from All would break the status totals and the route back to old results.

- **Leave the statuses to All sessions**: Control stays as it is. It is the first page of the phone, and its numbers would go on to leave out what is done and read.
- **Hide the filters without rows, as before**: takes less room. Whoever sees no "Failed" does not know whether nothing failed or the page does not say so.
- **Keep "New" for unread results**: they are what the user looks for first. They are done, so the numbers would count them twice, and the blue dot on the row marks them already.
- **Put snoozed rows into "All"**: "All" would be the whole. Snoozing is there to take a conversation out of the list.
- **Take "Running" away while no host answers**: nothing is known to run then. Its rows would be in "All" and under no status.
- **List the sessions of every host with the archived ones**: it needs no ledger. It sends whole snapshots, where a record takes about 1 KB, and a host that is away has none.
- **A status "Queued"**: the ledger has it. Work that starts by itself is under "Running", and a session without a message under "Needs input", because it goes on only when someone writes.

## Consequences

- "Needs input" has more rows than the tab's dot counts. The dot (`ControlState.Waiting`) is for open requests only, and the filter also has sessions that came to a stop. *(Partly superseded by [ghost waiting-input reconciliation and phone Activity waiting cards](../bug-fix/2026-12-30-ghost-waiting-input-reconciliation-and-phone-display.md): `waiting_input` sessions without an open permission, question, or `Progress.Needs` now map to `Done` on the phone so Activity counts match control `needs-input` and `ControlState.Waiting()`.)*
- A turn that a usage limit stopped is under "Running", as in the ledger. It was under "Failed" before. The sidebar, Home, the inbox, the pet and the badges say the same: `AttentionUsageLimited` ranks behind an unread finish, just before work, and `NeedsUser` leaves it out (`TestAWaitForAResetCountsAsWork`). It means only a turn that goes on by itself at the reset; without that it is a failure and waits for the user. Keeping it among the failures would call the user to something that solves itself, and the row still says "Limit" in its place for the time.
- The app asks each daemon for the 500 archived tasks that changed last, so older ones are neither listed nor counted. The list shows 30 of them at first.
- A daemon without a ledger, or a device without `daemon.read`, gives only the archived sessions that the app has seen itself.
- Conversations that the user marked Done stay out of the list and of its numbers until something happens in them.
- What `ControlState.Counts` returns is shared by all readers and must not be changed. `controlPage.counts` changes a copy.

## Verification

The phone tests cover the Active default (running plus needs-input, its count and labels across locales), queued work, matching workspace IDs on different computers and opening an archived session before the live directory has seen it. The history test opens the file browser from that same workspace.

`TestControlCountsAddUp` in `apps/internal/state` has a row of every kind and compares each number with the rows under its filter. `control_archive_test.go` there covers hosts, moved tasks and hosts that do not answer. `TestControlRowsSayTheirStatus` and `TestControlCountsStayWhileTheHostIsAway` in `apps/internal/ui/phone/pages` read the filters and the rows on the page.
