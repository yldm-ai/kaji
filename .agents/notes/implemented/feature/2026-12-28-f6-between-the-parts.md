# Agent Note: F6 between the parts of the window

Status: implemented

## Problem

Tab reaches every control of the window, one after the other. A person without a mouse needed dozens of presses to get from the message box to the files or to a terminal. Editors and browsers have F6 for this.

## Decision

- F6 goes through the sidebar, the page, what is beside the conversation, the files and the terminals. Shift+F6 goes back. Parts that do not show are passed over.
- A part gets the keyboard where it had it last. The first time, a conversation starts in the message box, the sidebar in its list, a terminal on its screen and any other part at its first control.
- `ShellUIState.Parts` holds a reference to the view of each part, and `FocusPart` moves the focus with NSGo's `MoveFocusWithin`.
- Both are ordinary shortcuts and can be changed in the settings. They are not in the command center (`ShortcutAction.KeyOnly`), which has the focus that they move.

## Alternatives considered

- **Leaving F6 to the program in a terminal**: there would be no way out of a terminal with the same key. VS Code takes it there too. Someone whose program needs F6 gives the shortcut another key.
- **NSGo's focus navigation for game controllers**: it goes to the nearest control in a direction, not from part to part.

## Consequences

- Programs in a terminal no longer get F6 and Shift+F6 while they have the default keys.
- The page of a destination without a workspace, such as Fleet, is one part. Settings has no sidebar, so F6 stays in it.
