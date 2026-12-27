# Agent Note: A refused change of a session says so

Status: implemented

## Problem

The app showed a new agent, model, mode, thinking level or option in the message box before the host had taken it, and dropped the error of a refusal. The session went on as before while the message box said otherwise. `/handoff typo` announced "Handed off to typo", and `/mode typo` gave the session a mode its agent does not have.

## Decision

- All changes of a session's settings go through one function that reports a refusal or a missing connection, and puts those fields of the message box back that still show the refused choice. A field changed since then keeps the newer choice.
- `/handoff`, `/mode` and applying a profile say that it happened after the host answered.
- `/handoff` and `/mode` take the id or the shown name of an agent or mode, whatever its case. An unknown one leaves the command in the message box and lists the names there are. An agent that is not ready counts as unknown.

## Alternatives considered

- Showing the new choice only after the answer: every press would feel late on a remote host.

## Consequences

- A new choice still shows before the host has answered, so a refused one is visible until the refusal arrives.
- The message of a handoff, a mode or a profile comes only with the host's answer.

## Verification

- `TestARefusedModelGoesBackAndSaysSo` and `TestHandoffSaysItOnceItHappened` in the app's state.
