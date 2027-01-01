# Agent Note: Clients ship only after their tests

Status: implemented

## Problem

On 2026-12-30 a merge took the list of bots off the Team page. The tests of the clients said so, but nothing asked them: a rollout tests the daemon and the CLI and does not check out the clients, CI starts by hand, and [no release waited for a test](2026-12-26-releases-start-by-hand.md). Two versions were tagged with the fault within two hours, and only their older installers kept it from the users of the desktop app.

## Decision

The user decided on 2026-12-30: a client goes out only when its tests passed for the commit it is built from. The daemon and the CLI go out as before.

- `.github/workflows/clients.yml` holds the tests of the clients, in parts. CI calls it for all of them, and a release for its own: `ade`, `studio`, or `others` for every other client, and always `shared`. `shared` has the tests of the package `apps` too, which look at every client. They were in `others` until 2027-01-01, so an `nsgo.yaml` that NSGo refuses passed the tests of the desktop app and ended only its build.
- `studio-release.yml`, which releases every client for the Mac except the ADE, looks whether the commit has passed already and runs the tests otherwise. It signs and publishes nothing when they fail.
- `backend-release.yml` runs the tests of the ADE when `KAJI_DESKTOP_TARGETS` is set. When they fail, the release has the new commands and the installers of the release before, which is what `carry-desktop.sh` does for every release without a desktop app.
- `kaji rollout`, which builds the clients for computers after each release ([2026-12-30-the-desktop-app-follows-the-daemon](../feature/2026-12-30-the-desktop-app-follows-the-daemon.md)), runs the tests of each on the same Mac unless the commit has passed already. `release-desktop.sh` does so by hand for the desktop app, and `desktop-update.yml` on GitHub. All run them with `test-clients.sh`.
- `make build-phone-store` asks `clients-passed.sh` first, because the phone app is built and uploaded from a computer of a developer. It refuses a commit without a result, and files that are not committed.
- **The slow packages are tested by four processes each** (since 2027-01-02): `ade`, `studio` and `internal/state` took 7 to 20 minutes, and an app reached its users an hour after the merge. Their tests run one after the other and mostly wait for a daemon, a timer or the disk: `internal/state` took 403 seconds of time and a sixth of one processor. `test-clients.sh` deals the names of the tests to three processes, and the fourth runs every test that the others do not name, so a test that the script does not see still runs.
- No result counts as not passed. GitHub often has no Mac to run a job, and a release that takes this for a pass checks nothing.

`clients-passed.sh` finds the results by the names of the jobs, `Clients (<part>)`. Whoever renames them changes the script too.

## Alternatives considered

- **Also hold the daemon back**: a fault on a page of the phone would then keep a repair of the daemon from every computer, for the half hour to hour that the clients take.
- **Hold a rollout of the daemon until the clients are tested**: it would find faults after every merge. The daemon would wait for them each time. The tests also wait in real time for a real daemon, which a busy computer exceeds, so for a release they run beside the rollout without holding it back, and those that fail then run again after it.
- **Only warn**: this is what a CI that somebody has to start and read already did.
- **Accept the result of an earlier commit when no client changed since**: the clients are tested with the daemon of the same commit, so nearly every merge can break them.
- **Let the tests of a package run in parallel with `t.Parallel`**: the scenarios share the environment of their process, the home of Kaji and package variables that stand in for the system. Each would have to be freed from these, and a new one could bring them back unnoticed. Processes share none of them.
- **Move the scenarios into several packages**, which Go tests beside each other by itself: the helpers they share would have to move too, and where a scenario lives would depend on how long it takes.

## Consequences

- A release of a client takes up to an hour longer, unless CI has passed for its commit before. For several clients at once, start CI, wait, and start the releases on the same commit.
- While main fails a test of `shared`, no client can be released. The way out is to repair the test, not to go around it.
- A build made and uploaded by hand without `make` is not stopped. `docs/development.md` names the script for it.
- The tests run headless. They do not say how a client looks or feels on a device.

## Verification

`clients-passed_test.sh` covers passes, failures, later runs, cancelled ones, checks of other apps and files that are not committed. `test-clients_test.sh` covers which packages a part has, and that the parts together have each once. It also covers that the processes of a slow package have each test once and that one which fails fails the part. `TestIndependentReleaseChannels` fails when a release workflow publishes a client without waiting for `clients.yml`.
