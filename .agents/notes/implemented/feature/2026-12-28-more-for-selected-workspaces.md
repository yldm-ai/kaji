# Agent Note: More for selected workspaces

Status: implemented

## Problem

Several workspaces can be selected in the sidebar and in the phone's list, but the selection could only be archived. Pinning, reading and labeling went one row at a time.

## Decision

- The bar of the selection has one more button, a menu with Pin, Mark as read, Mark as unread and the labels. Archive keeps its own button, as it is what a selection is used for most.
- Pin and a label turn on for all, and turn off when all selected workspaces have them, as a check mark over a group of rows does.
- Mark as read and Mark as unread show only when one of the selected workspaces has something to mark, and only those are asked for.
- The selection stays after an action, so pinning and labeling go together.
- The computer and the phone share the menu.

## Alternatives considered

- **A button for each action in the bar**: the sidebar is narrow, and the bar would push its count away.
- **The row's own menu acting on the selection**: its other entries, such as Rename, are for one workspace, so half of the menu would have to go or to mean something else.
- **One request for all workspaces**: the daemon would need a new kind of request that older ones do not have. The requests go one after the other and one error is shown.

## Consequences

Snooze, mute, color and Done are still for one row.

## Verification

`TestSelectionActions`; the scenario of the workspace shell labels, pins and unpins two workspaces and asks the daemon, the one of the phone's list opens the menu.
