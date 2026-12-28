# Agent Note: Kaji's own agent tells what it costs

Status: implemented

## Problem

The limits of a turn, a session, a budget and a swarm count what an agent reports as its cost. Kaji's own agent reported none: the library under it knew the price of many models and kept the cost in a file of its own. A limit therefore showed as set and never held, and nothing said so. The same was true, without a word, of every other agent that tells no cost.

## Decision

- The library's usage events carry the cost since the last one, summaries included, and say when the price of a call is not known. Kaji adds that to the session's running total, which the daemon hands to each turn, as a turn knows only what it cost itself.
- The price and the context of a model come from the first that knows them: what the user entered (`ProviderUserConf.ModelFacts`), the service's model list, the library's catalog. The list is read once an hour per process, and only when it can tell something new. OpenRouter, Vercel, Together, DeepInfra, Chutes, Groq, Mistral, vLLM and Anthropic use different words for the same things; prices for a token and for a million are told apart by their size.
- A model of an Ollama on a computer is free. Any other local address is not taken to be, since a gateway to a paid service may run there; the user can enter a price of 0.
- Not known is not zero. `CostUnknown` goes along with the usage, the session's limits, the swarm's budget and the usage history, and the interface writes "Not known" or "$1.20 or more".
- A session with a cost limit whose cost is not known gets one warning in the conversation, for any agent, with a way to the price where one can be entered, on the phone as well.
- A reply tells what its own turn cost. It showed the running total of the session before.

## Alternatives considered

- **Stop a session whose cost is not known**: a limit set for all sessions would then block every agent that reports no cost.
- **Keep price and context in the list of models added by hand**: such an entry makes a model stay listed after its service dropped it, and removing it would forget the price.
- **A price list of our own**: it ages with every release, and the services know theirs.

## Consequences

Prices are estimates: discounts, batch prices and more than one step for long prompts are not in them. A model call that is broken off reports no usage and is missing from the cost. A service that sends no token counts leaves the cost not known even with a price. The usage history keeps whether the cost of a turn is known, and does not show it yet.

## Verification required

`TestOwnAgentKeepsToTheCostLimit`, `TestOwnAgentsTurnsAddUp`, `TestCostLimitsSkipProviderWithoutCost`, `TestKajiReadsWhatServicesTellOfAModel`, `TestKajiKnowsAModelFromTheBestSource`, `TestCLIAddsAnotherModelService`, `TestKajiAgentSetup`.
