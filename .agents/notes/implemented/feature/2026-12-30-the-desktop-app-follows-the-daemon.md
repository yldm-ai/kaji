# Agent Note: The clients for computers follow the daemon

Status: implemented

## Problem

`kaji rollout watch` publishes a release of the daemon minutes after a merge, and daemons install it by themselves ([2026-12-26-releases-from-a-local-build](2026-12-26-releases-from-a-local-build.md)). It does not build the desktop app: every such release carries an app that somebody built by hand. On 2026-12-30 the release 0.2.4.103 had the app 0.2.2.151. The app also looked for an update once a day and installed it only when the user quit, which nobody does with an app that shows running agents. NSGo's updater keeps nothing of the version it replaces, so a version that does not start leaves the user without an app.

The user asked on 2026-12-30 for the client to be built and updated by itself as the daemon is, on macOS first.

## Decision

**The rollout builds the clients on a Mac of the maintainers.** `kaji rollout watch` on a Mac with the signing key looks for the newest release every minute (`packages/daemon/release/rollout/desktop.go`). It builds the commit of that release: the desktop app under the number of the daemon, so that both are one commit, and Studio, Muse and Ops under versions of their own. `kaji rollout desktop` does the same on another Mac or for another try.

- **Why here**: from 2026-12-30 a workflow built the desktop app on GitHub. Of its first three runs two got no Mac at all and one found tests that failed, so the release 0.2.4.112 still had the app 0.2.2.151. Nothing released the other clients: Studio's feed was two days old, and Muse and Ops had none. The user then decided against paid runners and for the maintainers' Macs. On 2026-12-31 the desktop app was first built there by hand, with `make release-desktop`, and an app came only when somebody thought of it. The user asked for it as part of the rollout.
- **What is missing decides, not what happened**: a client is due when the release has no app of its own number, or when `standalone-clients.sh` finds no version from the commit. A runner that was ended goes on, and two Macs do no harm: the second finds the work done or an existing tag.
- **The first release of a client is made by a person**: `standalone-clients.sh` leaves out a client without a tag of its own. A feed in its `nsgo.yaml` says where its updates go and not that it may be public, and what is public cannot be taken back. Before this rule a rollout that was started with the clients would have published Muse and Ops for the first time, which the user had decided against on 2026-12-31. A list of names to leave out would have to be remembered for every new client.
- **It never holds back the daemon**: it runs beside the rollout. Each heavy step takes a [build slot](2026-12-30-automatic-phone-client-rollout.md) of its own and leaves a pause before the next, in which a waiting rollout gets it.
- **Tests first** ([2026-12-30-clients-ship-only-after-their-tests](../process/2026-12-30-clients-ship-only-after-their-tests.md)): a part runs once for a commit. The tests get an empty home and no keys. Only the script that builds gets the key that signs updates.
- **The certificate is chosen by its team**: a Mac can have certificates of several, and installed apps take an update only from the team that signed them.
- **The check signs a file**: a session over SSH or of an agent lists the certificate of the login keychain but cannot use its key, and finds no issuer there either. Looking for the certificate alone let such a build start and fail after an hour of tests. The keychain is open for the graphical session, so a build that an agent starts has to run there, as a LaunchAgent.
- **The key of the notary is found where Apple's tools look for it**, in `~/.appstoreconnect/private_keys`, and its issuer in the keychain beside the key for updates. A rollout that a service or another shell starts has no variables of a login shell, and would release no client. Several keys are refused without an ID, since a wrong one shows only after a whole build.
- **One owner for each step**: `test-clients.sh`, `build-client.sh` and `publish-client.sh` are run from the released commit, here, by the workflows and by `make release-desktop TAG=v…` (`release-desktop.sh`). That one builds the desktop app for one release by hand from a checkout of its own, and can run the tests on another computer with `TEST_ON`. `desktop-update.yml` and `studio-release.yml` start only by hand, on GitHub's free Macs, for a time when no Mac of the maintainers can build. `retry-unassigned.sh` starts such a run again when it got no Mac.
- **In a release that is out**: `attach-desktop.sh` puts the desktop app into its own release, from which `carry-desktop.sh` takes it for every later one, and into the latest release, which the daemon has usually moved on to. Files go up under another name and are renamed at the end, the signed list last, so an app never reads a list whose packages are missing. An older app never replaces a newer one.
- **A release of its own for every other client, as a draft until the feed has the version**: a tag counts as released, so nothing would fill a feed that failed after it. A release that failed after the feed left installed apps with a number that the next commit used again for another build, which they never took. A draft makes no tag, takes the uploads that can fail, and needs one small call at the end.

