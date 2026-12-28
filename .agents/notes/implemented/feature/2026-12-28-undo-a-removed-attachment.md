# Agent Note: Undo brings a removed attachment back

Status: implemented

## Problem

The cross on an attachment is small and next to its name, and one press on it was final. The file had to be found, or the screenshot taken, again. Undo did nothing for it, and with the keyboard outside a text field it took back the last archived workspace instead.

## Decision

`state.AttachmentUndo` remembers what the user removed from the main composer, the split composer and Home's dispatch bar, with its place and the text the box had then. The undo key brings it back while the box has the keyboard focus and holds that same text. With other text the key belongs to the text, so undoing the typing since leads back to the attachment. Up to twenty removals are kept, for as long as the app runs, each for the draft it belongs to, and a sent message takes its own along. A session or forge item that comes back counts as attached again, so that its mention works as before.

On the computer, removing an attachment leaves the keyboard in the message box, where the undo key then works.

## Alternatives considered

- A toast with an Undo button: one more thing on the screen for a rare slip, and it is gone after a few seconds.
- One history for text and attachments: the platform's text field keeps its own history of the text, which the app cannot weave other steps into.

## Consequences

Redo does not remove the attachment again. A phone without a keyboard has no undo key; an iPad with one does.
