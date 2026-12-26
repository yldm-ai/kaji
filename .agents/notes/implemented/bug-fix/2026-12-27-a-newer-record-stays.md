# Agent Note: A newer record is not replaced by an older one

Status: implemented

## Problem

The app learns about a session, workspace, project, label or schedule in three ways: a push, the answer to a change and the lists of a refresh. A refresh applies its lists only once its last request is answered. A label, project or schedule pushed until then was gone from the app until the next refresh, and a session deleted meanwhile came back. On a busy computer that wait is seconds. The daemon also broadcasts a session after it let go of the session's lock, so two changes can be sent in reverse order, and the app took whichever came last.

## Decision

- **`Sequence` orders two records**: the daemon numbers every save, so a push with a lower number than the record the app has is dropped. Equal numbers are accepted, as what a session is doing is sent without a save.
- **Per connection**: a daemon that got a backup back counts from an earlier number on, so numbers are compared only between records of one connection.
- **Lists merge** (`mergeListed`, `mergeSessionSnapshot`, `mergeWorkspaceSnapshot`): what was written after the refresh began stays, unless the list has a later save. A deleted entry stays away. The lists of an earlier refresh are dropped once those of a later one were taken.
- **No local numbers**: the answer to a permission no longer raises the session's `Sequence` in the app, which would make real updates look old.
- **Background hosts** apply what was pushed before their lists arrived on top of the lists.

## Alternatives considered

- **Send broadcasts under the session's lock**: it orders the pushes of one session, but not a push and a list, and a slow listener would hold up the session. Older daemons would stay as they are.
- **Apply every list as soon as it is read**: the window gets shorter and does not close.

## Consequences

- Schedules carry no `Sequence`, so two pushes of one schedule are still taken in the order they arrive.

## Verification

`refresh_order_test.go` in `apps/kaji/internal/state` holds the last request of a refresh while another client makes changes. `workspace_writes_test.go` covers the order of two records, a new connection and overlapping refreshes.
