# Agent Note: Suggested replies wait for the saved switch

Status: implemented

## Problem

The app shows a changed setting at once and saves it afterwards. With suggested replies just switched on, it asked the daemon about the turn on screen while the save was still on its way. A daemon that has the switch off answers with an empty list and no error, and the app asks once for each turn, so the turn on screen had no suggestions. `TestKajiSuggestedReplies` failed that way on a busy machine.

## Decision

The app asks once the host's daemon has confirmed the switch. While an edit of the host's settings is under way, it looks at the last config that the daemon confirmed instead of the one on screen.

## Alternatives considered

- **An error from the daemon while the switch is off, and a second try**: older daemons would still answer with an empty list.
- **Forget the turn after each save**: one save of another setting would ask about the same turn again.

## Consequences

The first suggestions after switching them on come one round trip later.
