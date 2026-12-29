# Agent Note: A scheduled run the user wrote in stays

Status: implemented

## Problem

A schedule with "Archive when finished" archived the conversation of every run at its end, with the workspace the run had of its own. When the user had opened the conversation while the run went on and had written in it, the answer to them left the list the moment it was complete, and the folder it was about was put away with it. A silent schedule already kept such a round, one that archives did not.

## Decision

- **A run's conversation is archived only while it still works for the run.** A session has the label `kaji.started-by` with the source of the run that started it, and a message of the user removes it: the user takes the session over. `session.Manager.ArchiveRun` compares the label under the lock of the session, so a message that arrives at the same moment is not missed.
- **The workspace of the run stays with its conversation**, as the user goes on there.
- What the daemon sends by itself, such as the message that goes on after a usage limit, does not remove the label.

## Alternatives considered

- **Compare the last text of the user with the prompt of the run**: the daemon's own messages are counted there too, and the prompt is not kept as it was sent.
- **Archive it once the user's own turn is over**: it would leave the list before they have read the answer.

## Consequences

- A conversation that stays is a finished session like any other, which `archive_finished_after` and the cleanup of workspaces handle by their own rules.
- An answered question or a permission is no message, so such a run is archived as before.

## Verification

- `TestRunTheUserWroteInIsNotArchived` writes in a run with a workspace of its own. It fails without the change. The tests that a run is archived with its workspace stay as they were.
