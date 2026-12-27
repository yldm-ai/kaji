# Agent Note: Terminal profiles in Settings

Status: implemented

## Problem

A new terminal could start from a profile, but profiles could only be written into the daemon's config file, so the menu for them stayed hidden for almost everybody.

## Decision

Settings > Appearance has a text below the look of terminals with one profile on each line, as `name: command`, like the quick replies. It belongs to the active host, whose daemon starts the programs.

- A command is read and written with the rules of the shell, by the parser that custom agents use already. Nothing expands on the app's computer: `~` and `$HOME` become a leading `~`, which the daemon resolves on the host.
- A profile that keeps its name keeps its ID and its environment variables. A line that is not changed changes nothing, whatever the config file has in that profile.
- The default profile is not in the text. It is the user's login shell.
- Save is off, and the line is named, while a line has no name or no command.

## Alternatives considered

- **A dialog with a field for each part**: four fields and a phone version of the dialog for what is one short line.
- **Variables in the text**: they can hold secrets, which the daemon never sends to an app. The config file keeps them.
- **A choice of the default profile**: the shell a terminal starts by default is the one of the user's account, and agents and scripts count on it.

## Consequences

- An older daemon starts a profile whose command begins with `~` only if the shell is found under that name, so there the whole path is needed.
- Renaming a profile makes a new one, without the variables of the old one.

## Verification

`TestTerminalProfileLines` covers reading and writing the text, `TestTerminalProfileStartsInTheHome` in `packages/daemon/server` the home directory, and the scenario `TestKajiTerminalProfiles` the section in Settings.
