# Agent Note: A push without a remote says so

Status: implemented

## Problem

In a repository without a remote the first Git action was Publish. It asked for a confirmation, ran `git push` and showed git's own text, "fatal: No configured push destination." or "'origin' does not appear to be a git repository", in English whatever the language of the app. The Push item of the menu beside it was already disabled with "No remote" for the same state.

## Decision

- `shipPrimary` keeps Publish as the step and disables it with `ShipBlockNoRemote`, as the menu does. Nobody can press what the status already knows cannot work.
- Pull is off for the same reasons (`shipPull`), and also while the branch follows none, since there is nothing to pull before the first push. The menu on the phone writes the reason beside the item.
- The daemon refuses to ship in the modes that push, a pull request for a branch and a commit on the trunk, when the repository has no remote (`Service.WithoutRemote`). It started an agent before, which could only find out the same. A project that ships with a saved prompt of the user's own may do without one, so that mode stays.
- The daemon gives a push that has nowhere to go the code `NO_REMOTE` (`CheckoutErrNoRemote`), for the callers that do not look at the status first: a run of several steps, the agents' tools and a status that is out of date. `DescribeErr` words it in the user's language.
- A branch counts as pushed only when its remote has it. The next step after "No remote" is to add one, and a default branch that was never pushed then said "Up to date"; once it has a commit it offers Push, with a confirmation. The clone of an empty repository did the same: git names its configured upstream although the remote has no such branch, so the status leaves the upstream out when git counts nothing against it. The clean-up of worktrees still asks git itself whether an upstream is gone.
- The daemon's message stays English, as those of the other codes do, and carries git's output for whoever wants it.

## Alternatives considered

- **Hide Publish**: the place of the first action would be empty, and nothing would say why the commits stay where they are.
- **Match git's text in the app**: older daemons would profit, but the texts of git are read in one place, the daemon, which also knows the language that it runs git in.

## Consequences

- An app that does not know the code shows the daemon's message, as it does for every unknown code.
- With a daemon that does not say whether there is an `origin` (before 0.2.0.170), the remote of the project decides, as it already did for the Push item.

## Verification

`TestTheFirstCommitOfAnEmptyCloneIsNotPushed` and the cases "default never pushed" and "default without a commit" of `TestShipActionPrimary` hold the first push. `TestPushWithoutRemote` pushes from real repositories without a remote and without `origin`, `TestClassifyPushOutput` holds git's text, `TestShipActionPrimary` the disabled step, `TestPullNeedsAnUpstream` and `TestPhonePullSaysWhyItIsOff` the pull, and `TestShipAndRestackDaemonFlows` the refusal to ship.
