# Agent Note: One folder in two spellings

Status: implemented

## Problem

On Windows `c:\work\app`, `C:/Work/App/` and `C:\Work\App` are one folder. The list of past conversations of Codex and Claude compared folders letter by letter, so a conversation that was begun with another spelling of the folder was missing for its workspace.

## Decision

- `sameFolder` compares two Windows paths without regard to letter case, direction of the slashes and a slash at the end.
- The path itself says whether it is one of Windows: a drive or a share. The rule is the same on every system, so its test runs everywhere.
- Paths of other systems are compared as before, with their letter case.

## Alternatives considered

- **Ask the file system** (`os.SameFile`): also right for links. The list reads many files, and a folder that is gone would no longer match its own conversations.
- **Compare every path without letter case**: simpler. On Linux `App` and `app` are two folders.

## Consequences

Two folders whose names differ in nothing but letter case, which Windows allows for single folders by a switch, count as one in this list.

## Verification

`TestSameFolderOnWindows` failed for three spellings before the change. Nothing was tried on a Windows computer.
