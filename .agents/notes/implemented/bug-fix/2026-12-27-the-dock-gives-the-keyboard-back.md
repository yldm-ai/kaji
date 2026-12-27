# Agent Note: The terminal dock gives the keyboard back

Status: implemented

## Problem

Since Kaji Desktop keeps its terminals in a dock (#984), a terminal stays on screen while the user opens a session, a file or a tool. It also kept the keyboard: text went to the shell, and on Linux and Windows Control+K did too, because a terminal with the keyboard takes such keys from the app. Before, the opened pane replaced the terminal, which took the focus away.

The review had the opposite fault. It opens beside the conversation now, so the conversation stays the main pane, and what the user typed while nothing had the keyboard went to the message, without the letters that are keys of the review.

## Decision

`AppState.leaveTerminal` takes the focus from a terminal that has it. The places where the user opens something else call it: `OpenWorkspacePane` (tabs, menus and pane shortcuts), `toggleBeside` (the title bar's tools), `OpenSession` and `OpenFile`. A session's tab also gives the keyboard to its composer. After the others, text goes to the composer through `FocusOnTyping`, as it does whenever nothing has the keyboard.

The composer asks for that text only while no review shows (`PaneOpen`), wherever the client puts it.

## Alternatives considered

- Clearing the focus in `ShowPane`: agents and the daemon show panes through it too, and would take the keyboard from a user who types in a terminal.
- Leaving the app's keys live while a terminal has the keyboard: Control+K, Control+D and others belong to the shell.

## Consequences

A new way to open something in Kaji Desktop has to go through one of these functions, or call `leaveTerminal`.

## Verification

`TestKajiDesktopLeavesTerminal` opens a file, the review, a document's tab and a session's tab from a focused terminal, with the keys of Linux. `TestKajiDesktopReviewKeys` types beside the review and after it is closed.
