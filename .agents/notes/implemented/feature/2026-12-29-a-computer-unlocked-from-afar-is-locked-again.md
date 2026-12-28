# Agent Note: A computer unlocked from afar is locked again

Status: implemented

## Problem

A viewer of the remote desktop can unlock a Mac with its account. After the viewer had left, or its connection had dropped, the Mac stayed unlocked with nobody at it, open to whoever walked by. The view has a button to lock it, which a dropped connection takes away and which is easily forgotten.

## Decision

The daemon locks the computer again half a minute after the last use from afar, when a viewer had unlocked it.

- **Who unlocked it**: two things have to be true. A client says that it answered the computer's question for an account (`remote_desktop.unlock_answered`), since the video session is encrypted from one end to the other and the daemon does not see the answer. And the daemon saw the lock screen go while somebody watched. A computer that was in use when the viewer came is left alone, and so is one that somebody at it unlocked.
- **When**: a clean end and a dropped connection are the same. The half minute lets a phone come back from a tunnel or another app without the password, and whoever connects in that time takes the duty over. With several viewers it is the last one that counts.
- **Sessions that operate the computer** keep it unlocked until they are done, because they could not go on behind a lock screen.
- **A switch** below "Allow remote control" turns it off, for a computer whose sessions need the screen for hours with breaks in between. It shows only where the daemon can lock the computer.
- **How**: `SACLockScreenImmediate` of the login framework, which is what Control-Command-Q does. It needs no permission, unlike posting those keys.

## Alternatives considered

- **Leave it unlocked when somebody moved the mouse meanwhile**: it could be the owner who sat down, or anybody else who found the computer open. The owner types a password once more.
- **Lock at once after a clean end**: it would save half a minute, but a view closed by a slip would ask for the password again.
- **Ask nsgo-remote who unlocked it**: its host knows about the answer but not whether the screen opened, so the daemon would watch the lock screen all the same.

## Consequences

- macOS only. On Windows and Linux Kaji does not ask for an account, and the daemon has no lock to use there.
- A daemon that stops or is replaced while a viewer is connected forgets that it was the viewer who unlocked the computer, which then stays unlocked.
- While video sessions run, and half a minute longer, the daemon looks at the lock screen once a second.

## Verification

`TestLocksAgainWhatAViewerUnlocked` drives the rules with a lock screen of its own and a clock that jumps. `TestRemoteDesktopUnlock` unlocks a host through the app and sees it locked after the view has gone. `TestMacLockIsFound` checks that macOS has the functions, and locks nothing. The lock itself was not tried on a real Mac.
