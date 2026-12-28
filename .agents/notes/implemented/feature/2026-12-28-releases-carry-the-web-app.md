# Agent Note: Releases carry the web app

Status: implemented

No longer in force: the releases have no web app, see [the decision of the same day](../simplification/2026-12-28-releases-without-the-web-app.md). No release was published with one.

## Problem

A daemon whose user turns the web app on looks for `kaji-web.yaml` in its own release (`2026-12-28-the-web-app-comes-beside-the-command.md`). No release had it.

## Decision

- The web app is built in the releases that build the desktop app, and in no other. Its files are about 61 MB, `kaji-web-<version>.zip` and the signed `kaji-web.yaml`.
- `pack-web.sh` makes both from a web build. It leaves out the large files as they are and their `.br` and `.gz` copies, because the daemon serves everything from the `.gzip` one.
- `carry-desktop.sh` carries the two files on as it carries the desktop files, from its cache, and compares the archive with the SHA-256 in its list. When the latest release has no web app, it goes on without one.
- A release that builds the desktop app without the web app is refused. The releases after it would have none to carry, and a daemon that updates to one of them would find no web app any more.

## Alternatives considered

- **Build it in every release**: the build takes three minutes and 440 MB of disk, and it needs the app's private modules, which the service that releases each merge does not have.
- **Let a daemon look in older releases when its own has none**: each release would no longer say by itself what belongs to it, and a daemon would have to walk through them.

## Consequences

- Each release uploads about 61 MB more.
- A change of the web app reaches the browser with the next desktop release, as it does on the desktop.
- When a release between raises the protocol, the carried web app may no longer fit. The daemon then says so and keeps one it has that fits.

## Verification

`pack-web_test.sh` packs a small build and checks what is in the archive and what is signed. `carry-desktop_test.sh` carries from a release without the web app, with it, with a missing and with a wrong archive, and refuses a release that builds only the desktop app.
