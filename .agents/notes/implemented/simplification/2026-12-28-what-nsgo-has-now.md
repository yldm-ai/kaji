# Agent Note: What NSGo has now

Status: implemented

## Problem

Kaji carried code of its own for things NSGo could not do when that code was written. The NSGo of 28 December has them, and some of Kaji's copies had begun to work against it: the list of keys a focused terminal takes was written by hand and had to follow NSGo's own list.

## Decision

- The Dock icon is set with `desktop.SetAppIcon` (nsgo#4900) instead of calls to AppKit through the Objective-C runtime. The pictures stay macOS only, as the choice in Settings does.
- A focused terminal keeps its keys because NSGo prefers the bindings of the view that has the focus (nsgo#3230). `shortcuts.Bindings` binds the app's keys always and no longer knows which keys a terminal takes. Alt+F12 still works in a terminal, because the desk of terminals has it among its own commands.
- The submenus of the composer follow their text with `TextFunc` (nsgo#3362) instead of being made again when a memo of the text changes, so an open one also stays open when its own choice changes.
- The toasts of the phone use `NoCloseOnEscape` (nsgo#5393), so the back gesture leaves the page and not the toast above it.
- The field for the number of cards at a time has one width; NSGo widens it for the buttons of a touch screen (nsgo#3469).
- A tablet with a keyboard is told about changed keys after an update, now that `Env.HardwareKeyboard` says so (nsgo#3241). A phone is not, because its sheet has no comparison.

## Alternatives considered

- Leaving the copies in place: they work today, but a key NSGo adds to its terminal would have to be added here as well, and nobody would notice until it went to the wrong place.
- Showing the comparison on a phone with a keyboard too: it would need a page of its own for a rare case.

## Consequences

- Pressing Escape in a terminal whose program has ended goes to the app, as it does outside a terminal.
- These stay until NSGo has more: the line of one point at the top of the control page (`Scroll.AnchorContent` follows its first view even while it rests at the top, nsgo#6858), the download of a daemon with its progress in `packages/daemon/release/backendrelease`, and the measured heights of a diff, which are tuned for long files.

## Verification

- `TestGlobalKeysLeaveTheFocusedTerminalItsKeys` in `apps/internal/ui/shortcuts` presses Control+D, Control+J, Control+W and Escape in a focused terminal, also after the app's keys were bound again.
- `TestTabletWithAKeyboardLearnsTheNewKeys` in `apps/internal/ui/phone/shell` covers a tablet with and without a keyboard.
- `TestKajiComposerSubmenuSurvivesProviderRefresh` keeps the submenus open while the list of agents is refreshed, and the scenario of the terminal dock presses Alt+F12 inside the terminal.
