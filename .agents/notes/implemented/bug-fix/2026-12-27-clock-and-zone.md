# Agent Note: Schedules follow the clock and the time zone of the computer

Status: implemented

## Problem

- A time in the hour that summer time skips did not run on that day, and one in the hour that comes twice in autumn ran twice (robfig cron, documented there).
- A schedule without a time zone of its own ran by the zone the daemon had started in. After a flight that was the wrong one until the daemon started again. The pause hours of a board and the working hours of bots had the same fault.
- A clock that was set back by hours left the cron waiting for times by the old clock, so today's runs did not happen.
- A snoozed workspace came back late by the time the Mac had slept, since one Go timer waited for it. Nothing told the user that it was back.

## Decision

**`cronwake.Parse` reads all cron expressions**, those of schedules and of workflows. An expression with fixed hours is computed on a wall clock without a zone, and then placed in the zone. A skipped time comes later by as much as the clocks moved, and a time that comes twice runs the first time. An expression for every hour runs in every hour there is, as before.

**`cronwake.Zone` is the zone the computer is set to now.** The watch that already reads the clock every 30 seconds also asks for the name of the zone. When it changed, all cron entries are set again, as after a sleep. The name comes from `github.com/thlib/go-timezone-local` (Unlicense).

**A clock that was set back by more than an hour counts as a sleep.** After a smaller correction nothing is set again, since what ran in that hour would run twice.

**The wait of a snooze is cut into minutes, and its end is a notification** that opens the workspace. Before, the workspace came back without a word. Several that come back together are one notification. The event has the new reason `back`, which an older app does not show.

## Alternatives considered

- **Set `time.Local`**: it would fix each place at once, but it is a plain variable that every goroutine reads, so changing it later is a data race.
- **Restart the daemon after a change of the zone**: it would have to wait for all turns, and that is when the schedules matter.
- **Leave the skipped hour alone**, as classic cron libraries do: a nightly run at 2:30 then fails without a word once a year.

## Consequences

- A workflow with a day of the month from 29 to 31 now also runs on the last day of shorter months, as a schedule does.
- Times in the log and in some reports keep the zone of the start of the daemon.
- `TZ` in the environment of the daemon still decides, and then nothing follows the computer.

## Verification

`cronwake/zone_test.go` runs expressions over the days on which the clocks change in New York and Berlin and moves the computer from Tokyo to Los Angeles. `clock_test.go` sets the clock back. `snooze_test.go` waits for the notification.
