# Agent Note: Webhook queues exist before the first attempt

Status: implemented

## Problem

The webhook Sender kept a newly emitted event only in memory while its first HTTP request was in flight. The queue file was created only after a failed attempt or during an orderly close. If the daemon was killed in that window, the next start had no event to replay, even though the delivery contract promises that undelivered events survive a restart.

## Decision

`Sender.Emit` persists a non-empty queue before waking the delivery goroutine whenever the Sender has a queue file. The existing retry, queue-folding, and close persistence rules remain unchanged. A receiver that answers successfully still sees the same event once; a crash during the first request can now replay the event by its stable ID.

The test uses a blocking HTTP transport. It emits an event, waits until the first request is in flight, and verifies that the queue file already exists before releasing the request.

## Alternatives considered

- **Keep persistence after the first failure**: preserves the smallest write footprint, but leaves the confirmed crash window and loses the event before retry state exists.
- **Write a separate journal entry for every event**: gives stronger crash granularity, but duplicates the existing queue format and recovery path without improving delivery semantics.
- **Persist before the first attempt and keep the existing queue format**: chosen because it closes the narrow window with one ordinary atomic queue write and preserves stable IDs, retry, and replay deduplication.

## Consequences

The first event queued for a file-backed Sender incurs an atomic write even if delivery succeeds immediately. Later events follow the existing disk-backed behavior. A hard daemon restart during the first request no longer silently drops that event; the receiver may see it again, which is already handled by the stable delivery ID and receiver deduplication.
