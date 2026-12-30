# Agent Note: A bot keeps its conversation after a provider fallback

Status: implemented

## Problem

A bot answers from a session that it uses again for the next message, as long as the session still has the provider, model and mode of the bot. The [automatic provider fallback](../feature/2026-12-28-provider-rate-limit-fallback.md) moves a session to another provider when its own reaches a limit or cannot be reached. The session then no longer matched its bot. The next message started a new session on the provider that was still limited, without the conversation so far, and had to fail there before it was answered. This happened with every message, in the chat with one bot, in groups and in chat services.

## Decision

`usesModelOf` in `packages/daemon/automation/bots/service.go` decides whether a session still runs as its bot is set. It accepts the provider and model of the session, and also those it had before a fallback, which the fallback keeps in the labels `kaji.provider_fallback_from` and `kaji.provider_fallback_from_model`. The conversation therefore goes on where it is, on the provider that took over, as it does in every other session.

## Alternatives considered

- **Move the session back to the bot's provider for each message**: it returns to the bot's provider as soon as that works again, but until then every message waits for a provider that is known to fail, and the history is handed over twice.
- **Change the provider of the bot when its session falls back**: a passing limit would change a setting of the owner, for all its other sessions as well.
- **Ignore the provider when a session is looked up**: an owner who gives the bot another provider or model would go on with the old one.

## Consequences

- A bot stays on the provider that took over until its owner switches the session back or begins a new chat.
- The labels are written only when the provider changes. When a backup model of the same provider takes over, the next message still starts a new session.

## Verification

`packages/daemon/automation/bots/provider_fallback_test.go` runs a limited provider and its backup on a real session manager, in a chat and in a group.
