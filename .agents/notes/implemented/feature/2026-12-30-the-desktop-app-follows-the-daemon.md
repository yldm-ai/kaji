# Agent Note: The desktop app follows the daemon

Status: implemented

## Problem

`kaji rollout watch` publishes a release of the daemon minutes after a merge, and daemons install it by themselves ([2026-12-26-releases-from-a-local-build](2026-12-26-releases-from-a-local-build.md)). It does not build the desktop app: every such release carries an app that somebody built by hand. On 2026-12-30 the release 0.2.4.103 had the app 0.2.2.151. The app also looked for an update once a day and installed it only when the user quit, which nobody does with an app that shows running agents. NSGo's updater keeps nothing of the version it replaces, so a version that does not start leaves the user without an app.

The user asked on 2026-12-30 for the client to be built and updated by itself as the daemon is, on macOS first.

## Decision

**The app is built on the maintainer's Mac after the daemon's release.** `make release-desktop TAG=v…` runs `.github/scripts/release-desktop.sh`. It builds the commit of that release under the same number, so the app and the daemon of a version are one commit and no number is given twice. Until 2026-12-31 `.github/workflows/desktop-update.yml` did this after every release. Its first run waited nearly two hours for GitHub's Macs and published nothing, and the user decided to release from here and not through CI. The workflow stays for a day without that Mac and starts by hand only.

- It builds from a checkout of its own, so the branch and the changes of whoever starts it do not get into the app.
- It publishes only after the tests of the clients passed for the commit ([2026-12-30-clients-ship-only-after-their-tests](../process/2026-12-30-clients-ship-only-after-their-tests.md)). They run beside the build, or on another computer with `TEST_ON`.
- It builds for macOS and Linux, because one signed list names the packages of all.
- `attach-desktop.sh` puts the app into its own release, from which `carry-desktop.sh` takes it for every later one, and into the latest release, which the daemon has usually moved on to. Files go up under another name and are renamed at the end, the signed list last, so an app never reads a list whose packages are missing. An older app never replaces a newer one.
- A rollout that copied the older app while the new one went up publishes a release that is behind. The end of the script looks for that once. The next release carries the new app.

**The app restarts by itself when nobody would notice.** It checks every hour (`updates.interval`). When NSGo has downloaded an update and checked its signature and checksum, the app keeps a copy of itself in `app-updates/<bundle id>` of the Kaji home. It restarts once nobody touched the computer for five minutes and its windows hold nothing that a restart loses: a call, dictation, a remote screen, an agent in the browser, an upload, an unsaved file, text typed into a form that nothing else keeps, or the exchange of the local daemon. This goes for every window of the app (`TestAnUpdateWaitsForEveryWindow`). Fields of one line do not count, because most are searches that keep their text. Agents do not count, as they run in the daemon, and a restart into an update leaves the daemon running also when the user chose that it stops with the app.

**The old version comes back when the new one does not work.** A watcher runs from the kept copy, because the new version cannot be trusted to watch itself. The new version notes its start and confirms after 20 seconds in its main window. When it ends before that, does not start or does not confirm within three minutes, the watcher checks the signature of the copy, puts it into the bundle and opens it. It ends only the app's program and never `kaji-cli`, which is the daemon and runs from the same bundle. The version that failed is not installed again. After a quit nobody watches, so the third start of a version that never confirmed starts the watcher itself.

The app of `apps/ade` passes the updater in with `BootOptions.AppUpdates`. Without one, as in the other clients and on Linux, NSGo installs at the next quit as before.

## Alternatives considered

- **Build on GitHub after every release**: this was the first version. Nothing competes with a rollout there and nobody has to start it. The runners for Macs are few: on 2026-12-30 the first run was given up for want of one four times, and an app came hours after its daemon or never.
- **Build in `kaji rollout watch`**: the lane and the lock of releases are there. That computer builds the daemon and runs simulators, and has neither the key of the notary nor room for an hour of client tests, which wait in real time.
- **A release and a feed of its own for the app**, as the other clients have: nothing would have to be exchanged in a release that is out. Installed apps, `install.sh` and the website read `releases/latest/download/`, so apps that are installed now would never find the new feed.
- **Hold the daemon's release until the app is built**: one release would have both from the start. A repair of the daemon would then wait for an hour of client tests.
- **Ask before the restart**: it is what the app did in effect, and the version stayed old for weeks. The notice in the sidebar has a button for whoever does not want to wait.
- **Let the new version roll itself back**: no second process is needed. It cannot when it does not start, which is the case that matters.

## Consequences

- An app reaches users when somebody releases it, later than the daemon and not for every version. While the tests of the clients fail on main, none does.
- Every app version up to this change installs at a quit only, so the first restart by itself is the one from the first version that has this to the next.
- For some seconds of an exchange `nsgo-update.yaml` of the latest release is missing or older than the packages. An app that checks right then finds nothing and checks again.
- The copy shares its blocks with the app on APFS and takes no space until the update is installed. It is removed when the update confirms.
- The Mac that releases holds the certificate, the key for updates and the key of the notary, so whoever uses it can publish to every user. It held them before, for releases by hand.
- `backend-release.yml` still builds the app itself when `KAJI_DESKTOP_TARGETS` is set. Its releases are made with the workflow's token, which starts no other workflow.

## Verification

`release-desktop_test.sh` runs the script with stand-ins for the tools: it publishes an app whose tests passed, and nothing when they fail, when the release is a canary or when it has its app. `attach-desktop_test.sh` covers the exchange, requests that fail, a run that broke off and a release that is behind, and checks at every step that a list never names a missing package. The tests of `apps/internal/system/appupdate` cover the watcher with a stand-in for the system: a version that works, crashes, hangs or never starts, and a damaged copy. `TestKajiAppUpdatesWhileNobodyIsThere` and its neighbours run the app through an update with NSGo's updater. On a Mac, `TestAMacGoesBack` does the exchange with real bundles, signatures and processes.
