# Agent Note: An arena checks its entries and remembers whose work was kept

Status: implemented

## Problem

An arena gives several agents the same prompt and leaves the comparison to the reader: branches and line counts next to each other. The first question, whether the result works at all, took opening each worktree and running the tests by hand. And what the comparison taught was gone with the next one, though choosing whom to enter is the decision an arena could inform best.

## Decision

- **An entry needs a provider before any branch is created.** The launcher takes the ready agents from the current host and keeps a model choice per lane. A catalog refresh cannot replace a choice or a recovered request. A demo session or an explicit demo preference can offer the demo agent. A missing provider cannot start it. The daemon checks every lane first, so a bad second lane leaves no first worktree behind.

- **An arena can have a check**, a command such as the project's tests. It runs in each entry's folder when its session finishes a turn, and the entry shows whether it passed and the end of what a failed one printed. It can be run again, from the entry or with `kaji arena check`.
- **A check command belongs to its base workspace.** The launcher starts from that project's last check and remembers edits, including a deliberate blank, separately for each base until the host changes or the window closes. A reply to a launch cannot dismiss a changed command. Only a workspace offered by the picker can be launched. Removing a selected workspace leaves the draft waiting for a new selection.
- **A new turn outdates the check.** A run that is going is ended and its outcome is cleared, so a green mark never belongs to older work. A run that the end of the daemon cut short starts over.
- **The check informs and does not decide.** An entry that fails can be kept, since the test may be what is wrong.
- **A check without a verdict is not a failed one.** One that ran out of time or could not start says nothing certain about the work. `ArenaCheck.Unfinished` says which of the two it was, the entry shows it, and the standings leave it out. The status stays `failed` beside it, because an app that does not know the field would show neither the outcome nor the output nor a way to run it again for a status of its own. A command that is missing (exit code 127) or that a signal ended still failed: the work may be the reason, and the output names it.
- **Two checks at a time**, because entries finish close together and a test run may use the whole computer. Each has 15 minutes.
- **A check needs the permission of a terminal** (`workspace.write`), on top of the one to launch an arena, because it runs a command on the computer.
- **Adopting an entry again keeps the outcomes noted before**, since the entries archived by the first time have lost theirs.
- **Adopting an entry records who took part and whose work was kept**, with the outcome of the checks, but no prompt. `kaji arena standings` counts the last 500 arenas per agent and model, for one project if wanted, and the launcher shows it next to each entry. An arena of one says nothing and does not count.

## Alternatives considered

- **Sharing one command across bases** makes trying the same checks on two branches convenient. The list also includes unrelated projects where running the first command could change the wrong files.
- **Ranking by a model that reads the changes**: it costs a request for each entry and is an opinion, while a check is a fact the reader chose.
- **Adopting the first entry that passes**: a passing test says that the work is not broken, not that it is the better one.
- **Points or levels per agent**: with few arenas they look exact and are not. "Kept 4 of 7" says how much it rests on.

## Consequences

- An older daemon would drop the check without a word, so the app does not offer it there and the command refuses.
- Only arenas that are decided by adopting an entry count. One that is archived without a choice does not.

## Verification

`TestArenaChecksStayWithTheirBase` switches between projects, clears a command, reopens the launcher and removes a base. `TestArenaFindsBasesByBranch` picks between equal titles in the searchable selector.

`TestArenaStandings` covers the count, `arena_check_test.go` in the package `server` the runs, a turn during a run, a rerun of the launch, a check without a verdict and the record, `TestRunCheckTellsWhyThereIsNoVerdict` the ways a command ends, `TestArenaCLI` the commands and `TestKajiOrcaFeaturesVisualAcceptance` the launcher and the entries.
