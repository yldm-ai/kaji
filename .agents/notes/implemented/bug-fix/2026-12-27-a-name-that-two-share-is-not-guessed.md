# Agent Note: A name that two share is not guessed

Status: implemented

## Problem

Copying a folder to a connected computer, a session that moves itself, and the image of a cloud node accept a name in place of an ID, and took the first entry with it. With two computers called "MacBook Pro" the files, or the session, could reach the wrong one, and copying can delete what is extra there.

## Decision

- `protocol.FindConnectedHost` finds a computer for all of them: an ID or server ID wins, then a name in any case. A name of several is an error that lists their IDs.
- The project of a cloud node follows the same rule.
- Filters that only show something, such as `kaji tasks list --host`, go on matching every computer of that name.

## Alternatives considered

- **Take the one that is online**: which computer that is changes from one moment to the next, so the same command could reach another one later.
- **Forbid equal names**: computers bring their own names, and two of the same model often have the same one.

## Consequences

- A script that uses a shared name stops with an error until it uses an ID. IDs and names that only one has work as before.

## Verification

- `TestFindConnectedHost` and `TestCloudProjectByName`.
