# Agent Note: Lists go on in the message box

Status: implemented

## Problem

Tasks are often written as lists, and each marker, number and task box had to be typed by hand.

## Decision

- Every box that takes a message (the chat, its split, a side chat, the home screen and those of the phone) sets NSGo's `ContinueLists`. A new line in a list item starts the next one, and in an item without text it ends the list.
- It is not a setting. The marker stands before the caret like typed text, so one undo or one more new line takes it away.

## Alternatives considered

- Doing it in Kaji when the draft changes: the draft alone does not tell a typed new line from a paste or an undo, and the change would come as a second edit.

## Consequences

- Fields for other text, such as commit messages and notes, stay as they are.

## Verification

- `TestKajiComposerPowerTools`, and the tests of `ContinueLists` in NSGo.
