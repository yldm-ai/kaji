# Agent Note: A page of the conversation renews what live rows spare

Status: implemented

## Problem

The turns of the diff view, the list of the user's messages and the plan of the agent are worked out from all rows of a conversation. To spare that for every piece of a streamed reply, `applyStreamEvent` counts the live rows that matter for each of them, and the lists keep their value while the count stands still and the rows are the ones the last live row left. A page read from the host replaces the rows without that count. When the first live row came behind the page before a list was worked out again, the rows were the last live row's and the count had not moved, so the list stayed the one from before the page. After a reconnect, turns, messages or plan steps from the time away could be missing until the next one came.

## Decision

A live row looks at the rows it is put into. When they are not the ones the live row before it left, all three counts move.

## Alternatives considered

- A count in every place that sets the rows: there are several, and the next one would forget it.
- Working the lists out for every live row: that is what the counts were made to spare.

## Consequences

The lists are worked out once more after every page. A streamed reply costs what it did.

## Verification

`TestTurnsOfAPageBeforeALiveRow` puts a page and a live row into one batch and fails without the change.
