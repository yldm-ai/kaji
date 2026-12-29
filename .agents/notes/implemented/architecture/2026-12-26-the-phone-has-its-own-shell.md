# Agent Note: The phone has its own shell over a shared core

Status: implemented

## Problem

People use a phone to look at sessions, answer them, start one and hear from them. The phone layout lived inside `apps/studio/internal/shell` next to the desktop workbench. The state of the computers was a page deep in Settings, and so were notifications. What both layouts say about a host (its state, its readings, why it takes no automatic task) was written inside desktop screens, so a phone screen could only reuse it by importing the desktop or copying it.

## Decision

`apps/companion/internal/mobile` is the phone's shell and `apps/studio/internal/shell` the desktop's. Each belongs to one app: the phone's is [a project of its own](2026-12-26-the-phone-is-a-project-of-its-own.md), also on a tablet, and the desktop's has no other layout. Both use the same app state.

- **The phone has four tabs**: Control, Spaces, Hosts and Team. Control opens notifications from its bell, and says above the sessions when a host runs short of something.
- **No package chooses between the layouts.** The phone's shell routes to `apps/companion/internal/mobile/pages`, `apps/companion/internal/mobile/spaces` and `apps/companion/internal/mobile/thread`. The desktop's opens `ui/desktop/screens`, `ui/desktop/sidebar` and `ui/desktop/workspace`. Cross-layout tests can exercise both presentations.
- **Shared state goes to `internal/state`, words and thresholds to `ui/hostview`, phone controls to `apps/companion/internal/phone`.** A screen never decides itself when a reading is high: `hostview.Reading.Level` does.
- **The phone owns its history.** `apps/companion/internal/phone/navigation` keeps the tabs and pages, restores the last conversation and decides when a turn gets haptic feedback. The mobile root installs the stack once. Through `state.PageNavigation`, a pending notification can tell when the user has gone somewhere else without knowing how a tab or page works.
- **Keep a single owner for each form and action.** The feature packages in `ui/screens`, `ui/sidebar`, `ui/workspace` and `ui/modals` expose shared controllers, views and data. Phone-specific presenters in `apps/companion/internal/phone/orders`, `apps/companion/internal/phone/preferences`, `apps/companion/internal/phone/review` and `apps/companion/internal/phone/sheets` consume those models. The phone's root provides the sheets and the desktop's root does not, so a shared dialog never asks which device it is on.
- **Whoever shows readings calls `Nodes.Watch`.** Hosts are asked while a watcher is shown and the app is in front. Tabs stay mounted when they are hidden, so mounting must never start the polling. After a pause of more than 5 seconds the charts start again, because a line across the gap would show readings nobody took.
- **A webhook added on the phone gets the events chosen on that phone**, with notifications on. Its token is a whole UUID, made once per opened form, so that a retry replaces the entry instead of adding a second one.
- **A list that could not be read says so.** It never shows as empty.

## Alternatives considered

- **Copy private helpers into each layout** would let the same edit, submission or host check produce different results depending on which layout was open.
- **Hosts inside Control**: three tabs. Load is what people look at between approvals, and the session list pushes it off the screen.
- **Remote push to the device itself**: the right end state. NSGo has no APNs or FCM registration yet, so a token could not be obtained. The host's push to webhook addresses exists and works while Kaji is closed.

## Consequences

- A new phone screen has one home, and a word about a host changes in both layouts at once.
- A phone gets notifications of its own only while Kaji runs on it. The page says that webhook addresses also get events when it is closed.
- Settings > Hosts on the desktop stops asking hosts while the window is in the background, and its charts start again afterwards.
- The package split exposes more Go names inside the app. A change to a shared form or controller needs tests for both consumers. `TestImportBoundaries` checks all platform files, including files excluded from the current build.
- `kaji push` makes webhook tokens of eight characters as before.

## Verification

`TestNarrowWindowStaysTheDesktop` and `TestOfficeSurvivesANarrowWindow` narrow the desktop's window. `TestPhoneRoutesWithAndWithoutAHost` and `TestTabletOpensUsageOnce` start the phone's root. `TestKajiMobileHostsTab`, `TestKajiMobileHostSwitch` and `TestKajiMobileNotify` drive the screens against a real daemon.
