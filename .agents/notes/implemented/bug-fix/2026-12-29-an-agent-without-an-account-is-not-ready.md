# Agent Note: An agent without an account is not ready

Status: implemented

## Problem

A daemon called Claude Code and Codex ready as soon as their program was installed. On a computer where nobody had signed in to them, they were offered like the working ones. A bot made there took Claude Code, the first in the list, and answered every message with "not logged in", while Claude Code through EveryAPI worked on the same computer. Placement, the models for titles and summaries, and the fallback after a limit trust the same word. The app's own check of the sign-in covers only agents on the computer it runs on.

## Decision

- When the daemon reads an agent's models, which it does in the background every ten minutes and on a refresh, it also asks the agent about its account with `providers.SignedOut`, which the choice of a backup model uses too: `claude auth status`, and `account/read` of `codex app-server`. Neither sends anything to a model.
- Pi is asked with `get_available_models` of its RPC mode, which lists only models it has a sign-in or a key for: none means signed out. Without this, Pi 1.12.0 was ready with a placeholder model, and the first turn failed with `No API key found for the selected model`. Those words are a refused sign-in too, so the turn offers the way to sign in. Signing Pi in through EveryAPI by itself is not done: that is the provider `everyapi-pi`, and plain Pi uses the user's own accounts. OMP is not asked, as its answer without an account was not seen.
- An agent that certainly has no account is unavailable, with `signedOut` in its entry and an error that names the command to sign in. It is asked again after a minute, as the user is about to sign in, and at once when the app refreshes it after a sign-in.
- Everything unclear leaves the agent ready: a command of its own, Claude Code before 2.1.41 (which takes the words for a prompt), a timeout, another answer. `claude auth status` itself counts API keys, tokens, key helpers and the clouds. Codex says whether its model provider wants an account at all; with an OpenAI key or address in the environment, or a model provider in the options, it is not asked.
- The pages that set up an agent offer the sign-in instead of the installation when `signedOut` is set.
- Sessions that exist go on as before: a message to one is sent whatever the entry says.

## Alternatives considered

- **`codex login status`**: says "Not logged in" with a model provider of the user's own, where Codex works.
- **Looking for the files of the credentials**: misses the keychain and every other way to sign in.
- **A field alone, with the agent still ready**: each place that chooses an agent, also in older apps on the phone, would have to learn about it.

## Consequences

Until the first answer, shortly after a daemon starts, an agent without an account still counts as ready. The daemon starts two or three short processes more every ten minutes. Pi is asked outside any project, so one whose only models come from an extension of a project counts as signed out.

## Verification

- `TestAnAgentWithoutAnAccountIsNotReady` and `TestSignedOut` in the daemon's providers.
- The scenario `TestKajiSignInCheck` signs in through the app, after which the daemon calls the agent ready.
- The answers of Claude Code 2.1.358, Codex 0.180.0 and Pi 1.12.0 were read on a Linux host without an account.
