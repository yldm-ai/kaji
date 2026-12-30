# Agent Note: A turn that thinks in circles is stopped

Status: implemented

## Problem

A model can say one passage over and over while it thinks. It calls no tool, so the guard for repeated calls sees nothing, the stall watchdog takes every new piece of text for progress, and the thoughts are folded away in the chat. The turn runs until the model's output limit.

## Decision

`thinkingGuard` in `packages/daemon/agents/session/repeat_thinking.go` reads the end of a turn's thinking and stops the turn once that end is one passage repeated word for word, at least four times and over at least 4,000 bytes. The rule and its numbers are alma's (MIT).

- **Exact copies only**: thinking that comes back to a point in its own words, or counts something up, goes on.
- **A tool call starts over**: a model that acts between its thoughts is watched by the other guard.
- **The same switch**: `turn_repeat_calls` at 0 turns both off. A number for the thinking would be one nobody could choose.
- **The same end**: the row carries `ErrorCodeTurnRepeated`, here without a `TurnRepeat`. The app says in its language what happened; an app that is older shows the row's English text.

## Alternatives considered

- **Watching the reply too**: a reply may well repeat on purpose, such as a table of zeros or a test file, and the user sees it.
- **Comparing the sense of passages**: it needs a model and stops thinking that is slow but goes somewhere.

## Consequences

- A loop whose passage carries a counter is not found.
- A provider that does not send its model's thinking cannot be helped.

## Verification

`TestThinkingGuard` covers what counts, `TestTurnThatThinksInCirclesIsStopped` a stopped turn, its row, and the guard turned off.
