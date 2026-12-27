# Agent Note: Codex sessions that Codex packed are found

Status: implemented

## Problem

Codex packs the file of a thread that was quiet for about twelve days: `rollout-….jsonl` becomes `rollout-….jsonl.zst` in the same folder. Kaji looked only for names that end in `.jsonl`. Such sessions were missing from the list to import, and the history of one that Kaji knew came back empty without an error. On a computer where Codex is used every day this was half of all sessions.

## Decision

The list and the history take a rollout file in either form. A packed file is unpacked while it is read, with `github.com/klauspost/compress/zstd`, which the daemon's module had as an indirect dependency already. Kaji writes nothing to disk and never changes Codex's files.

Codex packs and unpacks in place, so both forms can be there for a moment, and a name that was just found can be gone. A thread is listed once, the plain file wins, and the other name is tried when the first one is gone.

A packed file that is damaged gives an error instead of an empty history.

## Alternatives considered

- **Ask Codex for its threads through `codex app-server`**: it knows its own files. It would start a process for each look at the list, and Codex would have to be installed for a history that is only read.
- **Unpack into a folder of Kaji**: reading twice would be faster. A history is read once, on import, and the copies would need tidying.
- **Run the `zstd` command**: no module is needed, but most computers do not have the command.

## Consequences

Listing opens each packed file and unpacks its beginning to read the folder of the session. The list still ends after the 30 newest sessions of a folder.

## Verification required

`TestCodexSessionsThatArePacked` lists and reads a session as a packed file, as both forms at once, under a name that is no longer there, and with a damaged file.
