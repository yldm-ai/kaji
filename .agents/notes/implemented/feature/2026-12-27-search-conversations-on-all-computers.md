# Agent Note: Search conversations on all computers

Status: implemented

## Problem

The search over conversations asked only the computer the app was looking at. Somebody who works on several computers got "No matching chats" for a conversation that was there, only elsewhere. A search that failed looked the same as one without matches.

## Decision

- `AppState.SearchChats` asks the active computer at once and every other known computer once the typing has paused for 300 ms, through `callRemoteHost`, so over the daemon's link or the app's own connection. No daemon was changed.
- The matches of the active computer come first, then those of the others in the order of the hosts list. They appear as each computer answers. An answer to an older query is dropped.
- A match of another computer carries that computer's name. Opening it changes to that computer first, as a row of Home does.
- Computers that are offline or did not answer within 8 seconds are named under the list.

## Alternatives considered

- The daemon asks its connected hosts: it does not know the computers saved only in the app, and every link would have to run a newer version.
- One list sorted by rank over all computers: the ranks of two daemons cannot be compared, and rows would jump whenever a slower computer answers.

## Consequences

- A word typed on a phone goes to every connected computer, so a slow link carries one more request per pause.

## Verification

- The scenario `TestKajiCrossHostSearch` with two daemons.
- The scenario `TestKajiSessionSearchQuery` for the search on one computer.
