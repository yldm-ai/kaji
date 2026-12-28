# Agent Note: F6 between the parts of the window

Status: implemented

## Problem

Tab reaches every control of the window, one after the other. A person without a mouse needed dozens of presses to get from the message box to the files or to a terminal. Editors and browsers have F6 for this.

## Decision

- F6 goes through the sidebar, the page, what is beside the conversation, the files and the terminals. Shift+F6 goes back. Parts that do not show are passed over.
- A part gets the keyboard where it had it last. The first time, a conversation starts in the message box, the sidebar in its list, a terminal on its screen and any other part at its first control.
- While a terminal has the keyboard, F6 and Shift+F6 go to its program, as mc and htop use them. Command+Shift+F6 (Ctrl+Shift+F6 on Linux and Windows) leads out of it to the part before. The list of keys shows it as "Leave the terminal".
- `ShellUIState.Parts` holds a reference to the view of each part, and `FocusPart` moves the focus with NSGo's `MoveFocusWithin`.
- All three are ordinary shortcuts and can be changed in the settings. They are not in the command center (`ShortcutAction.KeyOnly`), which has the focus that they move.

## Alternatives considered

- **Taking F6 in a terminal too**, as VS Code does: the same key would lead in and out, but programs that use it would lose it.
- **The keys Kaji already had**: hiding the terminals also leaves them, but closes what the user was looking at. Command+I goes to the message box and is a tab for a terminal on Linux and Windows.
- **NSGo's focus navigation for game controllers**: it goes to the nearest control in a direction, not from part to part.

## Consequences

- Going round the window with F6 ends in a terminal until Command+Shift+F6 leads out.
- The page of a destination without a workspace, such as Fleet, is one part. Settings has no sidebar, so F6 stays in it.
