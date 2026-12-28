# Agent Note: Piped input becomes part of a message

Status: implemented

## Problem

`kaji run` took its prompt from the arguments only, so the output of another command had to go through the shell's quoting, and `kaji send` could read a file but not a pipe.

## Decision

- **A `-` as the last argument stands for the standard input**, which goes behind the message, or is the message when there is no other: `git diff | kaji run "Review this" -`. The same holds for `kaji send` and `kaji later add`.
- **`--prompt-file` works for `run` too, and `-` there means the standard input**, as in the other commands that read files.
- At most 1 MB of UTF-8 text is taken. More belongs in a file that the session reads in parts, and the error says so.

## Alternatives considered

- **Reading the standard input whenever it is not a terminal**: a loop such as `while read -r task; do kaji run "$task"; done < tasks` would lose all tasks after the first, and a program that starts `kaji run` with an open pipe would wait forever.
- **A flag `--stdin`**: `-` is what the other commands of Kaji and most tools use.

## Consequences

- A message whose last word is a lone `-` cannot be written as an argument; `--prompt-file` takes it.

## Verification

`TestReadPromptInput` covers the sources, their order and the limits, `TestCLIRunTakesTheStandardInput` the command with a session.
