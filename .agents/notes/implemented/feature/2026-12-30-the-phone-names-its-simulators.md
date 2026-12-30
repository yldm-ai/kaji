# Agent Note: The phone's settings lead to the simulators by name

Status: implemented

## Problem

[Simulators start from the remote desktop](2026-12-27-simulators-start-from-the-remote-desktop.md), in the menu of an icon without words in the bar of its view. On a server without a screen, where [Tinydroid](2026-12-29-tinydroid-android-device.md) runs, the view ended with "This computer cannot be controlled remotely" beside that icon. Nobody found Tinydroid who did not know the way.

## Decision

- **Settings on the phone has a row "Simulators"** below the remote desktop. `RemoteDesktopState.ShowSimulators` opens the same view with `SimulatorsPage` on: with several computers it asks for one first, then lists its simulators and starts no stream of its screen.
- **A press on a simulator starts and shows it.** `ShowDisplay` ends the page, so everything after that is the remote desktop as before, with its menu to shut the simulator down.
- **The view shows the same list on a computer without a screen**, however it was opened, in place of the error.
- **The switch of the remote desktop still counts.** While it is off, the page says so and offers to turn it on. A Tinydroid that is not installed has the same button as in the menu, which opens how to get it.

## Alternatives considered

- **A label on the icon in the bar**: no new page. The bar of a phone has no room for it beside the computer's name, and it is still inside a view that shows an error on a server.
- **A page of its own among the settings**: it would repeat choosing a computer, turning the remote desktop on and showing a stream.

## Consequences

- The settings of a computer without simulators have the row too, and its page says that none is installed: the phone only knows after asking.

## Verification

`TestPhoneOpensSimulatorsFromSettings` goes from Settings to the picture of Tinydroid on a server without a screen and with remote desktop off. Not run: a real phone.
