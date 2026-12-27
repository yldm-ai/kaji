# Agent Note: The usage history shows a year and everything recorded

Status: implemented

## Problem

The History tab stopped at 90 days, though the daemon keeps one row per turn for good. Nothing showed which weeks of a year were busy, or what a host had used in all.

## Decision

Two more periods stand next to 7, 30 and 90 days.

- **1 year** asks for 365 days and draws a calendar: a column for each week, a square for each day, in four strengths of the accent colour by the day's part of the busiest day. A square says its day, tokens and spend like a bar does.
- **All time** asks for the beginnings of the last 120 months and drops the months before the first recorded turn, so the bars begin where the record does.
- `kaji usage history --all` prints the months, and `--by month` works with `--days` too.

The protocol is as it was. The client already sent where the periods begin, up to 400 of them, so a daemon from before this change answers both.

## Alternatives considered

- **365 bars**: each would be one or two points wide, too narrow for the pointer, and weekdays would not line up.
- **A period without a start in the protocol**: it needs a new daemon, and one row per day of several years is more than the chart can show.
- **Levels by rank of the day**: a quiet week would look as busy as a heavy one. The part of the busiest day is what the bars show as well.
- **All years in the calendar**: it would need a second scroll direction in the window.

## Consequences

- One exceptional day makes the others of its year look pale.
- Turns older than ten years are left out of "All time".
- The week begins on the day that the user's region or system setting says.

## Verification

`TestUsageHistoryDays` covers the months, `TestHistoryCalendar` the weeks, months and strengths, `TestMonthsSince` the first month shown, and `TestUsageHistoryTable` the group by month. `TestKajiUsageHistory` opens both periods.
