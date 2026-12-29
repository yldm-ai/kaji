# Agent Note: A restart of the computer is no crash

Status: implemented

## Problem

A build that took over is on trial for ten minutes. When a daemon starts anew in that time, `Record.Crashed` took it that the build had crashed, went back to the previous one and reported the rollout as failed.

A Mac of the cluster restarted on its own seven minutes after it had got 0.2.2.162. Its daemon log ends without an error, and the other nine computers ran the same build. It went back to 0.2.2.161 with "the daemon 0.2.2.162 ended unexpectedly", and the rollout, which had been done, turned into a failed one that is not tried again before the next merge.

## Decision

- **A trial notes which boot of the computer it runs in** (`Trial.Boot`): `kern.bootsessionuuid` on macOS and `/proc/sys/kernel/random/boot_id` on Linux.
- **A daemon that starts in another boot goes on with the new build**, and the trial goes on too, in the new boot. When the build crashes after the restart, it goes back as before.
- **Where the boot is not known, every new start counts as a crash**, as before. That is also so for a trial that a version from before this change began.

## Alternatives considered

- **Compare the time the computer started with the start of the trial**: that time moves when the clock is set, and gopsutil computes it from the clock.
- **End the trial with the restart**: a build that crashes right after it would then stay.

## Consequences

- A build that takes the whole computer down is not recognized and stays. The daemon runs without special rights, so this is less likely than a restart that has nothing to do with it.
- A container that is started again keeps the boot of its host, so that still counts as a crash.

## Verification

`TestARestartOfTheComputerIsNoCrash`: a start in another boot keeps the build and its trial, a second start in the same boot goes back, and so does a record without a boot.
