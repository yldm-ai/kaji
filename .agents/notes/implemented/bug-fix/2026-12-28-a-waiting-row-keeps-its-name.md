# Agent Note: A waiting row keeps its name

Status: implemented

## Problem

In the desktop sidebar a workspace whose sessions wait for a swarm said so in the row's last place, beside its name. That place holds a time such as "3m" and never shrinks, so "Waiting for 30 sessions" took 120 of the row's points and the name broke in the middle of a word.

## Decision

**What a workspace waits for on other sessions or a lock stands on the line under its name**, where the row already says what a working session does. The last place shows the time, as in every other working row. The hover card reads both together, such as "Waiting for 30 sessions · 3m". The branch leaves that line to the wait: beside it the narrowest sidebar cut "30 sessions" to "3…".

What a workspace waits for from the user, such as an approval, stays in the last place: those texts are one short word and the reason to look at the row.

`RowTimeTextFromSummary` is the text of the last place. `RowStatusTextFromSummary` adds the wait for the phone's list, whose rows have no line for the activity.

## Alternatives considered

- **Let the last place shrink**: then the wait would be cut to "Waiting for…", without the count that makes it useful.

## Consequences

- The name of a waiting workspace has the same room as that of a working one.
- While a workspace waits for other sessions or a lock, its row does not show the branch.
- The phone's list still has the wait in the status text, because its rows have no second line.

## Verification

`TestWaitingWorkspaceKeepsItsName` compares the name of a waiting row with that of a working one. `TestKajiWaitingSessions` reads the line in the app.
