# Agent Note: The macOS daemon runs at normal priority

Status: implemented

## Problem

`kaji control digest`, `status` and `sessions` timed out after 15 seconds on a Mac that built releases, although the daemon used half a second of CPU in 45 and nothing in it was locked. The LaunchAgent that `kaji daemon service install` writes had no `ProcessType`. launchd then applies "light resource limits": the daemon and everything it starts ran at scheduling priority 20, and a build that somebody started over SSH at 31. With more builds than cores the daemon was the first to get no CPU.

Two short LaunchAgents that ran the same loop for 8 seconds beside each other on a busy Mac showed the difference: 109 rounds at priority 20 without the type, 1118 at priority 31 with `Interactive`.

## Decision

- **`ProcessType` is `Interactive`** in `RenderPlist` (`packages/daemon/system/service/service.go`), so launchd runs the daemon like a program that somebody started.
- **Installed services get it too**: `RaisePriority` (`packages/daemon/system/service/priority.go`) adds the key to the definition when a daemon started by the service begins to serve. It changes only a definition that `RenderPlist` wrote for the daemon's own home, and leaves one that already names a type.

## Alternatives considered

- **`ProcessType` `Adaptive`**: it follows XPC activity, which the daemon has none of.
- **Loading the changed definition again at once**: launchd ends the daemon for that. An update keeps the daemon's process, so the turns and clients of the user would pay for a key that also takes effect at the next login.
- **Lower priority for builds**: they are started by other programs too, which Kaji does not control.

## Consequences

- Agents, terminals and the builds they start run at normal priority as well, because they inherit it from the daemon. A build of an agent competes with the user's own programs like a build in a terminal does.
- A service that was installed before this change keeps the low priority until the next login. `kaji daemon service install` applies it at once and restarts the daemon.
- Linux is not concerned: the systemd unit has the normal CPU weight.

## Verification

- `TestAnOlderDefinitionGetsTheProcessType` and `TestRaisePriorityLeavesTheServiceOfAnotherHome` in `packages/daemon/system/service/priority_test.go`; the golden definition in `testdata/daemon.plist`.
- `ps -o pri` of the two LaunchAgents and of their children, as described above.
