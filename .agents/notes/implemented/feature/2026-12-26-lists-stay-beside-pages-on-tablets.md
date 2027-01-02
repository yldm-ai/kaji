# Agent Note: Lists stay beside their pages on tablets

Status: implemented

## Problem

A tablet and an unfolded phone got the phone's single column: a conversation covered the list it came from, and going from one session to the next meant back, scroll and press. The room beside the 640 point column stayed empty.

## Decision

- From 670 × 540 points, phones and tablets show two columns: the four tabs with their bar on the left, and the stack of pages they push on the right.
- The pages are the same stack in both layouts and are never built anew when the window turns or unfolds, so the draft, the selection and the place in a conversation stay. The lists are built anew and start where they were left (`phone.KeepOffset`).
- A tab changes the left column alone. The page on the right stays until another one is opened.
- The lowest page on the right has no back button, since it would lead to nothing. The system's back still closes it.
- Until a page is opened the right column lists every session of every computer, with a key for a new conversation (`pages.PhoneLanding`). It was blank with one icon, more than half of an iPad, and looked as if the app did not fit. The list has a filter of its own and asks the computers only while it shows.
- A new conversation takes the right column instead of the window. Whatever opens another page closes it, also a press on the row that is open already (`LeaveOverlays`), and its text is kept.
- Only the size of the window decides. The interface that a computer serves runs in a web view, and there an iPad with a trackpad has a fine pointer, which NSGo takes for a desktop.
- Dialogs are the phone's sheets here too, 560 points wide in the middle (`phone.Sheet`). Tablets had the desktop's dialogs, with its small type and keys, over pages of the phone.
- Pages that the desktop shares always have the phone's form (`screens.PageLook.Compact`). They asked for the window's width and so drew the desktop's tabs and rows in a column of 424 points.
- The list marks the conversation that stands beside it.
- The height counts too: a phone on its side is wide enough and leaves no room for a list, a keyboard and a composer.

## Alternatives considered

- The desktop layout on tablets: it needs a pointer, small targets and a keyboard, and every phone page would have a second version there.
- A list that folds away, as in a mail app: one more control for a column of at most 390 points. It can come when somebody misses the room.
- An empty right column that opens the last conversation by itself: it would mark as read what nobody looked at, and the last conversation may be on a computer that is away.
- Columns in the sheets for tablets, or a centered form: a second layout for each of some forty sheets.
- One tree with the lists always mounted under the pages: folding would keep the lists too, but the platform's own push and swipe back could not show them.

## Consequences

- A page must take its width from its own layout and not from the window. The composer's list of suggestions did, and no longer does.
- A window of the desktop's clients has neither: they keep their layout at any width.
- Where the hinge of a dual-screen phone lies is not asked for: the columns share the window and do not avoid it.

## Verification

`TestKajiMobileTwoColumns` opens, switches, turns, folds and unfolds against a real daemon. Every tab, the settings, the pages of the team, a conversation with its tools, the dialogs and a new conversation were opened in the simulators of an iPad Pro 13 and an iPad mini, upright and on the side. It was not run on a device.
