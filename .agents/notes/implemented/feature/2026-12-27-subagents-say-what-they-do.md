# Agent Note: Subagents say what they do and for how long

Status: implemented

## Problem

The panel of a session's subagents showed "Running" for each, with nothing to tell one that has just begun from one that has hung for an hour, or a reading one from one that tests. Since #412 sessions say what they do; the subagents an agent starts inside its own process did not.

## Decision

- **`ProviderSubagent.Activity`** is the counterpart of the session's activity, taken from the tool calls in the subagent's own timeline by the same rules. A call keeps its activity until the next call or until the model writes again. It is told to the clients and, as for sessions, not saved for its own sake.
- **The state says the activity** where there is one ("Testing"), else "Running" as before.
- **The time** a subagent runs stands beside its kind and model, and stays as the time it took once it ended. A child session shows how long its turn runs.
- The desktop panel, the phone's list and `kaji session subagents ls` show the same.

## Alternatives considered

- **The command or file of the current call**: long, changing every moment, and one press away in the transcript.

## Consequences

- A daemon before this change sends no activity, and its subagents still say "Running" with their time.
- The times come from the host's clock, corrected as elsewhere in the app.

## Verification required

`TestProviderSubagentUpsertIsStickyAndTimelineReplacesByID` for the activity, `TestKajiBackgroundWorkAndSubagentTracks` for the panel.
