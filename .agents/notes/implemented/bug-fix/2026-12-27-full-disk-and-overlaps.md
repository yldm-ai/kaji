# Agent Note: One start, one run

Status: implemented

## Problem

- On a full disk a one-time schedule ran again every 30 seconds, since neither its run nor its end was saved.
- A disk that filled up during a run did the same, and once there was room the work was done a second time.
- A workflow with a cron trigger started a new run each time, also while the run before waited for an approval. After a weekend there were dozens of approvals for the same question.
- A start that failed, for want of an input for example, left no trace.

## Decision

**A scheduled run that cannot be saved does not start.** It waits like one that waits for a slot, and starts with the first look at the clock, every 30 seconds, that finds room.

**The end of a run that cannot be saved is kept and saved later.** Until then the schedule starts nothing.

**A cron start is skipped while an earlier run of the workflow is not over.** The history has an entry with the status `skipped` and the reason. The skips in a row are one entry with a count, `WorkflowRun.Skips`, so they do not push the waiting run out of the list. A workflow with a `subject` says itself what happens to several runs, and is left alone. So is a start by hand or by a webhook.

**A start of a cron trigger that fails is a failed run** with its reason.

## Alternatives considered

- **Keep the time of the last fire in memory only**: a restart of the daemon on a full disk forgets it.
- **Queue the cron starts behind the waiting run**: they would all run one after another on Monday morning, about a state that is long gone.
- **Skip without an entry**: the user would look for a run at that hour and not know whether the trigger works.

## Consequences

- A cron start is also skipped while the run before still works. Two rounds of the same workflow no longer work in one directory at a time.
- An older app shows the status as the word it is.

## Verification

`full_disk_test.go` in the package `schedule` makes the database refuse writes before and during a run. `cron_start_test.go` in the package `workflows` fires the trigger while a run waits, and with an input that is missing.
