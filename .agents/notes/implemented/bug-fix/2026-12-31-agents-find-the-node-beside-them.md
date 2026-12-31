# Agent Note: Agents find the node beside them, and say when there is none

Status: implemented

## Problem

Agents that npm installs start with `#!/usr/bin/env node`. A daemon that no terminal started has the PATH that [it completes itself](2026-12-26-the-daemon-completes-its-path.md), and that note leaves the folders of version managers to the binary path in the provider's settings. That did not work:

- The binary path named the agent, and `env` still looked for `node` on a PATH without that folder.
- An agent through EveryAPI did not know the binary path of the agent at all.
- The provider was shown as ready, because the script was there. Placement gave it work, and every first turn failed with `env: node: No such file or directory`.

## Decision

- **The program of an agent has its own folders at the end of its PATH** (`binaryDirs` in `packages/daemon/agents/providers/runtime_path.go`): the folder it lies in, and behind a link the `bin` folder of the npm prefix, or the `bin` folder, that the link leads to. This holds for turns, for questions about models, versions, updates and the sign-in, and for the agent behind EveryAPI's shim.
- **EveryAPI's profiles search the folder of the agent's binary path after PATH** (`LaunchOverride.PathDirs`).
- **What PATH has stays first and in its order**, as in the daemon's own PATH, so a session keeps the `node` it had.
- **A script whose interpreter is neither on its PATH nor in those folders makes the provider unavailable, with the script and the interpreter as the reason.** The first line of the file is read once per change of the file, and no program is started. A line that is not plainly a path or `env` with a name says nothing, and the provider stays ready.
- **For Codex through EveryAPI one program that can start is enough**, because the shim [passes over the others](2026-12-27-everyapi-starts-the-codex-that-is-codex.md).

## Alternatives considered

- **Search the folders of nvm, fnm, nodenv, pnpm, n and Homebrew's `node@*` when the daemon starts**: needs no setting. The daemon would choose one of several versions that the user chooses by project or shell, and follow the layout of each manager. The daemon's PATH deliberately leaves them out.
- **Run `<agent> --version` for the snapshot**: would find every reason why it does not start. The list of agents must not wait for programs, and a slow one would count as broken.
- **Put the folders first on PATH**: the `node` that belongs to the agent would always win. It would also replace the user's `node`, `npm` and other programs in what the agent runs.

## Consequences

- The binary path in the settings is enough for an agent below nvm or fnm.
- A shell script that calls `node` further down is still ready and fails at its first turn.
- A plugin can set a PATH for the launch of one session. The snapshot does not know it, so an agent whose interpreter only that PATH has is unavailable. `env.PATH` of the provider counts.
- Agents that EveryAPI starts without a shim, such as Claude Code, get the folder of their binary path but not those behind a link on PATH.

## Verification

`runtime_path_test.go` starts Codex and Codex through EveryAPI without `node`, with it on PATH, beside the binary path, and in the npm prefix behind a link. It also has first lines that say nothing, an agent with a PATH of its own, and programs that are no scripts, which stay ready.
