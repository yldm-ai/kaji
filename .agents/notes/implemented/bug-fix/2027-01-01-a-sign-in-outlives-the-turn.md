# Agent Note: A sign-in outlives the turn that started it

Status: implemented

## Problem

An agent started `gh auth login` and other device sign-ins in the background, showed their codes and ended its turn. The session then asked for input or counted as done although its task was not finished, the sign-in was killed with the turn, and the configuration folder it wrote to was in `/tmp`. So each approval came too late for its command and the user was asked for the next one. No webhook told of the wait, so the user had to ask the session.

There were four causes:

- `SessionHookState` looked at background work only when the session also had a need, and a code at the end of a reply is not a question, so nothing noted it.
- `CodexProvider` runs an app-server for each turn and killed it at the end, with the commands in it. The commands of ACP agents run in Kaji, which closed them too. Claude Code keeps its process, but another model, mode or environment replaces it, and nobody told the agent what ended.
- Agents had no lasting folder for the programs they run.
- `event_webhook` had no `session.question`. Only the control center sent it, and no event had the code.

## Decision

- **A session beside a running command is `waiting`, never `done`.** An open permission or question is still `needs_input`, and heartbeats do not count as commands.
- **A need has a `code`** (`SessionNeed.Code`), reported or read from its text by `protocol.ApprovalCode`. With a code and a running command the session is `waiting` even if it reports `blocked`, because it goes on by itself once somebody confirms. With a code and no command it is `blocked`.
- **A code is over with its command.** When the last running command of a session at rest ends, its codes are dropped, whether they were confirmed or ran out. An agent that goes on by itself within half a second, as Claude Code does, needs nothing. It may begin before the end of its command is heard, so within a turn the codes from before that turn are dropped too. What the reply of a turn asks for is read from that turn alone, as otherwise the code of the turn before, which no message separates from it, came back at its end. For the others the session then needs a message (`SessionProgress.SignInOver`), which is told at once and without a code. Before, the live check of this change found that an approved sign-in left the session `blocked` and sent the used code again, with Claude Code for good.
- **A reply that ends with a sign-in address and a code is a need** (`protocol.PendingApproval`), in every session, not only in dispatched ones.
- **A turn that ends by itself leaves its commands running** (`providers/left_running.go`). ACP agents hand over their terminals, and Codex keeps the app-server of that turn until its last command ends. They are background work of the session: they are listed, can be stopped between turns, and end with the session. A turn that somebody stops takes its own commands along, but not a sign-in of an earlier turn unless both run in it.
- **The next Codex turn runs in the app-server that stayed** (`providers/codex_app.go`), because Codex lets one process write to a thread and refuses another with "already has an active writer". A turn names its model and effort itself. Another mode, environment, system prompt or other setting of the thread replaces the process, and so does a rewind.
- **What cannot survive is checkpointed.** When a process is replaced or a restart ends it, its commands go to `SessionSnapshot.EndedWork`, or for Claude to the provider, and the next prompt names them once. A prompt that begins with `/` is passed on unchanged and the one after it is told.
- **`KAJI_STATE_DIR` is a folder of the workspace** below `workspace-state` in the daemon's home, mode 0700. All sessions of the workspace have it, the system prompt says what it is for, and it goes with the last of them, archived ones included.
- **`session.question` goes to `event_webhook` at once**, with the session, every question and the code. `session.stuck` reminds of a code that nobody confirmed.

## Alternatives considered

- **One Codex app-server for a whole session**: commands would survive without special handling, as with Claude Code. Model, environment, sandbox and MCP servers are given when it starts, so every change would need the restart that this avoids, and an idle session would hold a process.
- **A second app-server beside the one that holds the commands**: no process would have to change hands between turns. This was built first and every test with a fake Codex passed, but the real Codex 0.180.0 refused the second turn. The fake now refuses it too.
- **Restart commands that ended**: nobody would have to notice. A sign-in that starts again has another code, which is the repeated approval of the report, and other commands may not be safe to run twice.
- **Set `HOME`, `GH_CONFIG_DIR` and the like**: agents could not forget the folder. The sign-ins that the user has on the computer would be gone for every agent, and the list of variables would never be complete.
- **Keep `needs_input` for a code**: it would be told through the state alone. There is nothing to answer in Kaji, which [a session that stopped with a need is blocked](2027-01-01-a-session-that-stopped-with-a-need-is-blocked.md) made the meaning of that state.

- **Drop the code only when the command ended with exit code 0**: a failed sign-in would keep its code, which is worthless as well, and the exit code does not reach the session from the agent's process.
- **Have Kaji send the message itself when the sign-in ends**: nobody would have to write. It starts a turn that costs money without being asked, which no other ended command does, so it stays a choice of its own.

## Consequences

- A code stays while another command of the session, such as a development server, goes on, as nothing says which of them waits for it.
- A session beside a development server is `waiting` until that ends. It is still put away after the time that [over sessions are reclaimed](../feature/2026-12-29-over-sessions-are-reclaimed.md) gives it, as `SessionOver` leaves commands out.
- A command that never ends holds its Codex app-server until it is stopped or the session is closed.
- Codex starts no turn of its own when a left command ends. The next turn is told how it ended. That note is in the memory of the provider and is lost when its worker ends before that turn.
- Nothing forces a program to use `KAJI_STATE_DIR`. The agent is told to, and may still choose `/tmp`.
- The environment of Claude sessions changes with the update, so each replaces its process once at its next turn.

## Verification

`TestCodexSignInSurvivesTheTurn` has a sign-in that is approved two turns later, and `TestCodexSignInAndLaterTurns` a later turn that is stopped or needs another process, with `TestACPCommandSurvivesTheTurn` and `TestClaudeReplacedProcessNamesItsCommands` for the others. The Codex path also ran once with the real Codex 0.180.0 and a local stand-in for its model. `TestEndedWorkIsToldAfterARestart` has the checkpoint, `TestStateDirStaysWithTheWorkspace` the folder and `TestSessionHookStateBetweenTurns` the states. `TestEventWebhookDeliversAQuestionAtOnce` and `TestEventWebhookDeliversThePendingCode` receive the events over HTTP. `TestEventWebhookForgetsAConfirmedCode`, `TestAnEndedSignInAsksForNoCode` and `TestAnAgentThatGoesOnAfterItsSignInNeedsNothing` have the end of the sign-in, which also ran with the real Codex and Claude Code.
