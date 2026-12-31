# Agent Note: Control watch retries after pending overflow

Status: implemented

## Problem

While a control center waited for a host's first `ControlWatch` response, linked `control.event` messages accumulated in `controlHost.pending`. The slice was capped at `eventLogSize`; once full, `linkEvent` silently discarded later events. The watch response then made the host look ready, so those event sequence numbers could never be requested again and Muse permanently missed them.

## Decision

The control center records `pendingOverflow` instead of silently accepting the loss. After applying the pending events from the current watch response, it keeps the host not ready and immediately performs another watch from the sequence it actually applied. The host's bounded event log can then replay events that arrived during the overflow window. A normal watch still completes once, and the pending slice remains bounded.

The regression test exercises the state transition directly: an overflowed first watch requests a catch-up, leaves the host not ready at the applied sequence, and a resumed response makes it ready at the next sequence.

## Alternatives considered

- **Silently drop events at the cap**: bounded memory, but permanently loses events and creates an undiagnosed sequence gap.
- **Remove the cap**: avoids this particular drop but allows a slow watch to consume unbounded memory.
- **Increase the cap only**: reduces the probability but preserves the same permanent-loss behavior at a larger burst.
- **Mark overflow and re-watch from the applied sequence**: chosen because it keeps memory bounded and uses the host's existing replay window to recover the burst.

## Consequences

An unusually slow first watch may issue one or more additional watch RPCs before declaring the host ready. Events inside the host's retained event-log window are recovered; a burst larger than that upstream window still requires state reconciliation and may omit transient events, but it is no longer silently treated as fully synchronized.
