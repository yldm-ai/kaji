# Agent Note: Kaji has no releases for Windows

Status: implemented

## Problem

Kaji is for macOS, Linux and iOS. Its releases still held a Windows app, its appcast, `install.ps1` and a Windows CLI. No release built them any more: `.github/scripts/carry-desktop.sh` copied those of version 0.1.1.24 from each release to the next, for the release workflow and for `kaji rollout` alike, and the website offered them.

## Decision

No release builds, carries or offers anything for Windows.

- `KAJI_DESKTOP_TARGETS` is `macos_arm64` or not set. `backend-release.yml` refuses any other value before it builds.
- `carry-desktop.sh` names the files it carries, all of macOS. What the latest release has besides them stays behind, so the first release from this commit on has no Windows files, whichever way it is made.
- NSGo writes `install.ps1` on every desktop build, also on one for macOS alone. The workflow deletes it after the build, because it would ask for an installer that nobody uploads.
- NSGo's `install.sh` told Windows to run that `install.ps1`, which ended with a 404. `carry-desktop.sh` takes the hint out, of a script that was just built and of one that it carries, as releases without a desktop build pass the old one on.
- The workflow stops before it publishes when a file for Windows is among the assets.
- `build.targets` and the icons in `apps/ade/nsgo.yaml`, the website and the documentation name no Windows.

The Go code keeps its `_windows.go` files and `runtime.GOOS` branches. Nothing builds or tests them, and they may be deleted at any time.

## Alternatives considered

- **Delete the Windows files from the releases by hand**: it needs no change here. The next release would stop, because the script refused a latest release without them.
- **Delete the Windows code in the same change**: no dead code would stay. It touches some 25 files and well over a hundred branches and tests in all modules, which would hide the change to the release pipeline, and no user sees the difference.
- **Have NSGo leave out the script of a platform it does not build**: the workflow would need no deletion. Other projects build the platforms in separate jobs and may upload what any of them wrote.

## Consequences

- Releases are smaller, and nobody installs a version that gets no fixes.
- Installed Windows apps find no appcast at `releases/latest/download/` any more, so their update check fails. They stay at the version they have. The old releases keep their files.
- `irm …/install.ps1 | iex` from an old page or script ends with a 404.

## Verification

`carry-desktop_test.sh` carries from a latest release that still has the Windows files and expects only those of macOS, with an `install.sh` that does not name Windows. `TestRelease` in `packages/daemon/release/rollout` expects the same of a release that `kaji rollout` makes. Neither runs `backend-release.yml`, which only a release does.
