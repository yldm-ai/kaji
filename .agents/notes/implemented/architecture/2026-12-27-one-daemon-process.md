# Agent Note: A daemon is one process that replaces itself

Status: implemented

## Problem

Every computer ran a load balancer that held port 6767 and started the daemon behind it, although at most one daemon served the home at any time. It balanced nothing: its purpose was to swap versions. For that it proxied every connection of clients and workers, kept a member protocol of standby, active and draining daemons, moved worker links between them, and stayed at the version it was installed with until the service restarted. Each computer therefore ran two versions of Kaji at once, and an old daemon lingered beside the new one for as long as a script ran. Users saw balancers, members and drains for what is one update.

## Decision

A home has one daemon process. It holds the address itself and becomes the next version with `execve`, in `packages/daemon/release/selfupdate`.

- **Order**: the new binary runs `daemon rehearse`, which opens a copy of the database. The daemon then drains, which fails with `BusyError` while it does work that only it can finish. After that it records the trial, selects the build and replaces its program. Before the drain a failure changes nothing.
- **What passes over**: the listening socket and the pipes of running scripts, as inherited descriptors described by an unlinked temporary file. The PID stays, so scripts stay children of the daemon and their exit codes arrive. Workers of sessions and terminals are separate processes that the new daemon connects to by their sockets.
- **Nobody is refused**: the socket stays open, so clients wait in its backlog. `config.PIDRecord.Replacing` tells `control.Find` to wait instead of reporting a daemon that does not answer.
- **Trial**: for ten minutes `daemon-rollout.json` names the previous build. A new build that fails to start, does not answer its first health check or takes longer than three minutes goes back by itself. One that crashes goes back at the next start, which is the job of launchd or systemd. A requested stop ends the trial in favor of the build.
- **Protocol**: `DaemonVersions` and `DaemonVersionAction` replace the cluster messages, and the feature `daemonVersion` replaces `cluster`. There is no shim for the old ones.

## Alternatives considered

- **Keep the balancer and run it on one computer only**: that is the shape the word suggests. The balancer never spread work over computers; the [placer](../feature/2026-12-26-swarms-are-scheduled-like-a-cluster.md) does. A daemon behind a balancer on another computer would lose its address when that computer goes away.
- **Stop the service and start it again**: it needs no code. Connections are refused meanwhile, scripts die, and a build that does not start leaves the computer without a daemon.
- **Socket activation by launchd or systemd**: the service manager would hold the socket. Both need a different service definition, and a daemon started over SSH or by hand has neither.
- **Start the new daemon beside the old one and pass the socket over**: a failed start would cost nothing. Two processes would need the home lock and the database at once, scripts would lose their parent, and the service manager would see its main process exit.

## Consequences

- Installations with a balancer cannot take this over by an update: it starts a new build with arguments that it does not know, notices the failure and keeps the old version. On each, `daemon service install` of the new release has to run once, which ends running scripts but no sessions or terminals. No rollback crosses that line.
- A daemon started by hand that crashes stays down, since nothing supervises it.
- Clients wait while the daemon closes and starts, normally for less than a second.
- Windows has no `execve`, so a daemon there is updated by the desktop app or by hand, as before.

## Verification

`apps/cli/internal/daemoncmd/standalone_test.go` replaces real processes beside a running script, a terminal and constant connections, and with builds that fail the rehearsal, fail to start, hang and crash. `TestRolloutAppliesABuild` does the same through `kaji rollout apply`. `packages/daemon/workspace/scripts/adopt_test.go` checks that no output is lost.
