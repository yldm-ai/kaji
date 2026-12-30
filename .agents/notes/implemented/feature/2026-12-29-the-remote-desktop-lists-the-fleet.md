# Agent Note: The remote desktop lists the computers of the fleet

Status: implemented

## Problem

The remote desktop showed the screen of the active host and of no other. Its page named that computer and had no way to another one: the user had to leave it, find the list of computers at the top of the phone's first page, go to the other computer and open the remote desktop again. A phone is often paired with a server that has no screen, and then the page led nowhere. When the active host changed under an open view, nothing started the screen of the new one.

## Decision

- **On a phone or tablet that knows several computers the page opens with their list.** A press shows that screen. With one computer it connects at once, as before, and so does a desktop.
- **The computer's name at the top is a menu of the same computers**, everywhere, so that going from one screen to the next takes two presses.
- **The list is `AppState.Computers`**, which [the phone's header shows too](../bug-fix/2026-12-28-the-phone-names-the-whole-fleet.md), asked for `remote_desktop.status`: a saved computer over the background session to it, a linked one through the daemon that leads there. A linked computer counts as in reach when the daemon that leads there says so, not the active host, which may have no way to it although the app has. All are asked again every ten seconds while the list shows.
- **It offers what can be connected to.** A computer with remote control off or without a grant is offered with those words, because its page is where both are put right. One without a screen of its own is offered when it has [a simulator to show](2026-12-30-servers-with-simulators-are-listed.md). [One in reach that has neither](../bug-fix/2026-12-30-the-remote-desktop-tells-away-from-screenless.md) stands below the others, and those out of reach are named in a line at the end. One that gives no answer to the question is offered, as an older daemon does not know it and the page says what is missing.
- **Choosing a computer makes it the active host.** `RemoteComputersState` keeps the chosen one as `target` and starts the stream when the app's connection to it is up, not before. A failure shows its reason, and the screen still starts if the app gets through later by itself.
- **Only the chosen computer's screen starts.** When the app enters the fleet by another computer because the chosen one is away, the view ends and says so. Input meant for one computer must not reach another.
- **What belongs to a computer is dropped with it**: the display, the picture, the privacy screen, the view of one window, and the lists of windows and simulators.
- `RemoteDesktopStatus` has `os`, the daemon's GOOS, for the list to tell a Mac from a Linux or Windows computer. It is empty from older daemons.

## Alternatives considered

- **A connection of its own for the remote desktop**, so that the active host stays. Its settings, grants, windows, simulators, reconnecting and unlocking all go through the active host, and the app would hold two connections to different computers under one name at the top.
- **Showing the active host at once and offering only the menu.** On a phone paired with a server the page would open with an error.
- **Listing every computer in one order, those without a screen greyed out.** In a fleet of servers the few with a screen would be hard to find.

## Consequences

- After the remote desktop closes, the app shows the computer that was looked at last.
- Each opened list costs one small request per computer in reach every ten seconds.

## Verification

`TestRemoteDesktopPicksComputer` has a phone paired with one of five computers: one more with a screen, one with remote control off, one without a screen and one out of reach. The others are linked to the paired one alone. It opens the list, goes to the second screen, by the menu to the one that is off, which it turns on, and back to its own, and types on each to see that the computer whose screen shows gets it. The pictures on a real phone were not tried by hand.
