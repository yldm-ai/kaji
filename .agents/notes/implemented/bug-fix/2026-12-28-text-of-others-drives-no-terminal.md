# Agent Note: Text of others drives no terminal

Status: implemented

## Problem

`kaji attach` takes escape sequences out of what a session wrote. The other commands printed such text as it came: messages and tool output in `kaji logs`, titles in lists, bodies of issues and reviews. An agent can repeat what a hostile page or file told it, and many terminals obey: OSC 52 writes to the clipboard, other sequences change the title, or go back and print over a line, so that a list shows something else than what is there.

## Decision

- `PrintOutput`, through which nearly every command prints for people, passes the text on through one filter when the output is a terminal: colors stay, everything else that drives it goes. A file or another program still gets the output as it is, and the structured formats always hold the whole text.
- Tables and the timeline leave control characters out everywhere (`PlainText`), because their columns and lines are wrong with them.
- What somebody is asked to allow never loses a part: `kaji permit ls` writes control characters out, and `kaji run` takes only the characters and leaves the rest of a sequence to be seen.
- A message that is still being written may be cut inside a sequence. Only its control characters are taken out then (`PlainChunk`); without them the rest is plain text.
- Logs of a deployment and output of a script, which are printed while they run, go through `ProgramOutput`.
- The standard error is a terminal of its own, often while the output goes to a file. The error a command ends with, which can hold the whole output of an installer that failed, and what a plugin's command wrote to its standard error go through `ProgramErrors`. A notice or a warning with text of others in it, such as the error of one of several repositories that are imported or the name of a computer that is away, is written to `cmdutil.Stderr`, which does the same with each write.

## Alternatives considered

- **Clean each text where it is printed**: more than a hundred places, and the next one would be forgotten.
- **Take colors out as well**: the output of scripts and builds is hard to read without them.
- **Write the sequences out, as `kaji permit ls` does**: right for a command that somebody is to allow, noise in a log.

## Consequences

`PrintOutput` replaces `os.Stdout` with a pipe while it prints on a terminal, so what is printed inside of it cannot ask that terminal for its size. Text can still hold colors that make parts of it hard to see.
