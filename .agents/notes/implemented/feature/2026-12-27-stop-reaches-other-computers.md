# Agent Note: Stop reaches subagents on other computers

Status: implemented

## Problem

A session can start a subagent on another computer and go on without waiting for it. Its own computer kept no record of that, so Stop ended the session and everything it had started there, while the subagent on the other computer worked on and kept costing. When that computer was away at the moment of the stop, nothing told the user that work was still going on.

## Decision

- **The computer of the lead writes the subagent down before it asks for it.** `store.RemoteSubagent` holds the host, the session, the lead, the operation it was started for and the text it was last sent. The lead's computer chooses the ID of the session, so an answer that is lost does not lose the subagent. When Kaji chooses the computer, the record is made with the answer.
- **The other computer knows the starter too.** `startedBy` of a new session and `sentFor` of a message carry a reference, `<serverId>/<sessionId>`. A follow-up of the lead therefore does not count as the user's, and one from the user there does.
- **The request says on whose behalf it comes.** `session.stop_started.request` names the lead. The other computer compares it with the starter it has on record and stops the subagent, with everything that one started, or answers that it works for somebody else by now.
- **The wish to stop is kept until it is confirmed.** It is saved with the record, sent again as soon as the link is up, every 30 seconds otherwise, and after a restart of the daemon. When there is no answer within three seconds, the conversation in which the user pressed Stop says that the subagent is still running on that computer, and later what became of it. A stop that is confirmed at once says nothing.
- **A stop and a message to the same subagent go one after the other.** When the lead writes to a subagent whose stop is still open, the stop goes first. When that computer cannot be reached, the message is refused, because it would be ended by the older stop. A stop that comes while a message is on its way waits for the answer to it, since a subagent without work would confirm the stop and then start with the message.
- **What only the user can change is said once and not tried again.** A link without the right to stop sessions there, and a computer that was removed from Kaji, end the wish to stop with one notice that the subagent goes on. A computer whose connection is turned off keeps the wish, and the notice says what it waits for.
- **A subagent that has stopped or that somebody took over is left alone by later stops** until the lead gives it work again. The user is told once that somebody took it over, and the model hears which subagents go on.
- **An older Kaji on the other computer is asked in two steps**: what the user or the lead wrote there last, and a plain stop when that is still the text of the lead. Such a Kaji calls the unknown request a lack of rights when the link does not have all of them, so that answer leads there as well.

## Alternatives considered

- **Wait for every subagent on another computer**: the subscription for a report would be the record. The lead would get reports it did not ask for, each of which starts a turn. A subscription now exists for [the children whose end the lead is to hear](2026-12-30-signals-of-remote-quiet-and-issue-work.md), and the record stays, since a child can also be started without one.
- **Ask every computer at the stop which sessions work for this one**: nothing to keep here. A computer that is away cannot answer, and that is the case in which the user has to be told.
- **Stop a subagent when the link to its lead is lost**: no stop would be missed. Work that is meant to go on while a laptop is closed would end with it.
- **Let every link that may start sessions stop them too**: no stop would be refused. It would widen what a link that is already in use may do, which is for its owner to decide.
- **A plain stop request**: works with every version. It would also end work the user has taken over there.

## Consequences

- The conversation can say that a subagent goes on for as long as its computer is off. The next message to the lead is not held up by that, and its model is told which ones may still run.
- When the subagent started one on a third computer and that one is away, its notice is in the conversation of the subagent and not in that of the lead.
- When Kaji chooses the computer and the answer is lost, there is no record and the subagent goes on.
- With an older Kaji on the other computer, a message of the user there with the same text as the lead's last one does not count as taking over.
- Subagents created before this version have no record.
- The names in `startedBy` and `sentFor` are what the sender claims. Only links that may start or write to sessions anyway can send them.
- A lead that moves to another computer gets a new ID there, so the subagents it had started elsewhere no longer hear its stop. A subagent whose workspace moves on leaves the old session behind, which confirms the stop while the work goes on. Subagents on the same computer have the first limit too.
- A computer that is removed and added again is not asked any more to stop what was still to be stopped there.
- An app that does not know why a subagent goes on would take it for stopped. These notices are therefore in a field of their own, `remoteRuns`, and such an app shows their English text.

## Verification

`stop_elsewhere_test.go` in `server` runs two daemons with a link that can be cut: a subagent that is stopped, one the user goes on with, one of the user's own, a stop while the other computer is away, a follow-up of the lead, one whose computer Kaji chose, a link that may not stop, and a computer that is turned off or removed. Before the change the subagents went on. `stop_elsewhere_test.go` in `session` covers a restart with an open stop, a creation that outlasts the stop, an answer that is lost, an older Kaji with and without all rights, one operation among others, a stop while the lead writes, and an old stop that is still on its way when the lead gives new work.
