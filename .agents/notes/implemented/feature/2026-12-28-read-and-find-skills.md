# Agent Note: Skills can be searched and read

Status: implemented

## Problem

Settings listed the discovered skills by name and description. What a skill tells an agent was to be read only by finding its file by hand, and a host with many skills had one long list.

## Decision

- A list of more than six skills has a search over names and descriptions; every word has to occur.
- A button on the row shows the instructions as formatted text, without the front matter, whose two values the row has already.
- **Pictures in a skill show their description and are not fetched**: a skill may come from anybody, and opening it should not call a server of its author.
- "Reveal in files" shows the file in the system's file manager when the host is this computer.
- The daemon sends the text with the list already, so an older daemon serves this too.

## Alternatives considered

- **Opening the file in Kaji's editor**: it opens files of the workspace, and most skills lie in the home folder.
- **Switching a single skill off here**: agents read the folders themselves, so it would mean moving other programs' files. That needs its own decision.

## Consequences

- The text is what the daemon read when the list was last loaded.

## Verification

`TestSkillText` and `TestSkillsAreFoundAndRead`.
