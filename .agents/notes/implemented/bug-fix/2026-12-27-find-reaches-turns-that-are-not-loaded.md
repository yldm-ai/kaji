# Agent Note: Find reaches the turns that are not loaded

Status: implemented

## Problem

A chat opens with its latest turns and reads older ones as the reader scrolls to them. Find searches the texts that the chat shows, so in a long conversation it said "No results" for a word that an earlier turn holds, and Previous went from the first loaded match to the last one as if nothing came before it. Nothing told the reader that only a part was searched.

## Decision

- **`Find`** in `FetchTimelineRequest` makes a page of older turns reach back to the latest message before the cursor that holds the text, compared as the session search does. `FoundSequence` in the response names it. When no message does, the page has no rows, so a word that is nowhere costs one small request and not the whole history.
- **When the app asks**: `SessionConversation` asks a quarter of a second after the last change while Find is open and nothing matches, or while the first match is selected. The second case keeps the match that Previous goes to loaded before it is pressed. It is shared by the chat, the split and the phone.
- **When it stops**: `TimelineView.NotInOlder` names the text that no older message holds.

## Alternatives considered

- **Load the whole conversation when Find opens**: every row of the transcript is a view, and conversations of hundreds of turns are the ones that need this most.
- **Load older pages one after another until something matches**: the app did this for a few hours (2026-12-27-find-reads-the-whole-conversation.md). A word that is nowhere, such as a typing mistake, loads the whole conversation, and Previous never goes past the first loaded match.
- **Ask the session search**: it reads its own query language, in which quotes and colons mean something, and cannot be limited to one session and to what lies before a row.

## Consequences

- The count of matches covers the loaded turns and grows as Previous goes back.
- The host knows the text of messages only. A word that stands just in the reasoning or in the output of a tool of a turn that is not loaded is still not found.
- An older host ignores `Find` and sends one ordinary page after the other, until the text is in one or the conversation begins.

## Verification

`history_pages_test.go` in `packages/daemon/agents/session`, `timeline_find_test.go` in `apps/internal/state` and the scenario `TestKajiFindInOlderTurns`.
