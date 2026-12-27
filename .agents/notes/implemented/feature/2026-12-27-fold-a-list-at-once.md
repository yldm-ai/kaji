# Agent Note: Folders and projects fold at once, and a file gives its absolute path

Status: implemented

## Problem

A tree with many open folders, or a sidebar with many projects, could only be folded one by one. The menu of a file copied its path below the workspace, which a terminal in another folder cannot use.

## Decision

- **Collapse all folders** stands beside Refresh over the files, and is off while no folder is open.
- **Collapse all projects** is in the options of the sidebar while it groups by project, on a phone in its sheet. Once all are folded it opens them again. It uses the same remembered keys as a press on a project, so the two agree.
- **Copy absolute path** is in the menu of files and folders. An entry of a further folder has no path below the workspace, so its menu has only this one.

## Alternatives considered

- **An entry that also opens all folders**: a repository with its dependencies would list thousands of folders one request at a time.

## Consequences

- Workspaces nested under others stay as they were left when their project opens again.

## Verification

`TestKajiExplorerFolders` for the files, `TestKajiWorkspaceStatusLineage` for the sidebar, and `TestKajiMobileSpacesViews` for the phone.
