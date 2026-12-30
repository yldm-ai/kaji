# Agent Note: The app does what kaji ui may not

Status: implemented

## Problem

`kaji ui screenshot` needs Screen Recording and the other `kaji ui` commands need Accessibility. macOS gives both to a program: by its signing identity, or, for an ad hoc signature, by the hash of the file. A development build of the CLI was signed ad hoc until [Mac builds got one identity](2026-12-30-mac-builds-keep-one-identity.md), and [the command is a link to the daemon's build](2026-12-26-the-kaji-command-is-a-link-to-the-daemons-build.md), so each rollout made another program of it and the permission was void, while System Settings still showed it as given. Over SSH the user had to add `sshd` and a file deep in `daemon-builds` by hand, and again after the next rollout.

While the screen of a Mac is locked, the permission does not help. macOS then answers other programs with the application element in place of each of its windows: in `AXWindows`, as main and focused window, and for a point on the screen. The window server still lists the windows, so `kaji ui windows` showed a window that `kaji ui tree` reported as moved or closed.

## Decision

The running desktop app does for the command what macOS does not allow the command. The app is not replaced by a rollout of the daemon.

- **The link**: `packages/client/uilink` is HTTP on the Unix socket `~/Library/Application Support/Kaji/ui/<pid>.sock`. The home folder comes from the user's account, because `HOME` and `TMPDIR` differ between an app and a shell over SSH. The folder has mode 0700 and must keep it: it is the only access control.
- **Screenshots**: the app captures its own window with NSGo's `Scope.Capture`, for which macOS asks no permission. The command always asks the app first. Only when that fails and the terminal has Screen Recording does it use `screencapture` itself.
- **Actions, `tree` and `wait`**: when the command is not trusted for Accessibility, the app runs the `kaji-cli` of its own bundle with the same command. macOS looks for the permission at the app that started a program, so it is Kaji that needs it. When Kaji has not got it, the app asks macOS, which puts Kaji into the list, and opens that page of System Settings, at most once a minute.
- **`tree` and `wait` on a locked Mac**: the app lists the controls of its window itself (`GET /tree` of the link), from the `NSAccessibility` answers that AppKit gives to other programs otherwise. This needs no permission. The command chooses among them with the same selectors. All other commands say that the screen is locked, except those for the menu bar (`--menu`), which macOS leaves readable. The command reads the lock from `CGSessionCopyCurrentDictionary`, which also answers over SSH.
- **What the app runs**: only `kaji ui` with a command that `commandLine` in `apps/internal/system/uiserver` lists, for one of its own windows. `KAJI_UI_DIRECT=1` keeps that command from asking the app again. Text to type goes through standard input.
- **Windows**: without Accessibility, or while the screen is locked, the command cannot tell real windows from others and left out those on another Space. The app now names its windows.

## Alternatives considered

- **A helper app with a bundle identifier of its own, installed once**: it would work without a new desktop app. It still needs both permissions once, and an ad hoc signature binds them to the file, so it could never change. Over SSH it would have to be started through launchd to count as itself.
- **An ad hoc signature with a designated requirement that names only an identifier**: the permission might survive a new build. Any program could then sign itself with that identifier and have it too.
- **Through the daemon**: an app may use a daemon on another computer, and each picture would need messages in the wire protocol. The command and the app are always on the same computer.
- **Accessibility inside the app's own process**: AppKit answers there without a permission, but the system's accessibility API returned no windows for an untrusted app that asked about itself. All commands would have to be written a second time. `tree` is the exception, for the locked screen alone: otherwise other programs' view of the app stays the reference, because actions go by it.
- **Find the window of a locked Mac by its number or an element token** (`_AXUIElementGetWindow`, `_AXUIElementCreateWithRemoteToken`): both are private, and on a locked Mac no token gives a window either.
- **Only say that the screen is locked**: a Mac that agents work on is locked most of the time, and screenshots of it work.

## Consequences

- Screenshots need no permission, in a terminal and over SSH, and rollouts change nothing about that.
- Actions need Accessibility for Kaji once. A release keeps it through updates, because its signature has an identity. An app that is built locally is signed ad hoc and loses it when the app itself is built again; a rollout of the daemon does not touch it.
- A program of the same user can take pictures of Kaji's windows without Screen Recording and, once Kaji has Accessibility, operate them. Such a program can read the daemon's credential already, which gives it more.
- The app has to be of a version with the link. For an older one the command says so.
- A window that is hidden or on another Space is drawn by the app itself, which leaves out web pages in the browser.
- Whoever can open the link reads the controls of a locked Mac's Kaji, as they could take its picture before.
- The app's own list leaves out what is inside a web page, which belongs to another process, and can group the parts of the title bar differently.
- The remote desktop still captures from the daemon and needs the permissions of the daemon's program.

## Verification

`uilink_test.go` covers the socket, its modes and what a crashed app leaves. `link_darwin_test.go` in `apps/cli/internal/uicmd` covers the way through the app, and `uiserver_darwin_test.go` what the app runs.

On macOS 27.3, in an SSH session with neither permission, two CLI builds with different hashes behind one link each took a full picture of the window of an ad hoc signed app. A program started by an app has that app as its responsible process. An action with the permission given to Kaji was not tried by hand.

For the locked screen, a window was read on macOS 26.7 by both ways, with Accessibility given. Unlocked, both lists had the same paths, roles, names, values, states, actions and places of the controls, but for a second group inside the zoom button; locked, only the app's own remained, and it was unchanged. The `kaji` command listed the controls of an app with this link over SSH on a locked Mac without any permission. `TestTheAppListsItsOwnControls` reads a real AppKit window, and `TestTheAppListsControlsWhileTheScreenIsLocked` covers the command.
