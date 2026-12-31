# Agent Note: Low-risk requests do not wait, and the others are pushed whole

Status: implemented

## Problem

A manager agent behind the control center had to look into sessions to find out what they waited for. `session.permission_requested` arrived within a second, but said no more than `mcp__kaji__pull_request_create: mcp__kaji__pull_request_create`, or the first words of a command, and not how to answer. Most of the requests did not deserve an answer: of 140 on the hosts of one fleet, the greater part were `git fetch`, `git status`, `gh pr view`, searches, and Kaji's own tools that list or report. A severe shortage of memory or CPU was sent only after five minutes, and a session that had come to a stop after 15 to 20 seconds.

## Decision

- **Low-risk requests are approved by the host before anybody is asked** (`Manager.approvesLowRisk`): reading files that are no credentials, commands that only look, in another folder with `git -C` too, `git fetch` and `git ls-remote` from a configured remote, the reading subcommands of `gh`, the project's own tests and linters, and the tools of Kaji's own server that only read.
- **Only for sessions that were given their work** (`SessionDispatched`), as with [routine asks](2026-12-27-routine-asks-are-answered-by-policy.md). Whoever starts a session in the app sits in front of it and has chosen to be asked.
- **`auto_approve` in `config.yaml` is on unless it is `off`**, on each host. No client can change it, since it loosens a protection.
- **It is a list of what may run, judged by the shell parser of the auto mode.** A script passes only when every command in it does. Expansions, redirections into files, environment assignments, unknown programs and unknown options wait for an answer.
- **What an agent wraps around a command is taken off by the adapter of that agent** (`codexScript`). Codex sends each command as `/bin/bash -lc '...'`, and the parser knows no shell among the programs that may run. Only a wrapper of exactly three literal words is taken off, with a shell from a system folder, because the agent can name a shell of its own. Whoever is asked, and the conversation, see the command without it too.
- **Reaching out counts as reading only towards a known place.** `git fetch` takes the name of a remote and no address, `gh` takes repositories on github.com only, since another host could be sent a token. `WebFetch` waits: a URL can carry data away.
- **Tests run only in the folder of the session and not in the plan mode**, because they run code.
- **Everything else is pushed at once with all of it.** `needs[].request` has the tool, the command, the input and the folder, or the form with its options, or the plan. `needs[].commands` has the command lines that answer it from the computer whose webhook sent the event, with `--on` for another host.
- **Texts are cut at 8,000 characters and input at 32 kB**, and `shortened` says so. Known secrets are masked as in every event.
- **The details are only in events.** The digest has one line for each request, see [waiting sessions get their answers](../bug-fix/2026-12-27-waiting-sessions-get-their-answers.md). The pages, which can be open to a network, leave requests out.
- **A severe shortage is sent at once** when `pressure_after` is not set, and once until it has been over for five minutes. A session that came to a stop is sent at once too, except in the 15 seconds after its daemon started.

## Alternatives considered

- **The control center approves**: one switch for the fleet. Each request would go to the center and back, would show up as waiting meanwhile, and would wait for real while the link is down.
- **Start dispatched sessions in the auto mode**: exists, and asks a model about what the list does not know. It also lets sessions edit files and spends money on reviews, which nobody asked for.
- **A list of dangerous commands, everything else passes**: fewer requests. A danger that is not on the list would run.
- **Approve for sessions of the app too**: would change what the default mode promises to a person.
- **Look into every `bash -c`**, in the shell parser: one place for all agents. Another agent that writes it chose to, and the rule that "always allow" adds for it is meant for exactly that command.
- **A second webhook only for requests**: the events are delivered in order within milliseconds, so it would not be faster.

## Consequences

- Of 1,779 commands that sessions had run on one host, 427 pass. The largest part of the others uses `$(...)`, variables, globs or loops.
- `go test` runs code that the session may have changed. In the default mode it had to ask for those changes.
- A user's own rule in Claude Code that asks before such a command does not stop it in dispatched sessions, because Kaji cannot tell why the agent asks. `auto_approve: off` does.
- A webhook that somebody else can read now shows whole commands. It has to be as trusted as the sessions are.
- Hosts need this version. For requests of older ones the event has the commands and no `request`.
- A computer that is often busy to the limit sends more `host.pressure`; `pressure_after: 5m` brings the old delay back.

## Verification

`TestCodexScript` has the wrappers of Codex that are taken off and those that stay. `TestLowRisk` has what passes and the ways around it that do not. `TestPermissionRequestsArePushedWhole` and `TestQuestionsArePushedWhole` run a center and a host over a real link: what is harmless does not wait, the rest arrives within five seconds with its input and commands, and a session of a person asks as before. `TestControlCenterSendsSeverePressureAtOnce` and `TestControlCenterReportsStoppedSessions` cover the delays.
