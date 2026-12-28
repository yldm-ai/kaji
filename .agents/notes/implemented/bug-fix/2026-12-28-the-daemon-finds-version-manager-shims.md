# Agent Note: The daemon finds the shims of version managers

Status: implemented

## Problem

On a computer whose only `node` came from mise, every Codex session failed at once with `exit status 127 … env: node: No such file or directory`. The daemon had found `codex` in `~/.npm-global/bin`, which it adds to its PATH since [the daemon completes its path](2026-12-26-the-daemon-completes-its-path.md). That file is a script that `env` runs with `node`, and the folder with `node` was not on the PATH.

## Decision

- **`toolpath.Augment` also appends `~/.local/share/mise/shims` and `~/.asdf/shims`**. Both version managers put one small program for each installed tool there, which starts the version that the working directory or the user's settings select.
- **They come last**, so a program that is found anywhere else is not replaced.

## Alternatives considered

- **Naming the folder of one installed version**: it changes with every update, and there would have to be a choice between several versions.
- **Reading the login shell's environment**: the reasons against it in the earlier note have not changed.
- **Running `codex` with a `node` of our own choice**: other providers from npm have the same line in their script.

## Consequences

- A provider that is installed with mise or asdf alone is found too.
- A shim exists as soon as any version of a tool is installed. When neither the directory nor the user's settings select one, the shim fails and says so.
- nvm and fnm have no shims, only folders by version. For them, the earlier note's way holds: the binary path in the provider's settings, or installing the service from a terminal.

## Verification

- `TestAProgramFindsItsInterpreterInTheShims` runs a script like that of Codex with the short PATH of a service. It fails without the change.
- On the computer that had the error, `codex --version` works once the shims are on the PATH.
