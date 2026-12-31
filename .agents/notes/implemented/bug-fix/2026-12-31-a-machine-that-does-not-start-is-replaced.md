# Agent Note: A cloud machine that does not start is replaced soon

Status: implemented

## Problem

On 2026-12-31 the promotion of a canary failed because its cloud host was still `booting` after 30 minutes. The next version was accepted on a new host with the same image, so one machine was bad and not the image or the build. The code made half an hour and a failed promotion out of it:

- The limit of 15 minutes for a start began again whenever the daemon of the control computer restarted, which each rollout does. Two halves of it are the 30 minutes after which the acceptance gave up.
- `ssh` limits only how long a connection takes to open. One that hung afterwards was waited for until the end of the limit.
- A machine that stopped while it started was taken for one without an address yet.
- Another zone was tried only when the provider said that one was full, and another provider never.

What was wrong with that machine is not known: the log of the control computer could not be reached. The restart is concluded from the code and from the rollout of that hour. A healthy node at Google Cloud, measured on 2026-12-30, had finished cloud-init 66 seconds after its kernel started.

## Decision

- **A machine has 8 minutes to start, counted from the request for it** (`bootTimeout`, `RequestedAt`), across restarts of the daemon. After a restart it gets 2 minutes at least, since nobody looked meanwhile.
- **One with an address that gives no answer over SSH is given up after 4 minutes** (`answerTimeout`). A single connection has 90 seconds (`lookTimeout`), then a new one is opened.
- **One that stopped is given up at once**, if the provider says so.
- **It is destroyed and one more is made in the next zone of the region** (`notStartedError`, `ZoneLeft`), as after a zone that turned out to be full. This happens once per node. A zone that the user chose is kept, and so is a node that was ready before, because it holds work.
- **The acceptance of a canary then goes to the next account of the pool** that has credentials: Google Cloud first, then in the order of `cloud_pool.prefer`. Each stays within the budget. It goes on only when a machine cannot be had, does not start or [does not get its tools](2026-12-31-tools-that-hang-replace-the-machine.md). What else fails on one that runs, such as its agents, would fail elsewhere too.

## Alternatives considered

- **Only a shorter limit**: the promotion would fail sooner and still fail.
- **Two machines at once and keep the first**: the fastest way, and every canary would pay for two.
- **Every zone after a bad start**: two machines in a row point to something that the zones share, and each costs minutes.
- **Other regions**: images, prices and quotas differ by region, as [queued work reaches every cloud](../feature/2026-12-30-queued-work-reaches-every-cloud.md) says.
- **No packages in cloud-init**: images have them, and their download is half of a healthy start. Setup scripts may rely on the package lists that this brings, and nothing shows that it hung here.

## Consequences

- A machine that never answers costs about 4 minutes and its removal instead of 15 minutes and more.
- A machine that needs longer than 8 minutes is given up although it might have come. Azure deploys a network first, which counts.
- With no cloud in reach a canary tries each account, up to 20 minutes each, before the rollout waits for its next try.
- The control computer makes the host with the version it runs, so the limits and the second zone work once it has this one. The next account works as soon as the command that promotes has it.

## Verification

`TestMachineThatDoesNotStartIsTriedInAnotherZone`, `TestBootLimitCountsAcrossRestarts`, `TestHungConnectionIsReplaced` and `TestSlowStartSaysWhy` in `packages/daemon/fleet/cloud`, and `TestCanaryGoesToTheNextCloud` in `packages/daemon/release/rollout`, run against fakes in simulated time. They create no real machine.
