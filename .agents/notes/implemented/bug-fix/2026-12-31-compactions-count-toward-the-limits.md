# Agent Note: A compaction counts toward the limits of its session

Status: implemented

## Problem

A compaction runs in the turn slot of a session but settles on a way of its own. Its cost reached the session's total, the [usage history](../feature/2026-12-26-usage-history.md) and the budget of the day, but not the cost cap, the budget of the session, or the budget of a swarm once the compaction was over. A session could compact past its cap, and the next message still ran.

## Decision

- **The end of a compaction books the same cost as the usage history**: what the session's cost counter grew by while the compaction ran (`turnSpend.cost`). Both are taken under one lock, so the sums agree, also for a compaction that failed or was stopped.
- **Everything else stays with the turn it belongs to.** A compaction that the agent does within a turn is part of that turn's cost. One whose agent tells no cost shows in what the counter grew by at the end of the next turn. A compaction that outlives its daemon is told again from where the counter stood when it began (`SessionSnapshot.CostBeforeTurn`), and is booked only by the daemon that settles it.
- **It uses money and tokens of a budget, but no turn.** The session's Work does not count it as a turn either.
- **A used-up limit holds what waits behind the compaction** as after a turn: the queue stays in its order, the card and the notice appear, and a lead hears that its session stopped. "Continue once" covers a compaction with the turn after it.
- **Work that ran ends the stop that held it before.** A cap raised in the settings leaves the stop on the session until something runs. A turn clears it when it starts. A compaction leaves it until it ends, and the limits are then looked at anew.

## Alternatives considered

- **Register the compaction with `watchTurnLimits`**, which counts the cost of turns: the limits of a turn and the end of a swarm would then stop it with `finishTurn`, which knows nothing of its row or of the prompt to send again.
- **Set the used cost to the session's total**: the counter of some agents starts again with their process, and a session that changes its agent has two.
- **Count a compaction as a turn of the budget**: whoever gives a session five turns means five answers.

## Consequences

Compactions from before this are not added to the sums of existing sessions. A single compaction can go beyond the cap by all of its cost, as a turn can. The time and cost limits of a turn do not apply to compactions.

## Verification required

`TestCompactionsCountTowardTheCostCap`, `TestACompactionThatTellsNoCostCountsWithTheNextTurn`, `TestWhatWaitsBehindACompactionIsHeldByTheBudget`, `TestACompactionEndsTheStopOfARaisedCap`, `TestCostOfACompactionThatOutlivesItsDaemon`.
