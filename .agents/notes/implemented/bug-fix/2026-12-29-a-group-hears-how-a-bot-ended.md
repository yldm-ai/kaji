# Agent Note: A group hears how a bot ended

Status: implemented

## Problem

- A bot in a group answers with the final text of the turn that a message of the group started. A turn that started later for the same request was not posted: the one a session the bot had started wakes it for, or the one that goes on after a usage limit. The bot is told that Kaji posts its final response, so it took its answer for delivered while the group never saw it.
- A bot that was asked and ended its turn without text left the group without a word, and so did a reply that could not be saved.

## Decision

- A turn without a message of its own belongs to the last prompt of the session. When that was a message of the group, the reply is posted as an answer to it. When the owner typed something in the session since, it is not.
- This is read from the timeline and the messages of the group, not kept in memory, so it also holds after a restart of the daemon.
- A message from before the group was stopped or cleared gets no later reply.
- A bot that said nothing at all about a message it was asked is reported with "finished without a reply" once it no longer waits for anything. A bot that may pass, because the message named nobody, stays silent as before, and so does a bot that already answered and has nothing to add. The bots are told that they may answer a later turn with `[PASS]`.

## Alternatives considered

- **Keep the request in memory while the session waits**: lost with every restart, and a usage limit can take a week.
- **Let the bot post later results with its tool**: the rules of the group say the opposite, and a model that forgets it leaves the group without an answer.

## Consequences

- A bot that follows several sessions may write to the group once for each that ends, unless it passes.
- When the group was stopped and the daemon was restarted after that, a session that still works for the bot can lead to a late reply.

## Verification

- `TestGroupHearsWhatAHelperOfItsBotBrought`, `TestStoppingAGroupStopsAHelper`, `TestGroupTurnWithoutTextDoesNotRepeatTheLastReply` and `TestSilentPartsStayOutOfTheGroup` in `packages/daemon/automation/bots`.
