# Agent Note: A folded turn keeps its problems

Status: implemented

## Problem

On the desktop a finished turn folds to one line above its reply. An error, a missing MCP server, an action that auto mode refused or a card of a plugin folded away with the commands when the turn went on afterwards, so the reply looked as if nothing had happened. The phone showed these rows, because there only the steps of a turn fold.

## Decision

- **A turn folds its work, not what the user has to know.** Errors, notices, prompts that a plugin held back, cards of plugins, refusals of auto mode and the note that auto mode cannot review stay visible under the summary, in their order.
- **Two kinds still fold**: the notice that a request is tried again, which the reply settles, and what auto mode let through, which can be one row for every command.
- **The note that Kaji stopped reporting failed checks** also stays, and never becomes part of a group of tool calls. The phone uses the same function for it.
- **The to-do list in the transcript** marks the step in progress, as the list above the composer does.

## Alternatives considered

- **Count the problems in the summary line**: failed calls are counted there already, but a number does not say that a tool is missing.

## Consequences

A turn with several notices takes more than one line when it is folded.

## Verification

`folded_turn_test.go` in `apps/internal/content/chatview` and the scenario `TestKajiFoldedTurnKeepsNotices`.
