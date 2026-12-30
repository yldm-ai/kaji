# Agent Note: Pi and OMP say what they did not take

Status: implemented

## Problem

A turn with Pi or OMP first sets the chosen model and thinking level, and the answers were not looked at. An error went unnoticed, and the turn ran with another model or level. Pi gives no error at all for a level that the model does not have: it answers with success and takes the nearest one, so "max" can mean "high" without a word.

## Decision

An error in the answer is noted in the conversation. After the level is set the state is read once more, and a different level is noted too, with the one in use. A note that would repeat the one of the turn before is left out. What was told last is kept in the handle with which the session goes on, as the token counts of Muse are, because the process that runs the turns ends between them.

## Alternatives considered

- End the turn with an error. Rejected: the answer is still useful, and a level that is one step lower is no reason to refuse work.
- Take the choice back in the session, as a refused change of the session's settings does. Rejected: the level can be right again with the next model, and the default of Pi's own model list is not known to Kaji before the turn.
- Ask Pi for the levels of the model beforehand. Rejected: older versions of Pi and OMP do not have that request, and the state says the same afterwards.

## Consequences

A turn with a chosen level makes one more short request to the harness. A session whose model has no thinking says so once.

## Verification required

`TestPiSaysWhatItDidNotTake` in `packages/daemon/agents/providers` runs seven turns against a Pi that refuses, lowers and takes what is asked.