**The app restarts by itself when nobody would notice.** It checks every hour (`updates.interval`). When NSGo has downloaded an update and checked its signature and checksum, the app keeps a copy of itself in `app-updates/<bundle id>` of the Kaji home. It restarts once nobody touched the computer for five minutes and its windows hold nothing that a restart loses: a call, dictation, a remote screen, an agent in the browser, an upload, an unsaved file, text typed into a form that nothing else keeps, or the exchange of the local daemon. This goes for every window of the app (`TestAnUpdateWaitsForEveryWindow`). Fields of one line do not count, because most are searches that keep their text. Agents do not count, as they run in the daemon, and a restart into an update leaves the daemon running also when the user chose that it stops with the app.

**The old version comes back when the new one does not work.** A watcher runs from the kept copy, because the new version cannot be trusted to watch itself. The new version notes its start and confirms after 20 seconds in its main window. When it ends before that, does not start or does not confirm within three minutes, the watcher checks the signature of the copy, puts it into the bundle and opens it. It ends only the app's program and never `kaji-cli`, which is the daemon and runs from the same bundle. The version that failed is not installed again. After a quit nobody watches, so the third start of a version that never confirmed starts the watcher itself.

The app of `apps/ade` passes the updater in with `BootOptions.AppUpdates`. Without one, as in the other clients and on Linux, NSGo installs at the next quit as before.

## Alternatives considered

- **Build on GitHub after each release**: this was the first decision. Nothing competes with a rollout there, and the keys stay in the Actions secrets. GitHub's free Macs are often all taken, and a run that waits is overtaken by the next release.
- **Depot's paid Macs**: they were there when releases used them. They cost money for every release, of which there were 25 on 2026-12-30, and the user refused that.
- **A runner of GitHub on the maintainers' Macs**: the workflows would stay as they are. A runner of a public repository runs what others propose, and it knows nothing of the build slots.
- **Only `make release-desktop`, by hand**: a Mac that rolls out keeps its time, and the tests, which wait in real time, can run elsewhere. Somebody has to start it for each release, and it knows only the desktop app. The build slots, and the further tries of a failed test, answer the load.
- **Build inside the rollout, before the next daemon**: one lane is simpler. Every repair of the daemon would wait for four clients and their tests.
- **A release and a feed of its own for the app**, as the other clients have: nothing would have to be exchanged in a release that is out. Installed apps, `install.sh` and the website read `releases/latest/download/`, so apps that are installed now would never find the new feed.
- **Hold the daemon's release until the app is built**: one release would have both from the start. A repair of the daemon would then wait for an hour of client tests.
- **Ask before the restart**: it is what the app did in effect, and the version stayed old for weeks. The notice in the sidebar has a button for whoever does not want to wait.
- **Let the new version roll itself back**: no second process is needed. It cannot when it does not start, which is the case that matters.

## Consequences

- An app reaches users later than the daemon, by the time that the tests, the builds and Apple's notary take on that Mac. While the tests of the shared packages fail on main, none does.
- The Mac that rolls out is busier. A rollout can wait for one step of the clients, the longest of which are the tests of one part.
- That Mac holds everything that signs Kaji for every user: the key for updates, the Developer ID certificate and the access to the notary. The first was there before.
- When no such Mac is on, or its keychain is locked, no client is released, and the event `rollout.build_failed` says why.
- Every version leaves its installer in the feed of its client. A GitHub release takes 1000 files, so old ones have to be removed some day.
- Every app version up to this change installs at a quit only, so the first restart by itself is the one from the first version that has this to the next.
- For some seconds of an exchange `nsgo-update.yaml` of the latest release is missing or older than the packages. An app that checks right then finds nothing and checks again.
- The copy shares its blocks with the app on APFS and takes no space until the update is installed. It is removed when the update confirms.
- `backend-release.yml` still builds the app itself when `KAJI_DESKTOP_TARGETS` is set. Its releases are made with the workflow's token, which starts no other workflow.

## Verification

`release-desktop_test.sh` runs `make release-desktop` with stand-ins for the tools: it publishes an app whose tests passed, and nothing when they fail, when the release is a canary or when it has its app. `desktop_test.go` covers with stand-ins for GitHub and the scripts which clients a release gets and in which order, tests that fail, further tries, a runner that was ended, a Mac that cannot sign, who sees the key, and that a rollout gets the slot between two steps. `build-client_test.sh` covers the choice of the certificate, a keychain that refuses to sign, the checks and the order of the uploads with stand-ins for the tools of a Mac, and `standalone-clients_test.sh` which clients are due. `TestIndependentReleaseChannels` fails when a workflow for the clients starts by itself or on a paid Mac. A real signature, the notary and the upload are seen only in a rollout on a Mac. `attach-desktop_test.sh` covers the exchange, requests that fail, a run that broke off and a release that is behind, and checks at every step that a list never names a missing package. The tests of `apps/internal/system/appupdate` cover the watcher with a stand-in for the system: a version that works, crashes, hangs or never starts, and a damaged copy. `TestKajiAppUpdatesWhileNobodyIsThere` and its neighbours run the app through an update with NSGo's updater. On a Mac, `TestAMacGoesBack` does the exchange with real bundles, signatures and processes.
