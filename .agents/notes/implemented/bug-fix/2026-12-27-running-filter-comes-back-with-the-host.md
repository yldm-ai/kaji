# Agent Note: The filter of what runs comes back with the host

Status: implemented

## Problem

The phone's Control tab takes the "Running" filter away while the host does not answer, as nothing is then known to run. After the host answered again, the filter stayed away until something in the list changed. `controlPage.counts` deletes the entry from the map that `ControlState.Counts` returns. That map was new for every caller at first. Since the row index keeps it, all readers share one, and the deletion stayed in it.

## Decision

`controlPage.counts` changes a copy of the map.

## Alternatives considered

- **`ControlState.Counts` returns a copy**: it is read on every change of the list by callers that only look, and the page is the only one that changes it.
- **Test rigs that never dial**: the fault showed as a test that failed once in a while, because the rig's own failed dial takes the host away for a moment. Not dialing would have hidden it.

## Consequences

- What `ControlState.Counts` returns is shared and must not be changed.
