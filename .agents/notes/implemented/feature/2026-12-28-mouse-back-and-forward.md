# Agent Note: The side buttons of a mouse go back and forward

Status: implemented

## Problem

The way back through the window was on two keys and two buttons in the title bar, and the way back through a site on the buttons above the page. The two side buttons that most mice have for it did nothing on macOS and Linux.

## Decision

`destination-host` in `ui/desktop/root.go` takes the click of a side button and runs `nav.back` or `nav.forward`, the same actions as the keys. It sits below the dialogs, so a click over an open dialog does not change the page behind it. It records activity on mouse down to claim the press. Without a mouse down listener, macOS hands the side button to native navigation before the click reaches Kaji. Navigation still waits for the completed click so the browser can take it first.

`BrowserTabLayer` takes the click over a page, turns the page of the site and keeps the click from the window. On Windows it only keeps it: WebView2 goes back and forward by itself. The page also follows a swipe with two fingers (`BackForwardGestures`), except on a phone, where the swipe from the edge leaves the browser.

## Alternatives considered

- **Listen on the whole window** (`kaji-root`): a click over a dialog would leave the page the dialog belongs to.
- **Go back in the window when the site has no page before**: the same button would then sometimes leave the browser.
- **Swipe with two fingers in the window**: a list that scrolls sideways needs the same movement.

## Consequences

The setting for shortcuts does not list the mouse buttons and cannot change them. The swipe was not tried on a trackpad.
