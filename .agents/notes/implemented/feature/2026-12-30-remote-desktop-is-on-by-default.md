# Agent Note: Remote desktop is on by default on Macs and Windows computers

Status: implemented

## Problem

`DaemonConfig.RemoteDesktop` was off by default, and the daemon writes every setting into `config.yaml`, so each computer had `remote_desktop: false` without anybody having chosen it. A phone listed all computers of its owner as off, and the simulators were refused with them, because they follow the same switch.

## Decision

- **`protocol.RemoteDesktopByDefault` decides by operating system**: on for macOS and Windows, off for plain Linux. Cloud nodes later moved to default on via `protocol.RemoteDesktopDefaultFor` and `remote_desktop_version: 2`; see [owner pairing and cloud-node remote desktop defaults](2026-12-30-owner-pairing-and-cloud-remote-desktop.md) (superseding the earlier cloud-node off default in [cloud nodes with Tinydroid](2026-12-30-cloud-nodes-come-with-tinydroid.md)).
- **A config from before gets the new default once.** `protocol.MigrateRemoteDesktop` runs when the config is read, as the merged cleanup rule does, and `remote_desktop_version` records it. Switching remote desktop off afterwards lasts. A Linux computer that has it on keeps it.
- **The daemon owns the marker.** `Manager.UpdateConfig` keeps it when a client sends the whole config back.
- **Nothing else opens.** A client still needs the right to manage the daemon, macOS still asks for Screen Recording and Accessibility, and `session_computer_use` stays off.

## Alternatives considered

- **The new default for new configs only**: nobody's choice is changed. Every computer that exists already would stay off, which is the problem.
- **On everywhere except cloud nodes**: Linux desktops would be included. The files that mark a node, in `~/.config/kaji-node`, are written after its daemon first started, so a new node would turn it on before it is known to be one.
- **The phone turns it on when it finds it off**: no migration. A phone would then undo what somebody switched off at the computer.

## Consequences

- Somebody who switched remote desktop off on a Mac or Windows computer before this version has to do it once more, since the config does not tell that from the old default.
- A Linux desktop needs the switch in Settings or the button that the remote desktop page shows.
- Tests that begin with remote desktop off set it so, because the default depends on the computer that runs them.

## Verification

`TestMigrateRemoteDesktop` covers macOS, Windows and Linux; `TestRemoteDesktopDefaultIsAppliedOnce` covers a new config, an old one, and switching it off for good. Not run: a Mac that updates, with a real phone.
