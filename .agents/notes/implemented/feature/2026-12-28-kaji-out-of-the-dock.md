# Agent Note: Kaji can stay out of the Dock

Status: implemented

## Problem

Since closing the window leaves Kaji running, its icon stays in the Dock all day, also for a user who only reaches it through the menu bar, a key or a notification.

## Decision

- Appearance in Settings has "Show Kaji in the Dock" on a Mac, on by default. Off, `desktop.SetDockVisible` takes Kaji out of the Dock and the app switcher, which the row says.
- The menu bar icon is then the only way back to a closed window, so closing ends the app while that icon does not show, and a hidden window whose icon goes comes back, as on Windows and Linux (`keepWithoutWindow`).
- The window comes to the front again after the switch, since macOS makes an app that leaves the Dock inactive.
- The choice belongs to the device. Only the main window applies it.

## Alternatives considered

- **Hide the icon only while no window is open**: the icon would come and go with every closed window, and it is not what the setting of other apps does.
- **`nsgo.HideDock` at the start**: Kaji would never show in the Dock for a moment, but the option is set before the app can read its settings.

## Consequences

- With the switch off, the icon shows in the Dock for a moment while Kaji starts.
- The menu at the top of the screen still shows while a window of Kaji has the focus.

## Verification

`TestKajiWithoutWindow` switches it off and covers both ways back. The Dock itself is macOS's, which no test asks.
