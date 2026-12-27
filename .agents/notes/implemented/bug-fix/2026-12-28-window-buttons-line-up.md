# Agent Note: The system's window buttons line up with Kaji's

Status: implemented

## Problem

Kaji Desktop's title bar is 48 points high, but its windows opened with the platform's default height for a hidden title bar, which is 32 points on Linux and 28 on a Mac. The system centers its buttons in the height it is given, so close, minimize and maximize stood about 8 points above Kaji's own buttons beside them. It showed in a trial of the published Linux build on GNOME (Wayland) and on X11.

## Decision

The main window and every further window of Kaji Desktop open with `TitleBarHeight`, the height that the bar is drawn with. Kaji Studio has no bar of its own and keeps the platform's.

## Alternatives considered

- A bar as low as the platform's: the bar holds the branch, Commit and the tools, which need the room.
- `WindowControls.Offset`: it would have to know each platform's default height.

## Consequences

`desktop.TitleBar(cx).Top` is 48 in Kaji Desktop. The Cloudflare page and the notice that this computer is being controlled leave that much room above them, 16 to 20 points more than before.

## Verification

The build ran on Linux under X11 with openbox and under GNOME Shell 46 on Wayland, and the buttons were measured in the pictures. Windows and macOS follow NSGo's documentation of the height and were not looked at.
