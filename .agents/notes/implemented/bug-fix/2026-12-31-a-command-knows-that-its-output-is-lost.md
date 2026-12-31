# Agent Note: A command knows that its output is lost

Status: implemented

## Problem

`kaji logs`, `kaji daemon config`, `kaji status` and most other commands ended with success when a part of their text could not be written, as on a full disk, and a script went on with a cut file. Only tables, `PrintText` and the structured formats noted a failed write. All other text is printed with `fmt.Print`, whose error nobody looks at, in about a thousand places. `kaji logs -f` followed on for nobody.

## Decision

- `PrintOutput`, through which nearly every command prints for people, already passes the text through a pipe when the output is a terminal (see "Text of others drives no terminal"). It does the same now when the output is a file, and notes when the file does not take it. The help is printed this way too.
- A pipe or a socket is still written to directly. It is never full, and a signal ends the command when its reader is gone, so `kaji ls | head -1` stays quiet.
- What a command prints outside of `PrintOutput`, such as the lines of a follower, goes to `cmdutil.Stdout`, which notes a failed write.
- `execute` in `main.go` asks once at the end for what was noted. Commands that print until they are stopped ask after each part, and end.

## Alternatives considered

- **A pipe as the standard output of the whole process**: covers every `fmt.Print`, but what the command prints then arrives later than it returns. Lines for the standard error overtake it, output is lost with `os.Exit` or a crash of the daemon, an editor or another program started by the command gets the pipe instead of the terminal or file, and `kaji control follow` cannot see how much its reader has taken.
- **A checked print function in place of every `fmt.Print`**: a thousand changed lines, and the next command would forget it.
- **A look at the output when the command ends**: the system does not tell of a write that failed before.

## Consequences

- When the standard output and the standard error are the same file, a remark that is printed to the standard error inside of `PrintOutput` can come before the text around it. That was so on a terminal before.
- The daemon in the foreground does not end because of its output, and prints with `fmt.Print` as before. A new command that uses `fmt.Print` outside of `PrintOutput` does not notice a lost line.

## Verification

`unwritten_output_test.go` runs commands of each kind with an output that takes nothing, followers in a process of their own, and commands whose reader is gone. `plain_test.go` prints more than a pipe holds to a file that takes all of it and to one that takes nothing.
