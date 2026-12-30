# Agent Note: EveryAPI starts the codex that is Codex, and a failure keeps its reason

Status: implemented

## Problem

On one host every session of `everyapi-codex` failed within a second with `prepare codex: read bundled Codex model metadata ...: exit status 1`. `/usr/local/bin/codex` there is an unrelated script that wants an `OPENAI_API_KEY`, and the real Codex CLI is in `~/.local/bin`, which [the daemon appends to its PATH](2026-12-26-the-daemon-completes-its-path.md). The [shim](../../../../packages/daemon/agents/providers/everyapi.go) took the first program of that name. EveryAPI drops what the program prints, so the error named neither the program nor the cause, and the provider was shown as ready.

Whoever manages the work did not always learn the reason either: `session.state` with `failed` had none, `session.failed` had none when the control center found the failure out after a lost link, a host that is offline lost it in the digest, and the summary of the digest only counted failures.

## Decision

- **When PATH has several programs called `codex`, the shim starts the first whose `--version` begins with `codex-cli`.** If none does, it starts the first, as before. With one program nothing is asked. The check for updates looks at the same program.
- **An error with `prepare codex:` gets the path of the program and the first line of what it says**, in the turn and in `kaji provider diagnostic`.
- **`ControlSession` and the `session.state` event carry `error`** in the states `failed` and `waiting_reset`, redacted and bounded like other errors in events. The control center keeps it, so `session.failed` and the reports on an offline host have it too.
- **The summary of a digest names the last three failed sessions with their reasons.** The records of the task ledger in it stay without failure texts, as [decided](../architecture/2026-12-26-task-ledger.md); `digest.sessions` has them.

## Alternatives considered

- **Put `~/.local/bin` first on PATH**: fixes this host. It would replace programs that were found before, which the daemon's PATH deliberately never does.
- **Only tell the user to remove the other program**: no code. The script may be wanted, and the error did not even name it.
- **Ask each program for `debug models --bundled`**: that is what EveryAPI needs. It prints all models and fails for older versions of the real CLI, whose own message is then the useful one.
- **Show the provider as unavailable when no program is Codex**: says it before a session starts. A snapshot must not wait for a program, and a wrapper that prints another version would be refused although it works.

## Consequences

- With several programs called `codex`, each start asks for one or more versions, about 0.1 seconds each and at most 5.
- The provider `codex`, without EveryAPI, still takes the first program on PATH; its binary path in the settings chooses another.
- A host with an older daemon sends no `error` with its state. Its `session.failed` events have the reason as before.

## Verification

`everyapi_test.go` runs a turn with the other program alone and with Codex behind it. `control_center_test.go`, `event_hooks_test.go` and `control_digest_test.go` check the reasons.
