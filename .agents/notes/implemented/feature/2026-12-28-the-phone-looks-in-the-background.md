# Agent Note: The phone looks at its computers in the background

Status: implemented

## Problem

A phone hears from its computers over a connection of its own, which iOS cuts a few seconds after the app leaves the screen. A session that began to wait after that was told only when the user opened the app again. The app has no push capability.

## Decision

- **The app asks the system for time in the background** (`core.ScheduleBackgroundRefresh`, at most every 15 minutes) while notifications and the new switch "Look now and then in the background" are on. The switch is on from the start.
- **In that time it renews its connections**, by the same check that runs when the app comes back, asks each computer for its sessions and shows a notification for each that began to wait since the app last heard of it. The lists follow over the renewed connection, and with them the widget and the badge.
- **The notification has a title alone**: that of the notification a computer sends, with the names of the session or workspace. A computer takes a workspace's secrets out of the text of its notifications; the phone cannot, so it leaves the text out. There is no button to allow either, as nothing on the notification says what would be allowed.
- **All notification settings hold**: which events, mute, snooze, sound and the gathering of what finished.
- **The text says what cannot be expected**: iOS decides when, and nothing comes once it has closed the app.

## What does not work

- **After iOS has removed Kaji from memory nothing comes** until the app is opened. The system then starts the app without its window, and the credentials of the computers are readable only while the phone is unlocked. The look ends without an error, a change to a computer or a deletion. Making them readable while the phone is locked weakens their protection, which is a decision of its own.
- It is no push: iOS grants the time by how often the app is used, by battery and by network, often hours apart, and never while the user has turned off Background App Refresh.

## Alternatives considered

- **Push**: needs a service of ours that the computers report to and the capability in the App Store. It stays the way to notifications on time.
- **Keeping the connection open** with a silent sound or a location: against the rules of the App Store, and it empties the battery.
- **A longer processing run**: iOS grants those mostly at night on the charger.

## Consequences

- A session that a desktop has told of already can be told again on the phone, as the phone hears of it later and does not know of the other notification. When the app is still connected as the computer tells it, it stays with that.
- The Info.plist now lists background fetch. No permission and no entitlement come with it.

## Verification

`TestThePhoneLooksInTheBackground` with connections that die silently: one notification, none at the second look, none on screen, none when turned off, none without a window. Not tried on a real phone, where the times that iOS grants are seen only over days.
