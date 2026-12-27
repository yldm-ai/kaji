# Agent Note: Messages meant for a running turn wait in the order they were sent

Status: implemented

## Problem

A message that is sent into a running turn goes first in line when the turn cannot take it: with Claude Code and every agent that speaks ACP, with a full channel, and with a picture. Each one was put ahead of all others, so two corrections in a row ran in reverse, the later one before the one it builds on.

## Decision

The session remembers which waiting messages were meant for a turn, and a new one goes behind those at the front of the queue and ahead of the ordinary ones. Messages that a turn hands back unread stay ahead of them, as they were sent earlier.

## Alternatives considered

- **Mark the messages in the queue itself**: the mark would survive a restart of the daemon, but it is one more field in every client for an order that matters for seconds.
- **Append them to the queue like ordinary messages**: what the user sent to be read now would wait for everything else.

## Consequences

After a restart of the daemon, the next message meant for a turn goes ahead of the ones that waited before it. A message that the user moved away from the front keeps its new place.

## Verification required

`TestSteerWaitsFirstInLineWhenTheTurnCannotTakeIt` and `TestSteersTheTurnNeverReadAreSentAfterIt` send more than one that waits.
