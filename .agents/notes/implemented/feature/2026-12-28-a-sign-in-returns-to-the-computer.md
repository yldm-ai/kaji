# Agent Note: A sign-in returns to the program on the computer

Status: implemented

## Problem

Command line tools sign in through a page that sends the browser back to `http://localhost:PORT`, where the tool listens. A session shows such a link in its reply. Pressed on a phone, the page opened and the sign-in ended on the phone's own loopback address, where nothing answers. Somebody had to go to the computer.

## Decision

- **The return address is parsed, never searched for** (`returnAddress`). The link counts when it is a web page, not one on a loopback address itself, whose only `redirect_uri` is `http` to `localhost`, `127.0.0.1` or `[::1]` with a port. Any other link opens as before.
- **A press asks first** (`AppState.SignInLink`). The user sees the site, the port and the name of the computer, and chooses Kaji's browser or the system's. No session can open the question or answer it.
- **Only that port, only on the connected computer.** The device listens on the same port of its loopback address, as the page knows no other, and carries connections through the tunnel of `browser_forward.go`. If something on the device uses the port, Kaji says so. Kaji opens no port in its place.
- **Only a device that may already reach the computer's ports is asked** (`tunnel.manage`). For any other the link opens like every link.
- **The port closes** with the tab, after ten minutes, when the app goes to another computer, and with the app.
- **The same sign-in started again keeps the open port**, with ten new minutes and its new tab. Closing the port and opening it again failed at times: a program the device starts at that moment holds a copy of the closed listener until it runs, so something still answers there and the port looks taken.
- **The desktop app asks too.** Connected to another computer it had the same fault, and all links go through `OpenWebLink`.

## Alternatives considered

- **Have the daemon open the page on the computer**: it needs a new right and a desktop session there, and somebody still has to sit at the computer.
- **Follow any page that goes to a loopback address**: a page could then reach any port of the computer without the user having seen it.
- **Another port when the named one is in use**: the page would return to the wrong program.

## Consequences

- Google refuses to sign in inside another app. The system's browser is the way for it. The port is carried there as well, but iOS suspends Kaji shortly after the user leaves it, so there the return may come too late.
- While the port is open, the page and every app on the device can send requests to that one program.
- A sign-in that sends no `redirect_uri`, or packs it into another parameter, is not recognised.

## Verification

`browser_return_test.go` reads return addresses, among them ones that only look right, and has a phone sign in against a daemon in both browsers: nothing opens before the answer, the return reaches the program, and the port closes with the tab, after ten minutes and with the computer. The repeated sign-in runs with a copy of the listener held open. It also covers a port in use and a device without access to ports. `TestWorkspaceSheetsFitSmallPhone` checks the sheet on the narrowest phone.
