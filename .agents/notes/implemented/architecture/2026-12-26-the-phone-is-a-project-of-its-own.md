# Agent Note: The phone is a project of its own

Status: implemented

## Problem

A phone is for looking at sessions, approving, dispatching work and hearing about it. [The phone's shell](2026-12-26-the-phone-has-its-own-shell.md) had its own packages, but the desktop app still mounted it: `ui/shell` chose between the two layouts by the window's width, one `nsgo.yaml` shipped both, and dialogs, the terminal, scripts, browser profiles and file editing each had a phone version. Every change to a workspace tool had to be made twice, and the desktop binary carried a phone app that opened when somebody made its window narrow.

## Decision

`apps/kaji` is the app for macOS, Windows, Linux and the browser, on every device. `apps/kaji/mobile` is the app for iPhone and iPad, and nothing else. Both are NSGo projects in one Go module and share everything under `internal/`.

- **Each project mounts one shell.** `apps/kaji` mounts `ui/shell`, `apps/kaji/mobile` mounts `ui/mobile`, and neither may depend on the other's. `TestNoPlatformSDK` and `TestImportBoundaries` enforce it. What both do around their shell (the tray, sounds, links that open the app) is in `ui/approot`.
- **A narrow desktop window is still the desktop.** Its shell has no phone layout at any width, and `shell.WindowLimits` keeps windows at 600 points or more, the width from which the desktop layout has always been used.
- **The phone has no IDE tools.** Terminal, scripts, environment and secrets, design, browser profiles and developer tools, and every way to change a file by hand are on the desktop only. `phonePanes` in `internal/state/mobile_shell.go` lists the tools a phone has, and `HasPane` is the only question to ask. Whatever opens another tool on a phone shows the conversation of its workspace.
- **Files are read-only on a phone.** It can read, search, attach and save them. Changes to files come from a session.
- **The mobile root provides the phone's dialogs** (`modals.PhoneSheets`, `workspace.UseSheets`). A screen that opens a dialog must not ask for the idiom or the width: it takes what its root provides.
- **Both projects have the same ID and version**, since they replace one app. A test compares them.
- **iOS is the only target.** The phone's app has no web page: a daemon serves one page, the desktop's, to every browser. Android is not built or checked for now. Its settings in `mobile/nsgo.yaml` and the shared code stay, so building it again takes one target.

## Alternatives considered

- **Keep one project and choose by platform with build tags**: no second `nsgo.yaml`. The web build has one platform for both, so the choice at run time would stay, and with it the phone app in every web page for a computer.
- **One app that mounts either layout**: the state before this note. It was kept because both need the same state, protocol and locales, and because one window changes between the layouts as it is resized. Two projects in one module share all of that too, and a desktop window no longer changes into the phone's layout. A tablet and an unfolded phone keep the phone's app at every size, with its two columns.
- **A Go module of its own for the phone**: a boundary that the compiler enforces everywhere. The shared screens and state would have to leave `internal/`, and `TestImportBoundaries` already fails on an import across the boundary.
- **A page for a phone's browser**: for a day the daemon served a web build of the phone's app at `/phone/` and sent browsers that call themselves mobile there. It was a second product to finish, a second WebAssembly build in every Docker image, and a guess from the user agent. The phone's app is what gets finished, on iOS.
- **Keep the phone's terminal**: a shell on the phone is handy in an emergency. It is the tool that needs the most upkeep on a touch keyboard, and a session can run a command and report.

## Consequences

- A phone screen can change without a build of the desktop app, and the other way round.
- Text selected in a terminal can no longer be quoted on a phone, because the phone has no terminal.
- A browser can be narrower than 600 points, and the page is cramped there. That is every phone's browser.
- `ui/phone` is still linked into the desktop, because Settings, Projects, Automations, Fleet, Usage and Cloudflare are pages of both apps and draw their phone form with its parts.
- `mobile/resources/sounds` holds copies of the sounds of the desktop app, because NSGo refuses resources from outside a project (https://github.com/nsgo-dev/nsgo/issues/6432). A test compares them.
- The phone's app can be built and looked at only on a Mac with Xcode. CI does not build it: it runs its tests and scenarios on the desktop's platform.

## Verification

The scenarios of `apps/kaji` start the root of the device they imitate, so the phone's run on the mobile root. `TestNarrowWindowStaysTheDesktop`, `TestPhoneShowsTheConversationForADesktopTool` and `TestKajiPhoneFilesAreReadOnly` cover the changed behavior. `TestNoPlatformSDK` resolves the packages of the iOS build. The screens were looked at in a web build before that target was removed, and have not run on an iOS device.
