# Agent Note: GitHub reads fall back to REST when GraphQL is rate-limited

Status: implemented

## Problem

GitHub enforces separate hourly rate-limit buckets for GraphQL and REST (`core`), yet almost every `gh` read command (`gh pr list`, `gh pr view`, `gh issue list`, `gh issue view`, `gh repo view`, `gh api graphql`) and `repowatch`'s webhook conflict check consume the GraphQL bucket. When every token in the pool and the host sign-in exhausted GraphQL quota, pull request lists, checks, timelines, review threads, checkout lookups, watched PR snapshots and webhook conflict detection all stopped working even though the REST bucket still had full quota.

Three pool bugs compounded this:

1. `githubtokens.Pool` stored a single `LimitedUntil` timestamp per token across all API buckets, so exhausting GraphQL blocked the REST fallback from reusing pool tokens on hosts without a host `gh` login.
2. `githubtokens.Pool.Report` returned `false` when `len(p.data.Tokens) < 2`, so a single-token pool neither recorded `LimitedUntil` nor rotated out to the host login on rate limit.
3. `withGitHubTokens` capped rotation at 8 attempts, and `ReadGitHubChangeRequest` did not classify HTTP 200 GraphQL `{"errors":[{"type":"RATE_LIMITED",...}]}` responses as `*RateLimitError`.

Related notes: [every gh command uses the token pool](2026-12-31-every-gh-command-uses-the-token-pool.md), [GitHub delivers pull request events](../feature/2026-12-27-github-delivers-pull-request-events.md).

## Decision

- **Automatic GraphQL → REST fallback on rate limit.** When a GraphQL-backed GitHub read fails with a rate-limit error (HTTP 403/429, GraphQL `RATE_LIMITED`, or secondary rate limit), Kaji transparently falls back to GitHub's REST API via `gh api repos/{owner}/{repo}/...` (resolving `owner/repo` from the local `origin` remote without calling `gh repo view`). Covered paths: `ListGitHubPRs`, `lookupGitHubPR`, `PullRequestForCheckout`, `PRChecks`, `PRCheckoutTarget`, `PRActivity` (and `ReviewThreads`), `PRTimeline`, `ListGitHubIssues`, `githubForge.GetIssue`, `GitHubRepo`, `ReadGitHubChangeRequest`, and `repowatch`'s webhook `conflictsLaterLocked` (via `mergeStatesREST`).
- **A check that cannot be read is an error.** REST needs several requests where GraphQL needs one, so one of them can fail alone. A commit whose check runs are missing would look as if it had passed, and a watch would tell its session so. The whole read fails instead, and check runs are read page by page. The commit of a merge counts only for a merged pull request, because GitHub gives an open one the commit of a merge that it only tried.
- **Separate GraphQL and REST rate-limit tracking in `githubtokens.Pool`.** `storedToken` tracks `GraphQLLimitedUntil` and `RESTLimitedUntil` alongside the summary `LimitedUntil` (`UseFor`, `ReportFor`, `SpareFor`). `ghCommandResource` classifies `gh` invocations into `ResourceGraphQL`, `ResourceREST`, or `ResourceAny`, and `detectResource` honors `X-Ratelimit-Resource` response headers when present. Tokens exhausted on GraphQL remain eligible for `ResourceREST` (and `Token()` for git HTTPS/REST) and rotate across the pool independently if REST also hits a limit.
- **Single-token pools record limits and fall back to the host login.** `ReportFor` records `Remaining`, `ResetAt`, and `LimitedUntil` whenever `len(p.data.Tokens) > 0` and returns `true` so `withGitHubTokensFor` retries once with the host `gh` login.
- **Preserve partial-page safety in `ReadGitHubChangeRequest`.** REST fallback runs only when GraphQL actually fails with a rate-limit error (`spent == nil`). When GraphQL returns HTTP 200 with `X-Ratelimit-Remaining: 0` on a multi-page response, the existing partial-read guard still returns an empty snapshot and `*RateLimitError`.
- **Rotation loop bound.** `withGitHubTokensFor` tracks tried token IDs and caps iterations at 32 so pools larger than 8 tokens rotate cleanly without cycling.

## Alternatives considered

- **Replace all `gh` GraphQL commands with REST unconditionally.** GraphQL fetches PR lists, review threads, merge states, and status rollups in a single request, whereas REST needs multiple round trips per PR (pulls, check-runs, commit statuses, reviews, issue comments, inline comments) and does not expose `isResolved` on review threads. Keeping GraphQL as primary and falling back to REST only on rate limit preserves efficiency during normal operation while keeping workflows running under GraphQL throttling.
- **Only rotate tokens without REST fallback.** A user with one token or with all tokens hitting GraphQL limits would still stall even while 5,000 REST requests/hour remain unused on every token.
- **Drop `LimitedUntil` from `Token` metadata in favor of exposing two separate fields over RPC.** Keeping the existing `LimitedUntil` field as the summary timestamp preserves wire and CLI compatibility while `GraphQLLimitedUntil` and `RESTLimitedUntil` control internal selection.

## Consequences

- **Benefits:** PR lists, checks, timelines, watched PR snapshots, checkout targets, issues, and webhook conflict detection keep operating automatically when GraphQL quota runs out, including on pool-only hosts with no host `gh` login. Single-token pools now record rate-limit status and fall back to host login cleanly.
- **Costs and limits:** REST fallback issues more HTTP requests per PR than GraphQL (one per PR plus check-runs, statuses, comments, and reviews) and GitHub's REST API does not expose GraphQL review-thread `isResolved` flags (REST-fallback threads report `IsResolved: false` until GraphQL recovers). Write-only GraphQL mutations (`ReplyToThread`, `SetThreadResolved`, `SubmitReview`) still require GraphQL. If both GraphQL and REST are exhausted across all tokens and host login, callers still receive `*RateLimitError` and pause normally.

## Verification

- `packages/daemon/repo/githubtokens/pool_test.go`: `TestSingleTokenPoolRecordsLimitAndFallsBackToHost` and `TestGraphQLAndRESTLimitsTrackedSeparately`.
- `packages/daemon/repo/git/github_rest_fallback_test.go`: `TestGraphQLRateLimitFallsBackToRESTAcrossGitHubReads`, `TestReadGitHubChangeRequestHTTP200GraphQLRateLimitedFallsBackToREST`, `TestGraphQLPoolExhaustedStillUsesPoolTokensForRESTFallback`, `TestSingleTokenPoolFallsBackToHostLogin`, `TestRotationPastEightTokens`, `TestRESTFallbackDoesNotPassACommitWhoseChecksCannotBeRead`, and `TestBothGraphQLAndRESTRateLimitedReturnsRateLimitError`.
- `packages/daemon/repo/repowatch/deliver_test.go`: `TestPushConflictsFallBackToRESTWhenGraphQLIsRateLimited`.
