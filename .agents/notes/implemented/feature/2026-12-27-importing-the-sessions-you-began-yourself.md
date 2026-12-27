# Agent Note: Importing lists the sessions the user began in the agent

Status: implemented

## Problem

"Import session" listed the newest 30 files of each agent. Kaji's own runs, and those of its titles and recaps, are files there too, so on a computer where Kaji is in use they filled the list, and a session could be imported although it was open in Kaji already. Every Codex row was called "Codex " and a piece of its ID. The chosen session went into the workspace on screen, whatever folder it had worked in, so its agent ran in one folder and the files beside it were those of another.

## Decision

- **Only what a person began.** Codex notes in each file who started the thread: those of the client "kaji" and of sub-agents are left out. Claude Code notes `sdk-…` as the entry point of a session run by a program, which is how Kaji and its helpers run it, and those are left out as well. So is a file of Claude Code in which nobody said anything: a run that ended before its first message leaves one without the mark.
- **Nothing twice.** The daemon leaves out what a session of its own already goes on with, archived ones too: they can be brought back. A provider that shares the store of another, as EveryAPI's Claude Code does, holds the sessions which the other one lists.
- **A row is called by its first question.** What the agents write in the user's place, the instructions of the project, the environment and commands, does not count. A name given with `/rename` near the start of the file wins. Lines are read whole, however long: a picture in the first message makes one of megabytes, and the folder and the mark stand behind it.
- **100 for each agent, newest first**, and files are opened only until the list is full.
- **The session opens in the workspace of its folder.** An open workspace of that folder is used, otherwise one is made, as `kaji session import` does. When the folder is gone, the workspace on screen has to do.

## Alternatives considered

- **Codex's thread list through its app-server**: it knows names and previews, but starting it for each refresh of the app costs more than reading the heads of the files, which the list needs for Claude Code anyway.
- **Hide only what Kaji still has**: the runs for titles, recaps and deleted sessions belong to no session, and would stay.

## Consequences

- A session run by another program through the Claude Agent SDK or `claude -p` is not offered. `kaji session import <id>` still takes it.
- The suggestions for projects come from the same list, so folders where only programs ran an agent are no longer suggested.

## Verification

`TestPastSessionsAreTheUsersOwn` and `TestPastSessionsAreTheNewest` cover the lists, `TestImportedSessionIsNotOfferedAgain` and `TestSessionImportedIntoAnotherProviderIsNotOfferedAgain` the daemon, `TestKajiImportGoesToItsFolder` the app. The marks were checked against the files that both agents had written on one computer: 44 of the 60 newest of Codex and 117 of the 150 newest of Claude Code were Kaji's.
