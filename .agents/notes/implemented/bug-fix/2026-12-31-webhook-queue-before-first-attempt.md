# Agent Note: Webhook queues exist before the first attempt

Status: implemented

## Problem

The webhook Sender kept a newly emitted event only in memory while its first HTTP request was in flight. The queue file was created only after a failed attempt or during an orderly close. If the daemon was killed in that window, the next start had no event to replay, even though the delivery contract promises that undelivered events survive a restart.

## Decision

`Sender.Emit` synchronously persists the complete non-empty queue before waking the delivery goroutine whenever the Sender has a queue file. This includes every later event added while a queue is already on disk, so a crash during any request cannot lose a newly queued event. The existing retry, queue-folding, and close persistence rules remain unchanged. A receiver that answers successfully still sees the same event once; a crash during delivery can replay the event by its stable ID.

The test uses a blocking HTTP transport. It emits an event, waits until the first request is in flight, and verifies that the queue file already exists before releasing the request. The synchronous write is intentional: `Emit` may wait for disk I/O, but never waits for the receiver.

## Alternatives considered

- **Keep persistence after the first failure**: preserves the smallest write footprint, but leaves the confirmed crash window and loses the event before retry state exists.
- **Write a separate journal entry for every event**: gives stronger crash granularity, but duplicates the existing queue format and recovery path without improving delivery semantics.
- **Persist every queued event before delivery and keep the existing queue format**: chosen because it closes the crash window for the entire queue, at the cost of synchronous atomic writes, while preserving stable IDs, retry, and replay deduplication.

## Consequences

Every event queued for a file-backed Sender incurs a synchronous atomic write even if delivery succeeds immediately, followed by queue-file removal when the queue empties. A hard daemon restart during any request no longer silently drops newly queued events; the receiver may see them again, which is already handled by the stable delivery ID and receiver deduplication. The caller pays disk latency, but does not wait on network delivery.
