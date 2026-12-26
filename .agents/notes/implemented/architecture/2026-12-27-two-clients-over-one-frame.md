# Agent Note: Two clients over one frame

Status: implemented

## Problem

Kaji had one client, and its desktop window is a 3D world with panels over it. People who come from an editor look for their projects at the left, the conversation in the middle, files and diffs beside it and a terminal below. A theme or a setting does not give them that: the world decides how pages open and where a tool goes. A second client must not become a copy that has to be repaired twice, and Kaji Studio must stay as it is.

## Decision

Kaji Studio (`apps/kaji`) and Kaji Desktop (`apps/kaji/desktop`) are two thin executables of the same Go module over `internal/`.

- **`ui/frame` is what every window has**: theme, menus, tray, links, notifications, dialogs, toasts, further windows and the phone's layout. A client is a `frame.Client`, which names itself and mounts what a wide window shows.
- **`ui/shell` is Kaji Studio and `ui/ide` is Kaji Desktop.** Neither imports the other. `frame` and `ide` import neither the shell of the world nor `ui/studio`. Only `frame` imports `ui/mobile`, and only these three import the wide pages of `ui/desktop`, which both clients show. `TestImportBoundaries` in `ui/mobile` enforces it.
- **State asks for a pane, the client decides its place.** `AppState.ShowPane` replaces setting `ActivePane` to a tool. Kaji Studio shows the tool in the place of the conversation, as before. With `BootOptions.Workbench` it opens in the split beside the conversation, and terminals open in the dock below.
- **A narrow window is the phone's layout in both clients.** When the window becomes wide again, `KeepToolsBeside` moves the open tool beside the conversation.
- **Kaji Desktop has its own identity**, `dev.yldm.kaji.desktop`, so both apps install side by side. The `kaji://` scheme stays with Kaji Studio. Version and update key equal Kaji Studio's, and a test compares them.
- **The notification sounds are copied.** NSGo packages only `resources/` beside `nsgo.yaml` and refuses links there. A test compares the copies.

## Alternatives considered

- **A setting in one app that hides the world**: one binary and one release. Both clients would share one window layout with a branch at every place, and nobody could install or start only the one they want.
- **Its own Go module under `apps/`**: the usual place of an app here. `internal/` of `apps/kaji` would not be importable, so the state and the whole UI would first have to move to a package with a public API.
- **A copy of `ui/shell` without the world**: quick to begin. Every notification, dialog and menu would then be fixed twice.
- **Rename `ui/shell` to `ui/studioshell`**: a clearer name. More than a hundred tests and several open branches import it, and the rename changes nothing for anybody who uses the app.

## Consequences

- A fix to a pane, a dialog or a notification reaches both clients and the phone.
- Code that opens a tool must call `ShowPane`. Setting `ActivePane` to a tool puts it in the place of the conversation in Kaji Desktop too.
- Pages that both clients show ask `AppState.Workbench` where the world shows through them: Settings list their pages at the left, tabs and toolbars are flat, and Home, the fleet and the bots have no artwork.
- Kaji Desktop never mounts the world, but its binary still contains it, because `ui/screens` imports `ui/studio` for the team pages. Taking it out makes the download smaller and needs a cut in `ui/screens` first.
- Kaji Desktop is built in CI but is not in the release workflow and has no update channel. `make dev-desktop` and `make build-desktop` give the app.
