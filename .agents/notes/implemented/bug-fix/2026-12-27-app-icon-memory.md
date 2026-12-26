# Agent Note: The Dock icon goes through NSGo

Status: implemented

## Problem

With its window hidden and nothing running, the desktop app on macOS had a footprint of 290 MB. 64 MB of it were two copies of the Dock icon: AppKit keeps the icon at the size of its picture, 1024 points, which is 2048 pixels in 16 bits a channel. Another 44 MB were one window-size drawing in 16 bits a channel.

## Decision

- `internal/appicon` only holds the pictures. The root sets the chosen one with `desktop.SetAppIcon`, which did not exist when Kaji wrote its own call to AppKit.
- Both sizes are repaired in NSGo: a large icon is kept at the 128 points it is shown at (nsgo#6500), and a canvas in several colors in 8 bits a channel (nsgo#6499).

## Alternatives considered

- Setting the size in Kaji's own code: smaller, but every other app with an icon choice would keep the fault, and Kaji a second way to do what NSGo does.
- Smaller PNGs: the settings page shows the same pictures, and the size in points would still follow the file.
- Dropping the drawings of a hidden window: the window can come back without notice, and would then be empty for a frame.

## Consequences

- The icon is set only where `desktop.CanSetAppIcon` holds, so not in headless tests.
