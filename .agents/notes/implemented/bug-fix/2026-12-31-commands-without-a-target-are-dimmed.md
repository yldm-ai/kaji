# Agent Note: Commands without a target are dimmed

Status: implemented

## Problem

The menu bar and the command center offered Save, Stop, Toggle explorer, Find in pane, Context window and Focus attention slot on every page. On Home they did nothing, or changed a part of the workspace that was not on screen. An archived workspace offered the Repository and Deploy tabs, which only showed the daemon's "workspace not found".

## Decision

- **`ShortcutAction.Live` is the one place that says whether a command has something to act on.** It binds the key, and the rows of the command center that stand for the same command (`commandShortcuts`) are dimmed by it as well. A new command of a pane or session needs a `Live`, not a check in its row.
- **Escape keeps its binding, and only its row is dimmed** (`ShortcutAction.Dimmed`). It is a link of the back chain, where the last one bound goes first. A `Live` would bind it again as a turn starts, ahead of a dialog that is open.
- **Menu items follow the same conditions**, read as memos beside the menu in `apps/internal/ui/desktop/root.go`, so the menu is built again only when one of them changes.
- **"Find in pane" has a chat as its target too.** Its key always found in the chat that has the keyboard, by a binding of the chat's own, while the command was dimmed there. Each conversation on screen now says how it is searched (`ChatUXState.OnFind`), and `chatToFind` chooses the one the keyboard is for. A file or a page beside the chat still comes first. The command center runs it once it is gone, as no field below it can take the keyboard before.
- **The commands for workspace tabs are dimmed while no other tab is open** to go to or to close.
- **An archived workspace has no Repository and no Deploy tab**, because the daemon runs nothing in it.
- **"u" on a row of Home that has nothing read does nothing**, instead of asking the daemon and showing its refusal.

## Alternatives considered

- **Leave the rows out**: a command that is looked for by name would seem not to exist, and the menu would change its length with every page.
- **Tell the user why nothing happened**: a message for every press on the wrong page is more noise than a dimmed row.

## Consequences

- A key whose command has nothing to act on is not bound, so the text field or the system gets it.

## Verification

`TestMenusDimWhatHasNothingToActOn`, `TestThePaletteDimsWhatHasNothingToActOn`, `TestThePaletteDimsWhatHasNoOtherTab`, `TestThePaletteFindsInTheChat`, `TestRepositoryPaneAvailability`, `TestDeployPaneAvailability` and `TestAnUnreadRowIsNotMarkedAgain`.
