# Agent Note: The remote desktop lists the computer's windows

Status: implemented

## Problem

On a phone, finding a window of the computer means zooming to its Dock or taskbar, hitting a small icon and, on a Mac, the right window of that app. A window that is minimized or lies under others takes several such steps. The idea is that of alma's window list (yetone/alma, MIT); no code of it is in Kaji.

## Decision

- **The top bar of the remote desktop has a menu of the open windows**, the ones in front last first, by title with the app at the end. A tap brings one to the front, out of the Dock or the taskbar if it is there. The one in front has the check mark.
- **The picture follows.** When the window is on another display, that display is shown, and in the view of a single window the new one takes the shape of the phone. A video session names its displays in its own way, so there the user still changes the display by hand.
- **It needs what control needs**: remote desktop on, both grants and the right to manage the computer. Titles say as much as a picture, and a window that comes to the front changes what the next key goes to.
- **macOS answers through Accessibility**, which the remote desktop needs anyway: titles from the window server would need the grant for screen recording and miss minimized windows. Each app is asked by itself and side by side, with a second for each question, as one that hangs would hold up all others. An app that names no window is listed as a whole: Accessibility leaves out windows on another desktop (Space), and bringing the app to the front goes there.
- **A window on macOS is found again by its app, its place and its title**, as there is no public name for it. A title that changed since is still found by its place, and a window that moved by its title.
- **X11 answers with the lists of the window manager** (EWMH) and Windows with what its taskbar shows. Both name windows by themselves.
- `github.com/jezek/xgb` 1.3.1 and `github.com/jezek/xgbutil` are now direct dependencies of the daemon. They were in it already through robotgo.

## Alternatives considered

- **Pictures of the windows**, as the Mac's own overview has. Each takes a capture, on a phone's connection for a list that is open for a second.
- **Only apps**, as the agents' tools already list them. It does not reach the second window of an editor.
- **Switching the desktop's keys** (mod+Tab) from the key bar works today and stays, but it goes one step at a time and without names.

## Consequences

- Wayland has no list, as it has no remote desktop in Kaji.
- Windows refuses to bring a window to the front for a program that had no input for a while; the app then shows the error.
- Another shape of `RemoteWindow` is a change of the protocol.

## Verification

- `packages/daemon/screen/remotedesktop`: the grants, titles, displays and closed windows; `windows_darwin_test.go` finds a window again and reads the real list of a Mac; `windows_linux_test.go` is the window manager of its own Xvfb.
- `packages/daemon/server`: `TestRemoteWindowsOverTheSocket`.
- `apps/ade`: `TestRemoteDesktopShowsWindows` picks windows on a phone, one on another display and one that was closed.
- Bringing a window to the front was not tried by hand on a Mac, and on Windows the code was only compiled.
