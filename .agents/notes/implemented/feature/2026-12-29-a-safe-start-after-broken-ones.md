# Agent Note: A safe start after broken ones

Status: implemented

## Problem

A phone connects to its last computer, puts the kept lists on screen and returns to the last conversation as soon as it starts. When one of these ends the app, every start ends the same way. On a phone the only way out was to delete the app, and with it the paired computers.

## Decision

`state.StartGuard` counts the starts in a row that ended before the app was usable, on phones and tablets. After two of them the next start shows a page before any of the app's state is made. It offers a safe start and a normal one.

- A start is counted as broken when it begins and is cleared once the app was on screen for five seconds. Leaving the screen clears it too, since the user or the system ends the app then. A start behind other apps, which the system freezes and ends soon, is cleared after one second.
- The count belongs to one version. A new version starts at zero, as it may carry the repair.
- A safe start (`BootOptions.SafeStart`) connects to no computer and does not start the Tailscale node, leaves the kept lists and messages alone, and does not return to the last conversation. The user picks a computer from the list. Nothing is deleted or written over.
- After a good safe start one more broken start is enough for the offer, as nothing says that the reason is gone. A normal start that the user chose keeps the count for the same reason.

## Alternatives considered

- **Start safely without asking**: the user would find an app without a connection and not know why.
- **Delete the kept lists**: they may be the reason, but they are also what the phone shows while a computer is away.
- **Read the crash reports of the system**: iOS hands them over a day later.

## Consequences

- A crash after the first five seconds is not counted, also when it happens on every start.
- A crash of one moment after the user left the app is not counted.
- What a start does by itself from now on has to ask `AppState.SafeStart` first.

## Verification

`TestTwoBrokenStartsOfferASafeOne`, `TestOnlyBrokenStartsCount` and `TestASafeStartTouchesNothing` in `apps/companion/internal/mobile`.
