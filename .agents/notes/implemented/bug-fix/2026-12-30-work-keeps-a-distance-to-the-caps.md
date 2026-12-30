# Agent Note: New work keeps a distance to the caps

Status: implemented

## Problem

On 2026-12-30 at 12:06 and 12:07 two tasks were placed on pve3, at 91% of its limits with 79% of its memory in use, while an idle cloud node at AWS was refused. The pool created no node.

- pve3 has 62 GB, most of it in virtual machines, and a cap of 87%. The 4.9 GB below the cap were two sessions by their size, so it had a free slot. As the only host with one it was next, although it was the fullest of those that could be.
- The AWS node had nothing to do and 11.6 GB of free disk. 10 GB must stay free, and a session is expected to take 2 GB, so 0.4 GB were missing. [An idle host](2026-12-29-idle-hosts-and-cloud-disks-have-room.md) was allowed a tight first session for its memory only.
- The pool is asked when no host has a slot. pve3 always had one, so work never waited: the log of the control computer shows one wait in three hours and nine tasks on pve3.

The other hosts were refused rightly. The Macs were at 80 to 100% CPU from builds, tests and a game that Kaji did not start.

## Decision

- **A host close to its CPU or memory cap has no slot** (`nearCap` in `packages/daemon/fleet/placement/gauge.go`). Close is the last tenth of the cap, for the memory at most the size of three sessions. `HostLoad.nearCap` names the cap, and the reason says it.
- **The memory of an idle host counts for this only where that distance is a session or more.** The system alone fills three quarters of a laptop with 8 or 16 GB, and the rule for idle hosts decides there.
- **An idle host has a slot when half a session's disk space is free above the reserve**, and reopens at the reserve, as for the memory. The reserve itself stays free.
- **Work waits and the pool grows once only such hosts are left.** A host without a slot already leads to it. The message of waiting work now also says why no node comes.

## Alternatives considered

- **Refuse by the score, at 90% of any limit**: one number, the one that people see. The score counts sessions too, so a host with 9 of 10 sessions would lose its last one, and a host with 512 GB would close with 60 GB free.
- **Only order such hosts last**: they were last already. Being last does not help when the others are full.
- **Ask for a cloud node while a nearly full host takes the work**: no wait for the task. The host gets the work that overloads it, and the node comes too late for it.
- **Lower the caps**: no new rule. The caps are also where sessions [leave a host](../feature/2026-12-30-work-leaves-an-overloaded-host.md), so it would cut turns earlier.

## Consequences

- When all hosts are nearly full, work waits for minutes where it started at once before, and costs a cloud node if the pool is on. Without the pool it fails after 5 minutes and names the reasons.
- pve3 takes work only while its virtual machines leave about 5.5 GB below its cap.
- The first session on a node with a tight disk can bring it below the reserve. The node then takes no second one until garbage collection made room.
- A cap that somebody set is kept as it is: a host with `min_free_disk_gb: 25` and 22 GB free stays closed while it is idle.
- Each host measures itself, so this holds for a host once its own daemon has the change.

## Verification

`TestFreeSlotsComeFromTheLoadNow` has the readings of pve3 and of the AWS node from that day, `TestMemoryCapOfALargeMachine` a large host that stays open.

On 2026-12-30 the released build and this one ran side by side on pve3 and on the same AWS node, each pair with homes of its own, and both got `kaji run --on auto` within seconds. The released build chose pve3 at 92% (memory 80%) and refused the node. This build refused pve3, chose the node at 29%, and the session ran there. With the node cordoned the released build still used pve3 at 92%, and this one queued the work. **No node was created at a real cloud with this build**, since the credentials are on the control computer. There the pool of an earlier build had created a node at Google Cloud that morning, 34 seconds after work began to wait. That the policy of the AWS credentials allows `t3.large` follows from the nodes of 2026-12-27.
