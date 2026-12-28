# Agent Note: A limit on what git answers

Status: implemented

## Problem

The daemon read what git and the command lines of forges print into memory without a limit, except for diffs. A folder with millions of untracked files, a hook that prints without end or a broken extension of gh could take all memory of the computer.

Three callers also took a failed `git status` for a clean checkout: the base of a swarm, the start of a restack, and the undo of a restack, which resets the branch hard.

## Decision

- `gitbin.Answer` reads up to 256 MB of git's output and up to 64 MB of a forge's. A listing of a million files takes about 100 MB, and the lists of forges come in pages.
- A longer answer is dropped as a whole and is an error, `gitbin.ErrLongAnswer`: "the answer is too long: more than 256 MB, which Kaji does not read". Half a list looks like a whole one, and what is missing may be the work that is not saved. The error replaces the exit code, because some commands say "nothing found" with one.
- The command runs to its end all the same. It may be a commit or a merge with a talkative hook, which must not be stopped in the middle. The time limits of the commands stay as they were.
- `gitbin.Messages` keeps the first and the last 256 KB of what a command says on its error stream, with words such as "4.5 MB left out here" between them. Messages are shown to people, and what matters stands at one of the ends.
- The base of a swarm, a restack and its undo stop when git status fails.
- The marks of the file tree read at most 64 MB, about half a million changed files. With more the tree shows no marks, as it does when git status fails, because the marks are an extra of the tree and it asks every few seconds.
- The check of a commit before a rollout keeps the first and the last 4 MB of each output of the programs it runs. Only their time was limited, so a test that prints in a loop filled the memory of the computer that rolls out for up to 15 minutes. A list of packages or tests is read whole up to 256 MB, and a longer one fails the check, since the rest would go untested.
- The same check ends the compilers together with the go command that started them. Only the go command was stopped when a check ended early, so a compiler could go on writing and the folder of the check stayed behind (seen in 2 of 6 runs of `TestCheckRunsTheTestsOfACommit` on a busy computer).
- A command of the user that issues a credential for a node may print up to 1 MB, since that becomes a file on the node. With more nothing is issued, and the error names no part of the output. Of an installer that runs on a node only the first and the last 256 KB are kept.
- Where only a text is made from the changes, such as a commit message, a sentence takes the place of a patch that is too long, and the list of files stays. A diff on screen shows the file as too large.

## Alternatives considered

- Cutting the output and saying so in a flag: every caller would have to look at it, and one that forgets deletes work.
- Stopping the command at the limit: git leaves locks and half a merge behind.
- A lower limit: `git status` in a large repository without a `.gitignore` answers with tens of megabytes, and it worked before.

## Consequences

- In a repository whose list of changes passes 256 MB, a worktree is not removed and a restack does not start until the user has cleaned up there.
- A command whose answer is too long still runs to its end, so it takes its time. Stopping it could leave a lock behind.
- These read without a limit on purpose, because their answers stay small: a studio delivery asks git status, which names a new folder in one line, only whether there is anything. A rollout asks git for one commit and for the list of the files of Kaji's own repository, 0.6 MB. The cloud asks gh for single fields and the deploy keys of one repository, and the everyapi command line for the tokens of one account.

## Verification

- `TestLongAnswerIsNotNothingFound` lowers the limit and proves that unsaved work, the removal of a worktree, a swarm and a restack stop with the error, and that the files are still there. `TestResetRestackNeedsAnAnswer` does so for the undo.
- `TestLongPatchIsNamed`, `TestLongAnswerOfAForge` and the tests of `gitbin` cover the rest. `TestLongStatusShowsNoMarks` and `TestCheckKeepsLittleOfALoop` cover the file tree and the check of a commit.
