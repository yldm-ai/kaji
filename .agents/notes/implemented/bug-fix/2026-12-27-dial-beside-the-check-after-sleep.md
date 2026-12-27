# Agent Note: A new connection is dialed beside the check of the old one

Status: implemented

## Problem

A connection that dies while a phone or a computer sleeps gives no sign. On the return Kaji asks the daemon for an answer and gives it five seconds, which a slow road needs. Only then was the connection dropped, and the next one waited for its turn to dial. The user looked at a dead app for six seconds or more.

## Decision

The check keeps its five seconds, but has a head start of half a second only. When no answer has come by then, another connection is dialed beside it, and the first one ready wins: an answer ends the dial, and a finished dial replaces the old connection at once. The new connection is handed to the next ordinary dial (`dialerFor`), so signing in, the subscriptions and the state of the page go the way they always do.

Only the answer to the question asked after the return counts. What was sent before the sleep and arrives after it keeps the connection from being called silent, but does not end the check.

## Alternatives considered

A shorter check would drop living connections on a slow road. Dropping the connection on every return costs a sign-in and a reload each time somebody looks at another app. Two whole clients side by side would both subscribe, and the page would have to choose between two states.

A host reached over SSH keeps the plain check: a dial there starts a tunnel and a process on the other side, which may ask the user for something.

## Consequences

A living connection that needs longer than half a second for its answer costs one extra dial, which is closed again.

## Verification

`TestDeadConnectionsAreReplacedAfterWake` cuts the links without closing them, wakes the app and fails when the replacement takes longer than the check. It also checks that living connections stay.
