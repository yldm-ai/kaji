# Agent Note: Old waits are checked again, and merged work closes its session

Status: implemented

## Problem

Sessions stood in `needs_input` for hours, and nothing told one that waits for a person from one whose work was over. `needs_input` has two sources. An open question or permission is a fact: the agent stands still until it is answered. The other is what a session last said with `report_progress`, or asked at the end of its reply. That stays until somebody writes to the session, also when the deployment went through or the token was renewed meanwhile.

Sessions that were done stayed as well. A merge removes the worktree with its sessions, but many sessions work outside a worktree of Kaji, and archiving by time was off unless the user asked for it.

## Decision

- **A merged pull request proves that a session is done.** It is archived an hour after its end when it opened at least one pull request that is merged and none that is open, it did not stop in another phase than `done`, and nothing in its folders is unsaved (`workMerged`, `sessionKept`). The switch is the merged rule of cleanup, as it is the same decision. `Finish.MergedPR` keeps the proof, and the app and the lists show it.
- **A pull request counts as opened by the session** when the output of its own `gh pr create`, `glab mr create` or `tea pr create` shows it, or the answer of a `gh api` call that posts to `/pulls` of a repository. That answer can name other pull requests in its text, so only its `html_url` counts, or a URL that is alone in the output.
- **A closed pull request does not keep a session, but it can be opened again.** One that a listed session opened is read every ten minutes for 30 days (`closedRefPollKey`), so that the session stays once the pull request is open again.
- **What such a session left running ends with it**, and its worktree goes with the last session in it, by the rules of `cleanUpMerged`.
- **A session that somebody took back stays** (`Finish.Restored`) until it has worked again.
- **An old wait is put to the session itself.** After `recheck_needs_after` (2h) the daemon sends it a message of the kind `recheck`. The session looks at the present state and reports that it is done, that it goes on, or the same need again. The pause doubles, and there are three rechecks at most, three sessions per pass.
- **The message approves nothing** and leaves the needs as they are, so a turn that ignores it changes nothing.
- **Missing credentials restart the agent first**, for a need of the kind `credentials` and for a turn that failed because the sign-in was refused. An agent can hold on to what it read when it started. One that left something running is not restarted.
- **An open question or permission is never touched.** Only the mark of one that no longer exists is taken back.

## Alternatives considered

- **Close every session that has waited for a day**: simple, and the list is clean. A decision that only a person can make would vanish with it.
- **Let the needs expire without asking**: costs no turn. The session would count as done although it is blocked.
- **Have the daemon judge from the text whether a need is met**: no turn either. The daemon can see a merge, but not a deployment, an access right or a decision.
- **Archive all finished sessions after a day again**: this was the default and was taken back, as it emptied workspaces of conversations that people wanted to go on with. A merge is a proof, the time is not. It is the default again since archived conversations can be found and restored ([sessions that are over are reclaimed](2026-12-29-over-sessions-are-reclaimed.md)); a merge still closes a session sooner.
- **Read closed pull requests only when a session is about to be archived**: needs no reading in between. The pass would wait for the forge for each session, and the mark of the pull request in the app would stay wrong.
- **A setting of its own for merged sessions**: whoever switches the merged rule off means both.

## Consequences

- A recheck costs a turn, three per wait at most.
- A pull request that is opened again in the last ten minutes before the pass can still be missed. The session comes back with the next message.
- A deployment is not proven by the daemon. A session that waits for one is asked, and is closed for its merged pull request once it reports `done`.
- A restart does not grant rights that the account lacks. Such a session asks again and stays.
- Worktrees that an agent made for itself outside of Kaji's workspaces are left alone.

## Verification

`session_recheck_test.go` in `packages/protocol` covers the pauses and the message, `recheck_test.go` in `packages/daemon/agents/session` the restart and what is left alone, and `session_merged_test.go` in `packages/daemon/server` the proof, the reasons to stay and the worktree. `TestAReopenedPullRequestKeepsItsSession` in the same package and `TestAPullRequestOpenedWithGhAPIIsTheSessionsOwn` in `packages/daemon/agents/session` cover which pull requests count.
