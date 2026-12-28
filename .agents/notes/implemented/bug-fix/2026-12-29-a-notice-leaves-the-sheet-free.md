# Agent Note: A notice leaves the sheet free

Status: implemented

## Problem

The phone's notices stand at the bottom, above the tab bar or the composer, and over everything else. A sheet has its rows in the same place. After a task was sent to another computer, "Started on …" lay over the first computers of "Runs on" for as long as it showed, and a press on one of them hit the notice. The page of a new conversation had the same trouble with the row that names the project, the branch and the computer.

## Decision

- While a sheet is open, notices stand at the top. Everything there is under the sheet's backdrop, so a notice covers nothing that can be used.
- On the page of a new conversation they stand above its foot, as they stand above the composer of a conversation.

## Alternatives considered

- **Drop the notice when a new conversation opens**: its action opens the session that just started, and the user could not press it any more.
- **Draw notices under the sheet**: an error about what the sheet does would not be seen.

## Consequences

A notice that is on screen moves when a sheet opens or closes.

## Verification

`TestKajiPhoneSendsToAChosenComputer` compares the place of the notice with that of the row and of the computer it presses. In a real window the same test pressed the notice before.
