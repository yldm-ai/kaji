# Agent Note: A commit of every change asks about new files that look like secrets

Status: implemented

## Problem

Commit, Commit & push and `kaji checkout commit --all` take every change when nobody chose files, untracked ones too. In a project whose `.gitignore` does not name `.env`, one press put the passwords in it on the remote, where removing them again does not help.

## Decision

`checkout.stage.request` carries `secretFiles`: `refuse`, `leave-out` or `include`, for every change and for named files alike. With `refuse` the daemon looks at the untracked files it would stage, and stages nothing when some look like secrets: it answers `SECRET_FILES` with their names.

- The app sends `refuse` for every commit, on computers and phones, and for the amending of one. The Commit… window opens with every file ticked, so also a file that it names may be one that nobody chose. The refusal becomes a question that names the files, and Return leaves them out. The answer runs the same step again, the push and the pull request included. When the checkout is not on the screen any more, the step fails and says why, so nothing waits for an answer that nobody sees.
- Before it writes a message, the Commit… window takes such files out of the choice, because the model would read them. One that the user ticks again by hand stays, and the model reads it.
- `kaji checkout commit --all`, with `--amend` too, fails and names `--exclude-secrets` and `--include-secrets`. An agent or a script gets that text and an exit code, never a question.
- `packages/daemon/internal/secretfile` has the names, which the automatic review of tool calls uses too. For a commit it looks closer, because a wrong question is soon clicked away: `.env.example`, `.sample` and `.template` files, certificates without a private key, `.npmrc` without a login, empty files and links are no secrets.

A file that was staged by hand or that `kaji checkout stage` names is not asked about, and neither is one that git has already.

## Alternatives considered

- **Refuse in the daemon whatever the client says**: it would protect older apps too, but their only way on is to choose files by hand, and they would show the text of the error after a press that has always worked. An older app goes on as before.
- **Look in the client**: the app does not see untracked files as a list with their content, and each client would need the names and the rules again.
- **Search the content of every new file for tokens**: a search through everything that is new takes long in a large checkout and is wrong too often to stop a commit. The names are what a person would recognize as well.
- **Write the files into `.gitignore`**: that is a change of the project that nobody asked for.

## Consequences

An older app with a newer daemon stages everything as before, and so does a newer app with an older daemon. "Stage all" in the review and `kaji checkout stage --all` do not ask: they commit nothing, and what they staged is on the screen before the commit.

What was left out stays untracked, so the next commit of every change asks again until the file is ignored or committed.

## Verification required

`secretfile_test.go`, `TestStagingAsksAboutSecrets` and `TestStagingChosenFilesAsksAboutSecrets` in `packages/daemon/repo/git`, `TestMatchesCredentialPathParity` in `packages/daemon/agents/session/autoreview`, `TestCheckoutCommitAsksAboutSecrets` in `apps/cli`, `TestCommitAsksAboutSecrets` in `apps/internal/ui/phone/sheets` and the scenario `ShipPrimaryAction`.
