# Agent Note: Browser tabs come back after a restart

Status: implemented

## Problem

The tabs of the built-in browser lived in memory only. Every restart, also the one an update asks for, closed all of them, while the files, panes and terminals of a workspace came back.

## Decision

The app keeps the tabs that show a web page on this device: address, title, profile, size, the workspace and whether it showed the tab. They come back with the same ids, so a session can go on in the tab it opened. A page loads only when its tab is shown or a session uses it, which the browser already does for pages that nobody has looked at for a while. A page of another computer waits until the app is connected to that computer.

A name and password in an address are left out. Tabs of an archived workspace and of a deleted profile do not come back. At most 100 tabs are kept, the ones opened last.

The tabs of further windows end with their window. Otherwise two windows would write over each other, and a new window would open with copies of the tabs of the first one.

## Alternatives considered

- **Keep them in the layout of the workspace**: the layout belongs to the workspace on screen, while a session can open a tab in any workspace.
- **Load all pages at the start**: each is a process of its own, and most of the tabs are not looked at again.
- **Pinned tabs**: with the tabs back after a restart, a pin would only change their order.

## Consequences

What a page had in memory, its history and its scroll position are gone after a restart, as after a page has rested.

## Verification required

`TestBrowserTabsComeBackAfterARestart` starts the app again with tabs of the user, of a session, with a fixed size, of another computer, of a deleted profile and of an archived workspace, and opens a further window.
