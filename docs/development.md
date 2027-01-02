# Development

Use the Go version in [go.work](../go.work) and run these commands from the repository root. Building the desktop app from source requires read access to two private modules, `github.com/nsgo-dev/nsgo-voice` for local voice and `github.com/nsgo-dev/nsgo-office` for the pages of PDF and Office documents. Go finds the second under its module path, `github.com/oneo-dev/nsgo-office`. The [desktop installers](install.md#downloads) already include both.

Versions of builds made with `make` count from the newest release tag: `0.1.0.3-dev.11` is the eleventh commit after `v0.1.0.2`. Run `git fetch --tags` first to get new tags.

```sh
# Build bin/kaji and launch the native app with the local CLI
make dev

# Run in the browser (WebAssembly)
make dev-web

# Another client for computers; dev-web and build take CLIENT too
make dev CLIENT=apps/muse

# Run the phone's app on an iOS simulator or device (needs Xcode)
make dev-phone

# Run Go tests with a real local CLI for managed daemon scenarios
make cli
KAJI_CLI_PATH="$PWD/bin/kaji" make test

# Run headless NSGo app and UI tests with the CLI built above
KAJI_CLI_PATH="$PWD/bin/kaji" make test-app

# Run tests in a real native macOS window
go tool nsgo test -target macos -timeout 60m apps/ade

# Check all configured targets
make check

# Write the Go functions for the texts, before you use plain go commands on the clients
make catalog

# Run the standalone daemon / CLI
go run ./apps/cli daemon run
go run ./apps/cli run --provider demo "Summarize this repository"
```

The texts of the clients are the YAML files in `apps/internal/locales`. The Go functions that say them, `catalog_gen.go` in the same directory, are generated and not in Git. `nsgo dev`, `build` and `test` and the `make` targets write them. Run `make catalog` yourself before plain `go build`, `go vet` or `go test` in a new checkout, and after you change a text or pull such a change. Without the file, Go reports `undefined: Catalog`.

## Tests and releases

**No push and no pull request starts a workflow.** Every workflow starts by hand; the only others are the daily checks for vulnerable dependencies and for cloud images. A change is accepted on your own computer before it merges: run the tests that cover it, try it on a real machine, and write both into the pull request. Before you push a change of a workflow, run `go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12`. `gh workflow run pr-conflicts.yml` marks the open pull requests that no longer merge.

The result of a trial on a real machine can be recorded on the exact head commit, as the commit status `live-acceptance`: a valid bot-signed record is successful, a recorded failure is failed, and a head without a record has no status. Do not make this status required on `main`, where no pull request could merge before somebody starts the workflow. The workflows create the `live-accepted`, `acceptance-failed` and `in-review` labels when needed.

After rolling out a PR head, run `gh workflow run record-live-acceptance.yml --ref main -f pr=<number> -f head_sha=<sha> -f result=passed -f evidence='what was checked'`. A later push invalidates that marker. For a failed run, use `result=failed`; the repair workflow removes the acceptance marker, labels the PR, comments the failure and assigns it back to its author. When 20 or more open PRs carry `in-review`, the gate rejects feature PRs. PR #1835 is explicitly excluded from the merge train.

In Kaji itself, `acceptance.reviewLimit` in `kaji.yaml` is set to 20: while more than 20 tasks are In Review on the task board, sessions, the control center and the auto-run of boards start no new branch here. Accept tasks with `kaji tasks accept <id> --evidence "..."`, or repair one with `kaji run --fixes <id>` or on its pull request. New work goes on by itself after that.

Run the tests on GitHub only when your computer cannot, for example for macOS:

```sh
gh workflow run ci.yml --ref <branch>      # backend, CLI, Docker image and stage companion; on main also the desktop app
gh workflow run site.yml --ref <branch>    # website; with -f deploy=true on main it is also deployed
```

### Canary and release

A version of Kaji is in one of exactly two channels:

| Channel | On GitHub | Who gets it |
| --- | --- | --- |
| **canary** | the prerelease `vX.Y.Z.BUILD`, with all files | one new cloud computer that tries it |
| **release** | the same files, no longer a prerelease and marked as the latest | your hosts, then every daemon with automatic updates |

Every new version starts as a canary. It becomes the release only when a cloud computer that was made for it passes all of these checks:

1. **cloud host**: the control computer makes a new cloud computer, within the budget of the pool. One that does not start within minutes is replaced by one in another zone, and then by one of the next account of the pool, Google Cloud first.
2. **install**: it downloads the canary from GitHub, checks its SHA-256, and its daemon runs that version.
3. **hosts online**: the new computer is online, and so is every other host that was before, except a cloud computer that the pool destroyed meanwhile because it had no work. In a fleet of at least four, one single computer that went offline meanwhile is only noted.
4. **providers**: at least one agent is ready, and every one that was ready before the canary.
5. **modes**: every ready agent gets new sessions as from the app and as from a command line. One that is started in the mode that asks has that mode, and one without a mode has the default of the agent. These sessions get no prompt, so no agent runs.
6. **session**: an agent answers a real question in a new session.
7. **hook**: the event that this session ended reaches the control center.

Claude Code and Codex through EveryAPI are also asked once before the install, and again in the same session after the last check, if the computer has them ready. The log and `kaji rollout status` show the result as `recorded, not required`, and it refuses no version:

- **passed**: the agent went on with its session, or answered in a new one at the second try.
- **FAILED**: it answered before the update and failed twice after it.
- **not checked**: it was not ready or did not answer before the update, which is no fault of the version.

The checks are those of the `kaji` that runs the rollout, not those of the canary. When you change what the mode `default` means, change the check in the same pull request and update the computer that runs the rollout by hand: it refuses every canary with the change until then.

The cloud computer is removed afterwards, whatever came out. When a check fails, nothing is promoted and no host is touched: the version stays a canary, `kaji rollout status` shows the check and its reason, and the control center sends `rollout.failed`. The next merge brings the next canary. When no cloud computer comes up, the canary was not tried at all: the rollout makes another one every 20 minutes, up to 18 times, or goes on with the next merge.

`kaji rollout` does all of it by itself. For a canary of the GitHub workflow, run it by hand on a computer that is connected to the control computer:

```sh
kaji rollout promote 0.2.4.112   # try this canary, and make it the release when it passes
```

The control computer needs a cloud account and a [pool](cloud-nodes.md) whose budget covers one more computer. Kaji never agrees to costs above it: without it the check fails. Development builds, which go to your own hosts over SSH, R2 or a fork, are no versions of Kaji and are in no channel.

### Ways to a new version

New versions reach daemons in one of two ways. The desktop app [follows them by itself](#the-clients-for-computers-follow-the-daemon):

- **A local build** goes to your own computers with [`kaji rollout`](#rolling-out-merges-without-ci). It builds on your computer and can upload the build to a Cloudflare R2 bucket, from which the hosts download it. No GitHub workflow runs.
- **A GitHub release** goes to everybody once it is promoted. The maintainers' `kaji rollout watch` makes one of every merge by itself: it builds, tests, publishes, tries and promotes it. After a merge there is nothing to start, and `kaji rollout status` on the control computer shows how far it is.

  Only when no rollout runs, start the canary by hand:

  ```sh
  gh workflow run release-on-main.yml -f no_rollout_runs=true
  ```

  Never do that beside a rollout. Both number their versions from the tags at GitHub, so the workflow would take the number of the version that the rollout is testing, and that version could not be published. Without the input, the workflow refuses while the newest release came from a rollout in the last three days.

  It tags the newest commit of `main` and starts `backend-release.yml` on the tag to build, sign, notarize and publish it as a canary. Then `kaji rollout promote` tries and releases it. Canaries are published one at a time and in order. Standalone daemons that run an official release [replace themselves](install.md#standalone-daemons) with the new version.

A release builds the `kaji-cli` commands for macOS and Linux. With the repository variable `KAJI_DESKTOP_TARGETS` it builds the desktop app for macOS and Linux as well, and installed apps then offer the new version:

```sh
gh variable set KAJI_DESKTOP_TARGETS --body macos_arm64,linux_x64,linux_arm64   # all desktop apps
gh variable delete KAJI_DESKTOP_TARGETS                                      # none
```

A Mac can also leave the Linux packages to a Linux computer, which gets no key. Build the same commit and version there with `nsgo build -channel direct -target linux_x64,linux_arm64`. Copy its packages into the folder of the Mac's build, and its `nsgo-update.yaml` too, as `linux.yaml`. Then add them to the signed list:

```sh
nsgo sign updates -o nsgo-update.yaml -app dev.yldm.kaji -version 0.2.1.120 linux.yaml && rm linux.yaml
```

It is all of them or none, because the signed list of a release names the packages of all. When they are not built, the installers of the release before are attached to the new release again, so downloads and the update check of installed apps go on working.

### The clients for computers follow the daemon

`kaji rollout watch` on a Mac builds the desktop app, Kaji Studio, Muse and Ops from the commit of each signed release, once the canary was promoted. No GitHub runner takes part. For each client it runs the tests (unless they have passed for the commit on GitHub), builds, signs, notarizes, checks and publishes:

- The desktop app has the number of the daemon. It goes into that release and into the latest one, and later releases carry it on.
- Studio, Muse and Ops have versions and feeds of their own (`studio-feed`, `muse-feed`, `ops-feed`). A client that has never been released is left out until somebody releases it once by hand with `studio-release.yml`: Muse and Ops are not public yet. Studio is paused since 2027-01-02: `paused` in `standalone-clients.sh` leaves it out, and installed copies stay at their last version.

The desktop app comes first, and a client that fails keeps back no other. Its tests run while the daemon is still built and checked from the same commit, and it is packed while the canary is tried, so that it is out some minutes after the release. They run again after the release when they failed then, because the computer was busy. The clients take no [build slot](#the-phone-app), so neither they nor a new daemon wait for the other. Releases that come meanwhile share the next build: the other clients give way to the desktop app of a newer release, at most three times in a row. A build or an upload that fails is tried three times, a test that fails only for the next release. Installed apps look every ten minutes, and on a Mac they restart into the new version by themselves while nobody is there.

```sh
kaji rollout desktop status                     # the clients of the newest release
kaji rollout desktop now --repo ~/src/kaji      # build what it lacks, also what failed
kaji rollout desktop watch --repo ~/src/kaji    # only the clients, on a Mac that does not roll out the daemon
kaji rollout watch --desktop=false              # the daemon without the clients
make release-desktop TAG=v0.2.4.112             # only the desktop app, for one release; TEST_ON=rbuild runs the tests on another computer
```

The Mac needs, beside what the release target needs:

- the Developer ID certificate of Kaji's team, in a keychain that is open for the process. The login keychain is open for the graphical session, as in Terminal or a LaunchAgent, and not for a session over SSH or of an agent, although `security find-identity` lists the certificate there
- the App Store Connect key for Apple's notary, as `~/.appstoreconnect/private_keys/AuthKey_<ID>.p8`, where it is found by itself. If several keys are there, `NSGO_NOTARY_KEY_ID` names the one
- the issuer of that key, once in the keychain: `security add-generic-password -s dev.yldm.kaji.notary-issuer -a Kaji -w <issuer>`. App Store Connect shows it under Users and Access, Integrations
- instead of these two, `NSGO_NOTARY_KEY`, `NSGO_NOTARY_KEY_ID` and `NSGO_NOTARY_ISSUER`, or `KAJI_NOTARY_PROFILE` with a profile that `xcrun notarytool store-credentials` made
- access to the private modules `nsgo-voice` and `nsgo-office`, as for the phone app
- `SENTRY_DSN`, if the desktop app is to report crashes

`make release-desktop` also takes the key for updates from the keychain. `.github/scripts/build-client.sh --check` says what is missing. While something is, the daemon is released as before, and `kaji rollout desktop status` and the event `rollout.build_failed` name the reason.

To take back a bad app, revert the change on `main`: apps only move to higher versions, except that a Mac on which a version does not start goes back by itself.

When no Mac of the maintainers can build, two workflows do the same by hand on GitHub's free Macs, which are often all taken. A job that gets none within 15 minutes shows as cancelled and starts again by itself, up to ten times.

```sh
gh workflow run desktop-update.yml --ref v0.2.4.110           # the desktop app for a release
gh workflow run studio-release.yml -f client=studio           # Studio, Muse or Ops from main
```

**A client is released only from a commit whose client tests passed.** The daemon and the commands do not wait for them.

- The release above tests the desktop app first when it builds one. If the tests fail, it carries the installers of the release before and says so in a warning.
- `kaji rollout` and the two workflows run the tests of a client, unless they have passed for the commit already, and publish nothing when they fail.
- `make build-phone-store` refuses a commit without a pass, and one whose app was not [accepted in the iOS simulator](#the-phone-app). Before you build another client for release on your own computer, ask the same script: `.github/scripts/clients-passed.sh HEAD ade shared`.

When a release fails, nothing is published and all daemons stay as they are. If the cause needs a fix, merge it: the rollout goes on with that commit. Without a rollout, start `release-on-main.yml` again as [above](#ways-to-a-new-version). To start a failed release of an existing tag again, use `gh run rerun <run> --failed`. To take back a bad release, revert it on `main` and release again: daemons only move to higher versions.

A change that raises `MinProtocolVersion` shuts out the apps, tools and daemons of earlier releases, so it also needs a new MAJOR.MINOR.PATCH in `apps/ade/nsgo.yaml` and `apps/companion/nsgo.yaml`; the release is refused otherwise. Standalone daemons do not install such a release by themselves. Install it on all your devices together.

## The phone app

**Every change that the phone shows is tried in the iOS simulator before a build goes to TestFlight.** Merged is not accepted, and TestFlight is not where a change is tried first. Only the [build of the night](#the-phone-app) goes there without a person, to a group of its own.

**Trying it.** `kaji demo` is a host with sample work and touches none of your own. The app reaches it from the simulator with the link that it prints:

```sh
make cli && bin/kaji demo
make dev-phone                                                        # the app, to press yourself
go tool nsgo mcp -target ios_simulator -automation apps/companion     # the app, for an agent to press and photograph
```

**On a real computer.** The demo is tidy. Pair the simulator with a Kaji in daily use too, because names that are too long, dozens of projects and computers that are away only show there. Look at what is there and change nothing of it: write messages, approve and commit only in a session of a temporary folder. Afterwards delete the session and its project, and revoke the simulator with `kaji daemon devices revoke`. Pictures of it stay out of the repository.

**Changing the phone without a new build.** A phone can show the interface that its computer hands out in place of the one it was installed with. Publish a checkout on that computer:

```sh
make phone-ui                      # builds apps/companion for the web and hands it out; PHONE_UI_HOME=<home> for another Kaji home
bin/kaji daemon phone-ui           # what phones get now
bin/kaji daemon phone-ui withdraw  # phones show their own again
bin/kaji daemon phone-ui on        # phones offer it by themselves, and `kaji rollout` publishes that of each release
bin/kaji daemon phone-ui off       # all phones show their own, whatever is published
```

Do this on the control computer: the other computers of the fleet hand out what it has, unless they have one of their own. While it is on, a phone asks once for each computer whether to load its interface. Otherwise turn on "Interface from this computer" in the phone's settings. Connected phones download each new one and offer to load it. This covers what the app shows. The shell around it, permissions, widgets and Siri still need a build for TestFlight.

**Before a build for TestFlight.** `make build-phone-store` runs `.github/scripts/phone-accepted.sh`, which refuses a commit unless `apps/companion/acceptance/acceptance.json` accepts it:

1. `make phone-pending` lists the changes since the newest build in TestFlight, and `ui`, a hash over the files of the app. `.github/scripts/phone-ui-files.sh` says which files count.
2. Run that commit in the simulator, go through every change, and save a picture of each result in `apps/companion/acceptance`. Repair what fails and start again.
3. Write `acceptance.json`, take the pictures of the acceptance before out, and merge it:

   ```json
   {
     "ui": "the hash",
     "commit": "the commit that ran",
     "device": "iPhone 18 Pro, iOS 27.0",
     "date": "2026-12-30",
     "checks": [
       {
         "what": "Team leads to bots",
         "changes": ["#1889"],
         "steps": ["Opened Team", "Pressed a bot: its conversation opened"],
         "result": "PASS",
         "screenshots": ["team.webp"]
       }
     ],
     "unseen": [{ "changes": ["#1888"], "why": "It changes tests only." }]
   }
   ```

4. After the upload, write the number and the commit of the build into `apps/companion/acceptance/last-build`. While that is forgotten, the next acceptance has to cover the older changes again.

A later change of the app makes the acceptance void, since the hash is another one. So does one of `packages/client`, `protocol`, `relay` or `sshtunnel`, and of the few packages of the daemon that are linked into it. Other changes of the daemon do not.

**Automatic TestFlight rollout on Studio.** `kaji rollout phone` mirrors `kaji rollout` for the iOS companion app:

```sh
kaji rollout phone watch --repo ~/src/kaji            # watch main, coalesce rapid merges, gate in simulator, then upload to TestFlight
kaji rollout phone now --repo ~/src/kaji --dry-run    # run change detection, version checks, and acceptance gates without uploading
kaji rollout phone status                             # show the last phone rollout, simulator evidence, and TestFlight state
```

`kaji rollout phone` enforces the same rules automatically:

- **Phone changes only, coalesced.** It hashes phone UI files with `.github/scripts/phone-ui-files.sh`, skips commits without new phone changes, and debounces rapid merges (`--quiet-period`, default `2m`, capped by `--max-wait`, default `10m`).
- **Simulator acceptance first.** Except for the build of the night below, before any store build or TestFlight upload, it runs `.github/scripts/phone-accepted.sh` and live iOS simulator acceptance (`go tool nsgo test -target ios_simulator`, verifying `PASS` and screenshots). Unaccepted UI fails closed and is never uploaded, even under `--dry-run`.
- **Minor-only build increments.** It computes the build number via `.github/scripts/phone-version.sh`, verifies it strictly exceeds both `apps/companion/acceptance/last-build` and the last uploaded build number, and never bumps the marketing version in `apps/companion/nsgo.yaml`.
- **The App Store Connect key of the Mac.** It is the one in `~/.appstoreconnect/private_keys`, with its issuer in the keychain, as [the desktop build](#the-clients-for-computers-follow-the-daemon) uses it, unless `NSGO_APP_STORE_KEY`, `NSGO_APP_STORE_KEY_ID` and `NSGO_APP_STORE_ISSUER` name another. Without one the rollout ends before the simulator starts.
- **TestFlight verification and plain notifications.** After `nsgo publish ios`, it polls `nsgo publish status -store appstore -platform ios -watch -until testflight-ready -json` until the exact build number reaches `VALID` and `IN_BETA_TESTING` (or `READY_FOR_BETA_TESTING`), then records plain-English events in `rollout-log.json`. A watch that is stopped goes on with its commit at the next start, and does not upload a build again that Apple already has.
- **Shared Studio build concurrency cap.** Both `kaji rollout` and `kaji rollout phone` acquire cross-process OS locks in `$KAJI_HOME/build-slots` (default cap `1`, configurable via `rollout.maxConcurrentBuilds`, `KAJI_MAX_CONCURRENT_BUILDS`, or `--max-builds`) so server rollouts and iOS store builds do not compete on Mac Studio. The simulator run takes no slot, so server rollouts go on beside it.

**The build of the night.** `kaji rollout phone now --nightly` makes a build for TestFlight that nobody tried by hand, for a group of testers that knows this. The computer tries the app itself: it goes through it in the iOS simulator with the demo computer and takes pictures (`TestDemoPhone`), and runs all tests of `apps/companion`. TestFlight shows the changes since the last accepted build. Neither `acceptance.json` nor the tests on GitHub are asked, and `last-build` stays as it is, so the next other build still has to cover these changes. A night without a change of the app uploads nothing. A timer starts it, such as launchd with `StartCalendarInterval`:

```sh
xcrun simctl create kaji-nightly "iPhone 18 Pro"    # once: a simulator of its own, so it takes nobody's
kaji rollout phone now --nightly --group Internal --sim-device kaji-nightly --repo https://github.com/yldm-ai/kaji.git
```

## Rolling out merges without CI

If you develop Kaji, `kaji rollout` brings every merge to your computers without waiting for CI:

```sh
kaji rollout watch --repo ~/src/kaji   # roll out what is merged from now on, until you stop it
kaji rollout now --repo ~/src/kaji     # roll out the newest commit once, also when it failed before
kaji rollout status                    # the last rollout and what each host runs
```

`watch` looks at `main` of the remote `origin` every 30 seconds; the checkout itself is not touched. It needs git, Go and the local daemon, and for each new commit it does this:

1. It starts on the newest commit once nothing was merged for `--quiet-period` (default 1 minute), or after `--max-wait` (default 5 minutes) even if merges keep coming. While the computer is very busy, a build waits up to 10 minutes more, however many merges come meanwhile. While the disk is full, it waits until there is room. It does not wait for iOS simulators or Xcode, which run beside it. `kaji rollout status` says what it waits for.
2. It builds the `kaji` command for the platforms that this computer and your hosts have, and starts the one for this computer in an empty home. A commit that does not build or start reaches no host. A build that becomes a release of Kaji also has to pass `go vet` and the tests of the backend and the CLI, which run at the same time in a separate clone with an empty home. They are left out when nothing they reach changed since they last passed, for example when a merge only changes the desktop app. While they run, a release that will be signed is also built for the platforms that none of your computers has, so it can be published as soon as they passed. It is signed only then. When that build fails, for example because a module could not be downloaded, the commit is tried up to three more times. `kaji rollout watch` logs how long the builds and the tests took. Neither starts while the disk has less than 12 GB free (`--min-free`): the rollout waits and says so in its log.
3. When you chose R2 or a repository for development builds as the target (see below), it uploads the build, because the hosts download it from there. An upload that fails is tried again every minute, and no host is touched before it worked.
4. A build that becomes a release of Kaji is uploaded to GitHub as a [canary](#canary-and-release) and tried on a new cloud computer. Only when it passes, it becomes the release, and the hosts get it. When it is refused, the rollout stops here. An upload or a promotion that fails is tried up to three times, a minute apart, before a newer merge takes its turn. Merges wait meanwhile and share the next build. An upload that fails is tried again every minute.
5. It gives the build to one host after the other, the local daemon first, until one has run it and stayed healthy for 30 seconds (`--soak`). Then all other hosts that you added over SSH get it at the same time. The daemon there replaces itself as described for [standalone daemons](install.md#standalone-daemons). While every host is busy or out of reach, nothing goes out, and the log says so.
6. When a daemon does not start, crashes or stops answering, its host goes back to the previous version, and the rollout stops. The remaining hosts keep what they have until the next merge or `kaji rollout now`. A host that already has the build keeps it. A version that was released stays released; `gh release edit vN --prerelease` makes it a canary again by hand.

A host that is busy or out of reach is tried again every minute. Kaji is found in `~/.kaji/bin`, as a service, on the `PATH` or in `~/.local/bin`, and the home of the daemon that runs there is used. On a Windows computer whose SSH server starts Git Bash, all of this happens in WSL: in a running distribution with `~/.kaji`, or else in the default one. Hosts that were not added over SSH, have no Kaji, are managed by the desktop app or are pinned with `kaji daemon swap` (unless you pass `--replace-pinned`) are left alone; `kaji rollout status` says why. Desktop apps are not built.

To choose the platforms yourself, set `rollout.platforms` or pass `--platforms linux/amd64,darwin/arm64`; `darwin/arm64`, `darwin/amd64`, `linux/amd64` and `linux/arm64` can be built. While a host never told which platform it has, all four are built.

By default each host receives the build over its SSH connection, and nobody else gets it. To let the hosts download it from a bucket, or to publish it, choose a target. `--target ssh`, `r2`, `github` or `release` overrides the setting for one command:

```sh
# A Cloudflare R2 bucket. It can stay private.
kaji daemon config set rollout.target r2
kaji daemon config set rollout.r2.endpoint "https://$ACCOUNT_ID.r2.cloudflarestorage.com"
kaji daemon config set rollout.r2.bucket kaji-builds
export AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=...   # an R2 API token with "Object Read & Write"
kaji rollout watch --repo ~/src/kaji

# The next GitHub release of Kaji, here for one rollout by hand
kaji rollout now --repo ~/src/kaji --target github

# The same, and refuse to publish without the key that lets all users' daemons update
export NSGO_UPDATES_KEY=...   # the key that signs releases
kaji rollout now --repo ~/src/kaji --target release
```

- **R2**: the credentials are read from the environment or from the profile `AWS_PROFILE` names, never from Kaji's configuration. The builds are in the folder `kaji-rollout`, or `rollout.r2.prefix`.
- **GitHub**: it uses the sign-in of `gh`, or `GH_TOKEN`. When you follow `yldm-ai/kaji`, each build is its next release, as described under Release, but the signing key is optional. **Without `NSGO_UPDATES_KEY` the release is the latest one and yet not signed**: your hosts get it from the computer that runs the rollout, other daemons report an update that they cannot install, and a computer that runs it cannot install Kaji over SSH on a host of another platform. `kaji rollout promote` refuses a canary that is not signed. When you follow a fork, or `rollout.github.repo` names another repository, each build is a development build there, in a prerelease with a tag that starts with `kaji-rollout-`.
- **Release**: the build gets the next version number, such as `v0.2.0.171`, and is signed like a release of the workflow. It is uploaded as a canary, which no updater sees, and becomes the latest release when it [passes on a new cloud computer](#canary-and-release). From then on **every daemon with automatic updates installs it**, also those of other users and the hosts that were busy or out of reach. Your hosts receive it over SSH from the computer that built it. A canary that fails stays a prerelease, and its number is not used again. It needs a Mac or Linux computer, `gh`, write access to `yldm-ai/kaji`, the signing key and a control computer that can make cloud computers. The desktop installer is that of the release before, and the commands for macOS are not signed with a Developer ID, so macOS may ask for permissions again.
- With R2, or with GitHub for development builds, the hosts need `curl` or `wget` and no credentials: `kaji rollout` tells each host over SSH to download the build, with a link that expires. The host runs only a file with the SHA-256 it was told over SSH, so write access to the bucket or the release is not enough to change what it runs.
- The local daemon takes the build from the disk. The newest three builds stay at the target, and nothing else there is removed. The rollout removes no official release. `yldm gh prune --releases yldm-ai/kaji`, which runs on the control computer every few hours, keeps the newest five versions and the newest two that built the desktop app, from which `carry-desktop.sh` takes it. The tags all stay, because `next-version.sh` counts from them. A computer whose version is no longer there installs the newest release on a host of another platform.

The source, the last three builds and the state are in `rollouts` in the Kaji home; `--dir` puts them on another disk. Pass the same `--dir` to all three commands. A rolled-out build does not update itself to releases, unless it is a release: to return to them, install a release that is as new or newer.

A watch can run for weeks as a service, and the daemon beside it gets each version that it rolls out. So that the watch gets the repairs of `kaji rollout` too, one that runs in a release goes on in the daemon's build by itself once it is six hours old:

- It looks for a newer build only between two steps, when nothing is built, published, tried or rolled out. First it starts that build with its own command line and the hidden flag `--rehearse`, which reads the settings, the key and the state and ends. Then it starts no more desktop apps, waits for those that it is building and for the tests that run ahead of one, and replaces its own process. The process ID, the terminal and the environment stay, so launchd and systemd do not notice.
- When the rehearsal or the replacement fails, the watch goes on as before and tries that build no more, only the next one. `kaji rollout status` shows the version of the watch, since when it runs, and why it refused a build.
- A version from before this existed has to be started again once by hand, as does a watch that needs a repair at once or that runs in a development build (see below): `launchctl kickstart -k gui/$UID/<label>` for a LaunchAgent, best while `kaji rollout status` shows that no rollout is under way. A watch that can renew itself also keeps the build that it prepared for the next rollout when it is stopped.
- A development build never goes on in another build by itself. With the targets `ssh` and `r2`, and with `github` for development builds, the local daemon gets development builds, so a watch that began in a release goes on in the first of them and stays there until you start it again. `kaji rollout status` shows that version and no reason.
- When a build passes the rehearsal and then crashes at every start, the service tries it again and again, as after any restart. Set `KAJI_NO_FORWARD=1` in the environment of the service and start it again: the watch then begins as the program that the service names, and not as the daemon's build. After six hours it looks for a newer build again, which by then is usually that of a later release. This does not help when the service names `~/.local/bin/kaji` and that is a link to the daemon's build; name another copy of `kaji` then, or go back with `kaji daemon rollback`.
