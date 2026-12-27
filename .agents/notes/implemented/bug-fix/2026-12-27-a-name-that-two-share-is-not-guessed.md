# Agent Note: A name that two share is not guessed

Status: implemented

## Problem

Copying a folder to a connected computer, a session that moves itself, and the image of a cloud node accept a name in place of an ID, and took the first entry with it. With two computers called "MacBook Pro" the files, or the session, could reach the wrong one, and copying can delete what is extra there.

## Decision

- `protocol.FindConnectedHost` finds a computer for all of them: an ID or server ID wins, then a name in any case. A name of several is an error that lists their IDs.
- The project of a cloud node follows the same rule.
- Filters that only show something, such as `kaji tasks list --host`, go on matching every computer of that name.

## Verification

- `TestFindConnectedHost` and `TestCloudProjectByName`.
