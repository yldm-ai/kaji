# Agent Note: Toasts stand clear of the composer

Status: implemented

## Problem

The desktop showed its toasts in the corner at the bottom right. In Kaji Desktop the files beside the conversation take 256 points, less than a toast, so every notice covered the right end of the composer: Send or Stop, the microphone and the menu of ways to send. A request for permission of a session one just opened even lay over the card with the same buttons.

## Decision

- **A toast stands above a composer that reaches under it**, eight points over the tray and the cards that belong to the composer, as it does on the phone. Everywhere else it stays in the corner.
- **Each composer says how much room it takes from the bottom of the window** (`ShellUI.ComposerRooms`): the main one, the one of a second conversation and the one of a side chat. It measures itself again when its size, the window or its column changes, and takes its word back when it goes.

## Alternatives considered

- **The corner at the top right**: the title bar, the branch and Commit are there.
- **A narrower toast**: it would have to fit 224 points beside the files, too little for a title and two buttons.

## Consequences

A toast hides some of the conversation instead of the composer. Over the large composer it stands near the top of the window.

## Verification

`toasts_test.go` in `apps/kaji/internal/ui/desktop/workspace`.
