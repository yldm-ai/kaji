# Agent Note: Files an agent asks Kaji for stay in the workspace

Status: implemented

## Problem

An agent that speaks ACP can ask Kaji to read or write a file for it. Kaji compared the text of the path with the workspace and its further folders and then opened the file by name. A link in the workspace that leads out of it passed that check: the agent read files outside, wrote over them and created new ones there, without a question. The same path written out was refused.

## Decision

- The links on the way are followed anew for every request, the folder of the workspace that holds the real file is found, and the file is opened through an `os.Root` of that folder. Nothing is remembered between two requests.
- A link that leads to the workspace or to one of its further folders keeps working, also from one of them into another. A link without a target is judged by where it leads, so a file or folder that is still missing can be made through it as long as it lies inside.
- A target outside all folders is refused like the same path written out, for reads and writes and in every mode of the session. The message names the link and says that it leads out.
- Folders are compared as the system knows them, not by name, since a workspace is often opened through a link itself.
- Following links, which the automatic review of approvals already did, moved to `internal/realpath`, so both ask the same code.

## Alternatives considered

- **Only check afresh and write by name.** Another program can put a link in the place of a folder between the two. `TestAgentWriteWhileAFolderIsSwapped` finds that within its 2000 writes; through `os.Root` it does not happen.
- **Refuse every link.** Workspaces with linked folders are common, for example in a repository with several packages.
- **Write a new file and rename it over the old one, so that hard links outside keep their content.** The new file would have another owner and lose extended attributes, and folders that share files by hard links on purpose would come apart.

## Consequences

- The mode of an existing file, the making of missing folders, line endings and the limits of a read are as before.
- A hard link in the workspace to a file outside is still written through. The system does not tell where else a file has a name.
- This covers the files Kaji reads and writes itself. What an agent does with its own tools is the matter of its approvals and its sandbox.

## Verification

The tests for links that lead out, links without a target, circles and swapped folders fail with the old handlers.
