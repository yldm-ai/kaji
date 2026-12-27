# Agent Note: Kaji for Linux keeps its daemon beyond the app, and answers to `kaji`

Status: implemented

## Problem

Three things that hold on macOS did not on Linux:

- An AppImage is mounted while the app runs. The daemon ran from that mount, and so did the `kaji` command the app installs and the service, so all of them ended or pointed nowhere when Kaji quit.
- The packages link the app to `/usr/bin/kaji`, the name of the command everywhere else. `kaji status` in a terminal opened a window.
- An AppImage never offered to install the command.

## Decision

- An AppImage copies its commands to `~/.local/share/<app ID>/commands/<version>` and runs the daemon from there. A link `current` leads to the newest. The service and `~/.local/bin/kaji` name the link, so an update of the app changes what they start next. A version goes away once no process runs from it.
- The app on Linux hands its arguments to the bundled command when the first one is a word, such as `status`, or asks for the help or the version. Links, paths and flags of the app itself open the app as before.

## Alternatives considered

- **Keep the AppImage mounted while the daemon runs**: the daemon would hold an image that an update has replaced, and one `fuse` mount for each version.
- **Put the copies into the cache folder**: it may be emptied at any time, also while a daemon runs from it.
- **Link the packages' command as `kaji` and the app as something else**: NSGo names the link of the app after the app, which the menus and the updates rely on.

## Consequences

- An AppImage takes the space of its commands a second time, about 150 MB, for each version a process still runs from.
- A folder in the current directory whose name is a word, such as `kaji project`, is taken as a command. `kaji ./project` opens it.

## Verification

In a window on Linux x64, an X display without a window manager and without a graphics card, with the home of a new user:

- Kaji from the unpacked `.deb`: first start, a session, the terminal, the browser pane, the file dialog, a notification, quitting. `Kaji status` answered as the command.
- The AppImage kept its commands, found the next version in a signed list on the same machine, replaced itself and started again. The daemon and the kept commands were of the new version afterwards, and the old copy was gone.

`commands_desktop_test.go` covers the copies and the versions in use, `command_linux_test.go` what is taken as a command. Not tried: a `.deb` installed or updated by a package manager, a mounted AppImage (the machine has no FUSE, so it ran unpacked), a real desktop with a window manager or Wayland.
