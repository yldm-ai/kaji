# Agent Note: Placed work waits for a free slot

Status: implemented

## Problem

On 2026-12-27 `kaji run --on auto` started a session on mac-studio, and its own explanation said that the host was at 476% of its limits, with a load average of 48 on 10 cores and 0 free slots. Every other host took no work. [Placement ordered the hosts by their free slots](2026-12-26-placement-counts-the-load-now.md) but refused only at a cap, so a host without a slot was last in the order and still got the work once the others had refused.

## Decision

- **A host without a free slot refuses placed work**, with the reason `no_slot`. The host decides this in its gauge, under the lock that also keeps the reservations, so several daemons that place at once cannot overfill it.
- **The leading daemon applies the same rule to the load it reads.** A host whose daemon predates the reason says that it accepts work and tells its 0 slots, and is passed over too.
- **The work waits in the existing queue**: up to 5 minutes, as for a CPU, memory or number of sessions at its cap, or until a cloud node is ready. After that it fails and names the reason of each host.
- **A small machine expects smaller sessions.** Unless the config says otherwise, one more session is expected to take 1 core and 2 GB, but at most half of what the CPU and memory caps allow. An idle machine with one core has a slot that way.
- **A host without a slot needs no attention** on the status page. It is full, and nothing is wrong with it.

## Alternatives considered

- **Refuse only above 100% of the limits**: hosts just below a cap would go on taking work. Their own estimate says that one more session takes them over it, and the status would still call a host with 0 slots ready.
- **Check only in the leading daemon**: one place for the rule. Its reading is up to 3 seconds old, and two daemons could give the last slot away twice.
- **Close a host by its load average only while its cores are busy too**: an idle host would reopen at once after a burst. The load average of mac-studio was high while its CPU was below the cap, so this would have let the work through.
- **Wait without an end**: no work would fail on a busy fleet. Work whose client is gone would then stay queued with nobody to notice, as [the daemon owns it](2026-12-27-the-daemon-owns-queued-work.md).

## Consequences

- After a burst a host stays closed until its one-minute load average is down to its number of cores. On Linux that average also counts processes that wait for a disk, so a host with many of them takes no placed work.
- A host closes somewhat below its CPU and memory caps, where less than one session's share is left.
- [The cloud pool](../feature/2026-12-26-the-cloud-pool-works-within-a-budget.md) creates a node when the slots run out, which is earlier than before. Its budget and approval are the same.
- Work that can only run on this computer waits as well. Choosing a host by name starts it at once, whatever its load.
- A client from before this change says "did not answer" for the new reason.

## Verification

`TestPlacementQueuesWhileNoHostHasAFreeSlot` rebuilds the hosts of that day and frees one while the work waits. `TestGaugeRefusesAtEveryCap`, `TestFreeSlotsComeFromTheLoadNow` and `TestPlacerFollowsTheLoad` cover the reason, small machines, the last reservation and a daemon that predates the reason.
