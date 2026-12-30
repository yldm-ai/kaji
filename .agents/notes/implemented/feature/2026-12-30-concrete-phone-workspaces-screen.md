# Agent Note: Concrete phone Workspaces screen

Status: implemented

## Problem

On the phone, the Workspaces tab (`apps/internal/ui/phone/spaces/`) presented flat, abstract hairline lists of checkouts and remote hosts. Users could not tell at a glance what was waiting for input, running, failed, or unread across projects and linked computers; projects with no active workspaces disappeared from the screen; jumping into the most recent or urgent task required hunting through nested groups; and remote computer rows omitted live status and session task titles.

This extends the fleet listing introduced in [spaces on the phone lists the whole fleet](../bug-fix/2026-12-29-spaces-on-the-phone-lists-the-whole-fleet.md) without changing the underlying fleet data model or desktop sidebar.

## Decision

The phone Workspaces screen uses a concrete, glanceable hierarchy built on `surface1` cards and one-tap actions:

- **Status at a glance (`spaces-glance`)**: When any workspace across the active host or `FleetHosts` is waiting, running, failed, or unread (or a status filter is active), a horizontally scrollable row of tappable status pills sits directly below the header. Each pill shows a semantic dot, label, and tabular count, and toggles an in-place status filter over both local sections and linked-computer sections. The counts are taken from the list as the label, the hidden sources, the search and the project leave it, before the status filter, and one function gives a row its status for both. A count over all workspaces said 2 above a single row.
- **Concrete project cards (`spaces-projects`)**: In the default live project view, when there are multiple projects or a project with zero active tasks, a horizontal strip of `surface1` project cards shows every project with its colored tile, corner status dot, semantic status summary (`N waiting`, `N running`, `N failed`, `N unread`, `N tasks`, or `No active tasks`), and a dedicated `+` button (`spaces-project-new-<id>`) that opens Compose for that project. Tapping a project card with tasks filters the list to that project (with a clearable `spaces-project-filter` bar); tapping a project with zero active tasks starts a new task directly in one tap.
- **Recent tasks (`spaces-recent`)**: In the default unfiltered project view when tasks span multiple projects or computers, a `surface1` card surfaces up to 4 tasks ranked by attention urgency then recency across local and remote hosts. Each row displays a 36pt tile with provider mark and live status dot, concrete `WorkTitle`, semantic status, project/host context, relative time, diff counts, and opens the conversation in one tap. It reads from the same frozen section and host snapshots as the main list so rows never jump under a finger.
- **Card-wrapped sections and concrete rows**: Project, pinned, grouped, and linked-computer sections show a compact live status summary in their header and wrap their virtualized `motion.Near` rows inside `surface1` cards. Both local rows (`ws-row-<id>`) and remote computer rows (`host-ws-row-<host>-<ws>`) lead with a 36pt `TileAvatar` carrying a live status dot ringed by `colors.Surface`, show concrete task titles (`state.WorkTitle`), unread indicators, semantic status words, and diff counts, and open in one tap. Local rows keep their 44pt `Sessions` button (`ws-history-<id>`), swipe actions, long-press menu, nesting indent, and selection mode.
- **Sidebar index snapshot (`sidebar.SidebarIndex.SummarySnapshot` and `RowSessionProvider`)**: `WsSessionSummary` records the winning session's provider and exposes `LatestAt()`, while `SidebarIndex` tracks a session-index version signal so overview memos (`spaces-glance`, `spaces-projects`, `spaces-recent`, section headers) read O(1) summaries without rescanning `app.Sessions` per workspace.

## Alternatives considered

- **Replace the grouped project/fleet list entirely with a single flat task feed**: Simpler layout, but loses project grouping, nested workspace trees, batch selection, topic/status/timeline grouping, and per-computer folding/creation that existing workflows and fleet scenarios rely on.
- **Show Projects and Recent Tasks unconditionally even for a single-project workspace**: Consistent top chrome, but on a single-project setup it duplicates the exact same rows right above the project card and pushes the primary workspace rows below the fold on short viewports. Gating `spaces-projects` on multiple projects or an empty project, and `spaces-recent` on tasks spanning multiple projects or computers, keeps single-project screens tight while making multi-project and multi-computer screens concrete immediately.
- **Put the status filter inside the More sheet**: Saves 44pt vertically, but hides the live status summary behind an extra tap and defeats the goal of status at a glance.

## Consequences

- **Benefits**: Users see live waiting/running/failed/unread counts immediately, can reach any project (including empty ones) or top recent task in one tap, and get consistent concrete task titles and status indicators across local and remote computers.
- **Costs**: Multi-project and multi-computer views add the glance strip, project strip, and up to 4 recent task rows above the full grouped list; Back (`phone.InPage`) now clears active status/project quick filters before leaving the page.
- **Invariants preserved**: Existing section/row/host test IDs, 44pt minimum touch targets at 320pt and 390pt, `motion.Near` virtualization for large workspace counts, and touch/scroll hold-still behavior remain intact.

## Verification

- Unit tests in `apps/internal/ui/phone/spaces/` cover status-at-a-glance counts and one-tap filtering, concrete project cards (filtering and empty-project one-tap compose), cross-project/remote recent tasks ordering and one-tap open, remote host row concrete titles/status, nesting, touch hold-still, swipe-to-archive, and row virtualization.
- Phone scenario tests (`TestKajiMobileSpaces`, `TestKajiLinkedHostsPhone`, `TestKajiHostGroupsPhone`, and related mobile suite tests) verify layout bounds at 320pt and 390pt, status filtering, project cards, recent tasks, and multi-host interaction.
