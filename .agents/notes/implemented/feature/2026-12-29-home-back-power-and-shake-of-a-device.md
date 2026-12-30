# Agent Note: Home, Back, Recents, Power and Shake of a device

Status: implemented

## Problem

The menu of a device on the remote desktop had the [volume and turning](2026-12-27-buttons-of-a-device-on-the-remote-desktop.md). The home screen, going back and the list of recent apps needed a swipe or a key that nobody could see, and turning the screen off or shaking a simulator was not possible at all.

## Decision

The menu and `kaji simulator press` have Home, Back, Recents, Power and Shake.

- **A device says which buttons it has**: `RemoteDisplay.Buttons` lists them. Android has Home, Back, Recents, Power and the volume, an emulator also turns. An iOS simulator has Home, Power, the volume, turning and Shake. The app shows only those, and the daemon refuses any other and names the ones there are.
- **Android** gets key events. **iOS** gets Home and the side button through SimulatorKit, and for Shake the notification that Simulator.app posts for Device > Shake.
- **Sessions do not see the list**, as they have no tool for the buttons.

## Alternatives considered

- **The app decides by the kind of device**: it would have to guess it from the name, and turning was already decided by whether a display belongs to a simulator in another list.
- **Recents on an iPhone**: it has no button for them.

## Consequences

- Power locks a real Android phone. Its code or fingerprint may then be needed at the phone.
- An Android device has no Shake.

## Verification

`packages/daemon/screen/devices` tests the buttons of a phone, an emulator and a simulator and what each sends to a fake `adb` and a fake Xcode, `packages/daemon/screen/remotedesktop` the refusal, `apps/cli` the command, and `TestRemoteDesktopStartsSimulators` and `TestRemoteDesktopShowsDevice` the menu.
