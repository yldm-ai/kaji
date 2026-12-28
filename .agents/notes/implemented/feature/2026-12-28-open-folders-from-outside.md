# Agent Note: Open folders and files from outside the app

Status: implemented

## Problem

A project could be added from a dialog or with `kaji open`. A folder dropped on the sidebar did nothing, the app's icon did not take one, and the file manager did not offer Kaji under "Open with". A file that did reach the app opened its folder as a project, and with another computer on screen the path went to that computer.

## Decision

- **Every way in ends at `OpenPaths`**: a drop on the sidebar, the app's icon, "Open with", `kaji open` and the command line.
- **A folder shows its workspace, or gets one.** Folders are compared as folders and not by name, so a link or another spelling does not make a second workspace or project.
- **A file opens in the innermost workspace that contains it**, looked up where its links lead. One outside every workspace stays closed, and the notice offers to add its folder.
- **A path never goes to another computer.** With another computer on screen the notice says where the file is.
- `nsgo.yaml` registers folders only. macOS then ranks Kaji behind the Finder, Linux gets `inode/directory`, and the Windows installer adds the entry to the menu of folders.

## Alternatives considered

- **Registering text files as well**: Kaji would appear for every text file, though only one inside a project can open, and could become the default for types that no other app claims.
- **Opening a file outside every workspace by adding its folder at once**, as it was: opening one letter made a project of the whole folder it lay in.
- **Switching to this computer by itself**: it would take the user away from what they are looking at.

## Consequences

- Adding a folder reads its repository with Git, as "Add project" does, and starts nothing of the project.
- A folder inside a workspace becomes a project of its own when it is opened, as before.

## Verification

`TestFindOpenTarget` for links, nested, archived and missing folders. `TestKajiOpenPaths` drops and opens folders and files in the running app and checks that another computer hears nothing.
