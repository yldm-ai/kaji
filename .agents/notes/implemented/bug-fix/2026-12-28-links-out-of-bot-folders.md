# Agent Note: Links that lead out of a bot's folder, uploads and visuals

Status: implemented

## Problem

After [the files an agent asks Kaji for](2026-12-28-agent-files-stay-in-the-workspace.md), other places were found that compare the text of a path and then open it by name, although nobody chose the path at that moment:

- A link in the shared folder of a group was followed, so the content of a file outside came back as a file of the group. A client that may only read could fetch it as well, since that request names no path. The same held for the shared memory and for the memory, topics and skills of one bot, whose content also goes into its prompt.
- With `memory` or `skills` of a bot as a link, topics and skills were written and deleted where it leads. The brief of a group was written through a link in its place.
- With `.kaji` of a workspace as a link, a visual that an agent publishes, an attachment and the `.gitignore` beside them were written where it leads.

## Decision

- These places open the folder through `realpath.OpenIn`, which #1380 used for agents: links are followed anew, and the file is opened through an `os.Root` of the folder it must stay in. Links within the workspace or within the folder of the bot or group keep working.
- A refusal says which path is a link and which folder it leads out of, for somebody who linked the folder on purpose.
- In the list of a group's files such a link stays with its name but without content or size, as a file that is too large to show already does. It can be deleted there. The other files are listed as before.
- A bot whose `SOUL.md` or `MEMORY.md` leads out cannot be read, with that message, instead of seeming to have no memory that the next note would then replace. Its topics and skills that lead out are left out. The shared memory of a group reads as empty, as when its file cannot be read.
- A single file that is a link and is written again is still replaced by a file, not written through.

## Decided against: the rest of the file service

Reading, saving, creating, renaming, copying and deleting in the file tree still follow linked folders. These requests come from the app or another client with full access, and somebody named the path. People link folders outside into their projects on purpose, and a refusal would take those from the file tree.

Clients that may only read are checked in `server/read_paths.go` before a request is handled. Between that check and the read a link can still be swapped by a program on the host. Closing that means handing an opened file from the check to the handler; the check is one gate in front of all requests and knows none of their handlers, and one of them is a subscription that reads again later. It is left for a change of its own.

## Alternatives considered

- **Leave the link out of the list of a group's files.** Nobody could see why a file is missing, nor delete the link.
- **A new field that says why a file is not shown.** Older apps would not show it, and the state is the same as for a file that is too large.

## Consequences

Somebody who linked `.kaji`, or `memory` or `skills` of a bot, to a folder outside gets the refusal until a folder takes the place of the link, and a bot whose `SOUL.md` or `MEMORY.md` is such a link does not answer until then.

## Verification

The tests for links that lead out fail with the old files; those for links inside pass with both.
