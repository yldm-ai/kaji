# Agent Note: The phone is a project of its own

Status: implemented

## Problem

A phone is for looking at sessions, approving, dispatching work and hearing about it. [The phone's shell](2026-12-26-the-phone-has-its-own-shell.md) had its own packages, but the desktop app still mounted it: `apps/studio/internal/shell` chose between the two layouts by the window's width, one `nsgo.yaml` shipped both, and dialogs, the terminal, scripts, browser profiles and file editing each had a phone version. Every change to a workspace tool had to be made twice, and the desktop binary carried a phone app that opened when somebody made its window narrow.

## Decision

The Go module `apps` builds three NSGo projects, [side by side over shared code](2026-12-29-clients-side-by-side-over-shared-code.md). Kaji Desktop (`apps/ade`) opens the ADE console directly, [laid out as an editor](2026-12-27-kaji-desktop-is-laid-out-as-an-editor.md). Kaji Studio (`apps/studio`) starts in the 3D world and embeds the same console. Kaji Mobile (`apps/companion`) is for iPhone and iPad. All three share business state, data models and common controls under `internal/`.

- **The dependency goes from Studio to Desktop.** Only Studio mounts `apps/studio/internal/shell`, which embeds `ui/desktop.Console` at the desk. Desktop opens `kaji-studio://open` from the sidebar and keeps its current workspace. Station icons and dispatch data live in `ui/screens/company` so the console does not link the world. Only Mobile mounts `apps/companion/internal/mobile`. The roots share preferences and notifications through `ui/approot`.
- **Studio and Desktop share a host, with independent releases.** Studio has its own bundle ID, `studio-v` tags and signed update feed. The bundled CLI follows the backend version. Both clients can start the local service, and only the last managed client to quit may shut it down. A practice launcher keeps its explicit home and daemon URL.
- **A narrow desktop window is still the desktop.** Its shell has no phone layout at any width, and Studio's windows stay at 600 points or more (`shell.Client`), the width from which the desktop layout has always been used. Kaji Desktop needs more (`desktop.ADE`).
- **The phone links no scene.** Its Control and Team tabs read the company through `office.StudioGame`, which also is the 3D office. The office gets the scene from the app that shows it (`office.Scene`, filled in by `apps/studio/internal/shell`), and what both share, such as who sits where and what a press means, is in `ui/officefloor`, which has no assets. When `ui/office` imported `apps/studio/internal/studio` itself, the phone carried 140 MB of models that it never shows and read the plans of five floors at every start.
- **The phone has no IDE tools.** Terminal, scripts, environment and secrets, design, browser profiles and developer tools, and every way to change a file by hand are on the desktop only. `phonePanes` in `apps/companion/internal/phone/navigation/stack.go` lists the tools a phone has, and `HasPane` is the only question to ask. Whatever opens another tool on a phone shows the conversation of its workspace.
- **Files are read-only on a phone.** It can read, search, attach and save them. Changes to files come from a session.
- **The root chooses how a screen opens.** The mobile root supplies `screens.PageLook` for pages and `forms.Sheets` for dialogs. Tablets keep the shared dialogs. A change of width can resize a page without changing which app owns it.
- **Desktop and Mobile have the same version, but not the same ID.** They are released together, and a test compares their versions. The phone is `ai.yldm.kaji` in the App Store, as the other apps of its owner are. The desktop keeps `dev.yldm.kaji`, since installed copies refuse an update of another ID. The test expects both IDs by name, because neither can change once people have the app.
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
- The desktop can build without `apps/companion/internal/phone` or `apps/companion/internal/mobile`. A new shared screen that needs a control from the phone has to accept it from the caller. Tests that mount such a page directly must supply the same controls as its root.
- The sounds of the notifications are in `apps/resources`, and each client has a copy in its own `resources`, because NSGo 0.8.0 refuses resources from outside a project (https://github.com/nsgo-dev/nsgo/issues/6432). `apps/clients_test.go` compares them. With 0.8.1 an `nsgo.yaml` can list `../resources`, and the copies go.
- The phone's app can be built and looked at only on a Mac with Xcode. CI does not build it: it runs its tests and scenarios on the desktop's platform.

## Verification

`TestClientsLinkOnlyTheirOwn` fails when the phone or the desktop links `apps/studio/internal/studio`, `apps/studio/internal/city`, `apps/studio/internal/beach` or the assets of the scenes. The number of desks in each room is a table in `ui/officefloor`, and `TestDepartmentPlans` compares it with the scenes.

`TestImportBoundaries` checks source imports across build tags. `TestClientsLinkOnlyTheirOwn` checks the full dependency graph of each executable, including both web builds and the iOS build. Phone scenarios start the mobile root directly. NSGo applies `nsgotest.Idiom` only to headless tests, so a native test window on a Mac would otherwise start the desktop app. `TestNarrowWindowStaysTheDesktop`, `TestPhoneShowsTheConversationForADesktopTool` and `TestKajiPhoneFilesAreReadOnly` cover the changed behavior. The screens were looked at in a web build before that target was removed, and have not run on an iOS device.
