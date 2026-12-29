# Agent Note: Pages can load through the connected computer

Status: implemented

## Problem

With another computer connected, the built-in browser reached the servers on that computer itself, but every other page loaded from the network of this device. A router or an intranet beside the computer did not open, and a site that only answers the computer's address refused.

## Decision

The menu of profiles has one more entry while another computer is connected: "Through" and the name of the computer. Its pages load over the connection the app already has, which can open a connection from the computer to any address. The app listens for them as a SOCKS proxy on the loopback address of this device, with a password made for each run, so that other programs do not reach the network of the computer with it. `tailscale.com/net/socks5`, which is already part of the app, answers the web view.

It is a profile because a web view has one proxy for all pages that share their sign-ins. It also keeps the sign-ins of a router there apart from the usual ones. The user cannot rename or delete the profile. Removing the computer closes its tabs and deletes the cookies.

The servers on the computer keep their forwards in this profile too, because the web views of Apple never ask a proxy for a loopback address. The pages leave the screen when the app connects to another computer, and load again when it is back.

If the proxy cannot listen, the page does not load. It never goes out directly without saying so.

The proxy keeps its port while the app runs, because a web view takes its proxy only when it is made. iOS closes the ports of a suspended app, and another program can have the port when the app is back. The app then drops the proxy, and the tabs that run through it get new web views on a new one (`renewProxy`). They get them also when the new one cannot listen, since the old ones would go on talking to the other program; a notice says so.

## Alternatives considered

- **Load all pages through the computer whenever one is connected**: the user would be signed out everywhere, and pages would be as slow as the connection.
- **Forward single addresses of the computer's network like its own servers**: a site has to see its own name, and a certificate is for that name.

## Consequences

A web view on Windows cannot give a password to a SOCKS proxy, so there the proxy takes any program of this device while the app runs. Android, the web app and older systems of Apple have no profiles and so do not have this. The phone app has no menu of profiles yet. A tab that is closed and opened again now also finds the server of the computer again instead of asking this device.

## Verification required

`TestPagesLoadThroughTheComputer` fetches a page through a real daemon, tries the proxy without the password, moves to another computer and removes the first one. `TestPagesLoadThroughTheComputerOnAnotherPort` has another listener take the port, and `TestBrowserTabTakesANewWebView` sees the web view made again.
