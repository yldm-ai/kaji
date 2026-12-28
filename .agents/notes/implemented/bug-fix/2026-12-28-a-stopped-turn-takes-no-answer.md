# Agent Note: A stopped turn takes no answer

Status: implemented

## Problem

A turn that waits for an approval or an answer notices a stop only when its goroutine runs again. An answer that came in between was reported as taken, "Allowed once." in a chat, and written down as a decision, although the agent never got it. On a busy computer that moment is long enough to be met: `TestARequestEndsWithItsTurn` failed there.

Two tests also depended on the speed of the computer. `TestOnlyOwnWordsDecide` expected the confirmation before the reply of the turn that goes on. `TestCutChildTellsItsParent` waited exactly as long as a session waits before it looks again whether anything it follows still works.

## Decision

- A waiting request carries the context of its turn. An approval or an answer counts only while that context lives, so the stop itself ends the request for everybody.
- The chat test takes the confirmation and the reply in either order, and the other one shortens the wait between two looks, as its neighbours do.

## Alternatives considered

- **Withdraw all requests in the stop**: a turn also ends by a time limit, by its session's deletion and with the daemon. Each of these would need the same step.
- **Check after the answer has arrived in the turn**: the person has been told by then that the answer counts.

## Consequences

Whoever answers a moment after a stop reads that nothing waits. While a daemon shuts down it takes no answers either; the request stays and is asked again by the next one.

## Verification

`TestAStoppedTurnTakesNoAnswer`, `TestOneAnswerCounts`, `TestAQuestionEndsWithItsTime`, `TestARequestEndsWithItsTurn`, `TestOnlyOwnWordsDecide`, `TestCutChildTellsItsParent`.
