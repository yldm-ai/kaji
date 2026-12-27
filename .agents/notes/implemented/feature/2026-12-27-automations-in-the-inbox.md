# Agent Note: Failed and waiting automations where the person looks

Status: implemented

## Problem

Home, the phone's Control list, the badge and the notifications know workspaces and sessions. A schedule that failed before it had a session (its folder was gone, its agent not installed, its check before the run failed) and a workflow that failed or waited for an approval showed only on the Automations page. Nobody who looked at Home in the morning learned that something had not happened or needed them.

## Decision

A schedule keeps the last failure that no session shows as `trouble`, until someone has seen it, changes the schedule, or a run succeeds. Runs started by hand and runs somebody stopped do not count, and a check that fails for a moment stays quiet as before. A failed workflow run is `unseen` until the user has looked or a later run of the workflow succeeds. Failures of older versions have neither field and stay quiet.

Home and Control show what waits for an approval first and the failures after it, above the workspaces: the name, the time and what is asked or went wrong. A workflow that failed several times is one row. A press opens the Automations page, which also counts as seen. A failure can be ticked off. An approval stays until it is answered, and counts in the badge.

`automation_attention_required` is the notification for both, on the one client the user is at, or as a push message. It follows the preferences for errors and permissions. A schedule or workflow that keeps failing is told once until it was seen. The list of all runs always holds those that need the user, however many came after them.

## Alternatives considered

- **A page of its own for what happened at night**: one more place to look, and Home already is the place for what needs the user.
- **A hidden workspace for each automation**, so that the existing rows show it: every list of workspaces would have to know that it is not one.
- **Approve and Reject in the row**: a gate can have its own choices, a summary and a note, which the card on the Automations page shows.

## Consequences

- An older app ignores the event and the two fields. An older daemon drops the fields when it writes the record again, so a failure is forgotten and nothing else.
- Home shows only the automations of the computer it is connected to. The workspaces of other computers come without their schedules.

## Verification

`schedule/trouble_test.go`, `workflows/unseen_test.go` and `server/automation_attention_test.go` cover the daemon, `state/automation_alerts_test.go` the list, and the scenario `TestKajiAutomationAlerts` a window and a phone on one daemon.
