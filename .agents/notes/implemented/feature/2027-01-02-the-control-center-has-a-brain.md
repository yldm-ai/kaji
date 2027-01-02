# Agent Note: The control center has a brain

Status: implemented

## Problem

The control center sees everything that holds work up: sessions that wait, conflicts, failures, a full In Review column, hosts under pressure. It only told somebody. On 2027-01-02, 161 tasks were In Review and sessions stood `blocked` with questions that another computer or one sentence would have settled, until a person asked after them. [Routine asks](2026-12-27-routine-asks-are-answered-by-policy.md) cover fixed phrases only, and [the review limit](../process/2027-01-02-review-limit-pauses-new-work.md) stops new work without working the queue off.

## Decision

`fleetBrain` (`packages/daemon/server/brain.go`) runs in the daemon of the control computer and looks around at each `control_center.brain.interval`. It is off by default.

- **Rules choose what is done.** `brain.Plan` (`packages/daemon/automation/brain`) is a pure function of a `View`, a `Memory` and the setting. Each `Step` has a case and a print of its state; tries count per print, and after the last one the case is left to a person. A new print begins anew, so `Rounds` counts how often a rejected task or a conflict came back after it was tried: without that, a task that is rejected after each repair was repaired for ever.
- **A model only words an answer.** It gets the question without any tools and returns a `Verdict`: answer, hand over, leave to a person, or later. The text of the session is untrusted, and the worst it can bring about is a wrong message to that same session or one more session within `max_workers`.
- **The model names the risk, and code acts on it.** `Verdict.Risk` is required, and an answer or a hand-over with any risk but `none` goes to a person. The prompt alone asked for that before, and nothing held it. It is still the model that says it, so this is no guarantee.
- **Permissions, credentials, sign-ins and secret fields never reach the model.** They are left to a person by rule.
- **Its messages are not the word of the user.** `SentForBrain` ends a wait, but does not count as approval for automatic reviews, and a session that somebody stopped refuses it. The first prompt of a session counts as the word of the user whoever gave it, but that of a brain session quotes other sessions, so only its first paragraph does (`brain.Allowed`).
- **Nobody works beside another.** A session that works, asks or belongs to a person who talks to it keeps its pull request and its task; another one takes them up only after it was told without effect, or is gone. `Worker.For`, `Worker.From` and `Worker.Fixes` say what a session took over from another one.
- **What stops the brain is no try of a case.** When no model answers or no host takes a session, the try is taken back and a `Trouble` is kept, which is left to a person once. Counted as tries, a full fleet handed the whole In Review column to a person with "two sessions could not decide whether it works", though none had started. It is over as soon as any session starts. Work that only some hosts suit (a hand-over to Linux, a check that needs a Mac) is left to a person by itself half an hour after another session could start and it could not, and goes on waiting. That moment is kept once (`Passed`): a clock that began anew with each start never ran out in a busy fleet.
- **Sessions that wait for a person take no place of `max_workers`**, up to as many again. Three that waited for a password stopped every check otherwise.
- **What is left to a person is an event** (`brain.person`), and is in the status and the digest of the control center. `kaji control brain --retry` hands it back.
- **The rules of the owner are a setting** (`rules`), not text in the code: another owner wants CI run.
- **Its sessions are dispatched, but not boardable** (`TaskByBrain`). Otherwise every check would add a card to the column it works off. The same holds for what its sessions start (`TaskBySessionOf`).
- **A try is saved before it is made**, in `brain.json`. A session that waits for a host keeps its request there and is asked for again under the same idempotency key.
- **Merging is a setting of its own, and the daemon does it**, at the head that the pull request had when its check began, and with the method that the repository allows (`MergeMethods`): squash was fixed at first, which this repository refuses. When the head moved, or the pull request is a draft or has conflicts, it stays open and is checked again. Without the setting, or when GitHub refuses, a task that passed stays In Review with its verdict, and a person merges. Failed CI checks are ignored.
- **Work is handed over once, and to another host.** `HostRules.AvoidHosts` keeps the placement from choosing the host that could not do it. The first session often says `blocked` again when it is told to push, and was answered a second time in a trial, so that two sessions did the same work. From the moment that another one has the work, nothing that the first says counts. Its card is not checked before the other one is done.
- **The print of a failure is its error without request IDs and counts, not its time.** The same error a second time is not worth more words: an agent whose login ended or whose model is gone cannot read them. Another agent, with the provider of the brain, goes on in the same directory, so nothing that is uncommitted is lost, and the failed session is archived. The request is saved with its key before it is sent, and a host that was not heard gets exactly that request again every 15 minutes for a day, so it does not get two agents into one directory. Before each repeat the failed session is looked at: when somebody went on with it meanwhile, no other agent comes. A key made from what the request asks for was not enough: the prompt quotes the last reply, which changes.
- **Of two sessions at work on the same prompt, title and repository, the one with nothing to show is stopped and archived.** Work that Git did not describe counts as something to show. Comparisons, schedules and subagents run the same prompt on purpose and are left alone. Archiving alone does not end a turn, so it is stopped first.
- **A session without progress is asked once.** The message waits until the turn reads it, and a turn that hangs is left to a person, because stopping it could lose work.
- **Tasks for a Mac are checked in batches of their own**, so that one of them does not make the others wait for a Mac.
- **A session of the brain that no host takes gives its place to others** after 30 minutes, and goes on waiting. It is not withdrawn: the queue of the placement outlives the one who asked, so a request that was given up and made again under another key came to two sessions.
- **Three repairs of a task are the most, and five of the conflicts of a pull request** (`roundsOf`). Each rejection is a new state with tries of its own, so without this repairs and checks would take turns for ever. A person who rejects the task starts the count anew.
- **The brain records what its sessions found**, from `RESULT <task> passed|failed|unknown: <why>` lines at the end of their last reply, and only for the tasks it gave them. A check runs wherever there is room, and `kaji tasks accept` there speaks to a daemon that may not have the task. A rejected task that a session repaired goes back to In Review the same way, and so does handed-over work that the next session left unfinished when its card is off the board: nobody would hear of it otherwise, and the check finds what is missing. The check gets the last reply of each session, as a claim, and what the brain answered it: for a report the reply is the result, and without the answer a session that asked first and then went on looks disobedient.
- **A check is never handed over.** What it could not find out is its verdict: one that ends `blocked` is settled, and one that asks is told to end with a verdict.
- **A session that is done but left a command running is over** (`ControlSessionReport.Over`). Its state is `waiting` for as long as a development server runs, which kept its place and its tasks for a day.
- **A placement that lost its host on the way keeps its key.** The session may run there, and the same host answers the same key with what it made.
- **The fixed part of a check prompt must not name a platform.** The placement reads prompts for what they need, and would keep every check on a Mac.

