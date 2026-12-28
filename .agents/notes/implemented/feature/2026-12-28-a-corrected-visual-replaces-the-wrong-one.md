# Agent Note: A corrected visual replaces the wrong one

Status: implemented

## Problem

Each call of `render_visual` adds a card. When an agent corrects a chart, the wrong one stays above the right one, and the user has to work out which of them counts.

## Decision

- `render_visual` takes `replaces`, the `visualId` of a visual that the same chat shows. The new card comes at the end of the chat, where the agent speaks about it, and the old one leaves the chat.
- The old card is retired the way a message is that goes back into the queue, so every app that shows the chat drops it, also one of an earlier version.
- An ID that this chat does not show, because it belongs to another one or was replaced before, is an error, and nothing is stored or shown.
- The page file of the old visual stays in the workspace. A fork of the session made before the correction still shows it.

## Alternatives considered

- **The new page in the place of the old card**: a card far up would change without anybody seeing it, while the reply below says that the chart is now right.
- **Writing the new page into the old file**: an app that has the page open or keeps it would go on showing the old one, and a fork would show a page its own reply does not fit.
- **Replacing a card with the same title by itself**: two charts may have one title on purpose.

## Consequences

- After a rewind to a point between the two cards neither of them is in the chat.
- Replaced pages use space in `.kaji/visuals` until the workspace goes, as those of a rewound chat do.

## Verification

`TestVisualReplacesAnEarlierOne`.
