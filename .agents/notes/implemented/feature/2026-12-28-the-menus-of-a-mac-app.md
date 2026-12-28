# Agent Note: Kaji has the menus of a Mac app

Status: implemented

## Problem

Kaji sets its own menu bar, which replaces the one NSGo makes. It left out what every Mac app has there: the Window menu with Minimize, Zoom and the list of windows, and About, Services, Hide, Hide Others and Show All in the app's menu. On a Mac the menu also gives these their keys, so ⌘M, ⌘H, ⌥⌘H and ⌃⌘F did nothing.

## Decision

- **On a Mac the menus have these items by their roles**, so macOS does the work, fills Services and lists the windows by itself.
- **About opens the page About in Settings**, which has the version, the updates and what is new. The panel of macOS would show less.
- **Other systems keep the menus they had.** Windows and Linux have no such items in an app's menu, and their window managers have the keys.

## Consequences

- ⌘M, ⌘H, ⌥⌘H and ⌃⌘F belong to the menu. A shortcut of Kaji a user puts on one of them is not reached on a Mac, as in every other app.

## Verification

`TestKajiMacMenus` reads the menus on a Mac and on Linux and opens About. The menu bar of a real Mac was not looked at: that needs a window on the user's screen.
