# Agent Note: A session that waits keeps its cloud node for a day

Status: implemented

## Problem

A cloud node went after 30 idle minutes, also when a session on it had asked something. The history of a session exists only on its node, so the question and everything before it were gone. On 2027-01-02 a session asked at 12:04 after two hours of work, and its node was destroyed at 12:39. A session that waits for its usage limit to reset, or for the time of a message, was lost in the same way before it could go on. With the budget of the day used up, a node without unsaved files was destroyed at once.

[The rule for unsaved work](2026-12-29-unsaved-work-does-not-keep-a-cloud-node.md) had shortened a wait of two hours to 30 minutes because of its cost. The user decided that losing a session is worse than the price of a node for a day.

## Decision

- **The node says which sessions wait** (`CloudActivity.Waiting`, `goesOnLater` in `packages/daemon/server/cloud.go`): an open question or permission, a session that said what it needs, one that was cut off, reached its own limit or has a stopped goal, one that waits for a usage limit to reset, and one with a message for later. Sessions that are done, failed, archived or never had a message do not count, nor do inspections. A proposal beside finished work does not either, since many finished sessions have one.
- **The owner keeps the node for 24 hours** (`waitingIdle`), whatever its idle time is and also with a full disk. Then the usual rules apply, with the copy of unsaved work.
- **The day is time in which the node runs** (`CloudNode.WaitingSince`). It begins when the last turn on the node ended, and the time in which the owner was away or the node was stopped is left out, as nobody could answer then. It survives a stop for the budget, so a node that is stopped each day does not stay for good.
- **Over budget, the node is stopped and not destroyed**, as one with unsaved work.
- **The detail of the node names the sessions**, so that somebody can answer or archive them.

## Alternatives considered

- **A longer idle time for every node**: one number, and no new field. Each finished node would cost up to a day more, and most sessions end without a question.
- **Copy the session to the owner's computer, and destroy the node**: it would cost nothing. Its checkout, its tools and the history of the agent would have to come along, and a move between computers does not do that for every agent yet.
- **Stop the machine while a session waits**: cheaper than letting it run. An answer would have to start it first, which takes minutes, and not every provider can stop machines.
- **Count from the time of the question**: simpler. Not every state has such a time, and a question of this morning would end a node that worked all day.

## Consequences

- A session that nobody answers costs up to a day of its node, 0.2 to 0.45 USD per hour for the usual types. Archiving it ends that.
- A node whose Kaji predates this does not say what waits, and goes as before until it is updated. The computer that owns the nodes needs the update too.

## Verification

- `packages/daemon/fleet/cloud/waiting_test.go` covers the day alone, with unsaved work and with a full disk, a new question after an answer, an archived session, and a stop for the budget in between.
- `TestGoesOnLater` in `packages/daemon/server/cloud_test.go` covers which sessions count.
- No run has used a real cloud account.
