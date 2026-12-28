# Agent Note: Sessions through EveryAPI keep the sign-in of Antigravity

Status: implemented

## Problem

EveryAPI hands Antigravity its key in `GEMINI_API_KEY`, and Kaji asks `agy acp` to sign in with it, because agy takes its Google login otherwise. agy writes such a sign-in to `~/.gemini/antigravity-cli/cache/acp-auth-state.json`, for every later start. The user's own `agy acp`, in Kaji or in an editor, then insisted on a key it did not have and answered "Authentication required", although the Google login was still there. No session was needed for this: a look at the models of the provider signs in as well, and Kaji does that by itself.

## Decision

- **The key goes into the request to sign in, as `_meta.apiKey`.** agy uses such a key for that process only and writes nothing. Its own error text names this way next to the environment variable.
- **The launch shim adds it.** The shim already runs between EveryAPI and agy and has the key in its environment, so the daemon never sees the key. For agy it now stays as the parent and copies the input; up to the sign-in it looks at each message, after that it only copies. agy's output goes straight to the daemon.
- **Kaji does not touch agy's file, also not one that an earlier version of Kaji caused.** Neither the file nor agy's logs say which program signed in, and an editor may use a key of the user's own.

## Alternatives considered

- **Put the file back after the sign-in**: it writes to another program's file, and races with the user signing in and with other sessions.
- **No sign-in call**: with a saved Google login agy then runs on that account and not on EveryAPI's, also with `--settings '{"modelProvider":"gemini"}'`, which counts outside ACP only.
- **A folder of its own for agy (`--gemini-dir`, `--app-data-dir`)**: it would lose the user's settings, skills and tool servers, and the conversations that sessions so far go on with. `--cli_dir_name` moves only the logs and the onboarding state.

## Consequences

- One more small process lives as long as a turn through EveryAPI on Antigravity.
- Whoever was signed out by an earlier version signs in with Google once more in the program that asks for it, or deletes the file.
- A version of agy that does not know `_meta.apiKey` takes the key of its environment as before and remembers it.

## Verification

- agy 1.6.1 in a throwaway home with a made-up login, no access to the keychain and a local server in place of the gateway: started through the shim, it sends its requests to the server with the key of the environment, and the file stays absent, or as it was.
- `TestEveryAPIKeepsTheSignInOfAntigravity` runs a look at the provider and a turn against a fake agent that writes the file as agy does.
- Not tried: a real Google login in the keychain, and Windows.
