# Agent Note: A computer answers to its own name in the home network

Status: implemented

## Problem

The daemon refuses requests whose `Host` is not an address, `localhost` or a configured name, which keeps web pages from pointing a name of their own at it. It refused `mac-mini.local` as well, the name under which people know their computer at home. The app then showed that a WebSocket handshake got status 403 instead of 101, which says neither what is wrong nor what helps.

## Decision

- **The computer's own names pass**: its host name, the first part of it, that part with `.local`, and on macOS the name under Settings > General > Sharing. They are read again after a minute, since the user can change them.
- **Only for requests from another computer.** Those need a credential anyway. Requests from the computer itself can do without one, so nothing changes for them: a page in its own browser must not get there by a name.
- **Every other name stays refused**, also under `.local` and without a dot. Anybody in a network can announce such a name.
- **The refusal says which name and what helps**, and the client turns it into `HostNameError`. The app shows the name and the two remedies: the IP address, or adding the name in Settings > Hosts > Other addresses for pairing. The refusal of older daemons is recognised too, as it begins with the same words.

## Alternatives considered

- **Letting every `.local` name and every name without a dot through**: somebody in the same network could then point a page at the daemon, and requests from the computer itself need no credential.
- **Only explaining the refusal**: safe, but the most common name would need a setting on the other computer first.
- **Asking the system's resolver whether a name leads here**: the answer comes from the same network that the check guards against.

## Consequences

- A name that a router gives the computer on its own, other than the host name, still has to be added.
- The refusal repeats the name from the request, quoted and shortened, as plain text.
- A browser does not let the web app read a refused handshake, so the reason is missing there.

## Verification required

`TestNamesOfThisComputer` covers the names, `TestOwnNamesPassTheAllowlistFromTheNetworkOnly` who may use them, `TestDialSaysThatTheNameWasRefused` the client, and `TestRefusedHostNameIsExplained` the app. Reaching a real Mac under its `.local` name from a phone has to be tried by hand.
