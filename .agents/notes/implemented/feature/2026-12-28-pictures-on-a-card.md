# Agent Note: Pasted pictures and dropped files on a board's card

Status: implemented

## Problem

The form of a board's card took files only through the file picker. A screenshot had to be saved to a file first, while the message box takes it from the clipboard or from a drag.

## Decision

- Both fields of the form take the pictures and files of a paste, and the whole form takes files dropped on it. While files are dragged over it, it has another background.
- `BoardsState.AttachFiles` now takes `CardFile`, which is a path on this computer or the bytes that were pasted. All three ways go through it, so they share the size limit of the message box, the copy to the computer of the project and the wait before Save.
- Every type is taken, as in the message box. A folder is not.

## Alternatives considered

- **The upload chips of the message box**: they belong to the draft of a conversation and outlive the view. A card that is not saved has no such place, and the picker already works without them.
- **Dragging a card into the message box**: "Run in the open chat" does the same with one press.

## Consequences

- The form on the phone is the same code, so a picture can be pasted there too.
- A pasted picture shows as its name, not as a small picture, as files from the picker do.
