# Agent Note: Owner pairing and cloud-node remote desktop defaults

Status: implemented

## Problem

When an owner paired a phone or second computer through the quick Pair Device QR dialog (`pairDeviceDialog`) or `kaji daemon pair`, Kaji issued a `PresetOperator` invitation, which omits `daemon.manage`. When that phone then opened Android/Tinydroid on a GCP cloud node, two things collided:

1. Cloud nodes ran Linux and defaulted `remote_desktop` to `false` ([remote desktop default](2026-12-30-remote-desktop-is-on-by-default.md), [cloud nodes with Tinydroid](2026-12-30-cloud-nodes-come-with-tinydroid.md)), so opening simulators required enabling remote control.
2. Because the paired phone held `PresetOperator` instead of `PresetOwner`, the routed session to the cloud node was permission-limited and could not call `remote_desktop.start.request` or `set_daemon_config_request` (both require `daemon.manage`).
3. The UI surfaced raw daemon authorization errors (`permission denied: remote_desktop.start.request requires daemon.manage`, `permission denied: set_daemon_config_request requires daemon.manage`), offered a broken Enable button to devices lacking `daemon.manage`, and stacked duplicate error toast cards on every tap because `AppState.NotifyError` left `ToastContent.ID` empty.

## Decision

- **Quick pairing defaults to `PresetOwner` when the issuer is an owner.** Both `pairDeviceDialog` (`apps/internal/ui/modals/modals.go`) and `kaji daemon pair` (`apps/cli/internal/daemoncmd/pair.go`, which can [have another computer issue the invitation](2026-12-27-cli-fleet-pairing-qr.md)) request `PresetOwner` when the connected session holds full owner permissions (`protocol.AllDaemonPermissions`, or `Access == nil`). `kaji daemon pair` also exposes `--preset <owner|operator|viewer>` for scoped invites, and Settings > Access continues to create scoped Operator/Viewer invitations. If a custom principal has `access.manage` without owner permissions, quick pairing falls back to `PresetOperator` so it cannot escalate above its own grant.
- **A pairing link says what it allows.** The Pair Device dialog and `kaji daemon pair` name the access beside the code. An Owner link is worth every computer of the fleet: a session that this computer passes on keeps the rights of its device, and an Owner's are not cut. Nothing told the person that the quick link had grown from Operator to Owner.
- **Daemon authorization boundaries stay intact.** `remote_desktop.start.request`, `remote_desktop.simulator.set.request`, and `set_daemon_config_request` still require `daemon.manage` ([daemon owner rules](../architecture/2026-12-26-who-a-daemon-takes-for-its-owner.md)), and `limitHello` continues to cap routed sessions for non-owner principals.
- **Cloud nodes default `remote_desktop` to `true` once, while non-cloud Linux hosts stay off.** `protocol.RemoteDesktopDefaultFor(goos, cloudNode)` and `protocol.MigrateRemoteDesktopFor(c, goos, cloudNode)` use migration version `1` for macOS/Windows and version `2` for cloud nodes (`cloudNode == true`). `packages/daemon/config` detects cloud nodes via `KAJI_CLOUD_NODE=1`, `/etc/kaji-image`, or `~/.config/kaji-node`. Upgrading an existing v0/v1 cloud node turns `remote_desktop` on once without re-enabling desktop hosts whose owner turned it off after v1, and switching `remote_desktop` off on a cloud node afterwards is preserved.
- **The cloud fleet manager also enables `remote_desktop` once for managed nodes.** `CloudNodeRecord.RemoteDesktopDefaulted` records whether `Manager.ensureRemoteDesktop` has turned `remote_desktop` on once via `daemon.config.get` / `daemon.config.set` during `bringUp` and `watch`. That covers existing cloud nodes running older daemon binaries before they upgrade, while still respecting any subsequent manual switch-off.
- **UI permission errors are plain-language, localized, and deduplicated.**
  - `AppState.UserError` (`apps/internal/state/errors.go`) translates daemon RPC permission denials (`permission denied: <action> requires <perm>`, including prefixed variants) into localized strings (`permissionNeedsOwner`, `permissionDeniedHost`) while keeping OS filesystem errors (such as `sales.csv: permission denied`) and those of a shell (`zsh: permission denied: ./setup.sh`) untouched: behind a prefix a denial counts as the daemon's only when it names what it requires.
  - Remote desktop and simulator screens check `RemoteDesktopState.Refused()` / `CanManage()` (`Access.Allows(PermDaemonManage)`), hide Enable/Grant controls and simulator rows when the device lacks `daemon.manage`, and show localized Owner guidance (`remoteDesktopNotAllowed`, `remoteDesktopNotAllowedHint`, `remoteDesktopNoPermission`).
  - `AppState.NotifyError` normalizes the message via `friendlyErrorText` and assigns a deterministic toast ID (`"err:" + msg`) so NSGo's `ToastManager` replaces an identical active error card in place instead of stacking duplicates.

