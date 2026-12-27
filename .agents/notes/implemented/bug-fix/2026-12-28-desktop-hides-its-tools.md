# Agent Note: Kaji Desktop hides the tools that Settings lists

Status: implemented

## Problem

Settings > Appearance > Tools has a switch for each button a user can hide. In Kaji Desktop four of them did nothing. Its sidebar and title bar were written later than the switches and showed Bots, Review and Terminal whatever the switches said, and Focus mode has no button there to hide. No scenario saw it: they all started the layout that is Kaji Studio today.

In the details of Kaji's own agent the list of models was 25 points high, half a row. The form above it has grown, and a scroll view in a column gives way before the dialog begins to scroll.

## Decision

- The Bots section of the sidebar and the Review and Terminal buttons of the title bar follow their switches. A hidden place that is open keeps its button until it is left, as in Kaji Studio, so that the user sees where they are and can close it.
- Kaji Desktop does not list Focus mode, which has only a menu item and a shortcut there.
- The list of models and the output of the diagnostics keep their height in the dialog, which scrolls instead.
- The scenarios for hidden tools run in both shells.

## Alternatives considered

- Leaving out the switches of Kaji Desktop: a user who works without bots or terminals has the same reason to hide them in either app.
- A button for Focus mode: the title bar has three toggles, and the same is one key away.

## Consequences

Whoever has switched one of these off in Settings loses the button in Kaji Desktop with this version, which is what they asked for. The menu and the shortcuts reach a hidden tool as before.

## Verification

`TestKajiHideTools` and `TestKajiSidebarStatus` in both shells, `TestKajiAgentSetup`, and the round of all scenarios in Kaji Desktop on a Mac.
