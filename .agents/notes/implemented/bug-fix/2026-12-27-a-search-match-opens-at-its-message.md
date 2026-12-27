# Agent Note: A search match opens at its message

Status: implemented

## Problem

The search in all chats lists the message, the tool call or the file change that matched. Opening a match selected its chat and left the reader at the end of it, so in a long conversation the match had to be looked for again by hand, often in turns that were not even loaded.

## Decision

- **Opening a match jumps to its sequence**, with the same call that the list of prompts uses. A match of a title belongs to no message and opens the chat as before.
- **A chat that was never opened** has no rows yet. The jump then waits in `TimelineView.jumpTo` until the first page is there, and goes on from it.
- **The latest turns are read once.** Opening a match selects the workspace and then the chat, and each asks for them. When the second answer came after the jump had read the history back, it replaced the rows and the reader stood at the end of the chat again. An answer that finds the chat read already now only asks for what is newer than its rows.
- **A row inside a folded turn** has nothing on the screen to scroll to. The transcript opens that turn first, and falls back to the row before when it shows the row nowhere, as the phone does with the steps of a turn.

## Alternatives considered

- **Open Find with the words of the query**: a query has fields and several terms, which Find does not know, and its first match is seldom the one that was chosen.

## Consequences

A long reply is shown from its first line, also when the words stand further down.

## Verification

`timeline_jump_test.go` in `apps/kaji/internal/state`, `reveal_row_test.go` in `apps/kaji/internal/ui/workspace` and the scenario `TestKajiOpenAnOldSearchMatch`.
