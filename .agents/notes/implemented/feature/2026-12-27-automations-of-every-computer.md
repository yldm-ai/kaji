# Agent Note: Failed and waiting automations of every computer

Status: implemented

## Problem

Home, the phone's Control list and the badge show what the sessions of every computer need. Of schedules and workflows they knew only those of the computer the app is connected to, so a nightly run that failed on the build server, or a release that waited for an approval there, was seen by nobody.

## Decision

`automation.alerts.request` answers with the schedules and workflows of a daemon that need the user, in the short form a row shows: which automation and run, its name, the reason, the text and the time. The rule for what counts lives in `packages/protocol`, so the app uses it for the active computer and the daemon for the answer.

The app asks every other computer it reaches every 12 seconds, as often as it lists the sessions of a linked one, through the link of the active daemon or its own background session. This is a request of its own beside those lists: a computer that is slow or knows nothing of it changes neither its own workspaces nor anything of another computer.

Rows name their computer once there is more than one. Those of a computer that went away stay, dimmed and without their actions, as its sessions do, and leave the badge. The host filter of Home applies to them. Done goes to the computer the automation belongs to. Open connects to that computer and shows its Automations page.

## Alternatives considered

- **The existing lists of schedules and runs**: they work with older daemons, but carry every prompt and the output of 100 runs every 12 seconds, also over a phone connection.
- **The event of an automation that needs attention**: a daemon picks one client to show it, and would count a background session as a place where the user looks. It also says nothing of what was there before the app connected.
- **Approve in the row of another computer**: the gate card shows the summary, the choices and the note, which a row does not.

## Consequences

- A daemon without the request answers with an error and shows no alerts, as before.
- A new failure on another computer shows up to 12 seconds later than one of the active computer.

## Verification

`protocol/automation_alerts_test.go` covers what counts, `server/automation_attention_test.go` the request, `state/automation_alerts_test.go` the merged list, and the scenario `TestKajiAlertsOfEveryComputer` a window and a phone with three computers, one of which goes away.
