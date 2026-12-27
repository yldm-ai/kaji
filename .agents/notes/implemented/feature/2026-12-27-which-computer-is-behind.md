# Agent Note: Say which computer is behind

Status: implemented

## Problem

A daemon that the Kaji app started is updated by that app alone. An update of all computers left it out with "the desktop app manages this daemon", and Settings > Hosts showed its version without saying that it is old or what to do.

## Decision

- **The Hosts page names the newer release and says that the app has to be updated on that computer.** It does so for a daemon whose app manages it, when this app or another of the computers has a newer release.
- **Only releases count.** A development build on one computer is nothing the others could get. Two versions without a known order are not compared.
- **Nothing restarts from afar.** The daemon belongs to an app that somebody may be using. That app looks for updates by itself.
- **`kaji daemon rollout` gives the same advice** for a host it leaves out for that reason.

## Alternatives considered

- **Replacing the daemon over SSH**: the app would find a daemon it did not start, or start its own old one again.
- **Asking the other app to look for an update**: there is no such call today, and the app looks by itself.
- **Asking the release server for the newest version**: one more request for something the connected computers mostly know.

## Consequences

- When all computers have the same old release, none is behind. The app's own update notice covers that.
- A daemon without an app is not marked: it updates itself or from here.

## Verification required

`TestNodesBehind` covers which daemons are marked and which versions count. The line on the Hosts page has to be looked at once with a second computer whose app is older.
