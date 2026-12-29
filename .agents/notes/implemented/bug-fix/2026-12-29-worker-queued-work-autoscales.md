# Agent Note: Worker queued work can autoscale through the control computer

Status: implemented

## Problem

When every reachable fleet host was full, a worker's queued workspace request was sent to the control computer with an `askedBy` reachability list. Placement treated that list as a reason not to grow the cloud pool, and also rejected a pool node that appeared after the request began because the node was not in the worker's original list. The task therefore stayed queued until placement timed out even though the control computer could create and reach a pool node.

## Decision

Placement grows the cloud pool for movable work regardless of whether the request came from another daemon. The original reachability restriction remains for ordinary fleet hosts. A cloud host owned by the placing daemon is eligible when it becomes ready, because the control computer can route the worker's follow-up through that host. This keeps work within the asking computer's reachable fleet while allowing the fleet to expand for a queued task.

## Alternatives considered

- **Keep suppressing growth for requests with `askedBy`**: this preserves the old reachability check, but a full fleet has no path to start a movable task.
- **Remove the `askedBy` restriction for every host**: this would place work on a host the asking daemon cannot follow directly and would break the fleet reachability contract.
- **Add a new cloud host to the worker's list before placement**: this would require another fleet exchange before the existing queue can proceed and still leaves growth suppressed during the initial wait.

## Consequences

- A queued task from a worker can trigger the configured pool and starts on the new cloud host when it joins.
- Existing fleet hosts remain limited to the hosts named by the asking daemon; only cloud hosts owned by the control computer bypass that stale initial list.
- The pool budget and provider selection continue to decide whether a node is created. No cloud setting or approval requirement changes.

## Verification

`TestQueuedWorkerWorkGrowsAConfiguredGCPNode` fills a host, submits movable work with an `askedBy` list that cannot know the future node, and verifies that a configured GCP pool node is created and selected. The focused placement and queue regression suite passes.
