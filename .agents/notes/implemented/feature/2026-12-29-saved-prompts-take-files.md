# Agent Note: saved prompts take files, and are files

Status: implemented

## Problem

A saved prompt could ask for text, a choice, a number and yes or no. Work that starts from a screenshot, a log or a day needed the file attached by hand after the prompt was inserted, and `Run` could not take one along at all. A prompt could also not leave its host: the only ways were the encrypted file with all data of the daemon, which replaces everything on the other side, or writing a file into a repository by hand.

## Decision

- Three field types: `date` (a day as `2026-12-31`, whose default can be `today`), `file` and `image`. A file field always takes several files; its value has one path on each line, so `Fields` stays a map of texts in the protocol, the CLI and the MCP tool.
- The daemon turns the paths into attachments of the message (`take_files.go`), for a session, a new session and the text that is inserted into the composer. The app and the command line only upload the files, as they do for a message. A path has to be inside the session's directory or its workspace, because the daemon reads it for whoever runs the prompt, also for an agent through MCP.
- A prompt leaves and enters a host in the format a repository's `.kaji/prompts` already has. One file is one prompt, its name is the file's name, and nothing new has to be learned or kept compatible. An import saves all files or none and names what it would replace before it does.
- The daemon formats and parses, so that every client writes the same file.

## Alternatives considered

- One archive with all prompts: `kaji prompt export` without names writes all of them into a folder, and the app imports several files at once, so an archive would only add a second format.
- Limits for a file field, such as allowed types, smallest and largest number: the picture field covers the common case, and the template can say the rest in words.
- An option for one or several files: a second file nobody asked for is seen before it is sent and removed with a press.

## Consequences

An imported prompt keeps its agent, model and mode, as one from a repository does, so a prompt from somebody else should be read before it is run. A host with an older daemon refuses the new types when a prompt with them is saved.
