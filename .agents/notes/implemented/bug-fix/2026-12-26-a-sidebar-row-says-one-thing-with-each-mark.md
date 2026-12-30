# Agent Note: A sidebar row says one thing with each mark

Status: implemented

## Problem

Snooze and Done replaced the state on the row of the open workspace, so the state of the session in front of the user could not be seen. The open row, the keyboard's row and rows picked for a bulk action looked alike.

## Decision

- **The actions** show under the pointer, on the keyboard's row and while their menu is open. Everywhere else the state stays.
- **Looks**: a fill means open, a border means the keyboard is here, and a check in place of the state icon means picked. They can be combined.
- **Quiet text** on the open row keeps a contrast of at least 4.5 to 1 in every theme.
- **Titles** of sections and projects are written as they were named.
- Desktop keeps grouping and folding in the list menu so the team and its sessions start one row higher. A project reserves space for its actions even while they are hidden. Moving the pointer or tabbing into the header leaves the name in place.
- A task and its checkout qualifier share a line. When no task has a useful name, Desktop shortens a generated branch to its workspace number. The full name determines whether a second line would repeat the branch. Search still shows the full match. The Sessions heading appears only when its list has rows.

## Alternatives considered

- **Keep the state and the actions side by side**: nothing would be replaced. A narrow sidebar then has too little room for the title.

## Consequences

- The state icon of a picked row is hidden. The text at its end still says the state.

## Verification

`TestQuietTextIsReadableOnTheOpenRow` checks the contrast, and the scenario `TestKajiSidebarRowReadsRight` the row in each state.

`TestKajiDesktopWorkbench` checks the menu. `TestDesktopCheckoutIdentity` checks that duplicate names still have distinct labels.
