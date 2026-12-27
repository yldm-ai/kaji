# Agent Note: A health check waits for a free port

Status: implemented

## Problem

The update to 0.2.1.184 was taken back on one of eight computers with "stopped answering health checks", which also ended the whole rollout. The new daemon had come up and listened. A test of another project was opening thousands of connections on that computer, so it had no ephemeral port left, and at the same minute the desktop app logged `connect: can't assign requested address` for the daemon's address. This error comes at once. The last check of `soak`, which gives a busy daemon 30 seconds, therefore ended within a millisecond, and the healthy daemon was killed.

## Decision

`probeHealth` asks again every 250 ms while the connection fails with `EADDRNOTAVAIL`, until the time of the check is up. It holds for every health check, each within the time it already had.

## Alternatives considered

- Asking again after any error: a daemon that is gone refuses the connection, and callers count on hearing that at once.
- A longer time for the check: ports that were closed are free again after 30 seconds on macOS and 60 on Linux, and gradually before that. 30 seconds are enough unless the other program goes on.

## Consequences

On a computer without a free port, a health check takes as long as it may, where it used to fail at once. If the shortage lasts longer than the 30 seconds of the last check, the update is still taken back.

## Verification

`TestHealthCheckWaitsForAFreePort` has a dialer refuse the first connections. The shortage itself was not caused again on a real computer.
