# Agent Note: A phone counts what auto mode approved

Status: implemented

## Problem

On a phone the steps of a finished turn are one line, but every action that auto mode or a plugin had approved kept a row of its own beside it. A turn with twenty commands ended in twenty rows that say nothing went wrong, and the answer was a long way below.

## Decision

- `chatview.PhoneTurns` gathers the approvals of a turn in one entry, `PhoneAllowed`. The thread shows it as a line with the number, and a tap opens the decisions under it.
- In a finished turn the line stands after the work line. While the turn runs it stands above the live line, which stays the last one.
- Refused actions and notices, as that the reviewer cannot be reached, stay rows of their own: they are what the user has to read.

## Alternatives considered

- **Put the approvals into the sheet of the work line**: a session that approves by itself has to say so in the conversation, and the sheet lists what was done rather than who allowed it.
- **A page for the decisions, as the work line has**: they are one line each and read faster in place.

## Consequences

The approvals no longer show between the texts of an unfolded turn. Each decision names its tool and reason as it does on a computer, and the commands themselves are in the sheet of the work line.

## Verification required

`TestPhoneTurnsCountWhatAutoModeAllowed`, `TestPhoneFoldsAllowedActions`, `TestKajiApprovedActions`.
