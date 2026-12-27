# Agent Note: A font for the interface

Status: implemented

## Problem

The font of code could be chosen, that of the interface could not. People who read a certain font better, such as one made for dyslexia, had no way to use it.

## Decision

- Appearance in Settings has "Interface font" above the code font, with the same list for all fonts of the computer that have Latin letters.
- The root view of a window names the family, and NSGo passes it down to every text that names none, also in menus and dialogs. Code, terminals and drawings with a font of their own keep it.
- The system's font stands behind the chosen one for letters it lacks, and alone when the font is not installed any more.

## Alternatives considered

- **`Theme.Sans` of NSGo**: only Tailwind classes read it.
- **A font that comes with Kaji**: it would add to every download, and people have the one they want installed.

## Consequences

- Phones and tablets do not list their fonts, so the setting is not there.
- Texts that are drawn on a canvas, as in the studio's map, and the small windows of the pet keep the system's font.

## Verification

`TestInterfaceFamily` and `TestKajiCodeFont`, which finds the family in the sidebar, a reply and a menu.
