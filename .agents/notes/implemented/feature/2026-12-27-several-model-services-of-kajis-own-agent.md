# Agent Note: Several model services of Kaji's own agent

Status: implemented

## Problem

Kaji's own agent talks to one model service: an address, a key and a protocol. Somebody with a local server and a paid one had to change the settings back and forth, or write a profile with `extends: kaji` into `config.yaml`, which the daemon has read all along but neither the app nor the command line could make.

## Decision

- **Another service is another provider**, `kaji-<name>`, made the way a further account of Claude Code or Codex is made, with the same request. It takes nothing over from the first one, so no key reaches a service it was not entered for.
- **In the app** the settings of Kaji's agent offer "Add another model service" with a name; they then show the new one's empty form.
- **On the command line** `kaji provider add <provider> <name>` adds a service, and also a further account of Claude Code or Codex, which only the app could do. `kaji provider configure` sets it up.
- **Each form belongs to its provider.** The form for the first service would otherwise have stayed for the second one and changed the first.

## Alternatives considered

- **A list of services inside the one agent, with the model naming its service**: every place that picks an agent and a model would have to learn a third part, while profiles already work in all of them.
- **Presets for known services**: addresses change, and the address is all a preset would save.

## Consequences

- A service shows in the lists of agents, where it can be ordered, hidden and removed like any other.
- An older daemon refuses the request with its message for agents that have one account only.

## Verification

`TestAddProviderAccount` covers the daemon, `TestCLIAddsAnotherModelService` the command line with a check that the first service stays as it is, `TestAgentAccount` the app.
