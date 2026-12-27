# Agent Note: Home sets up an agent

Status: implemented

## Problem

A user who skipped the first-run wizard, or whose computer has no coding agent, saw a Home with a project and a message box that could not do anything. The agent picker said that no agent is available and led nowhere. The built-in agent, which needs nothing but the key of a model service, was somewhere in a list of agents to install, and its key could only be entered two pages deeper.

## Decision

- Home says "No agents available" under the message box when no agent of the active computer is ready and this client may change that (`AppState.NoAgentReady`), with one button that opens the wizard's step for agents alone. The demo agent does not count.
- That step lists the agents that are ready first, then the built-in agent, then those to install (`AppState.AgentsToSetUp`).
- The built-in agent's form for its model service, which Settings uses too, shows in the wizard's page of that agent while it has no service.

## Alternatives considered

- A card of its own on Home with a field for the key, as Alma has: a second place that sets up agents, which has to know every kind of service.
- Guessing the service from the key: keys of many services look alike, and a wrong guess sends the key to another company.

## Consequences

- A wizard of one step leaves the client's onboarding and release notes as they were, as the one for a new host's company did (`OnboardingOneStep`). Back shows inside an agent's page although there is no step before it.

## Verification

- `TestAgentsToSetUp`, and the scenario `TestKajiHomeSetsUpAnAgent` with a model service on the test computer.
- `TestKajiFirstRunAgent` and `TestKajiFirstRunOnboarding` for the whole wizard.
