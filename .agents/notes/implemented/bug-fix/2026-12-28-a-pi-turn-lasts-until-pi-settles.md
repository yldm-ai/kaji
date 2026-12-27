# Agent Note: A Pi turn lasts until Pi settles

Status: implemented

## Problem

Kaji ended a turn of Pi with its `agent_end` event and closed the process. Pi does its automatic work after that event: it compacts a context that is nearly full, goes on after a context that overflowed, and takes messages that waited. A real Pi 1.7 against a local stand-in model showed the order `agent_end`, `compaction_start`, `compaction_end`, `agent_settled`. So the compaction was cut off with the process in every turn, and a long session grew until the model refused it.

A prompt that a command of a Pi extension answers starts no run and has no `agent_end`. The turn waited for one until it was stopped.

## Decision

- Pi says in its answer to the prompt what became of it (`data.disposition`, since Pi 0.99). `started` promises `agent_settled`, which now ends the turn. An error is that of the last run, so a context that was full and is compacted no longer fails the turn.
- `handled` ends the turn at once.
- An answer without a disposition, from an older Pi or from OMP, leaves `agent_end` as the end.

## Alternatives considered

- **Wait a moment after `agent_end` for a compaction to start**: it slows every turn down and is still a guess.
- **Ask for the version**: the answer to the prompt already tells, also for a Pi behind a wrapper.
- **Let Kaji compact Pi sessions itself**: Pi already does it with its own settings.

## Consequences

A turn in which Pi compacts ends later, by the time of the summary. The conversation says meanwhile that Pi compacts.

Pi 0.80.4 to 0.98 send `agent_settled` without a disposition and keep the old behavior.

## Verification required

`TestPiTurnLastsUntilPiSettles`, `TestPiFailedRequestFailsTheTurn`.
