# Agent Note: The start does not wait for the shell

Status: implemented

## Problem

An app opened from the Finder, the Dock or a desktop entry reads the environment of the user's login shell, because agents, git and gh need its PATH. It did that before anything else, also when the daemon was already running and would not get that environment anyway. An interactive shell with completions and version managers takes one to three seconds, and one that hangs held the start for up to 30 seconds, with an empty Home on screen.

## Decision

- `localdaemon.Launch` first looks for a daemon that runs and attaches to it. `LaunchOptions.Environment` is called only right before a daemon is started, also when `ReplaceWith` swaps one for a newer version.
- The app then reads the shell's environment in the background for its own use, once.
- An app that keeps to the home its environment names (`OwnHome`) still reads the environment first, as it decides which daemon is the right one.
- On Linux the shell's environment can name another language (`LANG`) than the user's session, and NSGo reads the variables again while it runs, so an app that follows the system changed its language a few seconds after it opened. `shellenv.SessionLocale` keeps the session's language, and `approot.FollowPreferences` shows it. Agents and terminals get the shell's `LANG` as before.

## Alternatives considered

- Keeping the environment of the last start: a changed PATH would only count from the start after the next one, and nothing would say so.
- Starting the daemon before the environment is known and sending it later: agents are looked for as the daemon starts, so all of them would first be missing.

- Leaving `LANG` and `LC_*` out of what is taken over: somebody who sets them in the files of the shell to get English programs would get agents and git in another language.

## Consequences

- `KAJI_HOME` or `KAJI_CLI_PATH` set only in the files of the shell count when the app starts a daemon, not when one already runs in the default home.
- A start that has to start the daemon still waits for the shell.

## Verification

- `TestLaunchReadsTheEnvironmentOnlyToStartADaemon` and the other tests of `localdaemon`.
- `TestTheSessionsLocaleIsKeptForTheApp`.
