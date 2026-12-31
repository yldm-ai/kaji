# Agent Note: A workspace opens in any app

Status: implemented

## Problem

"Open in external editor" had nine editors that are written down in the code, looked for by the file name of their app in `/Applications`. Three kinds of users found their editor missing: those with another one, those whose editor lies in the Applications folder of their home, where JetBrains Toolbox puts it, and since version 3.36 everybody with Cursor, whose app is now `Grok Build.app`.

## Decision

- The menu ends with "Choose app…", which opens the file panel of the system. The chosen app opens the workspace at once, stays in the menu and has the shortcut like any other editor. There is one such app; another choice takes its place, so nothing has to be removed by hand. When it is gone from the disk it is gone from the menu at the next start, when the other editors are looked for too.
- A chosen app that is in the list already counts as that one, with all that Kaji knows about it.
- An app built on VS Code says so in its `product.json`, which also names its command. Such an app opens a file at its line. Every other app is only handed the folder or the file, because what it makes of further arguments is not known. Neither is offered for folders on an SSH host.
- An editor is found by its later name first, since an update can leave the old app behind, and is then shown under that name. What Kaji found is opened by its path and not by its name, which two apps can share.

## Alternatives considered

- To find apps by their identifier, which does not change: needs Launch Services, which also finds copies on disk images and in backups.
- A field for a command with placeholders: opens more, for fewer people. On Linux and Windows a script does the same and can be chosen.
- A list of own apps: needs a place where they are removed.

## Consequences

- Kaji cannot know what a chosen app does with a folder. One that opens no folders starts, and nothing more happens.
- The choice is one of this computer and its app, so it is made again on another one.
- On macOS the panel depends on NSGo offering app bundles for the type `.app`, which it does since nsgo-dev/nsgo#7490. Before that it asked only for `com.apple.application-file`, the type of an app in a single file, to which no `.app` folder conforms, so the panel showed every app greyed out.

## Verification

- `TestEditorsAreFoundUnderTheirNewName` and `TestOwnEditor` use folders with apps in them, `TestPreferredEditor` the shortcut.
- `TestKajiOwnEditor` refuses a text file and opens the workspace in a chosen program from the panel, the menu and the shortcut.
- The new name of Cursor and the commands in its bundle were compared with Homebrew's `grok-build-app` and an installed Grok Build.
- The panel that `AppFiles` opens was looked at on macOS in a small program with the NSGo of this change: the apps of the Applications folder can be chosen. The scenario does not see this, because it answers in place of the panel.