- **A device hears of its new rights at once.** The app offers and refuses by `ServerInfo.Access`, which it got once, when it connected. After somebody followed the guidance and made the device an Owner, it went on refusing by itself until its next connection. The daemon now sends `server_info` again to the live sessions of a principal whose grants changed; the client takes only `Access` from it (`EventHandlers.OnAccess`). Clients from before ignore a second `server_info`, so nothing about the protocol changes for them.

## Alternatives considered

- **Close the connections of a device whose rights grew**: works with every client, as they all dial again. Rejected because it cuts off terminals, uploads and commands of that device for a change that takes nothing from it.
- **Let the app ask the daemon in spite of what it knows**: repairs only the remote desktop, while other parts of the app hide what `Access` does not allow.

- **Allow `PresetOperator` to call `remote_desktop.start.request` and `set_daemon_config_request`**: avoids changing pairing defaults. Rejected because `set_daemon_config_request` mutates daemon-wide configuration and remote desktop grants full host/device control; granting them to Operators weakens the permission boundary between Owner and Operator.
- **Default `remote_desktop: true` on all Linux hosts**: simpler migration without cloud-node detection. Rejected because headless or shared self-managed Linux servers should still require an explicit opt-in, whereas Kaji cloud nodes ship with Tinydroid specifically for simulator use.
- **Enable `remote_desktop` only in the cloud-node daemon, without fleet manager migration**: fewer moving parts. Rejected because already-provisioned cloud nodes running older daemon binaries would remain stuck off until their daemon upgraded.
- **Disable the Enable button only, without toast deduplication or error translation**: fixes one click path. Rejected because direct config/simulator calls or concurrent failures could still leak raw permission strings or stack identical error cards.

## Consequences

- Newly paired personal phones and computers via QR code or `kaji daemon pair` receive Owner permissions and can enable/start remote desktop and Tinydroid on local and routed cloud hosts out of the box.
- Anyone who wants a restricted device can pass `--preset operator` / `--preset viewer` to `kaji daemon pair` or create a scoped invitation in Settings > Access.
- Existing devices that were previously paired as `Operator` remain `Operator` (no silent privilege escalation); they now see plain-language guidance to re-pair as Owner rather than raw protocol errors or stacked toasts.
- Newly provisioned and upgraded cloud nodes default `remote_desktop: true` so Tinydroid works immediately; an owner who switches `remote_desktop` off on a cloud node keeps that choice.
- Tests on Linux cloud nodes that exercise the `remote_desktop: false` flow must set `remote_desktop` off explicitly because cloud nodes now default it on.

## Verification

- `packages/protocol`: `TestMigrateRemoteDesktop` covers macOS, Windows, non-cloud Linux, and cloud-node v0/v1 -> v2 migration plus preserving explicit switch-off.
- `packages/daemon/config`: `TestRemoteDesktopDefaultIsAppliedOnce` and `TestCloudNodeRemoteDesktopDefaultIsAppliedOnce` cover default initialization, upgrade from v1, and keeping a later switch-off.
- `packages/daemon/fleet/cloud`: `manager_test.go` and `android_test.go` verify `ensureRemoteDesktop` turns `remote_desktop` on once and respects a later manual switch-off.
- `packages/daemon/server`: `TestOwnerPhoneControlsRemoteDesktopOnRoutedHost` verifies an owner-paired phone can toggle `remote_desktop` and start a remote desktop session on a routed host while an operator-paired phone is still denied `daemon.manage`.
- `packages/daemon/server`: `TestPairingInvitationScopesAndRevocation` verifies that a connected device is told its new rights.
- `apps/cli`: `TestDaemonPairDefaultsToOwnerPreset` and `TestDaemonPairPresetFlag` verify `kaji daemon pair` defaults to `PresetOwner` and honors `--preset`.
- `apps/internal/state` & `apps/companion`: `TestUserErrorTranslatesDaemonPermissionDenials`, `TestNotifyErrorDeduplicatesIdenticalCards`, and `TestPhoneRemoteDesktopPermissionNoticeAndDedup` verify localized plain-language permission errors, hidden Enable controls for Operators, deduplicated error toasts, and `PresetOwner` issuance from `pairDeviceDialog`.
- Live acceptance on GCP cloud node (`ubuntu 24.04 x86-64` with `/etc/kaji-image` and `/usr/local/bin/tinydroid`): isolated daemon defaulted `remote_desktop: true`, owner-paired client toggled `remote_desktop` off/on, started Tinydroid, captured live remote-desktop frame and PNG screenshot, sent tap and hardware key input, and stopped Tinydroid cleanly with zero leftover processes.
