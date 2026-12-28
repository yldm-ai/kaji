# Agent Note: Releases without the web app

Status: implemented

## Problem

Releases were to carry the app for the browser, so that a server with only the command can serve it (`2026-12-28-releases-carry-the-web-app.md`). That is 61 MB more in every release and a build of three minutes for each desktop release, and a release of the desktop app was refused without it.

## Decision

- The user decided on 2026-12-28 that the releases have no web app. Version 0.2.2.100 is the first that would have had one and goes out without it.
- `backend-release.yml` no longer builds it, `carry-desktop.sh` neither asks for it nor carries it on, and `pack-web.sh`, which nothing else used, is gone.
- "What's new" does not announce it.
- The serving stays: the Docker image has the web build in its command, and `--web-ui-dir` serves the folder of one.
- `kaji daemon web-ui` and the page at the daemon's address say plainly that the release has no web app, and name `--web-ui-dir` and the Docker image instead of a download.

## Alternatives considered

- **Remove `web_ui.enabled` and the download as well**: the daemon asks its release for the signed list and finds none, which costs a small request at most once an hour, and only where the web app is on. If the releases get a web app again, only the workflow has to change.
- **Leave the scripts in place unused**: nothing would test them against a real build.

## Consequences

- Who wants the app in a browser needs a web build of their own, which needs the app's private modules, or the Docker image.

## Verification

`carry-desktop_test.sh` leaves the web app of an earlier release behind and accepts a desktop release without one. `TestWebAppIsOffUntilAsked` reads the page while the web app is off and while the release has none, `TestWebUILine` the words of the command.
