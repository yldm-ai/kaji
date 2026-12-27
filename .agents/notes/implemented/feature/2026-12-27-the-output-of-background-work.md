# Agent Note: The output of background work can be read

Status: implemented

## Problem

The panel of an agent's background work names each command and how long it runs, and can stop it. What the command printed, which tells whether a server is up or a test run hangs, only the agent could read.

## Decision

- **Claude Code writes the output of a background command to a file** and says which in the answer to the call. Kaji takes the path from there, and only when the file has the name of that very task, so a path that merely appears in some output is not taken.
- **The daemon reads the end of the file on request** (`session.background_work.output.request`, 32 KB): without escape codes, with the last state of lines that were written over, with the workspace's secrets redacted as in every other output. Links are not followed. The path itself does not reach the clients; `HasOutput` on the item says that there is something to read.
- **The panel shows it under the item**, in the same view as the output of a tool, and reads again every two seconds while it is open. The phone opens it by a tap on the item, the command line has `kaji session background output <session> <item>`.

## Alternatives considered

- **Streaming the output to every client**: a busy server's log for a panel that is mostly closed.
- **Reading from an offset, as scripts do**: the end is what one looks at, and 32 KB every two seconds while it is open cost little.

## Consequences

- Only Claude Code has background commands that Kaji lists, so only they have an output. Monitors and heartbeats do not offer one.
- When the work ends, the item leaves the panel and its output with it; the agent reports the result.

## Verification required

`TestClaudeOutputFile`, `TestClaudeSessionPersistsAcrossTurnsWithBackgroundWorkAndSubagents`, `TestBackgroundWorkOutput`, `TestKajiBackgroundWorkAndSubagentTracks`.
