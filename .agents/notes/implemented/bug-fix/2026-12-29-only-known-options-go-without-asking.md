# Agent Note: Only known options go without asking

Status: implemented

## Problem

The static policy lets commands that only read, build or test go on without a question. Which programs those are was a list of what is allowed, but which of their options are not was a list of what is refused. A list of what is refused has gaps, and tries in real shells found several kinds:

- an option that the list did not name, or that was shortened or joined with others in a way the search did not see;
- a `--` that is the value of an option, or that does not end what the program looks at, while the search stopped there;
- braces with quotes inside, which the shell takes apart and the rules took for one word, and in zsh a word that begins with `=`;
- `printf` and `test`, which can evaluate a part of a name as a script in Bash;
- a secret file whose name was joined to an option, stood behind `--`, was named as part of a commit, or was taken for the pattern of a search;
- a folder of the project that is a Git repository without a `.git` folder, whose configuration names programs that Git runs.

The same rules decide for automatic approvals, for side chats that only read, for requests that go on when nobody is there, and for what "Always allow this command" covers.

## Decision

- **Every option has to be known.** `options.go` lists, for each program and each command of Git and of the build tools, the options that neither write a file, run a program nor read the environment, with what follows them. Any other word that begins with a dash is not known, wherever it stands: shortened long options, options of a newer version, and whatever comes behind `--`. Only for programs whose options are the same everywhere (`rg`, `grep`) does `--` end them.
- **A word has to be plain.** Braces are looked for in the unquoted text of the whole word, a quoted `~` is a name like any other, and a word that begins with `=` is not plain.
- **Programs whose options are all harmless** (`cat`, `ls`, `wc` and the like) are named as such, and may have any.
- **Every word may name a secret.** An option is looked at as a whole, behind its `=`, and behind each letter when it has one dash; for Git also behind the colon of `HEAD:path`. The pattern of a search is left out only when it is certain which word it is.
- **A redirect from a network address of Bash, a Git repository without `.git`, and a build or test pointed at code outside the project** need a review too.

The tries follow Alma (MIT), which closed gaps of this kind in its own rules at the same time; no code was taken over.

## Alternatives considered

- **Add the options that were found to the list of refused ones.** The next gap would be found by somebody else.
- **Ask for every option of a program that has a dangerous one.** `rg -n`, `sort -u` and `find -name` are most of what an agent does.
- **Take the options from the help text of the installed program.** It does not say which of them write.

## Consequences

- An option missing from the lists leads to the reviewer or to the user, not to a refusal. It is added to `options.go` after a look at what it does in the GNU, BSD and macOS versions of the program.
- Test flags that a project defines itself, such as `go test ./... -update`, are not known and ask.
- **Known limit:** a search through a whole folder, such as `grep -r x .`, goes on without a question and can still show lines of a secret file in that folder. The rules judge the names in the command, and this one names no file. Asking for every search of a folder would ask for most of what an agent does.
- The reviewing model is told that an option is not known to be harmless, and gives the user its reason in words. When no model could answer, the question says that Kaji does not know the command to be harmless (`AutoReviewCodeUnknownCommand`).
- What "Always allow this command" keeps for `git commit`, `git rebase` and other commands that change something is still checked against a list of dangerous options.

## Verification

`evade_test.go` holds the tries, and next to them about 300 commands that agents run all the time and that must go on. Most tries were first run in Bash and zsh in an empty folder to see what they do. They fail with the rules before this change.
