# Agent Note: Errors lead to the way out

Status: implemented

## Problem

The button under a failed turn chose a settings page by parts of words in the error. "API Error: Connection error.", which is what an agent says without a network, led to the list of computers. "authors.txt" counted as a sign-in. A wrong key showed "Please run /login" as it came from the agent, and the button opened the page of all agents, whose details had no way to sign in to an agent that was installed the usual way. These are the first errors a new user meets.

## Decision

- The daemon names the kind of a failed turn in the row's `errorCode`, where it already named stalled, repeated and limited turns: `turn_service_away` for what the automatic retry calls a passing failure, `turn_sign_in` for a missing or refused sign-in, `turn_no_credit` for an account without money or quota, which a new key often is. Claude Code (`authentication_failed`) and Codex (`unauthorized`) say themselves that it is the sign-in; other agents are read by the status, then by whole phrases. The row of a sign-in or an empty account names the agent, as the session may go on with another one.
- The app says these in the user's language with the agent's own words below. A model that could not be reached gets "Try again", which sends the same message with its attachments in its own place, so the conversation has it once. A sign-in or an empty account opens the details of that agent, where another account or key can be used.
- The details of an installed agent have the sign-in the first-run guide has.
- Errors without a kind, also those of an older daemon, are still read by their words, but by whole words. A lost connection in a turn is no longer taken for one to a computer.
- The phone and the desktop take the button from the same function.

## Alternatives considered

- A longer list of words in the app: each client would need the list again, and it changes with every version of an agent.
- "Try again" that sends a new message: the conversation would hold it twice.

## Consequences

- An older app shows the agent's own words, as before.

## Verification

- `TestFailedTurnNamesItsKind`, `TestSignInErrors`, `TestTryingAFailedTurnAgainSendsItsMessageOnce`, `TestRepairReturnsWithoutRetargeting` in the packages concerned.
- The scenario `TestKajiFailedTurn` with the demo agent and with a stand-in for Claude Code that is signed out.
