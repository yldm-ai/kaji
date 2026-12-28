# Agent Note: Review takes the keyboard when a shortcut opens it

Status: implemented

## Problem

Review has keys of its own: j and k step through the files, c writes a note, mod+enter sends the notes. When Review took the place of the conversation, the composer gave up the keyboard. In the desktop layout Review opens beside the conversation, the composer stays the focused view, and the keys go there. A user with a message half written who opens Review with mod+alt+4 and presses mod+enter sends that message instead of the notes. Since a removed attachment gives the keyboard back to the composer (#1439), the scenario of the comment column shows it.

## Decision

The shortcuts that open a pane take the keyboard from the conversation before they open a pane beside it, as they already do for a terminal. Nothing else moves the keyboard: a pane that opens because an agent or a click asks for it leaves the composer alone.

## Alternatives considered

- Move the keyboard to the first control in the pane. It draws a focus ring on a button nobody chose, and Review's keys work without it.
- Take the keyboard in `OpenWorkspacePane`. Agents and buttons open panes through it too, while the user may be typing.

## Consequences

After mod+alt+3 to mod+alt+0 the composer no longer has the caret. Typing goes back to it by itself beside every pane except Review, whose letters are its keys.
