# Agent Note: A goal from the Send menu

Status: implemented

## Problem

A goal, which keeps a session working until a condition holds, could only be set by typing `/goal`. Its turn and token limits existed on the command line alone, and at a limit the app said "Raise it to resume" without a place to raise it. The command line could not raise it either, as `kaji session goal set` starts the goal and its counts anew.

## Decision

- A dialog holds the condition and the two limits. The menu beside Send opens it, on the phone the sheet with the ways to send, and `/goal` alone. It starts from the text in the message box, which leaves the box once the goal is set. A goal typed after `/goal` still starts at once.
- The same dialog changes the goal a session has, from the pencil on its card or from the sheet "Beside this conversation". The turns and tokens so far stay and are shown there.
- Resume on a goal without room for another turn opens the dialog. Saving a higher limit then also goes on with the goal, and the button says so. A goal the user paused stays paused when it is changed.
- `kaji session goal change` does the same: it changes what its flags name and continues with `--resume`.
- `SessionGoal.Spent` in the protocol is the one rule for "at its limit", for the daemon and the app.

## Alternatives considered

- One dialog for goals and loops, as alma has: loops got their own dialog, with an interval and an end, and one form with both would show fields that do not belong together.
- A field for turns without progress: it stays on the command line, as few would know what to enter.

## Consequences

- The message for `/goal` without an objective is gone, and so is its text.

## Verification

- `TestKajiGoalModeChip` sets a goal in the dialog, sees it stop at its limit, raises the limit and sees it finish.
- `TestCLIAgentGoalShowAndInspect` changes a goal on the command line.
