# Agent Note: Every gh command of the daemon uses the token pool

Status: implemented

## Problem

A user can give the daemon several GitHub tokens (`packages/daemon/repo/githubtokens`), and the settings say that the next one takes over when one reaches its request limit. Only the commands that go through `forgeCLI` did that. The pull request of a branch, the lists of pull requests and issues, checks, review threads, watched pull requests, merges and new pull requests started `gh` in other places, with the sign-in of the host alone. These are the requests that the daemon makes most often, so they are the ones that reach the limit. On a host without a sign-in they failed although the pool had tokens.

The pool also took the limit for that of the token it had put first, whichever the command had used. Two commands that ran at the same time with a used-up token marked the next token as used up too.

## Decision

- **`withGitHubTokens` / `withGitHubTokensFor` in `packages/daemon/repo/git/forge_registry.go` is the only place that chooses the token for `gh`.** `runForgeCLIInput` and `runGitHubCLI` call it, and nothing else in the package starts `gh` except for `gh repo clone`, which signs in as the `git` commands do. GraphQL and REST rate-limit buckets are tracked separately, and GraphQL rate limits fall back to REST (see [GitHub reads fall back to REST when GraphQL is rate-limited](2026-12-31-github-graphql-rate-limit-rest-fallback.md)).
- **A token of the pool goes before the sign-in of the host**, as it did for the commands of `forgeCLI` and as it does in sessions (`addGitHubTokenEnv`).
- **A command names the token it used** (`Pool.Use` / `Pool.UseFor`, `Pool.Report` / `Pool.ReportFor`), by its ID and not by its value.
- **When all tokens are used up (including in a single-token pool), `gh` runs with the sign-in of the host**, and the user reads what GitHub says to that. The error "GitHub token pool exhausted" is gone, since it hid the reason and was not known as a limit by `isForgeRateLimit`.

## Alternatives considered

- **The sign-in of the host first, and the pool only at its limit**: a pull request would show its status through one account and its review threads through another, and the limit of the host would be reached before the first token is used.
- **Tokens only for reading**: comments and automatic merges already use them.

## Consequences

- A token of the pool needs access to the repositories the user works with. One without it hides a pull request that the sign-in of the host would see.
- After a request that used the last one of a token's quota, a watched pull request pauses GitHub for up to 15 minutes (`ReadGitHubChangeRequest`) only when no other token has requests left (`Pool.Spare`). GitHub refuses the next request with the used-up token, which puts the other one first. The tokens are for github.com alone, so another host is always paused.

## Verification

`TestEveryGitHubCommandGoesOnWithTheNextToken` and `TestAUsedUpPoolLeavesTheAnswerOfTheHost` in `packages/daemon/repo/git` run a script in place of `gh`. `TestALimitIsThatOfTheTokenInUse` in `packages/daemon/repo/githubtokens` covers commands that run at the same time. `TestAWatchDoesNotWaitWhileAnotherTokenHasRequests` in `packages/daemon/repo/git` reads a watched pull request with the last request of the first token.
