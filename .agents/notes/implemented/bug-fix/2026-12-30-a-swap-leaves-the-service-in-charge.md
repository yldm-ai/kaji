# Agent Note: A swap leaves the service in charge of its daemon

Status: implemented

## Problem

`kaji daemon swap` asked the daemon to shut down and started the next one itself, with `--service-managed` when the old one had it. launchd and systemd start the daemon again only after a failed exit, so for them the service had ended. The new daemon said that it was managed, and nobody watched it: a crash left the computer without a daemon, a rollout that went back waited for a service manager that did nothing, and `kaji daemon service install` did not stop it first, so the service could not start.

## Decision

- **The daemon becomes the selected build in its own process** when the service runs it, by the way that updates and rollouts take ([one daemon process](../architecture/2026-12-27-one-daemon-process.md)): `swapInPlace` in `apps/cli/internal/daemoncmd/swap.go` offers the build and waits for the outcome. The process stays the one that launchd or systemd started, so the mark stays true. A build that does not start goes back in the same process.
- **Otherwise the mark is dropped, with a warning.** A daemon or a build from before that way cannot take part, and neither can a daemon that waits for work with `--force`. The swap then goes on as before, beside the service.
- **The service manager is asked whether it runs the daemon**, by reading its state only. A mark that an earlier swap left behind does not count.

## Alternatives considered

- **Write the selected build into the service definition**: launchd and systemd would start it after a crash too. The definition would name a file that belongs to a checkout or is cleaned up later, and every way back would have to restore it.
- **Have the service's own build start the selected one**: it does that for updates and rollouts, and [leaves pinned builds out](2026-12-26-the-cli-runs-as-the-daemons-build.md). Installed services with an older build would not do it either way.
- **Refuse the swap of a service daemon**: it works today, only without anybody watching the result.

## Consequences

- After a crash or a restart of the computer the service starts the build it was installed with, not the pinned one. Before, it did so only at the next login. In the first ten minutes a crash goes back to the build before the swap.
- A swap in place checks the build against a copy of the database first, so it can take longer than the start alone.

## Verification

- `TestSwapOfAServiceDaemon` in `apps/cli/internal/daemoncmd`, with daemons in temporary homes and a stand-in for the question to the service manager.
