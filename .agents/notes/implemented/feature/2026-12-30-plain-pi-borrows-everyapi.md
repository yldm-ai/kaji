# Agent Note: Pi without an account of its own borrows EveryAPI

Status: implemented

## Problem

The provider `pi` was unavailable on every node of the fleet. Nobody signs in to Pi there, and what a node has is an EveryAPI token. Before [it was shown as signed out](../bug-fix/2026-12-29-an-agent-without-an-account-is-not-ready.md), its sessions failed after three seconds with `No API key found for the selected model`. That note left plain Pi to the user's own accounts and pointed to [`everyapi-pi`](2026-12-27-pi-runs-through-everyapi.md); this one takes that point back.

## Decision

- **Pi without an account runs as `everyapi use pi --`** when the `everyapi` CLI is there and signed in (`borrow_everyapi.go`). It is then ready, starts in full access as [the other launches through EveryAPI](../bug-fix/2026-12-27-everyapi-sessions-do-not-ask.md) do, and offers the models of the key. Kaji neither reads nor writes the key for it.
- **An account of the user's goes first**: a sign-in, or a key in the environment. So does a `command` or `binary_path` in `config.yaml`, since EveryAPI would start another program.
- **The default model is `smart-everyapi`, the router of the gateway, where the key offers it.** Without a choice EveryAPI starts Pi with the first model of its list. On 2026-12-30 that was `gemini-3.8-flash`, which answered 429 each time while others worked.
- **The daemon asks Pi about its account before its first turn**, if it has not done so yet. A session made before that has the mode `default`, in which Pi itself asks for nothing.
- **Hosts get Pi before the other [agents in the background](../bug-fix/2026-12-30-a-connected-host-gets-every-agent.md)**, because it is the smallest and a restart of the daemon ends what is not done. The computer that issues the credentials is in no list of hosts, so nothing was installed there. It gets Pi, under the same `node_credentials.install_agents`.

## Alternatives considered

- **Hide `pi` where only `everyapi-pi` works**: one provider for one way. Sessions, bots and schedules that name `pi` would still fail on nodes.
- **Always run `pi` through EveryAPI**: needs no question about the account. It would move people who signed in to Pi to another account that pays.
- **Write the token into Pi's `auth.json`**: Pi then works in a terminal too. The secret would lie in a second file, which nothing renews or deletes.
- **Run a refused turn again through EveryAPI**: costs nothing where Pi has an account. The worker process of a session takes a turn only once.
- **Install all agents on the issuing computer too**: the same list for all. It is somebody's own computer, and Pi alone is 60 MB instead of more than a gigabyte.

## Consequences

- The first turn of Pi after a start of the daemon waits a few seconds for that question.
- When the user signs in to Pi, the daemon notices within ten minutes, or at once on a refresh. A session with a model chosen from EveryAPI's list then needs another one.
- When Pi's own account ends, one turn fails before the next goes through EveryAPI.
- What a node may spend is up to its token, which has no limit unless one was configured.

## Verification

- `borrow_everyapi_test.go` covers the borrowed launch, the default model, the first turn, an account that comes and one that ends, and when nothing is borrowed. `TestTheIssuerGetsPi` covers the installation.
- By hand on 2026-12-30 on a cloud node at Google Cloud, with Pi 1.12.0 and EveryAPI CLI 3.48.2: a daemon of this change with an empty home answered a first and a second message with `pi`.
- Not run: macOS, and a host outside a cloud.
