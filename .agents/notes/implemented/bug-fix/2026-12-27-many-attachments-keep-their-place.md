# Agent Note: Many attachments leave the conversation its room

Status: implemented

## Problem

The files, pictures and quotes that wait in the message box of the desktop wrapped into as many lines as they needed. Twenty screenshots pushed the conversation out of the window. A long file name also pushed the button that removes the file out of a narrow column, and in a sent message the name reached over the edge of the bubble. The phone was not affected, it keeps attachments in one row that scrolls sideways.

## Decision

Attachments take at most two lines and a part of the third, which shows that there are more. The rest scrolls, and a new attachment scrolls into sight. The main chat, the split, the side chat and the form of a new session use the same component. A name that is too long for its line ends with an ellipsis, in the message box and in the sent message, so the button beside it stays in reach.

## Alternatives considered

- **One row that scrolls sideways, as on the phone**: a mouse without a horizontal wheel cannot reach the end of it.
- **Fold the rest into "18 more"**: a file attached by mistake would need another click to be found.
- **Limit the sent message too**: it is part of the transcript, which scrolls itself, and there all files should be readable at once.

## Consequences

The chips of the main chat and of the split sit eight points further left than before, in line with those of the form of a new session.
