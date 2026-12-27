# Agent Note: Stop ends the whole work

Status: implemented

## Problem

Stop ended the turn of one session. The subagents and swarm workers it had started worked on, each with a model that costs money, and the first one to finish sent its report, which started the stopped session again. To end the work, the user had to find and stop every session, in the right order.

## Decision

- **Stop is about the work.** `Manager.Stop` ends the turn, the session's swarms (as `swarm.end.request` does), its subagents at every depth, those on another computer that it waits for, and the subagents its provider keeps in the background. `Manager.Abort` still ends one turn only.
- **Who started a session decides, not its parent or project.** The label `kaji.started-by` is set when a session creates another one. The user's own prompt takes it away, also one that goes into the running turn, and work from the session that started it brings it back. So side chats, forks, sessions the user started, and a subagent the user goes on with stay, together with what that subagent started. The sessions of Kaji Studio stay too, because the studio directs them and not their parent.
- **The hold comes first.** The session gets the label `kaji.stopped` before anything is ended. Until somebody speaks to it, reports, questions, locks and time limits of questions wait in its queue, and a turn that its provider starts by itself is stopped at once. The label is saved with the session, so a restart changes nothing.
- **A stopped session starts nobody.** A tool call that was on its way when the turn ended is refused. The check and the start of a turn share the lock of the session that is to start, so a new subagent is either seen by the stop or refused.
- **The next message starts it normally**, and tells the model once which sessions were stopped and not to go on with them unasked. That is a line with the prompt and not a message of its own, which would be a turn for each subagent.
- **A message that interrupts a turn leaves the subagents at work**, as before. It gives the work a new direction and does not end it.
- **The request of older apps means the same.** They need nothing new. `turnOnly` is there for the pause of a swarm worker on another computer, which is to go on later.

## Alternatives considered

- **Stop the subagents from the app**: works with older daemons. Between two requests a report starts the lead again, and a phone or the command line would each need the same steps.
- **Ask whether to stop the subagents as well**: nobody who presses Stop because of the money wants a question first. Each subagent can still be stopped alone.
- **Use the parent link**: no new label. Forks and side chats have a parent as well, and a subagent that the user took over would be stopped with work of theirs.
- **End the reports instead of holding them**: nothing would be left in the queue. What is on its way at that moment could not be caught without a check at the same place.

## Consequences

- Stopping a session of Claude Code that has subagents in the background ends its process, and with it commands it left running. Without such subagents these commands go on.
- A subagent on another computer that its lead does not wait for goes on, as this computer has no record of it.
- A swarm that was stopped puts its one message into the queue, which the lead reads after the user's next message.

## Verification

`stop_tree_test.go` in `session` covers a lead with a subagent, one below it and a swarm worker, a restart, one subagent among others, what the user started, calls on their way, reports that arrive with the stop, another computer, and subagents in the background; before the change the lead and all workers went on. `kaji_stop_test.go` in `providers` has a service that writes for as long as somebody listens, in each protocol of Kaji's own agent and for Ollama, and sees the request end. No real model service was used.
