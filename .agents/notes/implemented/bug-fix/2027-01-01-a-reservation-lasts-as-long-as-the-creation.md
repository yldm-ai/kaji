# Agent Note: A reservation lasts as long as the creation it is for

Status: implemented

## Problem

A host keeps room for work that is placed on it, and gives it up after 2 minutes so that a daemon that asked and went away blocks nothing. The creation of the workspace may take 10 minutes (`forwardTimeout`), as a worktree of a large repository does. After 2 minutes the room was free again while the checkout still ran, no session showed in the load yet, and the host was given more work than its caps allow.

## Decision

- **The creation holds its reservation** (`Gauge.Hold` in `createWorkspaceHere`) for as long as it may take, and releases it when it ends, as before. One that nobody uses still ends after 2 minutes.

## Alternatives considered

- **Let every reservation last 10 minutes**: one number. An asking daemon that goes away would then close a small host for that long.

## Consequences

- A creation that arrives more than 2 minutes after its reservation has lost its room, as before.

## Verification

`TestAHeldReservationOutlastsTheOthers` covers few and many reservations, the release, and the end of a held one.
