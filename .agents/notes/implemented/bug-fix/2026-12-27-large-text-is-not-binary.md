# Agent Note: A text over the size for editing can be read

Status: implemented

## Problem

The daemon hands out the text of files up to 2 MiB. For a larger one it answers without the content and marks the file as binary, so the editor said that a log or an exported table is binary and cannot be shown.

## Decision

The daemon already tells what kind of file it is, also for a large one, so the app can tell a large text from a binary file without a change of the protocol, on older computers too. For such a text the editor shows its size and a button. The button downloads the file, up to the 16 MiB a download may have, and shows it as plain text to read. It cannot be edited, because a save has the same limit of 2 MiB. Find works in it, replace is not offered.

A large text that changes on disk is not loaded again by itself, because a log can grow every second. The notice about the change offers to load it again.

## Alternatives considered

- **Raise the limit for editing**: every open file is kept in memory twice, sent whole with each save and hashed on each change.
- **Load large texts at once**: opening one by accident would fetch megabytes over a slow connection.
- **Show the part around the end of a log only**: the terminal does that well, and find would miss the rest.

## Consequences

Files over 16 MiB still cannot be shown, and the editor now says so with their size. Large Markdown, HTML and CSV files show as their source.

## Verification required

`TestLargeTextShowsWhenAskedFor` opens, shows, changes and shrinks a log on a real daemon. `TestLargeTextIsOfferedAndOnlyRead` looks at the editor for each kind of file.
