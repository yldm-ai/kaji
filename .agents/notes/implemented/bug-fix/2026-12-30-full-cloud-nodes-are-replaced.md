# Agent Note: Full cloud nodes are replaced

Status: implemented

## Problem

The node gcp-e15 was down to 2 GB of free disk space again and again, while nodes at Azure have 128 GB. The code asks every provider for the same size, by default 100 GB since [idle hosts and cloud disks have room](2026-12-29-idle-hosts-and-cloud-disks-have-room.md), and 40 GB before; Azure alone rounds up to the sizes it bills. The audit found what can still leave a node short:

- A pool with one session per node ordered 70 GB. The clone, the build cache of up to 20 GB and an Android device take the same room for one session as for two.
- Nobody checked that the root file system grew from the 20 GB of an image to the disk that was ordered. cloud-init does that, but a failure there does not fail the boot.
- A full node takes no work, but with unsaved work it stayed for two idle hours, counted in the hourly cap, and so could keep its replacement away.
- A node keeps the disk it was made with, and a `cloud_pool.disk_gb` in the configuration goes before every default.

Which of these made gcp-e15 small is not known: its record and the configuration are on the owner's computer, which could not be reached.

| Provider | Disk | Ordered by default | Made and billed |
| --- | --- | --- | --- |
| Google Cloud | pd-balanced, hyperdisk-balanced for c4, n4, m4, x4 | 100 GB | 100 GB |
| AWS | gp3 | 100 GB | 100 GB |
| Azure | Standard SSD | 100 GB | 128 GB |
| Alibaba Cloud, Tencent Cloud, Volcengine | system disk | 100 GB | 100 GB |

## Decision

- **The default of the pool is never below 100 GB** (`protocol.CloudDiskGBForSessions`). At the default price of 0.13 USD per GB and month, the 30 GB more for one session are about 0.005 USD per hour at Google Cloud.
- **A new node shows that it uses its disk before it takes work** (`diskScript`). The root file system must have four fifths of what was ordered. A smaller one is grown, and if that fails the node is given up with the reason. Size and free space go to the log.
- **A node tells its owner that its disk is full** (`CloudActivity.DiskFull`), by the same rule that keeps placement away from it, so garbage collection has had its turn.
- **A full node of the pool goes after its usual idle time also with unsaved work.** The copy, its check and the failure that keeps the node are those of [unsaved work does not keep a cloud node](2026-12-29-unsaved-work-does-not-keep-a-cloud-node.md). Work that waits then gets a new node.

## Alternatives considered

- **128 GB at Google Cloud as at Azure**: Azure's number is only a step of its price list. Google Cloud bills each GB, and nothing measured needs the 28 GB.
- **Raise a configured `disk_gb` to 100**: it would fix a forgotten setting, but spend money that the user decided against. `kaji cloud pool` shows where the size comes from.
- **Enlarge the disk of a running node**: rejected in the note about room on cloud disks, and still true, as a node lives for hours.
- **Replace a full node while it works, or at once when it is idle**: its sessions end with it. The usual idle time leaves time to answer one.

## Consequences

- A session with unsaved work on a full node ends after the idle time of the pool, and its history with it. Since 2026-12-31 every node [goes after 30 idle minutes](2026-12-29-unsaved-work-does-not-keep-a-cloud-node.md), so this differs only for a pool with a shorter time.
- A copy needs room on the node for the archive. When a disk is too full even for that, the node stays and `kaji cloud list` says why.
- A node with an older daemon does not say that its disk is full and keeps the 30 minutes.
- A node of the user's own keeps the 30 minutes too, as nothing makes a new one for it.

## Verification

`TestDiskScript` runs the script with stand-ins for the disk tools, and it was run unchanged on a real Azure node of 128 GB. `TestFullNodeOfThePoolIsReplacedSooner` and `TestFullNodeOfTheUserKeepsItsTime` cover the replacement, `TestCloudActivity` what a daemon answers, `TestCloudDiskGBForSessions` the size. No Google Cloud account was used.
