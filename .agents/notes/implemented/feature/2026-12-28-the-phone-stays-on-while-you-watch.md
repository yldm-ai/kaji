# Agent Note: The phone stays on while you watch a computer

Status: implemented

## Problem

A phone that shows another computer's screen dimmed and locked after its usual half minute without a touch. Watching is what the view is for: a build runs, an agent works in an app, a page loads, and the user looks on without touching. The lock also ended the stream, and the way back led through unlocking the phone and waiting for the picture again.

## Decision

`RemoteDesktopState.stayOnWhileWatching` holds the display on iOS and Android for as long as the view is open and its stream is live, through NSGo's `KeepAwake` with `Display`. It applies to video sessions and single pictures, to a computer's displays and to the devices attached to it. Alma's phone apps do the same.

## Alternatives considered

- **Also hold while the view connects again**: a lost connection is tried again for as long as it takes, and the phone would stay lit over an old picture until its battery is empty. A short break does not lock the phone either, because the system counts its time from the moment the hold ends.
- **Also on a computer**: a laptop on a desk shows the view in one of many windows, often left open. Its user has a setting for the display, and the note "Scenes let the display sleep" describes what comes of overruling it.
- **A switch in the settings**: closing the view ends the hold, which is what a user who wants the phone to sleep does anyway.

## Consequences

A phone left with the picture open stays on and uses its battery until the view is closed, the stream ends or the user locks the phone with its button.

## Verification

`TestRemoteDesktopKeepsThePhoneOn` watches a computer from a phone, a tablet and a Mac and reads the holds from the headless platform: before, while the picture is live, after the computer ended it, and after closing the view.
