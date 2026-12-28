# Agent Note: Protected names are found in every spelling

Status: implemented

## Problem

The static policy of automatic approvals asks about credential files and has edits of Git's and the agents' own files reviewed. It finds them by name, and some spellings that open the same file were not found:

- **Letters that count as the same.** macOS opens `.ssh` as `.ßh`, `.config` with the ligature `ﬁ`, and `x.key` with the Kelvin sign for its `k`. The credential rules lost the Kelvin sign and the long s when they stopped being regular expressions in #445; the other spellings were never covered.
- **Case of `.git`.** `.GIT/hooks` is `.git/hooks` on macOS and Windows, but only the lower case was looked for, so a hook could be written without a question.
- **A NUL byte.** The shell and its parser leave it out. The shortcut for simple commands kept it, so `.s<NUL>sh` was not seen as `.ssh`.
- **`time -p`.** The parser took the option away with `time`; the shortcut keeps it, so `time -p sudo …` was looked at as a command named `-p` and went to the reviewer instead of the user. `command -p` was never understood.
- **No folder.** "Always allow this command" offered rules for a session without a folder, where `.` stood for it.

## Decision

- **Protected names are compared after full Unicode case folding**, with `golang.org/x/text/cases`, which the module has already. A path in plain ASCII skips it.
- **`.git` is compared without case**, like the other names.
- **A command with a NUL byte goes through the parser, `-p` and `--` after `time`, `command` and `builtin` are left out**, and there are no rules without a folder.

## Alternatives considered

- **Fold case only on macOS and Windows.** Linux can have such folders and volumes too, and a question too many for a folder named `.GIT` costs little.
- **Ask the system for the real name of the file.** That answers only for files that exist, and a new hook does not.

## Consequences

- Names that only look alike, such as a full-width letter, stay different names, as they are for the system.
- Old HFS+ volumes also ignore some invisible characters in names. That is not covered.

## Verification

`spelling_test.go` writes to each spelling with an edit, a command, a redirect and a build output; its tests, and those for the NUL byte, `time -p` and the missing folder, fail with the sources before this change. 120,000 generated commands were judged by these rules and by those before #445; the only softer verdicts are for arguments with broken UTF-8, which the parser refuses, and for a command behind `command -p` or `--`, which is now judged as it is without them. Which spellings open the same file was tried on an APFS volume.
