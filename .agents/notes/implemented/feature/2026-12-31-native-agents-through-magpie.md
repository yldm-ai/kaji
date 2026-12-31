# Agent Note: Native agents connect directly to Magpie

Status: implemented

## Problem

Magpie serves Claude and Codex models on a local gateway, but selecting it in Kaji required hand-written provider profiles.

## Decision

The bundled magpie-claude and magpie-codex profiles reuse the native Claude Code and Codex adapters. They default to the gateway at http://127.0.0.1:3425 with the key magpie and the model IDs claude/claude-opus-5-6 and codex/gpt-6.2-sol. Claude uses the gateway root through ANTHROPIC_BASE_URL and bearer authentication through ANTHROPIC_AUTH_TOKEN. Codex uses OPENAI_BASE_URL with /v1 and OPENAI_API_KEY; the existing adapter selects the Responses protocol and disables OpenAI account authentication for this key.

Profile environment overrides win over these defaults. Models, labels, commands, binary paths and disablement retain the existing profile semantics. An explicit extends replaces the bundled profile, as it does for EveryAPI. Profiles share native conversation stores without listing conversations twice. Permission modes remain those of the native adapters.

## Related decisions

The existing [separate accounts](2026-12-26-several-accounts-of-one-agent.md) decision partially overlaps: Magpie uses profiles but needs no separate account directory. The [Claude model picker](2026-12-26-claude-model-picker-setting.md) decision also partially overlaps: these profiles explicitly list gateway model IDs rather than changing native catalog discovery. Neither decision is superseded. The EveryAPI launcher and permission decisions concern a different launch path and remain unchanged.

## Alternatives considered

Using the EveryAPI launcher would reuse its routing behavior but introduce a CLI and account dependency that Magpie does not need. Using Kaji's built-in agent would support an OpenAI chat-only gateway, but would replace the requested native agent workflows. Magpie supports both native APIs, so direct profiles preserve those workflows without an API translation layer.

## Consequences

The profiles are available in all existing provider selectors without client-specific UI. The daemon must have the corresponding native CLI installed. Loopback addresses refer to its host; another host needs an explicit reachable gateway address. A profile whose gateway is on the computer of the daemon is ready only while something answers there. Every computer has the profiles, and most have no Magpie: a computer with Claude Code installed but not signed in counted as having an agent, so it never offered to sign in, and new sessions started with `magpie-claude` and failed. A gateway elsewhere was set by somebody and is not asked, as it can be behind a proxy; there readiness describes the installed CLI, and the native agents report gateway failures during a turn.

## Verification

TestMagpieProfiles checks registration, model defaults, identity, credentials and conversation ownership. TestMagpieOverrides checks explicit configuration and Codex Responses routing. TestMagpieIsReadyOnlyWhileItsGatewayRuns checks both profiles with and without a local gateway. TestMagpieTurns launches fake native CLIs to check child environment, model forwarding, permissions and persistence identity. Live inference is not exercised here: the gateway is on a different computer, where its owner verified the model listing and native API routes.
