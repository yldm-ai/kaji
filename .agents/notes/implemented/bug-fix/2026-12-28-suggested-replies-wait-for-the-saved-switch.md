# Agent Note: Suggested replies wait for the saved switch

Status: implemented

## Problem

The app shows a changed setting at once and saves it afterwards. With suggested replies just switched on, it asked the daemon about the turn on screen while the save was still on its way. A daemon that has the switch off answers with an empty list and no error, and the app asks once for each turn, so the turn on screen had no suggestions. `TestKajiSuggestedReplies` failed that way on a busy machine.

The same empty answer used up the turn in more cases: right after a change of the host, when the app still held the config of the host it had left, and for a session that the daemon passes over, such as an archived one or one that waits for its subagents, which then had no suggestions once it was ready. A question lost with the connection was not asked again either.

## Decision

The app asks once the host's daemon has confirmed the switch. While an edit of the host's settings is under way, it looks at the last config that the daemon confirmed instead of the one on screen, and before the config of a newly chosen host has arrived it asks nothing.

The app passes over the same sessions as the daemon does in `repliesFit`: archived ones, side chats, the demo agent, and those that wait for something. An error lets the turn be asked about again after a reconnect. An empty answer does not, since the model may have nothing to say. While a file is on its way into the message box, nothing is offered, as with a text or an attachment in it.

## Alternatives considered

- **An error from the daemon while the switch is off, and a second try**: older daemons would still answer with an empty list.
- **Forget the turn after each save**: one save of another setting would ask about the same turn again.

## Consequences

The first suggestions after switching them on come one round trip later. A change of `repliesFit` in the daemon needs the same change in the app.
