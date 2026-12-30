# Agent Note: Cards start again, and auto-run stops after two failures

Status: implemented

## Problem

A board that starts its cards by itself is left alone for a night. What went wrong there stayed wrong:

- With a full disk or a sign-in that had ended, every card of To do was started and failed, one after the other.
- A card that failed at work kept its place among the cards in progress. With one place, one failure ended the night.
- A card at its usage limit was marked as failed, although its chat goes on at the reset.
- A card whose turn somebody had stopped went to review with half a sentence as its result.
- A card whose start the end of the daemon cut off, or whose chat was deleted, stayed in progress for good. Nothing started a card a second time but a move to To do, which kept its old chat.
- A file attached to a card in the app was a path on the computer of the app. The agent on another computer could not read it, and an image above 512 KB reached the agent as that path only.

## Decision

**Two cards that fail one after the other stop auto-run on their board.** `FailedInARow` looks at the cards whose work ended last. One failure is about its card, and the next card takes the place. The board says that it stopped, and goes on when a card works again or somebody sets auto-run. `BoardAutoRun.Since` keeps when that was, so failures from before do not count. A board that comes from an older daemon gets it at the first start.

**A card can be started over** with the same request as the first time. It gets a new workspace and a new chat, and the old ones stay. A card at work or done refuses. The app shows "Start again" on a card that failed or lost its chat, `kaji board start` and the tool `start_board_card` do the same.

**A card without its session goes back to To do** and says so, at the start of the daemon and each minute.

**Files go to the uploads of the project on the board's computer**, by the way of the start page and of `kaji board add --file`. The session of the card reads them there.

## Alternatives considered

- **Tell causes apart and stop only for a full disk or a sign-in**: each agent words them in its own way, and an unknown one would use up the column again.
- **Try each failed card again after a while**: it spends the user's usage on work that may fail for the same reason, and the worktrees pile up.
- **Continue in the old workspace**: the chat is still there for that. Starting over is for when it is not wanted, or gone.
- **Send every file inline with the card**: a card is kept in the database and sent to all clients with the board.

## Consequences

- `BoardAutoRun.since` is a new field in the saved board. An older daemon ignores it and drops it when it saves the board, and the next start of a newer one sets it again. `stopped` is derived and never saved.
- A client with an older daemon does not offer to start a card again, by the feature `boardRestart`.
- A failed card in progress no longer counts as one of those that run at once.

## Verification

`restart_test.go` in `packages/daemon/automation/boards` covers each of the points with the dispatcher.
