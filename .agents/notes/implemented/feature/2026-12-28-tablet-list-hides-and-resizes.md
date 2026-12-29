# Agent Note: The list beside a page on a tablet can be put away and dragged

Status: implemented

## Problem

From 670 points on, a tablet or an unfolded phone keeps the four tabs beside the page that is open. The list took 38 % of the window, at least 320 points, and nothing changed that: held upright, a conversation had 424 of 744 points. The desktop's key for its sidebar went to the Spaces tab and closed the open page.

## Decision

- The first page beside the tabs has a key in the place where other pages have the way back. It puts the tabs away and brings them back. While they are away it also carries the number of other conversations that wait, as the way back does on a phone.
- With a keyboard, the key that toggles the desktop's sidebar does the same (`mod+b`, or what the user set for it). In one column it still goes to the Spaces tab.
- The line between the two columns is a handle. The list goes from 280 to 480 points and always leaves 340 for the page. A double tap gives it its own width again, and screen readers move it as a slider.
- Both are stored on the device (`kaji.phoneListHidden`, `kaji.phoneListWidth`). The width is stored as the user wanted it, so a tablet that is turned upright and back has the same list again.
- Without an open page the tabs always show. Whatever asks for a tab, such as a notice about a computer, brings them back.
- The tabs stay mounted while they are away, so a search and a place in a list are kept. The computers' load is not asked for meanwhile.

## Alternatives considered

- **A key in the list to hide it and one in the page to show it**: each of the four tabs would need it, in a header that is short of room already. One key in one place does both.
- **One column while the list is away**: the way back would then close the conversation instead of showing the list.
- **NSGo's `ResizablePanelGroup`**, as in the desktop's workspace: the pages are one navigation stack that has to stay mounted when a fold takes the second column away, and a panel group would build it anew.
- **A share of the window instead of points**: rows of a list need the same width whichever way the tablet is held.

## Consequences

- The handle takes 6 points on either side of the line, and 10 more for a finger, from the list and from the page.
- The desktop's own sidebar keeps its fixed width and shows again on the next launch, as before.

## Verification

- `apps/companion/internal/mobile`: the key, the keyboard, a tab that is asked for, folding, the next launch, and dragging to both ends.
- `TestKajiMobileTwoColumns`: a real conversation with a draft while the list goes, comes back and is dragged.
- Not tried on a real tablet: dragging the handle next to the system's own swipe back.
