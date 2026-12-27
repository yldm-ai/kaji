# Agent Note: Sessions ask before they use an app

Status: implemented

## Problem

One switch lets sessions use a computer, and then all of it. Somebody who wants a session to click through a simulator also lets it write in the mail app. Kaji itself, password managers and System Settings are off limits only for the tools that name controls, not for clicks and keys.

## Decision

Under "Let sessions control this computer" stands a second switch, "Ask before a session uses an app". While it is on, a session's click, key or look at controls that would reach an app the user has not allowed waits for an answer in the session's own chat: allow the app in this session, always allow it for every session, or deny.

- **The app that is really meant**: for the pointer it is the app that macOS finds under the point, for keys the one in front, and for controls the one that is named. A drag is checked at both ends before the button goes down.
- **Only the user answers**: no mode of the session, no rule for a tool, no plugin and no other session through `respond_to_permission` on this computer does. The question goes away with the turn it belongs to.
- **Back to the app**: answering in Kaji's window puts Kaji in front, so the daemon brings the allowed app forward before it repeats the step.
- **Off limits stays off limits**: while the switch is on, clicks and keys do not reach System Settings, the prompts of macOS, password managers or Kaji either, so a session cannot press the button of its own question.
- **The list stays with the daemon**: Settings and `kaji daemon computer-apps` show it and take apps back. The settings that clients save do not contain it, so an app or phone with an old copy cannot bring an app back.
- **Off by default**: whoever let sessions use the computer before is asked nothing new.

## Alternatives considered

- **alma's helper**: it records every app as approved unless strict approval is on, and refuses with an error that tells the user to approve the app elsewhere. A question where the user already looks needs no such trip.
- **On by default**: it would stop running automations of people who turned computer use on on purpose.
- **Hiding other apps from screenshots**: a session would act on a picture with holes. The switch is about what a session does, not about what it sees, and the note in the settings already says that sessions see the screen.

## Consequences

- Windows and Linux cannot tell Kaji which app is under a point yet, so the switch is not offered there. A config that turns it on by hand has sessions refused instead of let through.
- The question guards against a session that does too much, not against one that attacks: a session that may run commands unasked can still answer with the `kaji` command, and one on another computer with manage access through its tools, as either could change the settings.
- Attached devices are not asked for: a phone or a simulator is a display of its own.
- An app that comes to the front between the check and the key can still get that key; the check and the step are a few milliseconds apart.

## Verification

`TestSessionsAskForApps` covers points, keys, controls, drags, Kaji itself and taking an app back with a fake computer. `TestSessionsAskForEachApp` runs the tools over MCP against a daemon: deny, allow in one session, always allow, saving the settings, and forgetting. `TestAskApp` covers the card and the end of the turn. The scenario `TestSessionAsksForAnApp` turns the switch on, answers the card and removes the app in Settings.
