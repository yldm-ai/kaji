# Agent Note: The phone app is accepted in the simulator before TestFlight

Status: implemented

## Problem

Changes of the phone app were merged on headless tests, or on pictures of the app built for the web, and somebody used them for the first time in a TestFlight build. Build 0.2.4 (2388) was installed with a Team page that no longer led to the bots. An upload takes a build number and a person's time, and says nothing about which of its changes were ever seen working.

## Decision

The owner decided on 2026-12-30: every change of the phone's user interface is tested and accepted in the iOS simulator before any TestFlight build.

- **Release.** `make build-phone-store` runs `phone-accepted.sh` before anything is built. The acceptance is a file in the repository, `apps/companion/acceptance/acceptance.json`, with its pictures beside it. It must cover every commit since the newest TestFlight build that changed the app, by a check that passed or by a reason why nothing of it can be seen.
- **What was accepted is a hash over the files of the app** (`phone-ui-files.sh --hash`) and not a commit. A squash merge gives a branch a new commit with the same files, and a change of the daemon does not touch what was seen. A change of the app makes the acceptance void. Since 2027-01-01 the hash also has `packages/client`, `protocol`, `relay` and `sshtunnel`: they are linked into the app, and a change of how it connects could ship without anybody trying it. Since 2027-01-02 it also has the four packages of the daemon that the app links (`browserauto`, `frontmatter`, `backendrelease`, `gitremote`). `TestPhoneFilesHaveEveryPackageOfTheApp` compares the list with what Go links, so that a new one is not forgotten.
- **The newest build is in one file**, `apps/companion/acceptance/last-build`, which `phone-version.sh` reads too. When it is forgotten after an upload, the next acceptance has to cover more, never less.

It stands beside [the tests of the clients](2026-12-30-clients-ship-only-after-their-tests.md) and gates [automatic iOS phone client rollout](../feature/2026-12-30-automatic-phone-client-rollout.md): a build needs both.

## Alternatives considered

- **A check that fails a pull request without a device, steps, `Result: PASS` and a screenshot in its description**: it ran for a short time on 2026-12-30, and the owner had it removed. It went by the names of files, so it was red for shared code that the phone may not even show, and it did not require anything, as no branch rule named it. The gate before a build covers the same changes, on the commit that ships.
- **The descriptions of the merged pull requests as the evidence for the release**: nothing more to write. But each was tried on its own branch, and the faults come from changes that meet on `main`, as #1858 and the Team page did.
- **Taps and pictures by a workflow on a Mac**: nobody could forget it. A script sees what it was written for, and the point here is that somebody looks at the app. Runners for Macs are also the scarce ones.
- **The commit in place of the hash**: simpler to read, but every squash merge and every merge of the daemon would void an acceptance.
- **Pictures outside the repository**: it would stay smaller. The gate could then not tell whether they exist, and links die. Only the newest acceptance is kept, a few hundred kilobytes.

## Consequences

- A phone change that is merged after the acceptance holds the next build back until somebody has tried it. While many are merged, build from the commit that was accepted.
- An update of a module in `apps/go.mod` counts as a change of the app, since NSGo draws all of it.
- The gate checks that evidence exists and fits, not that it is true. Whoever writes PASS answers for it.
- A build made with `nsgo build -channel store` by hand is not stopped, as with the tests of the clients.
- A simulator has no camera, no push notifications from Apple and no Liquid Glass at the speed of a device. TestFlight is still where those are tried.

## Verification

`phone-accepted_test.sh` covers what passes and what is refused, among it a squashed branch, a change after the acceptance, a change that nobody tried and a missing picture. CI runs it.
