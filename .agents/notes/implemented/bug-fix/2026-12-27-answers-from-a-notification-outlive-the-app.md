# Agent Note: An answer from a notification counts after a restart

Status: implemented

## Problem

Allow once and Deny on a notification did nothing, and said nothing, when the app had been started again since the notification was shown: what each button meant was kept in the memory of the process that showed it. On a phone the system ends the app often, so that is the usual case there. An answer to a question from a notification that arrived too late said so only inside the app, which nobody was looking at.

## Decision

- The buttons of a permission carry all that answering takes, as the buttons of the Live Activity already do: the computer, the session, the request, the decision and a digest of the command shown.
- They take the same way as the Live Activity's buttons: the app connects first where the press started it, asks the computer whether it still asks exactly that, and answers only then. A request that changed is not answered.
- Where the answer did not arrive or came too late, the app says so. While nobody sees the app, a new notification of the session says it.
- The window that showed the notification answers it, and the main window answers for windows and runs that are gone.

## Alternatives considered

- **Keep the meaning of the buttons in the app's storage**: it has to be cleaned up, and another window or device does not have it.
- **Answer without asking first**: the computer refuses a request that is gone, but a request whose command changed under the same ID would be allowed unseen.

## Consequences

A notification does not say when the request was made, so that is not compared for it; the request's ID and the digest of its command are. While the app is closed no new notification arrives, as nothing pushes to it.

## Verification required

`TestKajiNotificationActionsAndRetirement` presses a button of a notification of an earlier run, and then one of a request that was answered. `TestKajiNotificationReplies` and `TestKajiNotificationActionsToastFallback`. The start of the app by the press itself only shows on a device.
