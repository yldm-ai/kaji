# Agent Note: The settings stand on one grid

Status: implemented

## Problem

The settings pages grew row by row. A choice stood at the right of its row when the row had one line and went across the page under the text when it had two, so the eye had no edge to follow. The hairlines ended 16 points behind the controls. States such as "Connected", "Not installed" or the kind of a plugin were capsules that looked like buttons beside the real buttons. On a phone, the capsule of a plugin pushed its switch under the text. Some headings and descriptions used the words of the implementation ("Hub Connected Hosts & Directory Sync", "app-server JSON-RPC + exec fallback").

## Decision

- `motion.FormRow` keeps a `Select` at the end of its row also when there is a detail. The row is a container, and below 480 points of its own width the field goes under the text, whatever the window's width is.
- Every other control stands beside the text as long as the text keeps its room, and wraps under it where the row has no room for both, which `ui.FormRow` of NSGo decides. A switch is narrow enough to stay at the end.
- The hairlines of the compact look end at the controls' edge.
- `motion.State` is for what a row says about its thing. It is plain words in the compact look, in the warning or danger color where it is one, and stays a capsule in Kaji Studio.
- The rows of Integrations are ordinary rows with their button at the end.
- A built-in plugin has no kind beside its name, which its name and description already say. On a phone its switch, with the button of its settings, stands at the end of the row.
- Headings are in sentence case and name the thing, field titles no longer repeat their example, and the agents describe themselves without their protocol.

## Alternatives considered

- **The width of the window as the limit**: a row in a dialog or in a narrow pane of a wide window would keep the field beside text that has no room left.
- **`motion.Badge` as plain words everywhere**: lists of cards, chats and changes use capsules to mark single items, where they work.
- **Cards around the sections of the desktop**: this is alma's look. Kaji's pages have no cards, and lines and headings already group the rows.
- **One limit for the width of all rows**: a switch would go under its text for no reason, and three buttons would still press the words into a column of single ones just above the limit.

## Consequences

- A new row with a state uses `motion.State`, not `motion.Badge`.
- A `Select` that must be wide in a row with a detail sets its own width.

## Verification

`TestFieldStandsAtTheEndOfItsRow` and `TestControlGoesUnderTheWordsOfANarrowRow` measure both widths, `TestStateIsPlainWords` the words. All pages were compared before and after in pictures of the desktop and the phone.
