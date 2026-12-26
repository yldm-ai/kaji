# Agent Note: Push devices are read under their lock

Status: implemented

## Problem

The daemon keeps the list of registered push devices in memory and drops it when a device registers or leaves. It read the list from the database without holding the list's lock. A device that registered during that read dropped a list that was not kept yet, and the older list was kept afterwards. The device then got no push until another one registered or the daemon started again.

## Decision

`listPushDevicesCached` holds the lock from the read to the moment the list is kept, so a registration drops the list after it is kept.

## Alternatives considered

- **A counter of changes that the reader compares before it keeps the list**: it lets other callers go on during the read, but the read is one short query that happens once per change.
- **No list in memory**: every notification would ask the database again, which the list was made to avoid.

## Consequences

- Callers that need the devices wait for a read that is under way instead of starting their own.
