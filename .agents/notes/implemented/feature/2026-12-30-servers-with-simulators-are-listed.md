# Agent Note: The remote desktop lists servers that have a simulator

Status: implemented

## Problem

The [list of computers](2026-12-29-the-remote-desktop-lists-the-fleet.md) left out every computer without a screen of its own. A Linux server or [cloud node](2026-12-30-cloud-nodes-come-with-tinydroid.md) has none, but it can run Tinydroid, whose screen the remote desktop shows. On a phone nothing led to it.

## Decision

- **`RemoteDesktopStatus.Simulators` says that a computer without a screen has a simulator or emulator it can run.** It is told while remote desktop is off as well, so that the list can offer such a computer with the words that it is off, and its page turns it on.
- **The app lists it as `RemoteComputerSimulators`**, with "Simulators" in place of "Ready". A server without one stands [below the others](../bug-fix/2026-12-30-the-remote-desktop-tells-away-from-screenless.md).
- **The daemon remembers the answer for a minute.** A list asks every ten seconds, and looking for simulators can run programs such as `adb`. The status is answered beside the client's other messages for the same reason. It waits at most a second for the first look and never for a later one: `simctl` took 24 seconds on a Mac on which several simulators ran, and `kaji daemon computer-apps`, which needs the same status, gave up after five. The attached devices that the same status shows come from `adb` and `simctl` too, so it waits at most a second for them as well, and then shows the last list. A session or a viewer that picks a device still waits for a current one.
- An older daemon does not send the field. There, a device that is attached and shown among the displays counts.

## Alternatives considered

- **The app asks for the simulators of each computer**: no new field. The daemon refuses that request while remote desktop is off, which is how a server starts.
- **Every server in the list, in one order**: simple. The few that have something to show would be hard to find among them.

## Consequences

- A server on which Tinydroid was just installed appears within about a minute, and one whose programs are slow to answer with the first question after they did.
- The remote desktop of a cloud node stays off until somebody turns it on.

## Verification

`TestStatusOfAComputerWithoutAScreenNamesItsSimulators`, `TestStatusDoesNotWaitForSimulatorsThatTakeLong`, `TestStatusDoesNotWaitForDevicesThatTakeLong` and `TestRemoteComputerState`. Not run: a real cloud node with a phone.
