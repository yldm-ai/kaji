# Agent Note: A directory of plugins

Status: implemented

## Problem

A plugin could be installed from a folder, a Git repository or npm, but only by somebody who already knew where it was. Nothing in Kaji showed that there are any.

## Decision

- The directory is one file of this repository, `packages/daemon/plugins/directory.yaml`. An entry is added by pull request, so somebody has read a plugin before everybody is offered it. There is no service to run and no account to make.
- The daemon reads the file from the main branch when somebody asks for it, so an entry does not wait for a release. Without GitHub it shows the copy it was built with, and `kaji plugin find` says so. Nothing about the user is sent, and opening the settings page asks for nothing.
- An entry names a public GitHub repository and the full commit that was reviewed, and that commit is what gets installed. Such a plugin follows the directory: an update is offered once the directory names another commit, not when its repository has one. The plugins of this repository need no commit, since whoever can change them can change the list.
- Entries that do not fit these rules are left out, one by one, so a newer list does not empty an older daemon's page.
- Three plugins are the start, under `plugins/`: release notes, a standup summary and sorting changes into commits. They are prompts only and run nothing.
- A plugin in a folder of a larger repository gets that folder only, and the contents of files are fetched as they are checked out. Installing one from this repository costs about 6 MB instead of 250. A plugin that runs something (a server, a build, a hook or a script) still gets the whole repository, since it may use what is beside its folder.
- For the same reason a change elsewhere in the repository is no update of a plugin that runs nothing.

## Alternatives considered

- A search of GitHub topics or npm: anybody could be in it, and plugins run with the rights of the user.
- npm sources in the directory: a version on npm is not the code somebody read in the repository.
- A separate repository for the list: one more place to look after, for a file that changes with the plugins.

## Consequences

- The list has only what somebody proposes, and each new release of a plugin costs its author another pull request.
- Reviewing an entry is reading code that will run with the rights of whoever installs it.
- An older app or daemon shows no directory and installs plugins as before.

## Verification

- `packages/daemon/plugins/directory_test.go`: the list and the plugins of this repository fit each other, entries without review are left out, the offline copy, installing and updating a listed plugin, and what gets the whole repository. The scenario `TestKajiPluginDirectory` and `TestPluginDirectoryCommands` in `apps/cli`.
- Not tried: a git older than 2.35, where the whole repository is checked out.
