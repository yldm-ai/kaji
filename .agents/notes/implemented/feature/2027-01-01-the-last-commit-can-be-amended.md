# Agent Note: The last commit can be amended while nobody else has it

Status: implemented

## Problem

A typo in the message of the last commit, or a file that was left out of it, needed a terminal. Only the embedded repository view had "Amend last commit", and it amends a commit that is pushed already without a word. The next push is then rejected, and a force push takes the commit away from whoever built on it.

## Decision

The window that Commit… opens on computers has the check box "Amend last commit", with the words of the embedded view. Turned on it fills in the present message, unless something is written there already. The chosen files go into the commit as into a new one, and without any only the message changes. With nothing changed at all, Commit… stays available and the box is on from the start. Phones do not show it. `kaji checkout commit --amend` keeps the message without `--message`.

- `checkout.last_commit.request` answers with the last commit, its whole message and why it is not to be amended, so the window disables the box and says where the commit is. `checkout.amend.request` checks the same again. `ServerFeatures.AmendCommit` announces both.
- It is refused when the upstream, any other branch of a remote or the base branch of the workspace contains the commit, when there is none, and while a merge, rebase, cherry-pick or revert waits. On the base branch itself only the remotes count: a commit there that was never pushed is nobody else's.
- The request names the commit that the message was written for. When an agent has committed meanwhile, nothing is amended.

## Alternatives considered

- **A field on `checkout.commit.request`**: an older daemon leaves an unknown field out and would add a second commit with the same message. It refuses an unknown request instead.
- **Offer a force push after amending a pushed commit**: the menu has Force push for that, and whoever wants it can amend in the embedded view or a terminal. The window for an ordinary commit does not lead there.
- **Generate the message**: the model sees only the staged changes, so it would describe the addition and not the commit. The button is off while the box is on, and `--generate` is refused with `--amend`.

## Consequences

The embedded repository view goes on amending without these checks, as it is git's own view of the repository. A commit that only another local branch contains can be amended, and that branch keeps the old one.

## Verification required

`amend_test.go` in `packages/daemon/repo/git`, `TestCheckoutCommitAmend` in `apps/cli`, `TestCommitWindowAmends` in `apps/internal/ui/phone/sheets` and the scenario `ShipPrimaryAction`.
