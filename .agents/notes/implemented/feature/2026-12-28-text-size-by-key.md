# Agent Note: Text and code grow and shrink by key

Status: implemented

## Problem

The interface size ended at 16 points and the code size at 15, too small for a large screen or weak eyes, and both could be changed in Settings only. The keys that make text larger in other apps did nothing.

## Decision

`text.larger` (mod+=) and `text.smaller` (mod+-) move the interface size and the code size one step each, and `text.default` goes back to 14 and 13 points. They are in the View menu and the command center too, and Settings offers 18 and 20 points for both.

- **Both sizes move together**: someone who presses the key wants to read what is on screen, which is mostly code. Each keeps its own setting for those who want them apart. A size at its end stays there while the other goes on.
- **No key for the default sizes**: mod+0 opens the fleet. Shortcuts in Settings can give it one.
- **A focused terminal keeps the keys**: it changes its own font size with them, as terminals do. The View menu shows its entries without keys, since macOS would give a menu's key to the menu before the terminal sees it.

## Alternatives considered

- **Zoom of the whole window**: decided against in `2026-12-26-interface-size-scales-text.md`.
- **A separate zoom level on top of the two sizes**: Settings would then name a size that is not the one on screen.
- **Moving the fleet off mod+0**: it would take a key from everyone who uses it.

## Consequences

- At 20 points texts are 1.43 times as large while columns, icons and spacing keep their size, so titles end in an ellipsis earlier.
- A user who had bound mod+= or mod+- to another action keeps that key, and the text action has none until they give it one.

## Verification

`TestStepSizeStopsAtTheEnds` covers the steps. `TestKajiTextSizeKeys` presses the keys in the app, checks the laid out size of a text and both settings, the default through the command center, and the last step.
