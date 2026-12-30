# Agent Note: Signals of remote, quiet and issue work

Status: implemented

## Problem

- A session that starts a child on another computer was never told when that child finished, also when Kaji had chosen the computer. It had to call `wait_for_session`.
- A turn from which nothing came for half an hour looked in the apps and in `kaji ls` like one at work. The daemon knew the time of the last progress and kept it to itself.
- Starting work from an issue made a second workspace and session without a word when the issue already had one. The workspace did not remember the issue.

## Decision

**The follower of swarms follows single children on other computers too.** `Manager.FollowElsewhere` makes the same durable `store.FinishSubscription` that a remote worker of a swarm has, so it survives a restart and a link that is down. It is made under the conditions of a child here: a first prompt, and no `notifyOnFinish: false`. A follow-up of the lead renews it, a stop by the lead ends it, and a turn whose end `wait_for_session` has delivered is not reported again. For that, `WaitForFinishResponse` names the turn. Usage limits follow [the rule for children here](../bug-fix/2026-12-27-real-ends-of-child-sessions.md).

The host is asked twice before an end counts, because a session reads as idle between a turn and the next message of its queue. When the host goes away in between, its first answer counts. The subscription remembers what the lead was told: permission requests, so that a follow-up or a restart does not repeat them, and the turn after which the child goes on later. When that is called off, the end is told although the lead knows the turn. An archived child is reported as closed, and a stop that does not reach the host leaves the lead subscribed.

**Quiet is a time in the snapshot, set by the watchdog of turns.** After `protocol.QuietAfter` (10 minutes) without progress the daemon sets `SessionSnapshot.QuietSince` and clears it at the next progress, at the end of the turn, and while the session waits for the user. `protocol.SessionActivity` turns it into one more activity, so every list shows it without a rule of its own. The watchdog observes every turn, also where the limit that ends a turn is off. A turn in which one of Kaji's own waiting tools runs, such as `wait_for_session`, is not quiet; a shell command that only waits is. Nothing is ended or sent because of it.

**A workspace keeps the issue it was made for** as `Workspace.Issue`, the same type as the issue of a board card. It is kept when Kaji puts the workspace on another computer, and when a session moves with it. The apps show "In Progress" on such an issue and offer to open the work first, with "Start Another" beside it. `kaji workspace create --issue` says on stderr which workspace and session exist, and goes on.

## Alternatives considered

- **Let the other daemon push the end to the lead's daemon**: no polling. It needs a link in the other direction, which most pairs of hosts do not have.
- **Compute quiet in each client from the time of the last activity**: no new field. Every client would need a clock and the rules for pauses, and the last activity is also moved by things that are not progress.
- **Use the limit of the control center (`no_progress_after`)**: one number less. Most daemons have no control center.
- **Refuse a second start from an issue**: no duplicates. Two attempts at one issue, with two models for example, are ordinary, and scripts already start them.
- **Recognize the issue by the name of the branch**: works for old workspaces. Branches get renamed, and a number says nothing about the repository.

## Consequences

- A long command without output, such as a build, is shown as quiet after ten minutes although it works.
- The watchdog looks once a minute, so the mark comes up to a minute late.
- Workspaces from before this version have no issue, so their issues offer a start as before.
- The lead only sees issues of workspaces the client knows. `kaji` asks one daemon, so it does not mention work on another host.
- An end elsewhere is told about a second later than the host knows it.
- When a turn is followed by a queued message, the lead only hears the last end. On its own computer it is told of both.
- With an older Kaji on the other computer the end has no turn. A turn that was waited for is then recognized by the wait alone.

## Verification

`follow_elsewhere_test.go` in `server` runs two daemons with a link that can be cut, and the one in `session` covers a restart and a usage limit. `quiet_test.go` in `session` covers the mark. `placement_test.go` and `issue_prompt_test.go` in `server` cover the issue, and the scenarios `SessionActivity` and `IssueWork` what the apps show.

By hand, two daemons of this branch ran on one computer, one linked to the other. A lead with a real model ended its turn and was woken with the result of its child on the other daemon, also after its own daemon had been stopped meanwhile. `kaji ls` showed a hanging turn as "quiet for 11m0s". Two physical computers were not tried.
