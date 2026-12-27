# Agent Note: The phone is a project of its own

Status: implemented

## Problem

A phone is for looking at sessions, approving, dispatching work and hearing about it. [The phone's shell](2026-12-26-the-phone-has-its-own-shell.md) had its own packages, but the desktop app still mounted it: `ui/shell` chose between the two layouts by the window's width, one `nsgo.yaml` shipped both, and dialogs, the terminal, scripts, browser profiles and file editing each had a phone version. Every change to a workspace tool had to be made twice, and the desktop binary carried a phone app that opened when somebody made its window narrow.

## Decision

The Go module now builds three NSGo projects. Kaji Desktop (`apps/kaji`) opens the ADE console directly. Kaji Studio (`apps/kaji/studio`) starts in the 3D world and embeds the same console. Kaji Mobile (`apps/kaji/mobile`) is for iOS, Android and phone browsers. All three share business state, data models and common controls under `internal/`.

- **The dependency goes from Studio to Desktop.** Only Studio mounts `ui/shell`, which embeds `ui/desktop.Console` at the desk. Desktop opens `kaji-studio://open` from the stripe and keeps its current workspace. Station icons and dispatch data live in `ui/screens/company` so the console does not link the world. Only Mobile mounts `ui/mobile`. The roots share preferences and notifications through `ui/approot`.
- **Studio and Desktop share a host, with independent releases.** Studio has its own bundle ID, `studio-v` tags and signed update feed. The bundled CLI follows the backend version. Both clients can start the local service, and only the last managed client to quit may shut it down. A practice launcher keeps its explicit home and daemon URL.
- **A narrow desktop window is still the desktop.** Its shell has no phone layout at any width, and `desktop.WindowLimits` keeps windows at 600 points or more, the width from which the desktop layout has always been used.
- **The phone has no IDE tools.** Terminal, scripts, environment and secrets, design, browser profiles and developer tools, and every way to change a file by hand are on the desktop only. `phonePanes` in `internal/ui/phone/navigation/stack.go` lists the tools a phone has, and `HasPane` is the only question to ask. Whatever opens another tool on a phone shows the conversation of its workspace.
- **Files are read-only on a phone.** It can read, search, attach and save them. Changes to files come from a session.
- **The root chooses how a screen opens.** The mobile root supplies `screens.PageLook` for pages and `forms.Sheets` for dialogs. Tablets keep the shared dialogs. A change of width can resize a page without changing which app owns it.
- **Both projects have the same ID and version**, since they replace one app. A test compares them.
- **A daemon serves both web pages.** The phone's is at `/phone/`, and a request for `/` from a browser that calls itself mobile goes there.

## Alternatives considered

- **Keep one project and choose by platform with build tags**: no second `nsgo.yaml`. The web build has one platform for both, so the choice at run time would stay, and with it the phone app in every web page for a computer.
- **One app that mounts either layout**: the state before this note. It was kept because both need the same state, protocol and locales, and because one window changes between the layouts as it is resized. Two projects in one module share all of that too, and a desktop window no longer changes into the phone's layout. A tablet and an unfolded phone keep the phone's app at every size, with its two columns.
- **A Go module of its own for the phone**: a boundary that the compiler enforces everywhere. The shared screens and state would have to leave `internal/`, and `TestImportBoundaries` already fails on an import across the boundary.
- **Keep the phone's terminal**: a shell on the phone is handy in an emergency. It is the tool that needs the most upkeep on a touch keyboard, and a session can run a command and report.

## Consequences

- A phone screen can change without a build of the desktop app, and the other way round.
- Text selected in a terminal can no longer be quoted on a phone, because the phone has no terminal.
- A computer's browser window can still be narrower than 600 points, and the page is cramped there.
- The desktop can build without `ui/phone` or `ui/mobile`. A new shared screen that needs a control from the phone has to accept it from the caller. Tests that mount such a page directly must supply the same controls as its root.
- `mobile/resources/sounds` and `studio/resources/sounds` hold copies of the sounds of the desktop app, because NSGo refuses resources from outside a project (https://github.com/nsgo-dev/nsgo/issues/6432). A test compares them.
- A tablet's browser that calls itself a computer gets the desktop page.

## Verification

`TestImportBoundaries` checks source imports across build tags. `TestNoPlatformSDK` checks the full dependency graph of each executable, including the three web builds that share a target platform. Phone scenarios start the mobile root directly. NSGo applies `nsgotest.Idiom` only to headless tests, so a native test window on a Mac would otherwise start the desktop app. `TestNarrowWindowStaysTheDesktop`, `TestPhoneShowsTheConversationForADesktopTool` and `TestKajiPhoneFilesAreReadOnly` cover the changed behavior, and CI compiles the phone's project for Android and the web. It was looked at in the web builds, and has not run on an iOS or Android device.
