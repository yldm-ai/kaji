# Agent Note: The phone resumes before the network flag settles

Status: implemented

## Problem

When iOS resumed Kaji from the background, the network watcher could still report `Online == false` for the first foreground update even though a route was usable. The wake handler skipped its probe in that case, leaving the phone on stale content until a later network event or liveness timeout. A newly connected client also waited for the heartbeat loop's next scheduling turn before the daemon knew the device had returned.

## Decision

The foreground transition from background probes unconditionally. Network-change and desktop-wake checks still require the system to report an online route, so ordinary offline states do not create needless dials. A successful connection sends the current client heartbeat immediately, then continues with the periodic and activity-triggered heartbeats.

## Alternatives considered

- Waiting for the network watcher to report online preserves the old guard, but leaves a resumed phone falsely offline when the watcher lags.
- Removing the online guard from every wake and network event retries while a device is genuinely offline, so the change is limited to foreground resume.
- Relying only on the periodic heartbeat delays presence after reconnect, so the successful-connect path sends one immediately.

## Consequences

Foreground resume can perform one probe while the system still reports offline; this is bounded by the existing probe and reconnect backoff. Phones recover stale connections sooner, and daemons learn presence immediately after reconnect. The regression test uses an explicit offline network flag during resume and verifies a fresh dial reaches connected state.

## Verification

`TestPhoneResumesWhileNetworkStillReportsOffline` covers the stale network flag and automatic reconnect. The focused state test command was attempted but is currently blocked before compilation because the environment cannot authenticate the private `github.com/nsgo-dev/nsgo-voice` module.
