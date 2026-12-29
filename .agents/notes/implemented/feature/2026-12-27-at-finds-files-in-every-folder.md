# Agent Note: "@" finds files in every folder

Status: implemented

## Problem

"@" in the message box listed the entries of the workspace's top folder alone. "@handler.go" found nothing when the file was in `internal/web`, and nothing said that the list was short. The host had a search over all folders that the file pane used.

## Decision

- "@" puts each query to the host's search (`Client.SearchFiles`), one question at a time and then the newest query. Its answer of up to 200 files is looked through for the letters that follow, beside the entries of the top folder, which are at hand at once.
- NSGo's list takes its rows once for each query and does not wait (`docs/architecture/mention-completion.md`, "Query timing and results"), so what the host finds shows with the next letter.
- The search skips what git ignores. A `.env` in the top folder could be mentioned before and still can, as the top folder stays in the list.
- Folders have the icon of a folder.
- On the phone a file in the top folder has its name alone. A file further down also shows the path, so two files of the same name can be told apart.
- The files of further folders come with their full path, as the search gives them, and work as a mention.
- The phone inserts @ or / once the add sheet has closed and the editor has focus. Inserting while the sheet still owns focus left the mark in the draft without opening the suggestions.

## Alternatives considered

- Load the whole tree once: large repositories would send tens of thousands of paths for a list of twelve.
- Ask only once the typing pauses: the answer would come when no further letter does, and the list would not show it.

## Consequences

- Where the host does not answer, the list is what it was.
- A name that is pasted whole, or typed faster than the host answers, shows files of further folders only with one more key.

## Verification

- `TestFileMentionsAnswerTheNextLetters` in `internal/ui/workspace`.
- `TestKajiCompletionTriggers` types the name of a file two folders down and takes it.
- `TestPhoneComposerInsertsTriggersAfterClosingTheSheet` covers both triggers from the phone's add sheet.
