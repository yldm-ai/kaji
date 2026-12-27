# Agent Note: A worker adds its own sessions to the answer of the control computer

Status: implemented

## Problem

A question about the sessions of the fleet is passed on by a worker to the [control computer](../architecture/2026-12-27-one-control-computer.md). That one lists the hosts it can reach. A worker that knows the control computer but was never added there was missing in the answer. One that it lost the way to was in it with what was last known, shown as offline and without the archive. The phone's list of all sessions then had no archived session of the very computer it is paired with, as those come from nowhere else.

## Decision

The worker looks for itself in the answer. When nothing in it is about this daemon, or only what was last known, it puts the reports on its own sessions there, chosen by the same request. A host in the request stands for this one once the control computer has matched it, as it may have another name there.

## Alternatives considered

Having the app ask its computer twice, once for the fleet and once for itself, would repair the page and leave `kaji control sessions` as it was. Making the control computer list every worker that asks would show hosts in all lists that nobody can open.

## Consequences

A worker the control computer does know, but whose sessions the request leaves out, looks for them once more itself. That is a read of its own memory.

## Verification

`TestKajiMobileSessions` pairs a phone with a computer that the control computer does not know and waits for its archived session. `TestAnEntryListsItsOwnSessions` has the control computer lose the way to one.
