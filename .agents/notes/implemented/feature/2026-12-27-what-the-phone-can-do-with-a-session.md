# Agent Note: Moving a session, loops and unmerged work on the phone

Status: implemented

## Problem

Several things the app can do with a session had no way to them on the phone. The sheet that moves a session to another computer opened from the desktop's palette only, a loop could only be started by typing `/loop`, which the desktop had no other way to either, and a side chat by typing `/side`, and nothing said that a workspace's commits are not merged yet. An app that the system ended while the changes or a file lay over the conversation started on its first page, as if no conversation had been open.

## Decision

- The menu of the page about a session has "Repeat a prompt", where the computer runs loops, and "Continue on host…", where there is another computer, and "Ask in side chat", which takes what is written as its question. The desktop has the loop in the session's menu and in the palette.
- A loop set up from a menu starts without a prompt. Leaving it writes nothing into the message box, which only the typed command goes back to.
- A workspace with commits its base branch does not have shows the desktop's mark in the list of Spaces, and says so in words to a screen reader and on its page, after what is not committed and not pushed.
- The conversation under a page counts as the one that was left, so the next start leads back to it.

## Alternatives considered

- **Bring back the page over the conversation as well**: its content, a file or the changes of that moment, can be gone, and one press opens it again.
- **Another agent for a session as an item of the menu**: the menu at the message box already lists the agents beside the models.

## Consequences

The mark for unmerged commits is as old as the last status of the checkout.

## Verification required

`TestKajiMobileComesBack` (leaves from the page over the conversation, and starts a loop and a side chat from its menu) and `TestKajiLoops` (sets one up from the menu of the session).