## Alternatives considered

- **Having the checking session merge what it checked** needs no code, but rests on a model keeping to a commit, and on a login to GitHub on whichever host it runs.
- **Having the checking session accept its tasks with `kaji tasks accept`** keeps the daemon out of it. The first trial did that, and the session found no such task on its computer.
- **A resident agent session with Kaji's tools as the manager** is the most flexible and needs little code. Its context fills up, it ends with its provider's limit, and text from any session could have it merge, delete or spend. What it does cannot be tested.
- **A receiver of the control webhook outside of Kaji** works today. It has to rebuild state that the daemon has, and is one more process that nobody restarts.
- **Leaving every task to a person that the app started** keeps the brain out of conversations, but they are most of the column, and working it off is what the brain is for. Only those whose session is still open are left.
- **Choosing no session while no host has room** saves placements that fail, but the placement is what asks the cloud pool for a node. The brain itself asks the pool only when it is on: a trial with real sessions on a busy Mac without a pool was told "the fleet: the cloud pool is off".
- **More fixed phrases in the routine policy** are free and predictable, but the questions that held work up were never the same twice.
- **Sending the output of failed checks to sessions** is left to `send_failed_checks`, which exists.

## Consequences

- Waiting sessions go on without a person, and the limits bound what a mistake costs: 5 messages per session in 6 hours, 8 messages per look, `max_workers` sessions.
- Each answer costs a model call, and each check a session.
- Two sessions that do the same thing under different prompts, or that both have changes, are left alone.
- A task without a pull request whose checkout is of an unknown repository is not checked. It was looked for in the first repository before.
- Whether a task is for a Mac is read from its words, so one can still land in the wrong batch.
- A switch to a dry run or back forgets what was tried, so that what was only written down is then really done. It keeps what is a fact: the sessions at work, what was written to whom, and who handed work over.

## Verification

`brain_test.go` of the planner covers who is answered, the limits and where they end, who sees to a conflict or a rejected task, batches, a dry run over hours, a fleet without room and what is quoted in prompts. `brain_test.go` of the server runs a control center with a linked host: an answer, a form, a case for a person with its event and its return, a stopped session, a hand-over with the task of the first session, the verdicts of a check, merging at the checked commit, another agent in place of one that fails, a host that was not heard, a session that cannot start, stopping a duplicate, a session that moved, a model that fails and a dry run.
