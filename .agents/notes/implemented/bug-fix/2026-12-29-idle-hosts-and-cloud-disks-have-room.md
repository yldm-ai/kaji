# Agent Note: Idle hosts and cloud disks have room for sessions

Status: implemented

## Problem

Work waited although the fleet had room. Cloud nodes were down to 0 to 8 GB of free disk space, below the 10 GB that placement keeps, so they took nothing. An idle MacBook Air with 140 GB free had no slot, and pve3 was held back by its memory cap.

- A node had a disk of 40 GB. The system, the tools and the reserve take about 20 GB of it, and one Go build cache was allowed 20 GB. Sessions on a node already share the clone and that cache, so the disk was simply too small for its own limits. Building and testing the daemon once took a fresh node from 6 to 16 GB.
- The slots of a host are the memory below its cap divided by 2 GB. On a laptop with 16 GB the system alone uses more than 72%, which leaves less than 2 GB below 85%, and so no slot, although nothing ran there.
- A host that once reached its memory cap reopened 10 points below it. With 16 GB that is 75%, which such a laptop may not see for days. With 128 GB it is 13 GB that have to become free.
- 15% of a large memory is kept free for nothing: 19 GB of 128. The cache of ZFS, which Proxmox often uses, counted as used memory as well.

The fleet could not be reached from where this was worked on. The disk numbers are from the report. That memory is what closed the MacBook Air follows from the rules above and was not read on the machine; `kaji cluster load` there names the reason.

## Decision

- **A new cloud node has a disk of 100 GB** (`protocol.DefaultCloudDiskGB`), in the pool and outside it. The disk counts in the budget as before. What [garbage collection](../feature/2026-12-26-garbage-collection.md) frees on a low disk is in its own note.
- **An idle host has a slot when half a session's memory is free below its cap.** The estimate of 2 GB is generous, the memory above the cap is free too, and waiting would free nothing on a host where nothing runs. The CPU counts as before, [the disk by the same rule](2026-12-30-work-keeps-a-distance-to-the-caps.md), and a second session needs its full share.
- **An idle host reopens at its memory cap**, since only sessions that come and go need a margin. With sessions the margin is room for two of them, and at most the 10 points from before.
- **The default memory cap keeps at most 8 GB free**, so it is 85% up to 53 GB, 87% with 64 GB and 93% with 128 GB. A configured cap is used as it is.
- **The cache of ZFS above its minimum counts as available memory** on Linux.

## Alternatives considered

- **A build cache that all nodes share** (`GOCACHEPROG` with a bucket): a new node would start warm, and disks could stay small. It needs a service with credentials on every node, and whoever can write to it can put code into the builds of all others. The cache on one node is shared by its sessions already.
- **Grow the disk of a running node**: it would help the nodes that exist. Each provider has its own call for it, the file system has to grow as well, and a node lives for hours.
- **A lower reserve than 10 GB on nodes**: free at once. A single build can use that much, and a full disk fails every session on the node.
- **Expect smaller sessions everywhere**: simpler than a rule for idle hosts. Busy hosts would be filled further, which is what [the free slot](2026-12-27-placed-work-waits-for-a-free-slot.md) prevents.

## Consequences

- At the default prices a node costs about 0.008 USD more per hour at AWS and 0.011 at Google Cloud, also while it is stopped.
- Nodes that exist keep their disk, and so does a pool whose configuration has `cloud_pool.disk_gb`.
- The first session on a laptop can push its memory above the cap for a while. The host then takes no second one.
- The setting for the memory cap shows "Default" without a number, because it depends on the host.
- Each host measures itself, so a host changes with its own update.

## Verification

`TestFreeSlotsComeFromTheLoadNow`, `TestGaugeReopensOnlyClearlyBelowTheCap` and `TestMemoryCapOfALargeMachine` cover the slots, `TestParseReclaimableARC` the cache of ZFS. No machine with ZFS and no cloud account was used.
