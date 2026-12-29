# Agent Note: The remote desktop's bar shows the computer's name on a phone

Status: implemented

## Problem

With several displays the bar held a select of up to 200 points beside its round buttons, so a phone showed one letter of the computer's name, and the select sat higher than the buttons.

## Decision

In a window under the compact breakpoint the displays and devices are a menu behind a round button like the others (`remoteDisplays` in `screens/remote_displays.go`). A wider window keeps the select. Both kinds of session, pictures and video, now fill the same control.

## Alternatives considered

- **The displays in the menu of open windows.** That menu is missing where the host cannot list its windows, such as under Wayland or without the Accessibility permission, and there the user still changes displays.
- **A row of its own below the bar.** It takes height from the picture all the time for something chosen now and then.

## Consequences

- The bar no longer says which display is shown; the check mark in the menu and the button's accessible name do.
- The view covers the app outside the phone's pages, so it goes by the window's width and not by `compactMemo`, which asks the page look.
