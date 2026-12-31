# Agent Note: A prompt says whose it is

Status: implemented

## Problem

A heartbeat, the news of a watched pull request, the word to go on after a restart and the message of a session on another host reach a session as a `user_message` row without a source. Three places had to know whether the user wrote such a prompt, and they knew only the digests of pull requests, by the first words of their text:

- Auto review gave the reviewer the last three rows as the words of the user, which may authorize actions of high risk. A session could write itself a heartbeat with `create_heartbeat`, run it, and so authorize itself.
- A heartbeat that fired counted as the answer to what a session had said it needs. The control center reported the need as resolved, and nobody was asked again.
- "Archive finished" took children with a loop or a heartbeat, which ended with them.

## Decision

- `SendSessionMessageRequest.SentFor` already says whose a message is. It is kept on the timeline row (`TimelineItem.SentFor`) and decides both questions. The text decides only for the rows of older daemons.
- What the user says to a whole swarm was sent as `SentForDaemon`, so that it takes over no session. It has a name of its own now, `SentForSwarm`, because it does answer and authorize.
- `Schedule.PromptBy` is the session that wrote the prompt or the end condition with a tool of Kaji. The daemon owns it: what a client sends is ignored, and it is cleared when the user writes other words.
- Of the run of a schedule, the reviewer reads the prompt that the user gave the schedule, not the row: the row also carries the event that started the run, which a stranger may have written.
- The task that a session was started with counts whoever gave it, as before. Without it the reviewer would have nothing to go by in the children of a session and would ask about everything.
- A child that an unfinished schedule comes back to is not finished, also while the schedule is paused. The automatic archiving already had this rule.

## Alternatives considered

- Leaving out every prompt of a schedule. A loop that the user started to push after each round would then ask about each push.
- Recognizing the heading of a heartbeat in the text, like that of a digest. Anybody can write it, and it does not tell who made the schedule.

## Consequences

- A session in auto mode is asked about more when only its own heartbeats, or a schedule that is deleted by now, would have authorized an action.
- A need stays open until a person or a session answers it or the session reports that it needs nothing more, also in a session that a schedule keeps for all its runs.

## Verification

- `TestReviewerReadsOnlyWhatTheUserWrote`, `TestArchiveFinishedKeepsTheChildrenOfALoop`, `TestPromptOfASessionStaysMarked`, the table in `progress_test.go`, and the schedule tools in `schedule_notify_test.go`.
- The three cases with a daemon of 0.2.5.102 and one with this change, with a fake agent and a webhook receiver.
