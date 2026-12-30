# Agent Note: The real end of a child session, and the words of its own turn

Status: implemented

## Problem

- A child session that stopped at its usage limit goes on by itself at the reset. Its parent was told at once that it had errored, and that ended the subscription, so the result of the child reached nobody. A swarm counted the worker as failed for the same reason.
- After a restart of the daemon a parent that still followed such a child was told that it had finished.
- A turn that ends without a word, after it only ran tools for example, was reported on the phone and on a card of a board with the reply of an earlier turn: "All tests pass." from yesterday.

## Decision

**The parent follows a child that waits for its reset.** It is told when the child goes on, and hears the real end later. In a group it hears nothing before the end, as with other work that goes on. When somebody calls the wait off, the child has errored, and the parent is told then. The limit of 24 hours for following a child does not end a wait whose reset is known, because a weekly limit takes longer.

**A finish names its turn, and only the reply of that turn is quoted** (`Manager.TurnReply`). Without one the notification has its general text, and a card keeps the reply it had.

## Alternatives considered

- **Report the limit as an error and subscribe again at the continuation**: the parent has mostly given the work to somebody else by then.
- **Tell the parent nothing until the end**: the parent, or the person behind it, cannot decide to use another model in the meantime.

## Consequences

- A swarm waits for a worker at its limit. The queue goes on without it, since its place is free.
- Children on other computers follow the same rule since [their end is reported](../feature/2026-12-30-signals-of-remote-quiet-and-issue-work.md).

## Verification

`child_limit_test.go` and `turn_reply_test.go` in the package `session`.
