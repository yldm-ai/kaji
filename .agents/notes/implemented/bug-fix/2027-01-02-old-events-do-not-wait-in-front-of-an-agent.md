# Agent Note: Old events do not wait in front of an agent

Status: implemented

## Problem

A manager agent still worked on events of 27 hours ago. [A wake is a signal](2027-01-02-a-wake-is-a-signal-and-has-no-events.md) found why: each output of `kaji control follow` became a run of the agent with the events in it, and the runs wait for each other. That was written down as advice for hooks, and nothing in Kaji kept a hook from doing it wrong.

Kaji has the same queue itself. A schedule with a webhook starts one run for each event, the oldest first, with the event as it arrived. A control center that wakes an agent this way gets up to 8 old events worked off one by one, each for as long as a run takes, and everything after the eighth is refused with an error meanwhile, a new question too.

## Decision

- **`kaji control wake` wakes an agent, and has no events to give it.** It looks from the cursor of the agent at what that has not read, and prints one line with the command to read it, `kaji control follow --once`.
- **The command that it prints works in any shell, and prints lines.** It has the full path of `kaji` as it was started and the Kaji home, as an agent often runs it through `ssh`, which has neither the `PATH` nor the `KAJI_HOME` of the hook. Without the home it would read another daemon. It asks for no JSON: ten minutes of events of the real fleet were 43 KB of JSON at the median and 712 KB at most, of which one digest is 198 KB, against about 7 and 49 KB of lines, and the lines name the sessions and the reasons too.
- **The cursor is the acknowledgement.** The wake is open until the cursor file has another content than at the wake, which a file beside it (`.wake`) remembers by its hash. So at most one wake waits, without a second cursor and without a step that the agent could forget. After an hour it counts as lost.
- **An open question and a merge conflict wake at once, everything else when it is 10 minutes old.** A question that was answered before the agent was woken is no reason to, nor is a conflict that was solved or whose pull request was merged or closed. At first a conflict waited as everything else. It was found and delivered within seconds, and then did not wake the manager for 10 minutes: nothing goes on with such a pull request until someone solves it, as with a question.
- **A run takes its event when it starts, and not when that arrives** (`Runner.nextEventLocked`). For events of a Kaji the rules of a reader apply (`eventhooks.Next`, which is `Follower.choose`): the most urgent of the new ones, and one `events.backlog` for all that is over 30 minutes old. Its text names the sessions that still wait.
- **Up to 1024 events of a Kaji wait for a schedule**, as in the sender, as they no longer cost a run each.
- **Each event of another sender still gets its run**, in order. An issue that was opened yesterday is work, and not news.

An event of a Kaji is recognised by its body, which has `id`, `serverId`, `stream`, `time` and the type of the header. It waits in the queue as `ScheduleRunTrigger.KajiEvent` and is not kept with the run.

## Alternatives considered

- **Have `control follow` hold back what its reader did not confirm**: fixes hooks that exist. It cannot tell a hook that hands on from a reader that reads, and every reader would have to be changed.
- **Drop old events in the queue of the schedule without a run**: nothing old is ever told. A question that was asked while the agent was busy would be lost, as the sender has its answer.
- **Have the sender wait for the end of the run**: one queue instead of two. A delivery would take as long as an agent works.
- **One run with all that is new**: fewer runs. The placeholders of a prompt name fields of one event.

## Consequences

- A hook that hands on the output of `control follow` has to be changed to `control wake` once; nothing in Kaji can do that from outside. Wakes that its runtime already queued stay as they are.
- A question that arrives while the agent works is read when that run ends.
- An agent that reads with another cursor than the one it is woken for is woken once an hour.
- An older daemon that reads the queue of this one ignores the new field and works the events off one by one.

## Verification

`control_wake_test.go` has an agent that is busy for a day, a lost wake, and a daemon as the source. `kaji_events_test.go` in `packages/daemon/automation/schedule` has 21 events of 27 hours ago and a new question behind a run, beside events of another sender, and `next_test.go` in `eventhooks` the choice itself.

With the daemons themselves, each with a schedule whose runs take 3 seconds, one run at work, 12 signed events of 27 hours ago and then a session that asks: release 0.3.0.109 refused 4 of the 12, worked through 8 and reached the question after 26.8 seconds. With the change the question was the next run, after 2.6 seconds, and the 12 came as one summary after it. `kaji control wake` ended 0.4 seconds after the command that started the asking session, and gave no second line before the agent had read.

For the conflict, a pull request between two scratch branches got a real one on GitHub, and two wakes watched the events of the control computer in use, each with a cursor of its own. The one with the change ended 28 seconds after the push that caused the conflict and the agent's command then printed `pr.conflict`; release 0.3.0.114 had not woken after 100 seconds.
