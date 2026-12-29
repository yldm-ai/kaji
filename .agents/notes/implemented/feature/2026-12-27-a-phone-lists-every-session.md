# Agent Note: A phone lists every session of every computer

Status: implemented

## Problem

The phone had two lists, and neither answered "what are all my sessions doing". Control has one row for each conversation, so the workers and further sessions of a workspace do not show, and its filters do not add up to "All": a session that is done and read has no filter, and a snoozed one is not in "All". Spaces shows the workspaces of the active computer only. Sessions of a computer that only the [control center](2026-12-26-control-center.md) reaches were nowhere, and so were the archived ones of any other computer. No list showed the ID that `kaji session` and other agents ask for.

## Decision

The "All sessions" page, opened from the header of Activity, has one row for each session: its state, computer, time of the last change and ID, which a tap copies.

- **Each session is in exactly one category**: Running, Needs input, Done, Failed or Archived. `state.CategoryOf` derives it from `protocol.SessionHookState`, the one name of a state that the CLI and the control page use too. Therefore the counts add up to "All". A session that goes on by itself, such as one that waits for its subagents or its limit, counts as running, and so does a state that only a newer daemon knows. The row says the state more closely than the category.
- **All sessions opens on "Active"**: what runs and what needs input. It first opened on "All", where the done and archived sessions of a whole fleet buried the few that go on. "All" is the last filter now. Both are divided into Running, Needs input, Done, Failed and Archived, with a title over each, and the last change first in it. While the list is touched or read further down, a session whose state changes keeps its place and says its new state, and it joins its group afterwards. The chosen filter is kept while the user goes to a session and back, also to one of another computer, which builds the page anew.
- **Sessions beside a workspace opens on "All".** To find a past conversation, the user had to scroll sideways to see the selected filter. Here "All" comes first. A filter appears only if it narrows the list. If the last session leaves the chosen group, its filter stays until the user can return to "All". An empty workspace offers a new conversation while connected. It asks the active computer for a local report, including archived sessions, and filters both the report and live snapshots by workspace before counting. A host change closes this page.
- **For All sessions, every computer the app reaches is asked `control.sessions.request`**, and not only the active one. Any of them can be the control center, which then answers for its hosts too. A daemon that is no center answers for itself.
- **The request got `archived` and `brief`, and a report `updatedAt`.** Without `brief` each daemon starts git for its sessions, which is too much for a list that is read every minute. An older daemon ignores both fields.
- **What the app follows anyway shows at once.** `mergeSessions` puts the live snapshots over the reports: a reachable host's word goes before what is remembered of it, and then the newer record counts. A session is identified by the daemon's `serverId` and its ID.
- **Old news is marked.** A row of a computer that cannot be reached says "Offline" and loses its color, and the page names the computers of which sessions can be missing.
- **Polling needs a viewer.** The page asks while it is on top and the app is in front, when a session leaves the lists the app follows, and when the user pulls.
- **A session of a computer that only the center reaches is listed but does not open.** The phone has no connection to it, and says so.

- A workspace history shows group headings only when it has more than one group. Its rows name the computer only when it is offline. The conversation leaves out the project name when the title already says it.

## Alternatives considered

- **Replace the rows of Control**: one list less. Its rows carry missions, bots and the decision deck, which belong to a conversation and not to a session, and a list of all sessions would bury them.
- **A fifth tab**: easier to find. On a phone 320 points wide each tab would get about 42 points, less than the 44 a finger needs.
- **Ask only the active computer**: one request. When it is not the center, the list ends at its own links, which was the complaint.
- **Fetch the full snapshots of all hosts with the archived ones**: needs no change of the protocol. It sends whole records for a line of text each, and does not reach the hosts of a center.

## Consequences

- A computer that is reached directly and through a center reports its sessions twice for each request.
- The archived sessions of an offline computer are not known to the center, so they are missing until it is back.
- Hosts of an older version list no archived sessions.

## Verification

`session_list_test.go` in `internal/state` covers the categories, their sum and the merge. `sessions_test.go` in `apps/companion/internal/mobile/pages` covers the filters, the copied ID, the order while the list is read and the layout at 320 points in three languages with large text. `TestKajiMobileSessions` runs a phone on a computer that links to a center, which alone reaches a third one. `TestControlSessions` covers the new fields across two daemons.
