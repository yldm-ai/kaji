# Agent Note: Releases start by hand, without tests

Status: implemented

## Problem

Every merge to main started a release on GitHub: a macOS runner for up to 90 minutes, Apple's notarization and a new version for every user, many times a day. `kaji rollout` builds a merge on a developer's computer and brings it to their daemons without any of that ([2026-12-26-local-daemon-rollout](../feature/2026-12-26-local-daemon-rollout.md)), so the automatic release no longer earns its runners.

A release that waits for tests also waits for the machines that run them. #413 stopped releases from waiting for CI, and since #417 and #423 no pull request or merge starts it.

## Decision

No push starts a release. `.github/workflows/release-on-main.yml` and `.github/workflows/backend-release.yml` have `workflow_dispatch` as their only trigger. Daemons get a new version in one of three ways:

- **Local build**: `kaji rollout` builds on one computer and delivers over SSH, or through a Cloudflare R2 bucket. This is the usual way for the developers' own computers.
- **Official release**: `gh workflow run release-on-main.yml -f no_rollout_runs=true` tags the newest commit of main and starts `backend-release.yml` on the tag. The result is a canary, which `kaji rollout promote` tries and releases ([2026-12-30-two-release-channels](2026-12-30-two-release-channels.md)). This is the way to all other users.
- **Official release from a local build**: `kaji rollout --target release` or `--target github` publishes the build as a canary and releases it once it works on a new cloud host ([2026-12-26-releases-from-a-local-build](../feature/2026-12-26-releases-from-a-local-build.md)). Somebody has to choose the target. Without the signing key, which only `release` insists on, other users' daemons cannot install it ([2026-12-26-github-rollouts-are-releases](../feature/2026-12-26-github-rollouts-are-releases.md)). With `rollout watch` every pause between merges then makes a release.

The desktop app, Studio, Muse and Ops follow a release of the daemon without a workflow: the rollout builds them on a Mac of the maintainers ([2026-12-30-the-desktop-app-follows-the-daemon](../feature/2026-12-30-the-desktop-app-follows-the-daemon.md)).

The workflow and a rollout must not publish side by side. Both count their versions from the tags at GitHub. On 2026-12-31 the workflow was started three times while `rollout watch` was testing a version, by agents that had been told to make a canary release and by hand on the advice of others, because `docs/development.md` named it as the way to a release. Each time it took the next number, and v0.2.4.120 passed all tests of the rollout and could not be published. The tag also marked its commit as released, so nothing could go out before the next merge. The workflow therefore refuses while the latest release carries the mark of a rollout and is younger than three days, unless the input `no_rollout_runs` is set, and the documentation says that a merge needs no command.

A pushed `v*` tag starts nothing either. A GitHub release made by hand creates such a tag, and the workflow would build for it and then fail, because the release exists.

No test decides whether the workflow publishes the commands and the daemon. The clients are different since 2026-12-30: they [ship only after their tests](2026-12-30-clients-ship-only-after-their-tests.md), and a release whose desktop app fails them has the installers of the one before. `.github/workflows/ci.yml` holds the tests and starts only by hand: `gh workflow run ci.yml --ref <branch>`. Authors run the tests of what they change before they merge.

The same holds for every workflow: none has `push`, `pull_request`, `pull_request_target` or `issue_comment` as a trigger. On 2027-01-01 `ci.yml` and the [acceptance gate](2027-01-01-live-acceptance-merge-gate.md) got such triggers, and the label for conflicts and the scan for vulnerabilities had them before. The maintainer wants no CI that starts by itself, so all four lost them on 2027-01-02, and the acceptance on the author's computer takes their place. Only the daily schedules of `vulnerabilities.yml` and `cloud-images.yml` are left, which no change starts.

`kaji rollout` does run tests before it publishes a release, because `rollout watch` releases without anybody choosing the commit.

What still stops a release are checks of the release itself: the secrets are set, the version is new and is raised when `MinProtocolVersion` is, the macOS signature and notarization are valid, the command reports its version, and the update manifest is signed. An installed app or daemon could not update to a release that fails one of these, or older ones would be cut off by it.

## Alternatives considered

- **Keep the triggers and write `[skip ci]` into every title**: it needs no change of a workflow. Everybody has to remember it, and GitHub ignores it for `pull_request_target` and `issue_comment`, so the gate and the label ran anyway.
- **Release every merge**: users get each fix within the hour and nobody has to remember to release. It takes a macOS runner for every merge, and the developers' daemons no longer need it.
- **Keep the trigger on `v*` tags**: pushing a tag is a deliberate act, and it is one command less. It collides with releases made by hand, and starting the workflow on the tag does the same.
- **Keep the test of `packages/daemon/release/backendrelease` in the release job**: that package reads the update manifest, so a bug in it can keep daemons from updating, and the test is small. It is still a test that can hold a release back, and the manifest itself is checked after it is signed.
- **Let the rollout take another number when its tag is gone**: the version is part of the build, so everything would have to be built again, and two versions of the same change would still go out. It would help the rollout to recover and can be added there, but it does not remove the cause.
- **Disable the workflow in the repository settings**: that also stops it for the time when no Mac of the maintainers can release, and nothing tells an agent why.
- **Run CI beside the release and only report its result**: it would show a broken main without delaying anything, but it takes runners for a result nobody waits for.

## Consequences

- Merges take no release runners, and a broken merge does not reach users by itself.
- Users who do not run `kaji rollout` get fixes only when somebody starts a release or rolls out a signed one. Nothing reminds anybody to do so.
- A local build is a development build unless the target is `github` or `release`: it is not signed as a release, and a daemon that runs it does not update itself to releases. Desktop apps and hosts without SSH are only reached by a release.
- Nobody is told that main fails its tests until somebody runs them.
- The `conflict` label is only as new as the last `gh workflow run pr-conflicts.yml`.

## Verification

The check of the workflow was run against the real releases: it stops for v0.2.4.118, which a rollout published the same day, and passes for a release without the mark and for one older than three days. `release-on-main.yml` and `backend-release.yml` have no trigger but `workflow_dispatch`, and the job that publishes runs also when the tests of the clients fail.
