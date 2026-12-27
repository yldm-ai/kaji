# Agent Note: Missed runs are made up for, and runs that wait give their slot back

Status: implemented

## Problem

A fire that came while no daemon ran, with the computer off or in the gap of an update, never happened, although one that came while the computer slept was made up for. A run that waited for a free slot when the daemon closed was forgotten as well.

A run whose session waited for its usage limit to reset, or for a permission, kept its slot. With the default of four slots, four such runs stopped every other schedule until the next morning.

## Decision

The schedule runner writes down once a minute, and when it closes, until when it watched (`schedules_seen_at` in `store_meta`). At its start it looks for schedules that were due since. Each is started once, however many of its fires were missed, unless it ran since or its next regular fire comes within the hour. The missed runs go through the normal slots, the oldest first, and the next one starts when the one before it is over. Workflows with a cron trigger are made up for by the same rule, one at each look at the clock. Data without that time, which an older daemon left, never starts anything. While runs are still owed the time is not moved, so another restart does not lose them. One-time schedules were made up for before and still are.

A run that waits for a slot when the daemon closes is left to the next daemon as a deferred one.

A run whose session waits for a reset or for an answer does not count against the limit. When a usage limit resets, the session manager asks the runner before it continues the turn. The runs that waited take slots in the order they began to wait and before any run that has not started, so the reset of an account does not start all of them at once. A session that has to wait for a slot asks again after 30 seconds. An answer to a permission goes to the provider at once, so that run counts again even when all slots are taken.

## Alternatives considered

- Every missed fire once: three days off would bring three morning reports.
- The last run of a schedule as the measure, without a stored time: after an update people would find runs that they never missed, and a schedule that skips by its rules would look like one that was missed.
- Holding back the answer to a permission until a slot is free: whoever just answered would see nothing happen.

## Consequences

- An older daemon ignores the row. After a rollback and a new update the time in it is old, so what ran or was edited since counts as well.
- "Slots in use" counts the runs that work, so it can be lower than the number of runs in flight.

## Verification

`schedule/missed_test.go`, `schedule/resting_test.go`, `workflows/missed_test.go`.
