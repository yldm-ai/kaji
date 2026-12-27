# Agent Note: A model service gets its own headers

Status: implemented

## Problem

A model service behind a gateway or a company proxy often wants more than a key: a team, a project or a token of the gateway in a header of its own. Kaji's own agent could send a key and nothing else, so such a service could not be used.

## Decision

- **The headers are text, one `Name: value` a line**, in the environment variable `KAJI_AGENT_HEADERS` of the provider. Their values may be credentials, so they are kept, protected and hidden from clients in the same way as the key, and the commands the agent runs do not get them.
- **They go with every request to the service**: the list of models, each turn, and the requests to Ollama's own address. A header named like the one that carries the key replaces it.
- **Clients see the names only.** The form shows a saved value as `••••••`; a line that still says so keeps the saved value, a line that is gone removes the header. `HeaderNames` in the config carries the names.
- **Key and headers belong to the service they were entered for.** The daemon itself now drops both when the address changes to another service, so an older app, which does not know the headers, does not hand them on either.
- `kaji provider configure <provider> --headers` reads the lines from stdin, like the key, so that they do not end up in the history of the shell.

## Alternatives considered

- **A field of its own in the config** instead of an environment variable: it would need its own protection in the file, in the answers to clients and in what is synchronized, all of which the environment has.
- **`${NAME}` for stored secrets, as MCP servers have it**: a second way to write one value, where the whole field is a secret already.

## Consequences

- The app and the command line offer the headers only where the daemon knows them (`ModelHeaders`); an older one would take the variable for the whole environment.
- The errors about a line that is no header do not repeat it.

## Verification required

`TestKajiAgentSendsItsHeaders`, `TestKajiAgentKeyKeepsTheOtherVariables`, `TestAnotherServiceGetsNoSecrets`, `TestCLIProviderConfigureAndVerify`, and `TestKajiAgentSetup` for the form.
