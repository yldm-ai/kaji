# Agent Note: Buttons of a device on the remote desktop

Status: implemented

## Problem

The remote desktop shows [attached phones](2026-12-26-attached-devices-are-displays.md) and [simulators](2026-12-27-simulators-start-from-the-remote-desktop.md), but only their screen could be used. Turning a simulator worked with a keyboard shortcut that nobody could see and a phone could not press, the volume could not be changed, and a picture of the screen had the size of the stream.

## Decision

While a device is shown, the top bar has a menu: save a screenshot, volume up, volume down, and for a simulator turn left. `kaji simulator press` and `kaji simulator screenshot` do the same.

- **Requests of their own**: `remote_desktop.device.press.request` and `remote_desktop.device.shot.request` name the display, so they work without a stream and the command needs none. The feature `remoteDeviceButtons` says that a daemon has them.
- **The same rules as the stream**: both need the right to manage the daemon and are refused while the remote desktop is off or for the computer's own screen.
- **A screenshot has the full size of the device**: it comes as PNG, or as JPEG when the PNG would not fit in one message.
- **Only a simulator turns**: a real Android phone could be forced into another orientation with a system setting, but that would stay after Kaji is gone.
- **iOS volume**: SimulatorKit has a message for any key of USB HID. An Xcode without it still shows and operates simulators; only the volume buttons say that they are missing.

## Alternatives considered

- **More kinds of `RemoteDesktopInput`**: an older daemon would ignore them silently, and the command would have to start a stream first.
- **Saving the last frame of the stream**: it is scaled down and compressed.

## Consequences

- The buttons of a real iPhone are out of reach, as Kaji does not show one.
- A simulator turns to the left only; four presses are a full round.
- Sessions that control the computer cannot press these buttons.

## Verification

`packages/daemon/screen/devices` tests what the buttons send to a fake Xcode and a fake `adb`, `packages/daemon/screen/remotedesktop` the rules and the picture, `packages/daemon/server` the requests, `apps/cli` the commands, and `TestRemoteDesktopStartsSimulators` and `TestRemoteDesktopShowsDevice` the menu.
