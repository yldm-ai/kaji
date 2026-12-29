# Agent Note: A goal is done when its check passes

Status: implemented

## Problem

A session ends its goal with a verdict of its own. Kaji only asked that the turn used a tool, so an agent that read one file could report a goal as complete, and the user found out hours later that the tests fail.

## Decision

- **A goal can have a check**, a command such as the project's tests. When a goal turn reports completion, the daemon runs it in the session's folder, and only the exit code 0 completes the goal. A goal without one works as before.
- **The check is the last part of the goal turn.** The session stays at work meanwhile, so everything that already knows a turn knows the check: messages wait in the queue, Stop ends it and pauses the goal, an update of the daemon waits for it, and nobody is told that the session is finished. The stall watch and the time limit of a turn leave out the time of the check, which the agent does not use.
- **A failed check goes back to the agent** with its exit code and the end of its output in the next goal turn. **After three in a row the goal is blocked** and waits for a person, because the check may be what is wrong. A message from the user or a resume starts the count over.
- **A check without a verdict is for a person at once**: it ran out of time, could not start, or its command cannot be found or run (exit codes 126 and 127). An agent that is asked to repair that changes the wrong thing.
- **It has 10 minutes**, less than the 15 of an arena's check, because the messages of the user wait for it.
- **An agent that goes on by itself outdates the check**, for example when a command it left in the background ends. The check is ended without a verdict and the goal goes on after that turn. A change of the objective or of the check does the same.
- **The session reads as running tests while the check runs**, or as what else its command does, so no client needs a state of its own for it. The goal's card shows the command, how often it failed and the end of its output, and the divider of a reached goal says that the check passed.
- **No agent replaces, resumes or clears a goal with a check** with `set_session_goal`. It may pause it, which ends no obligation.
- **Setting or changing a check needs the permission of a terminal** (`workspace.write`). A client that may only send prompts can still set a goal without one.

## Alternatives considered

- **Run the check after the turn, as an arena does**: the session reads as idle, so a queued message starts at once and changes the files under the check, and the user is told that the work is done before it is judged.
- **Ask the agent to run the check and read its output**: that is what the verdict already rests on, and it is the word of the one who is judged.
- **Go on without a limit after failures**: each round costs tokens, and an agent that cannot pass begins to change the test.
- **Let the agent set the check**: it would choose what it passes. The user names it.

## Consequences

- An agent with a shell can still call `kaji session goal`, or weaken what the check runs. The directive tells it not to, and the changes show in the diff.
- When the daemon closes during a check, the turn is left to the next daemon, which has the completion reported and checked again.
- An older daemon would drop the check without a word, so the command refuses there (`GoalChecks` in the server's features).
- The dialog of a goal offers the check only where the user may run commands on a daemon that knows it. `/goal` in the composer sets a goal without one.

## Verification

`goal_check_test.go` in the package `session` covers a check that fails and then passes, three failures, the count that starts over, checks without a verdict, Stop, a queued message, clearing and changing the goal, a turn the agent starts by itself and a daemon that closes. The one in `server` covers the folder and the permission, `TestGoalWithACheckIsTheUsers` the tool of the agents `TestCLISessionNamesAgainstADaemon` the command and `TestKajiGoalModeChip` the dialog, the card and the divider, and `TestKajiMobileGoalCheck` the phone.
