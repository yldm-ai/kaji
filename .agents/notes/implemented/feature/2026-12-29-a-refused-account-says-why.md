# Agent Note: A refused account says why

Status: implemented

## Problem

A failed turn already said "Claude Code is not signed in, or its key was refused." The settings did not:

- A wrong key for Kaji's own agent showed `list models: the service answered 401 Unauthorized`, and other agents showed the text of their protocol.
- The connection test said "No response" for a refused key, for an account without credit and for a used-up limit alike.
- The terminal of a sign-in that failed closed at once, together with the only words that said why.
- An account whose folder could not be made showed the error of the system in English, and stayed among the providers.

Several agents were not recognised at all, so their failed turns had no button to sign in either: every agent over the Agent Client Protocol, Muse, EveryAPI without a sign-in, and Google's models, which answer a wrong key with status 400.

## Decision

The daemon names the reason and the app says it in the user's language.

| Agent | How a refusal is recognised |
| --- | --- |
| Claude Code, Codex | The kind they name themselves, as before |
| Cursor, Gemini CLI, OpenCode, Kimi and others over the Agent Client Protocol | Its code for a missing sign-in, together with words about one, since other programs use that code for any fault |
| Muse | The kind it names itself |
| EveryAPI | Its command line that is not signed in |
| Kaji's own agent | Status 401, or status 400 with Google's words for a wrong key |

- `ProviderSnapshotEntry.CatalogErrorCode` and `ProviderError` carry the reason of a model list that could not be read. The words of the agent stay in the message, which the diagnosis and the command line show.
- `provider.verify` answers with `sign_in`, `no_credit` or `limit` besides the reasons it had.
- The terminal of a failed sign-in stays until it is closed or the user tries again.
- An account without its folder is taken back.

## Alternatives considered

- **Showing the agent's words below ours**: they are in English and often the raw answer of a service. The diagnosis in the same dialog has them.
- **Reading the words in the app**: each client would have to know the wording of each agent.

## Consequences

- A turn that fails for one of the newly recognised reasons is no longer an unknown error: it offers the sign-in, and a backup model can take over.
- A name for an account stops at 40 characters while it is typed, which the daemon allows at most.

## Verification

`TestSignInErrors`, `TestIsRefusedError` and `TestRefusedAccountNamesItsReason` cover the wording, `TestVerifyProvider` the answer of the connection test and `TestAddProviderAccount` the account without a folder. `TestKajiAgentSetup`, `TestKajiAgentAccount` and `TestKajiSignInCheck` show the three in the settings.
