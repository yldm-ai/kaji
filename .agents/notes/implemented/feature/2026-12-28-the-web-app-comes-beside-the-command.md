# Agent Note: The web app comes beside the command

Status: implemented

The official releases have no web app, see [the decision of the same day](../simplification/2026-12-28-releases-without-the-web-app.md). What follows holds for a release that has one, and for the serving.

## Problem

The daemon can serve the app to a browser, but only the Docker image has the web build in its binary. The released `kaji` answered `--web-ui` with "this kaji binary has no web UI", so a server without a second computer could not be used with the app. `serve_web_ui` in `config.yaml` was on by default and did nothing.

## Decision

- The web app is a file of its own in a release, `kaji-web.yaml` names it, signed with the key of the updates. `backendrelease.Web` checks the list and `packages/daemon/release/webapp` fetches the archive, keeps it in `web-app` below the Kaji home and serves it.
- `web_ui.enabled` turns it on, off by default. `kaji daemon web-ui on|off` sets it and says what came of it, and it applies while the daemon runs. `--web-ui` does the same for one start. A web build given with `--web-ui-dir` or built in goes first.
- A restart and an update of the daemon keep its arguments. `kaji daemon swap`, and a rollout that goes back from a build that hangs, start the next daemon from another process, so the daemon writes the two flags into `kaji.pid`, where its address stands already and which only its user can read. The folder is a path on that computer and goes to no client. When it holds no web build any more, they go on without it and say so, because no daemon would start with it. A daemon older than the fields is swapped without the flags, as before.
- Setup over SSH replaces the daemon from another computer. `kaji daemon status --json` has the two flags in `process`, which it writes from the PID file on the same computer, so they still go to no client. Setup gives them to the next daemon, and to the one before when it has to go back, as `KAJI_WEB_UI_ENABLED` and `KAJI_WEB_UI_DIR`: a version that knows no flag for them starts all the same. A service has no such flags and follows `web_ui.enabled`.
- Nothing changes about the address or who may connect: the files are served where the daemon already listens, under its host name and origin rules, and the connection behind them signs in as before.
- The app ID in the signed list ends with the protocol version the app speaks. The daemon takes an app whose version lies between its own oldest and newest. An older app never replaces a newer one that fits.
- The archive holds a large file only as its gzip copy, which NSGo's loader asks for by name and most browsers take in place of the file. The daemon keeps it like that and unpacks it for the client that takes no gzip.
- When the daemon's release has none that fits, `kaji daemon web-ui`, `kaji daemon status` and the page at the daemon's address say so. An app that was fetched before and still fits is served on. The daemon looks again after a minute, and then less and less often up to once an hour.

## Alternatives considered

- **Report the two flags in the daemon's status**: every client may read that, and only a process on the same computer needs them.
- **Build the web app into every released command (`-tags webui`)**: a web build is 440 MB, of which the archive needs 61, because it holds the module as it is and in three compressed copies. Built in as the Docker image has it, the command for Linux x64 grows from 155 to 534 MB, more than a daemon accepts as an update. Even with one copy each command would be 40% larger. The four commands go to every computer at each automatic release, whether it serves the app or not. Each of these releases would have to build the app for the browser, which needs the desktop app's private modules that the release service does without.
- **Take the app from the newest release instead of the daemon's own**: then the same daemon could get another app from one day to the next. The own release never changes, so one look is enough once it is there.
- **Use `serve_web_ui`**: it is on in the config of everybody, so the app would be served everywhere at once.

## Consequences

- The app can be older than the daemon, as the desktop app can. The protocol versions say whether they understand each other.
- NSGo's signed lists file everything under a desktop system. The archive is the same for each, and the daemon asks for the one of `linux_x64`.
- A daemon on a computer without access to GitHub cannot fetch it. `--web-ui-dir` serves a folder copied there.

## Verification

`packages/daemon/release/webapp`: fetched once, replaced by the next and by no older one, kept when the next release has none or one that does not fit, tried again after an error, nothing written outside its folder. `TestSignedWebApp` signs with the release command and refuses another signer, a changed list and another protocol. `TestWebAppIsOffUntilAsked` turns it on in a running daemon. `TestSwapKeepsTheWebApp` asks the daemon for its page before and after a swap. `TestBootstrapKeepsTheWebApp` runs the setup script on a daemon with each flag, on a way back and on a service.
