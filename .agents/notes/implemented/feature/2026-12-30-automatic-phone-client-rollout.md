# Agent Note: Automatic iOS phone client rollout matches server rollout

Status: implemented

## Problem

Server merges roll out automatically through `kaji rollout` without waiting for GitHub Actions, while iOS companion releases still required running `make build-phone-store`, `nsgo publish ios`, and `nsgo publish status` by hand on Mac Studio. Automating TestFlight uploads naively would create two regressions: unaccepted phone UI could ship to TestFlight before being exercised in the iOS simulator, and concurrent server rollout builds plus Xcode archive builds would saturate Mac Studio.

## Decision

`kaji rollout phone` (`watch`, `now`, `status`) extends the local rollout model from [local daemon rollout](2026-12-26-local-daemon-rollout.md) to the iOS companion app (`apps/companion`) with fail-closed simulator gating, coalescing, monotonic build numbers, TestFlight verification, and cross-process Studio build concurrency control:

- **Phone-change detection and coalescing.** `PhoneRunner` polls the branch (`--poll`, default `30s`), coalesces rapid merges with `--quiet-period` (default `2m`) capped by `--max-wait` (default `10m`), and hashes phone UI files via `.github/scripts/phone-ui-files.sh`. Commits without new phone UI changes relative to `apps/companion/acceptance/last-build` or the last uploaded UI hash are skipped.
- **iOS simulator acceptance gate first (never upload unaccepted UI).** Before any store build or TestFlight upload, every candidate commit must pass:
  1. `.github/scripts/phone-accepted.sh <commit>` as established in [the phone app simulator acceptance gate](../process/2026-12-30-the-phone-app-is-accepted-in-the-simulator.md) (refuses missing, stale, failing, or incomplete `acceptance.json` and screenshots).
  2. Live iOS simulator acceptance (`go tool nsgo test -target ios_simulator -screenshots .nsgo/test/screenshots/ios_simulator -run TestUnpairedPhone -v apps/companion`), requiring both `PASS` and non-empty captured screenshots (`>= 1000` bytes).
  3. `.github/scripts/clients-passed.sh <commit> others shared` (unless `--require-ci=false`).
  `--dry-run` enforces the same change detection, version checks, and acceptance gates, failing closed on unaccepted UI and stopping strictly before store packaging or upload.
- **Minor-only build number increments.** `PhoneSource.ComputeVersion` runs `.github/scripts/phone-version.sh <commit>` per [the App Store build numbering rule](../process/2026-12-27-the-phone-app-goes-to-the-app-store.md), never modifies the marketing version in `apps/companion/nsgo.yaml`, and rejects any build number not strictly above both `last-build` and `phone-state.json`'s `LastBuildNumber`.
- **Automatic TestFlight upload, state verification, and plain notifications.** Only after all gates pass does the pipeline run `go tool nsgo build -channel store -target ios`, upload with `go tool nsgo publish ios`, and poll `go tool nsgo publish status -store appstore -platform ios -watch -until testflight-ready -json` until the exact uploaded build number reports `VALID` and `IN_BETA_TESTING` (or `READY_FOR_BETA_TESTING`). Plain-English events (`protocol.HookRollout` with `Client: "ios"`, `BuildNumber`, `ProcessingState`, `TestFlightState`) are appended to `$KAJI_HOME/rollout-log.json` and forwarded by the daemon's `controlRollouts` without mutating server-host version tracking.
- **Shared Studio heavy-build concurrency cap.** `devrelease.BuildSlotPool` coordinates heavy builds across OS processes via kernel-released file locks in `$KAJI_HOME/build-slots` (default limit `1`, configurable via `rollout.maxConcurrentBuilds`, `KAJI_MAX_CONCURRENT_BUILDS`, or `--max-builds`). Both `rollout.Source` (server builds/checks and release completion) and `rollout.PhoneSource` (store IPA builds) acquire a slot only for local heavy build work and release it before network upload, SSH rollout, or App Store Connect polling. The clients for computers take none ([2026-12-30-the-desktop-app-follows-the-daemon](2026-12-30-the-desktop-app-follows-the-daemon.md)). Simulator acceptance takes no slot: it may last 15 minutes (`DefaultPhoneSimulatorTimeout`), and with the default cap every server rollout waited for it. Its compiler jobs stay bounded by `HeavyBuildJobs`.

