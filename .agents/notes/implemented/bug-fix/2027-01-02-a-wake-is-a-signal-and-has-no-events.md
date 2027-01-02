# Agent Note: A wake is a signal and has no events

Status: implemented

## Problem

For a week a manager agent reported control events of about a day ago, and after each fix they were still there: [a standing backlog](2026-12-28-new-events-pass-a-standing-backlog.md), [no replay of old events](2026-12-30-old-events-are-not-replayed.md), [the pipe on macOS](2027-01-01-the-pipe-on-macos-holds-one-event.md), [removed hosts](2027-01-02-a-removed-host-ends-its-waits.md). Each of these was a real fault, and none was this one. The earlier notes say that the reader was not found or that its cause was not proven, and every acceptance measured the output of `kaji control follow`.

On 2027-01-02 the reader was followed to its end. A hook in the runtime of the manager runs `kaji control follow --json --cursor` every 15 seconds and wakes the agent with what it printed. Of 1460 events that day the hook had taken half within 6 s, 95% within 13 s and all within 297 s. But each output was one wake, each wake one run of a model that checks the events and reports, and the runs are worked off one after the other. There were 616 wakes in 4 hours and 47 minutes, one every 28 s, and 71% of them had nothing of the severity `warning` or above. The runs cannot keep up, so the queue behind the hook grew to a day. None of the runs that the manager wrote about that day had been started in the last five hours.

Nothing in Kaji can see or shorten that queue. The cursor has moved on as soon as the hook has read, and the events are frozen in the wake.

## Decision

**What wakes an agent says only that there is news, and the agent reads the news when its turn comes.** `docs/control-center.md` describes it for everybody who builds such a hook:

- The watcher hands on no event and leaves the cursor of the agent alone.
- No second wake while the first was not handled. The agent's reading is what handles it.
- A question wakes at once, other events after an interval.

Then at most one wake waits, whatever the number of events, and its content is as old as the moment of reading. `kaji control follow` already has all that this needs: what got old meanwhile comes as one `events.backlog`.

## Alternatives considered

- **Another order, or a shorter age for old events, in Kaji**: was done four times. It works before the cursor and the queue is behind it.
- **Only filter by severity**: fewer wakes, but a busy hour still makes more than can be handled, and the queue never gets shorter by itself.
- **Leave the rule to those who write hooks**: this note first said so, as the rule needs a file and two lines of shell. The reports went on, so [Kaji has a command for it](2027-01-02-old-events-do-not-wait-in-front-of-an-agent.md).

## Consequences

- A question that arrives while the agent works is told when that run has ended, and not within seconds.
- A wake that gets lost has to expire, or no other follows.
- A complaint about late events is checked at the receiver of the complaint first: the time at which the agent handled an event against the time at which its hook took it.

## Verification

The hook was tried against the control computer in use with cursors of its own: nothing new, news that is not urgent yet, news that is due, a question while a wake waits, a reading that clears it, and a question right after that.
