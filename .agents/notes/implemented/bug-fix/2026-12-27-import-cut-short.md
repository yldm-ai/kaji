# Agent Note: An import of the data file that is cut short

Status: implemented

## Problem

`kaji daemon import` moves the old data away and the new data in, one name after the other. When the process ended in between, as after a power failure, the next daemon found no database and began with an empty one, and `--undo` did not know the half state. An agent that goes on while its daemon is stopped reports to a session that the imported data does not have; the next daemon ended it and its work was lost.

## Decision

- The old data moves to `backups/importing-...`, which has a note of what was where. When all is in place, the folder gets its lasting name `before-import-...`.
- A daemon that starts and an import that begins look for such a folder first and put everything back as it was before. If that fails, they stop and say where the old data is.
- An import and its undoing refuse while an agent still works without its daemon.

## Alternatives considered

- **Finish the import instead of taking it back**: the new data is unpacked in a temporary folder and may be gone; the old data is what the user had.
- **Exchange the whole home directory in one step**: the identity of the daemon, the devices and the plugins of this computer stay in it, and other programs hold files there.

## Consequences

An import has to wait up to a minute after the last agent ended.

## Verification required

`TestImportCutShort` ends an import after each of its steps, `TestStartTakesBackAnImportCutShort` starts a daemon on a half import, `TestImportWaitsForAgents` has a worker running.
