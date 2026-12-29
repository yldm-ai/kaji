# The remote desktop's bar shows the computer's name on a phone

With several displays the bar held a select of up to 200 points beside its round buttons, so a phone showed one letter of the computer's name. Below the compact breakpoint the choice is now a menu behind a round button like the others (`remoteDisplays` in `screens/remote_displays.go`); a wider window keeps the select.

The menu of open windows was no place for the displays: it is missing where the host cannot list windows, such as under Wayland or without the Accessibility permission, and there the user still changes displays.

The view covers the app outside the phone's pages, so it goes by the window's width and not by `compactMemo`, which asks the page look.
