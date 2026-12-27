# Agent Note: Kaji offers Kaji Studio on macOS only

Status: implemented

## Problem

Kaji Studio is an app for macOS only. Kaji itself also runs on Linux and Windows, and in a browser, where the Studio row of the sidebar, the command center and the list of tools led to an app that does not exist for the system. A notification about a mission did the same.

## Decision

- `AppState.OffersStudio` answers whether the user can open Kaji Studio from here, and everything that names it asks this one function: the sidebar, the command center and the list of tools under Settings > Appearance.
- The Studio page of Settings goes with it (`AppState.HasSetting`), from the list, the search and links to one of its settings. Everything on it describes the company in Kaji Studio and the work ordered there; the swarms of a session have their own limits. `kaji studio` and the phone still change it for a computer whose daemon does such work.
- Where Kaji Studio does not exist, a mission from a notification or from the control room opens in Kaji, among the work of the bot that leads it. If the mission is not listed any more, the page with the bots opens.
- Kaji Studio has its own office on whatever system it runs, so its scenarios still run on Linux.

## Alternatives considered

- **Say that there is no version for the system**: a button that can only answer no is not worth a row in the sidebar.
- **A build tag**: a test on one system could then not see what another one shows.

## Consequences

- A version of Kaji Studio for another system needs one line in `OffersStudio`.

## Verification

`TestStudioIsOfferedOnMacOSOnly` opens Kaji as on macOS, Linux, Windows and the web, looks for each of the places, its page in Settings included, and opens a mission from a notification and from a row of the control room.
