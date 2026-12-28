# Agent Note: Known model services

Status: implemented

## Problem

Kaji's own agent works with any service that speaks the OpenAI or Anthropic protocol, but it asked for the address and the kind of API of each. People had to look both up in the documentation of the service, and the page where a key is made too.

## Decision

- `protocol.ModelServices` holds 26 services with their address, API and page of keys. The app offers them above the fields for the API and the address, which stay: a choice fills them, and an address typed by hand shows its service.
- "Other" is any other address. A service that needs a key cannot be saved without one, the programs on the user's own computer can.
- Services with separate addresses for mainland China are in the list twice, since a key of one side does not work on the other.
- `kaji provider configure kaji --service <name>` does the same.
- Nothing is chosen for the user, and nothing is sent anywhere before a service is saved.

## Alternatives considered

- **A list that is loaded from the net** (models.dev): one more place to ask, and it has no pages of keys. Addresses change rarely.
- **A form of its own for each service**: they differ in nothing but the address.

## Consequences

- A service that moves needs a new version of Kaji; until then its address can be typed.
- Azure is not in the list, since its address holds the name of the user's resource and a choice could not fill it. Typed by hand, `https://<resource>.openai.azure.com/openai/v1` is an address like any other: this form takes the key as the other services do and needs no version, and a model goes by the name of its deployment. The older form, with the deployment in the path and `api-version` behind it, does not work, because the agent's library puts `/chat/completions` at the end of an address. This follows Microsoft's documentation; no Azure account was used.

## Verification

`TestModelServices`, the CLI's test of the provider set-up and `TestKajiAgentSetup`. Each address was asked for its list of models without a key on 2026-12-28 and answered, most with 401.
