# Agent Note: The end of a worker is saved before another one sees it

Status: implemented

## Problem

When a worker of a swarm or a gathered session ended, the daemon marked it as done under the orchestration lock and only then, without the lock, saved the mark and wrote the end into the swarm log. Another worker that ended in between was the last one of the group for the daemon: it sent the message with all reports and deleted the group from the database. The first one then went on and saved its mark after the deletion. That row stayed, and after the next start the daemon found a group whose only member was done and sent the lead its report a second time. The swarm log also lacked the end at the moment the message arrived. It showed as a failure of `TestBudgetStopsAWorkerOnAnotherHost` on a busy computer.

## Decision

- **A subscription is saved under the lock that changes it**, as `editSwarmTask` did already. A subscription leaves the memory under the same lock before its row is deleted, so no save can follow the deletion. This holds for every place that saves one: its end, following a session, a turn that was reported, joining a group, and a task that goes back into the queue.
- **The end is written into the log under the lock too**, and the listeners hear of it after the lock: they pass it on to the event hooks and the control center, which have locks of their own.

## Alternatives considered

- **Look again after the save and delete the row if the group is gone**: it leaves the log late and adds a second place that deletes.
- **Drop groups at the start whose members are all done**: they are also what a daemon leaves that stopped before the message was out, and that message has to be sent.

## Consequences

- The lock is held for one or two small writes to the database more when a worker ends.
- A row that an earlier daemon left behind is still reported once at the next start, and is gone then.

## Verification

- `TestWorkersThatEndTogetherLeaveNothingBehind` ends four workers at the same moment, 60 times, and looks for rows that came back and for ends that the log lacks. It fails without the change.
