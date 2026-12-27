# Agent Note: A long list builds only the rows near the screen

Status: implemented

## Problem

The workspace list, on the phone and in the desktop sidebar, the phone's Control page and the archived workspaces of Projects built one row for every entry. With several hundred workspaces, which is normal for an archive, opening such a page took a time that grew with the entries, and each of them kept its signals, its menu and its swipe actions while nobody could see it. The phone's list of all agents already built only what is near.

Opening a page with 500 workspaces took 572 ms for the phone's workspace list, 581 ms for Control and 258 ms for the archived ones, in the headless test kit on Linux arm64, whose own check of each layout is part of these times. With 30 workspaces it was 39, 29 and 13 ms.

## Decision

`motion.Near` is the one way to list rows on a page that scrolls when there can be hundreds. It is an NSGo `List` that uses the page's own scrolling, so groups, headers and whatever else stands on the page stay as they are, and each group of the workspace list has its own. A row's content is bound to its entry's key: a change reaches the row on screen without building it again, and a row that is far away is let go.

Every list guards the number of rows it builds with a test, not a time.

## Alternatives considered

- **One flat list with headers as rows**: a single list instead of one for each group, but it takes the groups' boxes, folding and drag targets apart, for the same number of rows.
- **Pages with "Show more"**: Control does this for its archive, 30 at a time, and keeps it, as that also keeps old sessions out of the way. In the workspace list every entry is looked for by eye and must be reachable by scrolling.
- **Build rows in the background after the page opened**: the first frame gets faster, and the memory and the work for each change stay.

## Consequences

What a row keeps for itself, such as an open menu, is lost once the row is far from the screen. State that has to outlive this belongs to the page or to the app's state, where picks and the cursor already are. Find in page and tests see only rows that are near, so a test scrolls to a row far down.

With 500 workspaces the three pages now build 71, 16 and 18 rows and open in 89, 24 and 10 ms. The workspace list builds about 14 rows for each group, also for one far down, as NSGo's lists have no length in a page's first layout: https://github.com/nsgo-dev/nsgo/issues/6703.

A row's height is a guess until it was on screen, so the scroll bar can move a little while the user goes through a long list for the first time.

## Verification

`TestNearBuildsOnlyTheRowsNearTheScreen` counts the rows built for a page of 500, changes one, removes one and scrolls to the end. `TestManyWorkspacesBuildOnlyTheRowsNearTheScreen` counts them in each of the four lists with 300 workspaces.
