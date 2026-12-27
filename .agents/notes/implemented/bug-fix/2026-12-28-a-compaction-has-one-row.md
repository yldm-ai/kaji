# Agent Note: A compaction has one row from its beginning to its end

Status: implemented

## Problem

When Pi or Muse compacted by itself, a notice said "Pi: compacting context…". The row of the compaction came below it at the end, and the notice stayed for good. After a compaction that failed or was stopped it still said that Pi compacts.

## Decision

- The turn's sink hears of the beginning too (`CompactionSink.OnCompactionStart`) and opens the row that Kaji's own compactions have, "Compacting context…". `OnCompaction` ends the same row with the tokens, with the error, or as canceled. It also has the time the compaction took.
- A turn that ends with an open row, as one that was stopped, ends it as canceled.
- Only a compaction that shortened the context counts among those of the session.
- An agent worker passes the beginning on as an event of its own. A daemon that takes up the turn after a restart takes over the open row, and one that ended stays as it is.
- Claude Code and Codex still tell Kaji of the end only, which records the whole row at once.

## Alternatives considered

- **Delete the notice at the end**: rows of a conversation are not taken back anywhere else, and clients would need a message for it.
- **Hide the notice in the clients**: every client and the command line would have to know the wording of two agents.

## Consequences

Conversations from before keep their old notice. A compaction that failed shows as a red row with its reason instead of a warning.

## Verification required

`TestAgentsOwnCompactionEndsItsRow`, `TestAgentsOwnCompactionIsRecordedOnce`, `TestAgentsOwnCompactionIsReported`, `TestAgentsOwnCompactionReachesTheTurn`.
