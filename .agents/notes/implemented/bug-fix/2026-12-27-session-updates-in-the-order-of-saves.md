# Agent Note: Session updates go out in the order of their saves

Status: implemented

## Problem

A session is changed and saved under its own lock, and announced after that lock is free, because listeners take time and may call back. Of two changes at the same moment the older one could be announced last. Every listener then stayed on the older record until the next change: the apps, the web page, linked hosts, `kaji` watching a session, and services of the daemon. Two of those services already read the current session again for this reason. A change could also follow the deletion of its session.

## Decision

- **One queue per session** (`updateOrder` in `packages/daemon/agents/session`): updates and the deletion are sent one after the other. The goroutine that sends also sends what others add meanwhile, so no lock is held while a listener runs, and a listener may change the session.
- **`Sequence` decides**: it numbers the saves, and a record saved later holds every earlier change. An update with a lower number than one already announced is dropped. Changes that are not saved keep the number and go out as they come.
- **Nothing follows a deletion**, unless a session with the same ID is created again.

## Alternatives considered

- **A check in each reader**: the app has one, since it also reads lists and connects to older daemons. The web page, the command line and the services in the daemon would each need their own.
- **Announce under the session's lock**: listeners that read the session would wait for themselves.

## Consequences

- When two goroutines announce at once, `broadcastUpdate` returns to one of them before its update is out.
- The app's own check stays for older daemons.

## Verification

`TestListenersEndWithTheLastSave` holds the announcement of a first save, lets a second one through and releases the first. Before this change the listener ended with the first.
