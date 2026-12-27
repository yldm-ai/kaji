# Agent Note: "@" finds files in every folder

Status: implemented

## Problem

"@" in the message box listed the entries of the workspace's top folder alone. "@handler.go" found nothing when the file was in `internal/web`, and nothing said that the list was short. The host had a search over all folders that the file pane used.

## Decision

- "@" asks the host's search (`Client.SearchFiles`) once no letter came for 120 ms, and shows its answer in the host's order. Until it is there, the top folder and what was found for the query before are filtered by the new one, so the list does not flicker or empty itself while typing.
- Matches in the top folder that the search leaves out follow the answer. The search skips what git ignores, and a `.env` in the top folder could be mentioned before.
- Folders have the icon of a folder.
- The files of further folders come with their full path, as the search gives them, and work as a mention.

## Alternatives considered

- Load the whole tree once: large repositories would send tens of thousands of paths for a list of twelve.

## Consequences

- Where the host does not answer, the list is what it was.

## Verification

- `TestMentionsPutWhatTheHostFoundFirst` in `internal/ui/workspace`.
- `TestKajiCompletionTriggers` types the name of a file two folders down and takes it.
