# Agent Note: Dialogs keep their size while they close

Status: implemented

## Problem

Since #1446 the width of five dialogs is worked out only while they are open: Usage, New bot, New group, the model browser and Import session. A closing dialog stays on the screen for 180 ms while it fades. In that time these fell back to the standard width of 440 points, and the list in Usage to a height of 240 points, so they jumped.

## Decision

A closed dialog keeps the last size it had while it was open. It still follows no window while it is closed, which is what #1446 was after.

## Alternatives considered

- Following the window while closed, as before: every change of the window's size then works out the width of dialogs nobody sees.

## Consequences

`TestClosingDialogsKeepTheirSize` closes each of the five and compares its size in the middle of the fade.
