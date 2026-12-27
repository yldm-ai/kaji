# Agent Note: Tools that are not used can be hidden

Status: implemented

## Problem

Kaji has more tools than one person uses. Each has its button in the tool bar, its entry in More or its pane in the menu of a new tab, and nothing could be taken away.

## Decision

- **A right-click on the tool bar lists the tools with a check**: the places and buttons of the bar, the entries of More, and the panes of a workspace. Settings > Appearance > Tools to show has the same list and says how many are hidden. The list stays open, as one rarely hides a single tool.
- **Hiding takes the button or entry away and nothing else.** Data stays, what runs goes on, and the command center and the shortcuts open the tool as before. The command center got a row for the Studio, the one place it did not have.
- **A hidden place shows its button while it is open**, so the bar always says where the user is.
- **Home, the search, Settings and a workspace's chat cannot be hidden.** Without them there is no way back.
- **The choice belongs to the app on this device**, like the theme. It is saved as names that never change their meaning; a name that a version does not know is kept and not counted.

## Alternatives considered

- **Presets such as a simple and a full mode**: which tools are too many differs from person to person.
- **Switching features off**: a schedule or a bot that stops because its button was hidden would surprise. Bots already have such a switch.
- **Hiding controls of the message box as well**: they show only when they apply, and the power menu holds the rest.

## Consequences

- A new place, entry of More or pane belongs in the list of `shellkit/tools.go` too, and needs a row in the command center.
- The phone's layout is not changed; it has its own few destinations.

## Verification required

`TestKajiHideTools` hides two places and a pane, opens a hidden place from the command center, and puts one back in Settings. `TestLegacyVisibleActionsStayInThePalette` keeps every place reachable from the command center.
