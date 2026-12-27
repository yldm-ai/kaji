# Agent Note: An import of the data file that is cut short

Status: implemented

## Problem

`kaji daemon import` moves the old data away and the new data in, one name after the other. When the process ended in between, as after a power failure, the next daemon found no database and began with an empty one, and `--undo` did not know the half state. An agent that goes on while its daemon is stopped reports to a session that the imported data does not have; the next daemon ended it and its work was lost.

## Decision

- The old data moves to `backups/half-before-import-...`, which has a note of what was where. When all is in place, the folder gets its lasting name `before-import-...`.
- Whoever opens the settings of a home, a daemon that starts or a command, looks for such a folder first and puts everything back as it was before: settings and database belong together and cannot be read one without the other. If that fails, it stops and says where the old data is. While the import still runs, it says so.
- An import and its undoing refuse while an agent still works without its daemon.

## Alternatives considered

- **Finish the import instead of taking it back**: the new data is unpacked in a temporary folder and may be gone; the old data is what the user had.
- **Exchange the whole home directory in one step**: the identity of the daemon, the devices and the plugins of this computer stay in it, and other programs hold files there.

## Consequences

An import has to wait up to a minute after the last agent ended.

## Verification required

`TestSwapDataCutShort` ends the exchange after each of its steps, `TestStartTakesBackAnImportCutShort` starts a daemon on a half import, `TestImportWaitsForAgents` has a worker running.
