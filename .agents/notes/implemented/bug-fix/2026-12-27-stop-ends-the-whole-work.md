# Agent Note: Stop ends the whole work

Status: implemented

## Problem

Stop ended the turn of one session. The subagents and swarm workers it had started worked on, each with a model that costs money, and the first one to finish sent its report, which started the stopped session again. To end the work, the user had to find and stop every session, in the right order.

## Decision

- **Stop is about the work.** `Manager.Stop` ends the turn, the session's swarms (as `swarm.end.request` does), its subagents at every depth, those on another computer that it waits for, and the subagents its provider keeps in the background. `Manager.Abort` still ends one turn only.
- **Who started a session is written down once, as it is made.** The label `kaji.started-by` names the session or the run of a schedule that started it, and `kaji.started-for` the operation there, which is the turn that the last message of the user or of another session began (`kaji.operation`). A subagent keeps both through a queue, a restart and a usage limit. Only the user ends it: a message or a steer of the user makes the session theirs for good. So side chats, forks, sessions the user started, and a subagent the user goes on with stay, together with what that subagent started. The sessions of Kaji Studio stay too, because the studio directs them and not their parent.
- **A message says whose it is.** A prompt without a source used to count as the user's, also when the daemon sent it. `sentFor` of a message now names the session that started the recipient (the first prompt of a session made with a key, or with attachments only), the run of a schedule, or the daemon (the turn after a restart, news of a pull request). What it means is settled when the message arrives, not when its turn begins, so waiting changes nothing.
- **The hold comes first.** The session gets the label `kaji.stopped` before anything is ended. Until somebody speaks to it, reports, questions, locks, time limits of questions and whatever else the daemon sends wait in its queue, also prompts that waited there before, and a turn that its provider starts by itself is stopped at once. The label is saved with the session: a daemon that ends right after the stop does not mark the turn as one to continue, and the next one does not start it. A session in which nothing worked or waited is not held. "Somebody" is the user, also through a message they planned for later, a waiting message they send now or a limit they raise, or another session that was not stopped itself, such as a subagent that the user has taken over.
- **The findings of a review wait as well.** They are sent on their own only after the next turn that the user starts, or when the user sends them. That holds for the findings of a stopped reviewer too, whose own messages are refused otherwise.
- **A stopped session starts nobody and frees nobody.** A tool call that was on its way when the turn ended is refused, also one that sends a waiting message or raises a limit of a subagent. The check and the start of a turn share the lock of the session that is to start, so a new subagent is either seen by the stop or refused. A creation that began before the stop is refused too when the user has written again meanwhile, because its operation has ended, and the empty session goes.
- **The next message starts it normally**, also when the stopped turn has not quite ended yet: it runs as soon as that is so. Before, it stayed in the queue. It tells the model once which sessions were stopped and not to go on with them unasked. That is a line with the prompt and not a message of its own, which would be a turn for each subagent.
- **A message that interrupts a turn leaves the subagents at work**, as before. It gives the work a new direction and does not end it.
- **A worker of a bot belongs to who asked for it.** The bot hears of every worker. Stop in its conversation ends those it started itself (`callerSessionId` of `bot.worker.spawn.request`), not those the user started from the app.
- **A heartbeat waits for the user.** It does not start a stopped session; the schedule shows that it is paused by the stop. A run the user asks for goes through.
- **The time limit of a schedule ends its run and what the run started** (`Manager.StopOperation`). The session is not held, and what the user does or started there goes on.
- **A swarm worker ends with what it started**, whether the user, the budget or the lead's stop ends the swarm, on this computer as on another one. A denial that stops the session is a Stop as well.
- **The request of older apps means the same.** They need nothing new. `turnOnly` is there for the pause of a swarm worker on another computer, which is to go on later.

## Alternatives considered

- **Stop the subagents from the app**: works with older daemons. Between two requests a report starts the lead again, and a phone or the command line would each need the same steps.
- **Ask whether to stop the subagents as well**: nobody who presses Stop because of the money wants a question first. Each subagent can still be stopped alone.
- **Work out from the last messages who started a session**: no label to keep. Queues, restarts and creations in two steps each lost the answer in a way of their own.
- **Use the parent link**: no new label. Forks and side chats have a parent as well, and a subagent that the user took over would be stopped with work of theirs.
- **End the reports instead of holding them**: nothing would be left in the queue. What is on its way at that moment could not be caught without a check at the same place.

## Consequences

- Stopping a session of Claude Code that has subagents in the background ends its process, and with it commands it left running. Without such subagents these commands go on.
- A subagent on another computer that its lead does not wait for goes on, as this computer has no record of it.
- A subagent created before this version has no label, so Stop does not reach it. The same goes for one whose creation chose the computer itself.
- An older computer that leads a swarm pauses a worker with a plain stop request, which here also ends what the worker started.
- A subagent that was already finished when its lead was stopped rests with it: news for it, such as a lock it asked for, waits until somebody writes to it.
- When the user steers into the turn of a schedule's run, the time limit of the run still ends that turn. A turn of the user's own goes on.
- A swarm that was stopped puts its one message into the queue, which the lead reads after the user's next message.

## Verification

`stop_tree_test.go` in `session` covers a lead with a subagent, one below it and a swarm worker, a restart, one subagent among others, what the user started, calls on their way, reports that arrive with the stop, another computer, and subagents in the background; before the change the lead and all workers went on. `stop_origin_test.go` in `session` and `server` covers a subagent that went on after a restart, a stop right before the daemon ends, a first prompt that waits, one that is sent after the creation, news from the daemon, a creation that outlasts the stop, one operation among others, a worker of the user, a denial, a swarm worker with a subagent, a stop between two turns, the last tool calls of a stopped lead and a message right after the stop; the first four and the last three failed before. `runner_test.go` in `review` covers findings that wait. `stopped_test.go` in `schedule` covers the heartbeat and the time limit, `worker_starter_test.go` in `bots` the workers. `kaji_stop_test.go` in `providers` has a service that writes for as long as somebody listens, in each protocol of Kaji's own agent and for Ollama, and sees the request end. No real model service was used.
