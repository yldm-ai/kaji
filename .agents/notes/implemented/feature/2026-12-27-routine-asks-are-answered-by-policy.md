# Agent Note: Routine asks are answered by a standing policy

Status: implemented

## Problem

Sessions that were given a fix or a feature finish it and then stop to ask "should I push and open a PR?". The answer is always yes, yet the work waits until a person notices. Most of these questions are plain text at the end of a reply. Such a session counted as `done`, so neither `session.question` nor `session.stuck` of the [control center](2026-12-26-control-center-reports-what-matters.md) said anything about it.

## Decision

- **Dispatched sessions are told the policy before they start.** `DispatchedWorkPolicy` stands in the instructions of Kaji's MCP server, beside the request to [report progress](2026-12-26-session-progress.md): push, open a ready pull request, do not merge, and ask only about product scope, spending, destructive steps and sending something outside. The task goes first where it says otherwise.
- **Dispatched means that no person sits in front of the session** (`SessionDispatched`): it comes from a session, the command line, a board, a schedule or a registered task. Sessions started in the app, on a phone or as a side chat, and bots, are left alone.
- **A question at the end of a reply is a need.** When a turn of a dispatched session ends with one, its daemon puts it into the needs of the session. It is then `needs_input`, and every event, list and escalation that exists works for it. A session that reported `done`, or whose parent session reads the reply, gets a need only for a routine ask, because offers of more work would keep finished sessions open.
- **A list of known words decides what is routine** (`packages/protocol/routine_ask.go`). Each word of the ask has to be on it, the ask has to name a push, a pull request or going on, and nothing around it may speak of force, secrets, production, money or a deletion. One unknown word makes it a matter for a person. A form is routine only if all of its questions and options are.
- **The host judges, the center decides, the host answers.** The host has the whole text, while events carry it shortened, so it marks a need as `routine`. The center has the role, the switch `control_center.auto_answer` (on by default) and the register of tasks. It sends `session.auto_answer.request`, and the host checks the ask again as it is then.
- **Each answer is `session.auto_answered`**, in the event log, both webhooks and the history of the task. `session.question` is left out for it, and sent after all when the host refuses. That includes an ask that the center only hears of when the link of the host is back.
- **Three answers within an hour are the limit** for a session. One that asks more often does not get on by being told to.
- **Permission requests are not answered here.** Those that only look, fetch or test do not come up in a dispatched session, see [low-risk requests do not wait](2026-12-27-low-risk-requests-do-not-wait.md). All others are for a person.
- **`session.stuck` stays the escalation after 10 minutes.** It has the session, the host and the question in `needs` and `summary`, so no second event says the same.

## Alternatives considered

- **A list of dangerous words, everything else is routine**: answers more questions. A danger that the list does not know, such as "should I rotate the certificates?", would be approved. A question that is wrongly left to a person costs minutes.
- **A model classifies the question**: understands any wording and language. It costs a request for each stop, can be talked into a yes by the text it reads, and its decision cannot be tested.
- **Only the instruction**: no new mechanism. Agents do not follow it every time, and nothing would notice.
- **The host answers by itself, without a center**: works on a single computer too. Nobody would have asked for unattended work there, and each host would need the switch.
- **The center answers with the messages that exist**: needs no new request. It would judge a shortened text, and a message sent after the session went on would start an unwanted turn.

## Consequences

- Asks in other languages than English, and ones that name a file or a component, go to a person. Which plain wordings were added later is in [waiting sessions get their answers](../bug-fix/2026-12-27-waiting-sessions-get-their-answers.md).
- A dispatched session that ends its reply with a real question is `needs_input` and no longer `done`, so it is not archived until someone answers.
- Hosts need this version. Needs from older ones are never marked as routine and are escalated as before.
- A `control_center.events` list written by hand gets `session.auto_answered` only once it is added; the answers are given all the same.
- An agent without Kaji's MCP server does not hear the policy and relies on the answer.

## Verification

`routine_ask_test.go` in `packages/protocol` has the asks that are answered and those that are not. `control_answers_test.go` in `packages/daemon/server` runs a center and a host over a real link: a question in plain text and one in a form go on by themselves, a destructive one is sent as a question and then as stuck, and the limit, the switch and the sessions of a person hold.
