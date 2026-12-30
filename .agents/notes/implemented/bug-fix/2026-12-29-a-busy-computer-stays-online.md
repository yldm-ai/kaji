# Agent Note: A busy computer stays online

Status: implemented

## Problem

A cloud node at AWS was reported offline many times a day while its agents built. It was looked at while that happened, on 2026-12-29:

- It is a `t3.large` in the credit mode `standard`, which [Kaji asks for](../../../../packages/daemon/fleet/cloud/aws.go) so that a quote holds. Its CPU credits were used up. Over five seconds the hypervisor withheld 70% of the CPU time that programs wanted, which left 0.6 of its 2 cores.
- `kaji.slice`, with all agents, and `app.slice`, with the daemon, had the same CPU weight of 100. The daemon's programs were waiting for the CPU 77% of the time.
- A daemon that took over from an older one needed 30 seconds until it listened. A host counts as offline after 15.
- On other distributions it is worse. The user's systemd gets the CPU controller on Ubuntu 24.04, but not on Oracle Linux 9, where the weight of a slice does nothing. [The note on the slice](../architecture/2026-12-27-agents-have-a-slice-of-their-own.md) took it for granted.
- The control computer could not tell a slow daemon from a computer that is gone. Both were "connection lost".
- A node without credits looks idle as soon as its build ends. It got the next session at once, and was throttled again within minutes.

## Decision

- **Agents have a CPU quota**: all cores but one, or three quarters of a computer with fewer than four (`agentsQuota` in `packages/daemon/agents/agentworker/cpu_linux.go`). It is the `CPUQuota` of `kaji-agents.slice`.
- **The daemon goes first**: `kaji.slice` gets a `CPUWeight` of 20 against the 100 of the user's services. The quota alone does not help a throttled machine, whose cores are not all there, and the weight does. It has to be on `kaji.slice`, as systemd puts `kaji-agents.slice` into it and a weight counts among siblings.
- **The daemon sets both at run time**, when it starts a worker or finds one that runs, so a node has them with its next update. What an administrator set stays.
- **Without the CPU controller the agents stay off one core** (`spareCore`), on computers with four cores or more. Any user may do that to their own processes, and what they start inherits it.
- **Workers run at nice 10**, a tenth of the weight of a normal process, in place of 5. This is all there is on macOS and on small computers without the controller.
- **Placement counts the CPU that a machine does not get.** `HostLoad.cpuStolenPercent` is the highest smoothed share of stolen time, which fades with a time constant of 30 minutes. The free slots are counted from what is left, so a throttled `t3.large` takes work again some 15 minutes after its build.
- **A host that does not answer in time but takes TCP connections is `busy`** (`packages/daemon/fleet/hub/busy.go`). Its kernel answers when its daemon cannot. One that refuses, or takes no connection, is offline at once as before. A busy host has 30 seconds for a connection in place of 10 (including over SSH, see [Heartbeats and brief drops stay online](2026-12-29-heartbeats-and-brief-drops-stay-online.md)), gets no placed work, shows as "Not answering" on the status page, and is not reported as offline.
- **Busy ends after 5 minutes** (`linkBusyLimit`). A daemon that hangs looks the same and needs somebody to look at it.

## Alternatives considered

- **The credit mode `unlimited` for burstable nodes**: AWS would not throttle them. It bills the extra CPU, which no quote or budget of Kaji knows. The default type is one without credits, `c7i.2xlarge`, and is the better answer for a node that builds.
- **A drop-in that delegates the CPU controller**: it needs root, and changes the computer for every user on it.
- **A negative nice value or real-time priority for the daemon**: both need root as well, and everything the daemon starts would inherit them.
- **Only a weight, without a quota**: it wastes no CPU. The cap was asked for, and it also keeps the load average from reaching the point where SSH logins time out.
- **A longer limit for silence**: a computer that is really gone would be noticed later too.
- **The last known load decides whether a host is busy**: a node that the kernel or its owner ends under load would count as busy.

## Consequences

- With four cores or more the agents leave one unused, even when nothing else runs. `systemctl --user set-property kaji-agents.slice CPUQuota=…` changes that where there is a quota; the spare core has no setting.
- The user's terminals and scripts are not limited, as before. They share the weight of `app.slice` with the daemon.
- Workers that run already keep nice 5 until they are replaced.
- A host that is reached with `ProxyJump` cannot be checked by a plain connection and is offline as before.
- A client from before this change shows a busy host as not connected.

## Verification

Two containers stood in for the node, with the build before this change and the one with it: Ubuntu 24.04 with systemd, two cores of which they got 0.6 in total, and two sessions whose agent kept 48 loops running. A control daemon outside watched each.

| | before | after |
|---|---|---|
| Restart of the daemon until it answers, with the CPU controller | 2.1 to 2.9 s | 1.5 to 2.0 s |
| The same without the controller | 4.6 to 11.3 s | 2.4 to 3.6 s |
| Daemon frozen for 55 s (`docker pause`, the kernel still takes connections) | offline and connecting in turns from second 38 | busy from second 37, online at once afterwards |
| Machine gone | offline after 3 s | offline after 3 s |

With nothing to do but answer, the daemon stayed online and answered within 0.1 s in both builds, so load alone does not reproduce the report: it takes a daemon with work of its own, such as a takeover. The hypervisor's stolen time was not reproduced either, only the CPU that is missing. The new build has not run on the node at AWS.

`TestAgentsLeaveCPUToTheDaemon`, `TestOnlyADelegatedCPUIsLimitedBySystemd` and `TestSpareCoreHoldsForChildren` cover the limits, `TestAThrottledMachineTakesNoWorkUntilItRecovers` the placement, and `TestABusyHostIsNotAway` and `TestABusyHostIsNotReportedOffline` the detection.
