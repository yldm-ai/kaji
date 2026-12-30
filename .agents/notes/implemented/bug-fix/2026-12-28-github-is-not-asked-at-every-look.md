# Agent Note: GitHub is not asked at every look at a checkout

Status: implemented

## Problem

`kaji ls` and `kaji workspace ls` ended with "context deadline exceeded" on a computer with ten workspaces, and `gh` of the same account failed everywhere with "API rate limit already exceeded". Three computers with dozens of finished workspaces started 293 `gh pr view` in 40 seconds, or about 26,000 in an hour, of which GitHub allows an account 5,000.

- The file watcher reads every checkout again after 30 seconds, or after 5 where the system reports no changes, and each status asked the forge for the pull request. The poller that is made for these lookups, with its rests after a rate limit, ran beside it.
- The poller asked about a workspace without an open pull request every 100 seconds, for as long as the workspace existed.
- The list of workspaces waited up to 8 seconds for the forge, eight workspaces at a time. More than eight of them outlast the 15 seconds that a client waits, and then the whole list is missing.

## Decision

- **A status that is read again and again takes the forge's last answer** (`WatchStatus`, used by the watcher and the list; `packages/daemon/repo/git/forge_reuse.go`). It asks when HEAD moved since the answer or the answer is old. "No pull request" is an answer too. The poller's answers count, so the watcher asks itself only where the poller does not, as on GitLab.
- **After a lookup that failed it waits a minute**, and after a rate limit all checkouts do. What was known stays.
- **The poller asks less, the longer nothing happened** (`pollInterval`): HEAD did not move and the answer stayed the same. Without an open pull request that is 100 seconds, 5 minutes after half an hour, and 15 minutes after two hours. An open one goes from 20 to 100 seconds after two hours.
- **All lookups for one list have 5 seconds together** (`checkoutForgeWait`). The list then comes with what is known, and the rest follows with the poller.

Whoever asks for the status of one checkout, or changes it in Kaji, still gets a new answer.

## Alternatives considered

- **No lookup in the watcher at all**: checkouts without a workspace and forges other than GitHub would show no pull request.
- **One query for all branches of a repository**: fewer lookups still, but it needs its own path for each forge, and the finished workspaces are the bulk of them.
- **A longer time limit in the client**: the list would come, after half a minute.

## Consequences

- A pull request that is opened or merged outside Kaji for a workspace where nothing happened for two hours shows up to 15 minutes later. One that an agent opens in its session is found through the session's output as before.
- When HEAD last moved is read from its log. Without one (`core.logAllRefUpdates=false`), a workspace counts as recent.
- With 60 finished workspaces a computer asks about 240 times in an hour instead of about 9,000.

## Verification

- `packages/daemon/repo/git/forge_reuse_test.go` counts the calls of a fake `gh`; `TestReadCheckoutsDoNotWaitForTheForge` lists 24 workspaces with one that never answers.
