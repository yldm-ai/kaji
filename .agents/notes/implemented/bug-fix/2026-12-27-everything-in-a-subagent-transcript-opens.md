# Agent Note: Everything in a sub-agent's transcript opens

Status: implemented

## Problem

The transcript of a provider sub-agent showed that it ran a command or changed a file, but not what came of it: its rows did not open on the desktop, and on the phone they had no page. A sub-agent that another sub-agent started could only be opened from the list of all of them, as Claude's calls in a sub-agent did not name the one they start and nothing said who started it. Its title was "Claude subagent".

An open transcript also missed what happened while the connection was away until it was opened again. A call that ended while the transcript was being read went back to running for good, since the answer replaced the newer row.

On the desktop, side chats use the same rows. A task list was empty there, and an error looked like a reply.

## Decision

A row of a tool call opens. On the desktop it shows the details that the main timeline shows, on the phone the page of the step, which now also reads the timeline of a sub-agent and of a side chat; the sheet gives way to the page and is back after it. A call that started a sub-agent opens that one's transcript in the same place, and a button leads back to the one that started it.

The daemon names the sub-agent in the call and records its parent, so the way back does not depend on how the transcript was reached. Everything in a transcript that is not a reply, a thought or a call is drawn as in the main timeline.

A transcript is merged by the rule of the main timeline, that a row only settles, and the open one is read again after each connect.

## Alternatives considered

- **Remember the transcripts opened one after another**: this would work for providers that do not say who started a sub-agent, but only when it was opened from its parent.
- **Expand a row in place on the desktop**: the dialog is small, and the details have a place with copy buttons and a diff already.

## Consequences

Only Claude reports who started a sub-agent today, so the way back shows for its sub-agents. Transcripts stored before this change keep rows that do not name the sub-agent they started; those open their details instead.

## Verification required

`TestSubagentStartedByASubagent` covers the daemon, `TestReconnectReadsTheOpenSubagentTranscript` the merge and the connect, `TestSubagentTranscriptOpensItsCalls` and `TestPhoneSubagentStepsOpen` both views, and the scenario `BackgroundWorkAndSubagentTracks` opens a call over the transcript in the whole app.
