# Agent Note: What an agent kept when it compacted opens under the line

Status: implemented

## Problem

The chat says when an agent [compacts by itself](2026-12-27-a-compaction-the-agent-does-itself.md), and nobody could see what it went on from. A conversation continued from the agent's own file was worse. The files of Claude Code and Pi showed nothing at the place. In a file of Codex whose messages are only there as the model got them, the summary, often pages of it, looked like an answer.

## Decision

- **The row of a compaction carries the text** (`CompactionDetail.Kept`) when the agent hands it over. It is cut like any other long text of a row. Older apps ignore the field, and rows of older daemons have none.
- **The three imports make the row.** Claude Code writes a boundary with the figures and then the summary. Pi writes both in one row. Codex writes the summary as a reply of the model and then a `compacted` row that repeats it under a sentence of its own. The reply goes only when it is the last thing before that row and has exactly the same text, so an answer that only ends alike stays.
- **It is closed at first**, on the desktop and on the phone. The line of the compaction opens and closes it, and only then is a button. Whether it is open is kept with the other folded steps of the chat.
- **Pi's live compactions have the text as well**, since its answer contains it.

## Alternatives considered

- **Read the text of a live compaction from the file of Claude Code or Codex**: their streams do not contain it. The daemon would have to follow a second source during the turn, at a moment when the file may not be written yet.
- **Leave the summary out**: it is what the agent knows of the conversation from there on, and explains what it forgot.

## Consequences

- Live compactions of Claude Code, Codex and Muse show the line without a text.
- A compaction at the service of OpenAI hands back no text, so its line has nothing to open.

## Verification

`TestHistoryOfACompactedConversation` in `providers`, `TestBoundCompactionKept` in `protocol`, `TestCompactionOpensWhatTheAgentKept` and `TestPhoneCompactionOpensWhatTheAgentKept` in the app.
