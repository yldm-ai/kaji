# Agent Note: A request keeps its time across a restart of the daemon

Status: implemented

## Problem

A turn that waits for an approval goes on in its worker while the daemon is replaced, and the next daemon shows the same request again. It gave the request the time of the restart. With several releases a day, a session that had waited for hours read as waiting for a few minutes, `kaji control sessions` and `kaji host waiting` put it below newer ones, and the control center reported it as stuck once more after each release.

## Decision

**The session manager remembers when the waiting requests were made.** When it loads a session whose turn goes on, it clears the pending requests, because the turn asks them again, and keeps their times by ID in `liveSession.askedBefore`. `requestPermission` and `requestQuestion` take that time for a request with the same ID. A daemon that closes leaves the pending requests in the saved session; before, it withdrew them one by one, and their times were gone.

## Alternatives considered

- **Let the worker stamp the request**: the time would travel with it. A worker keeps the build it started with until its turn ends, and the turns that wait for hours are the ones with old workers.

## Consequences

- The phone and the app still announce such a request again after a restart. The daemon knows only the notifications it sent itself, and it needs that to take them back once the request is answered.

## Verification

`TestPermissionRequestSurvivesARestart` compares the times before and after a restart.
