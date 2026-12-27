# Agent Note: Search from the address bar

Status: implemented

## Problem

Words typed into the address bar of the built-in browser became `http://two words`, an address that opens nothing.

## Decision

- General in Settings has "Search from the address bar" with five services and the user's own address, where `%s` stands for the words.
- **It starts off.** What is typed goes to a third party, so the user names it. Off, the address bar works as before.
- Words are what has a space and no address before it. One word stays a name of the local network, which is what this browser is mostly for; a question mark in front searches for it.
- The setting belongs to the device, as the browser's profiles do, and nothing is asked for while typing.

## Alternatives considered

- **Suggestions while typing**: every key press would leave the computer.
- **A default service**: see above.
- **Searching for a single unknown word**: the name would have to be looked up first, and a typo in the name of a server would go to the service.

## Consequences

On a phone the address field has the normal keyboard while a service is chosen, since the one for addresses has no space key.

## Verification

`TestBrowserAddress`, `TestBrowserSearch` and `TestKajiBrowserSearch`.