- **An upload is known as soon as Apple has it.** `phone-state.json` takes the hash and the number of a build right after `nsgo publish ios`, not after TestFlight is ready. App Store Connect may answer late or not at all, and the next commit without a change of the phone app then uploaded the same app under another number. Only a build whose processing ends as `FAILED` or `INVALID` gives its hash back, while its number stays taken.
- **A stopped watch did not fail.** Its commit stays pending, and the next start does it again, or goes on waiting for TestFlight when the build was uploaded. A dry run leaves `head` and `pending` as it found them, so the watch still uploads what the dry run looked at.
- **Nothing holds the build slot forever.** The store build ends after 90 minutes, the upload, which waits for Apple to process the build, after two hours and each script after 10 minutes, because `codesign` and `gh` can wait for an answer that nobody gives, and with the default cap of 1 that also stops every rollout of the server.

## Alternatives considered

- **Record an upload only when TestFlight is ready**: one place writes the state. Rejected because a timeout, an error of the network or a restart during the up to 45 minutes of waiting forgets a build that Apple has.

- **Run automatic TestFlight builds in GitHub Actions on push to `main`**: keeps orchestration in GitHub, but Kaji keeps releases off push-triggered CI, has no iOS signing certificates or provisioning profiles in GitHub secrets, and Mac Studio already runs `kaji rollout` with Xcode and App Store Connect credentials.
- **Rely only on in-process `devrelease.SharedBudget` for concurrency control**: requires no lock files, but `kaji rollout watch` (server) and `kaji rollout phone watch` (iOS) run as separate processes, so an in-process memory budget cannot prevent simultaneous server test runs and Xcode archive builds.
- **Emit server rollout events without a `Client` discriminator**: avoids extending `protocol.HookRollout`, but `controlRollouts` treats `HookRolloutDone` and `HookReleasePublished` as daemon versions to track across SSH hosts, which would corrupt fleet version tracking with iOS build numbers.
- **Hold a build slot during simulator acceptance**: keeps its compile apart from server builds, and was the first version, but it stalled server releases for as long as the simulator ran.
- **Upload to TestFlight first and run simulator tests in parallel**: reduces wall-clock time on passing builds, but directly violates the rule that merged is not accepted and TestFlight is never first testing.

## Consequences

- Phone changes merged to `main` are automatically gated, built, uploaded, and verified on TestFlight with plain status notifications once accepted, while server rollouts and phone store builds serialize on Mac Studio. The compile of the simulator run may overlap with a server build.
- Unaccepted phone merges fail closed without consuming TestFlight build numbers or exposing untested UI; maintainers still record simulator acceptance in `apps/companion/acceptance/acceptance.json` before a TestFlight upload proceeds.
- Because `phone-lock`, `phone-source.git`, and `phone-state.json` sit beside server rollout files in `$KAJI_HOME/rollouts`, both watchers can share one rollout directory cleanly while contending only on `$KAJI_HOME/build-slots`.
- Live simulator execution and App Store Connect upload still require a macOS Studio host with Xcode and App Store Connect API keys (`NSGO_APP_STORE_KEY*` / `NSGO_NOTARY_*`); non-macOS hosts fail closed at the simulator gate.

## Verification

- `packages/daemon/release/devrelease/build_slot_test.go` verifies cross-pool build slot capping (`limit=1` and `limit=2`), wait notifications, cancellation, and environment/config precedence.
- `packages/daemon/release/rollout/phone_test.go` covers a late or refused TestFlight answer, a stop in the simulator and during the wait, a dry run before a watch, missing space, and a store build that hangs. It also exercises real git repositories and `.github/scripts/phone-{ui-files,accepted,version}.sh` for non-phone skip, rapid merge coalescing, fail-closed refusal of unaccepted UI (live and `--dry-run`), simulator/screenshot gate blocking, minor-only build number monotonicity, simulator acceptance beside a server rollout, Studio build slot serialization of the store build, end-to-end TestFlight `VALID`/`IN_BETA_TESTING` reporting, and `ParseTestFlightStatus`.
- `packages/protocol/rollout_events_test.go`, `packages/daemon/config/rollout_test.go`, and `apps/cli/internal/daemoncmd/rollout_phone_test.go` verify plain client rollout summaries, `rollout.maxConcurrentBuilds`, and CLI flag validation.
- Live dry run of `kaji rollout phone now --repo . --dry-run` against `origin/main` confirms trigger detection, pending phone changes, version calculation, and fail-closed refusal of unaccepted UI with zero upload attempted.
