# Agent Note: Low-risk requests do not wait, and the others are pushed whole

Status: implemented

## Problem

A manager agent behind the control center had to look into sessions to find out what they waited for. `session.permission_requested` arrived within a second, but said no more than `mcp__kaji__pull_request_create: mcp__kaji__pull_request_create`, or the first words of a command, and not how to answer. Most of the requests did not deserve an answer: of 140 on the hosts of one fleet, the greater part were `git fetch`, `git status`, `gh pr view`, searches, and Kaji's own tools that list or report. A severe shortage of memory or CPU was sent only after five minutes, and a session that had come to a stop after 15 to 20 seconds.

## Decision

- **Low-risk requests are approved by the host before anybody is asked** (`Manager.approvesLowRisk`): reading files that are no credentials (including ACP `kind: "read"` calls normalized to `Read` with their file path, and capitalized `Path`/`TargetFile` inputs), commands that only look (including `git -C` for read-only/fetch subcommands and safe `ps` flags that do not dump environment variables), `git fetch` and `git ls-remote` from a configured remote, the reading subcommands of `gh`, the project's own tests and linters (respecting both `cwd` and capitalized `Cwd` inputs), and the tools of Kaji's own server that only read.
- **Destructive requests are never auto-approved and are escalated explicitly** (`autoreview.Destructive`). Commands or file operations that cross a consent boundary (credentials, protected system paths, privilege escalation) or destroy data/history (`rm -rf`/`-f`, `find -delete`, `git push --force`, `git reset --hard`, `git clean -f`, `git branch -D`, recursive `chmod`/`chown`, disk/power commands, `curl|sh`, destructive `gh`/`kubectl`/`terraform`/`docker`/SQL calls) set `destructive: true` on `ControlNeed`, attach a fixed host policy reason on `ControlRequest.Reason`, and are described as escalated destructive permissions. If a control center webhook omits both `session.permission_requested` and `session.question`, destructive requests still escalate immediately via `session.stuck` (`reason: "destructive_approval"`).
- **Approval and escalation events jump ahead of routine webhook backlogs.** `HookEvent.Urgent()` covers `session.permission_requested`, `session.question`, and `session.stuck`: they are never folded into `events.backlog` (`Stale()` is false), jump ahead of waiting routine events once a queue is backed up (while preserving causal FIFO order for normal microsecond bursts such as `session.state` before `session.question`), and evict waiting routine events instead of being dropped when the queue is full. Sequence numbers are assigned on send in `Sender.next()` so delivery-order sequence numbers stay strictly monotonic for the receiver.
- **Only for sessions that were given their work** (`SessionDispatched`), as with [routine asks](2026-12-27-routine-asks-are-answered-by-policy.md). Whoever starts a session in the app sits in front of it and has chosen to be asked.
- **`auto_approve` in `config.yaml` is on unless it is `off`**, on each host. No client can change it, since it loosens a protection.
- **It is a list of what may run, judged by the shell parser of the auto mode.** A script passes only when every command in it does. Expansions, redirections into files, environment assignments, unknown programs and unknown options wait for an answer.
- **Reaching out counts as reading only towards a known place.** `git fetch` takes the name of a remote and no address, `gh` takes repositories on github.com only, since another host could be sent a token. `WebFetch` waits: a URL can carry data away.
- **Tests run only in the folder of the session and not in the plan mode**, because they run code.
- **Everything else is pushed at once with all of it.** `needs[].request` has the tool, the command, the input and the folder, or the form with its options, or the plan. `needs[].commands` has the command lines that answer it from the computer whose webhook sent the event, with `--on` for another host.
- **Texts are cut at 8,000 characters and input at 32 kB**, and `shortened` says so. Known secrets are masked as in every event.
- **The details are only in events**, not in the digest, the reports and the pages, which can be open to a network.
- **A severe shortage is sent at once** when `pressure_after` is not set, and once until it has been over for five minutes. A session that came to a stop is sent at once too, except in the 15 seconds after its daemon started.

## Alternatives considered

- **The control center approves**: one switch for the fleet. Each request would go to the center and back, would show up as waiting meanwhile, and would wait for real while the link is down.
- **Start dispatched sessions in the auto mode**: exists, and asks a model about what the list does not know. It also lets sessions edit files and spends money on reviews, which nobody asked for.
- **A list of dangerous commands, everything else passes**: fewer requests. A danger that is not on the list would run.
- **Approve for sessions of the app too**: would change what the default mode promises to a person.
- **A second webhook only for requests**: the events are delivered in order within milliseconds, so it would not be faster.

## Consequences

- Of 1,779 commands that sessions had run on one host, 427 pass. The largest part of the others uses `$(...)`, variables, globs or loops.
- `go test` runs code that the session may have changed. In the default mode it had to ask for those changes.
- A user's own rule in Claude Code that asks before such a command does not stop it in dispatched sessions, because Kaji cannot tell why the agent asks. `auto_approve: off` does.
- A webhook that somebody else can read now shows whole commands. It has to be as trusted as the sessions are.
- Hosts need this version. For requests of older ones the event has the commands and no `request`.
- A computer that is often busy to the limit sends more `host.pressure`; `pressure_after: 5m` brings the old delay back.

## Verification

`TestLowRisk` and `TestDestructive` cover what passes, ACP `Path`/`Cwd` handling, and destructive classification. `TestSenderPrioritizesUrgentEventsOverBacklog` and `TestSenderEvictsRoutineForUrgentWhenFull` cover urgent queue ordering and receiver monotonic sequences. `TestPermissionRequestsArePushedWhole`, `TestQuestionsArePushedWhole`, and `TestDestructivePermissionsEscalateUnder5s` run a center and a host over a real link: low-risk requests auto-approve under five seconds without waiting, destructive requests never auto-approve and escalate under five seconds with `destructive: true`, reason, and commands (including `session.stuck` fallback when permission/question events are omitted), and a session of a person asks as before. `TestControlCenterSendsSeverePressureAtOnce` and `TestControlCenterReportsStoppedSessions` cover the delays.
