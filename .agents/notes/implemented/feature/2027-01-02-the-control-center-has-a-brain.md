# Agent Note: The control center has a brain

Status: implemented

## Problem

The control center sees everything that holds work up: sessions that wait, conflicts, failures, a full In Review column, hosts under pressure. It only told somebody. On 2027-01-02, 161 tasks were In Review and sessions stood `blocked` with questions that another computer or one sentence would have settled, until a person asked after them. [Routine asks](2026-12-27-routine-asks-are-answered-by-policy.md) cover fixed phrases only, and [the review limit](../process/2027-01-02-review-limit-pauses-new-work.md) stops new work without working the queue off.

## Decision

`fleetBrain` (`packages/daemon/server/brain.go`) runs in the daemon of the control computer and looks around at each `control_center.brain.interval`. It is off by default.

- **Rules choose what is done.** `brain.Plan` (`packages/daemon/automation/brain`) is a pure function of a `View`, a `Memory` and the setting. Each `Step` has a case and a print of its state; tries count per print, and after the last one the case is left to a person.
- **A model only words an answer.** It gets the question without any tools and returns a `Verdict`: answer, hand over, leave to a person, or later. The text of the session is untrusted, and the worst it can bring about is a wrong message to that same session or one more session within `max_workers`.
- **Permissions, credentials, sign-ins and secret fields never reach the model.** They are left to a person by rule.
- **Its messages are not the word of the user.** `SentForBrain` ends a wait, but does not count as approval for automatic reviews, and a session that somebody stopped refuses it.
- **Its sessions are dispatched, but not boardable** (`TaskByBrain`). Otherwise every check would add a card to the column it works off. The same holds for what its sessions start (`TaskBySessionOf`).
- **A try is saved before it is made**, in `brain.json`. A session that waits for a host keeps its request there and is asked for again under the same idempotency key.
- **Merging is a setting of its own, and the daemon does it**, at the head that the pull request had when its check began. When the head moved, or the pull request is a draft or has conflicts, it stays open. Without the setting, a task that passed stays In Review with its verdict, and a person merges. Failed CI checks are ignored.
- **Work is handed over once, and to another host.** `HostRules.AvoidHosts` keeps the placement from choosing the host that could not do it. The first session often says `blocked` again when it is told to push, and was answered a second time in a trial, so that two sessions did the same work. From the moment that another one has the work, nothing that the first says counts. Its card is not checked before the other one is done.
- **The print of a failure is its error without request IDs and counts, not its time.** The same error a second time is not worth more words: an agent whose login ended or whose model is gone cannot read them. Another agent, with the provider of the brain, goes on in the same directory, so nothing that is uncommitted is lost, and the failed session is archived.
- **Of two sessions at work on the same prompt, title and repository, the one with nothing to show is stopped and archived.** Work that Git did not describe counts as something to show. Comparisons, schedules and subagents run the same prompt on purpose and are left alone. Archiving alone does not end a turn, so it is stopped first.
- **A session without progress is asked once.** The message waits until the turn reads it, and a turn that hangs is left to a person, because stopping it could lose work.
- **Tasks for a Mac are checked in batches of their own**, so that one of them does not make the others wait for a Mac.
- **A session of the brain that no host takes gives its place back** after 30 minutes. One that is over, or that waits for a person, takes none.
- **Three failed checks end the repairs of a task.** Each rejection is a new state with tries of its own, so without this repairs and checks would take turns for ever.
- **The brain records what its sessions found**, from `RESULT <task> passed|failed|unknown: <why>` lines at the end of their last reply, and only for the tasks it gave them. A check runs wherever there is room, and `kaji tasks accept` there speaks to a daemon that may not have the task. A rejected task that a session repaired goes back to In Review the same way. The check gets the last reply of each session, as a claim, and what the brain answered it: for a report the reply is the result, and without the answer a session that asked first and then went on looks disobedient.
- **A check that ends `blocked` is settled and not handed over.** What it could not find out is its verdict.
- **The fixed part of a check prompt must not name a platform.** The placement reads prompts for what they need, and would keep every check on a Mac.

## Alternatives considered

- **Having the checking session merge what it checked** needs no code, but rests on a model keeping to a commit, and on a login to GitHub on whichever host it runs.
- **Having the checking session accept its tasks with `kaji tasks accept`** keeps the daemon out of it. The first trial did that, and the session found no such task on its computer.
- **A resident agent session with Kaji's tools as the manager** is the most flexible and needs little code. Its context fills up, it ends with its provider's limit, and text from any session could have it merge, delete or spend. What it does cannot be tested.
- **A receiver of the control webhook outside of Kaji** works today. It has to rebuild state that the daemon has, and is one more process that nobody restarts.
- **More fixed phrases in the routine policy** are free and predictable, but the questions that held work up were never the same twice.
- **Sending the output of failed checks to sessions** is left to `send_failed_checks`, which exists.

## Consequences

- Waiting sessions go on without a person, and the limits bound what a mistake costs: 5 messages per session in 6 hours, 8 messages per look, `max_workers` sessions.
- Each answer costs a model call, and each check a session.
- Two sessions that do the same thing under different prompts, or that both have changes, are left alone.
- Whether a task is for a Mac is read from its words, so one can still land in the wrong batch.
- A dry run starts from an empty memory when it is switched, so that what was only written down is then really done.

## Verification

`brain_test.go` of the planner covers who is answered, the limits, batches and the rules on rollouts. `brain_test.go` of the server runs a control center with a linked host: an answer, a form, a case for a person, a stopped session, a hand-over, the verdicts of a check, merging at the checked commit, another agent in place of one that fails, stopping a duplicate, and a dry run.
