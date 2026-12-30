# Live acceptance of the remaining gaps

Date: 2026-12-30, 05:12 to 05:25 UTC. Checked from one cloud node that runs release 0.2.4.101 (`84b49d490`). The node has no linked hosts, no screen control, no browser control and no phone.

- **PASS**: seen working live, within the limits named in the row.
- **FAIL**: checked live, and it does not hold.
- **MISSING**: no live evidence. Merged code and passing tests do not count as accepted.

Result: 2 PASS, 2 FAIL, 8 MISSING.

| # | Gap | Result | Evidence | Still needed |
| --- | --- | --- | --- | --- |
| 1 | UI private module | FAIL | `go build ./ade` stops at `nsgo-dev/nsgo-voice`: the repository and the Go proxy answer 404 without access, and the node's App token lists `yldm-ai/kaji` only. The daemon does not build in the workspace either; its packages do with `GOWORK=off`. | Read access to `nsgo-voice` on nodes, then a build of `ade` and `companion` there |
| 2 | Real Tinydroid phone view | MISSING | The device works on the node: Tinydroid 0.11.1 started, `adb` reported Android 11, and a tap on Settings opened that page. The picture and the tap did not go through Kaji or a phone. | A phone that shows and taps this device through Kaji |
| 3 | GitHub App and key push from a cloud node | PASS, scoped | The live `kaji-ade[bot]` token pushed a temporary empty commit over HTTPS and opened PR [#1857](https://github.com/yldm-ai/kaji/pull/1857) in `yldm-ai/kaji`; the PR was then closed and its branch deleted. The same token received HTTP 403 on push to `librefang/librefang` and `nsgo-dev/nsgo`. The repository API still reports `push:false` for `yldm-ai/kaji` even though the push and PR succeeded, so that permission field is stale or not authoritative for this installation token. | App installation write access on `librefang/librefang` and `nsgo-dev/nsgo`; refresh or correct the stale permission metadata for `yldm-ai/kaji` |
| 4 | Remote desktop on all hosts | MISSING | No linked host is visible from here, and remote desktop is off on this node. | One connection to each host |
| 5 | Simulator entry | MISSING | #1843 was merged at 05:18 and is in no release yet. Its screenshots use a fake host. | The released app against a real node, with remote control off and on |
| 6 | Tap on an Activity card | MISSING | No phone here, and the UI tests do not build (row 1). #1846 fixes a tap in Team that led to Activity; it was merged at 05:17 and is in no release yet. | A tap on a card of each state on a phone |
| 7 | Placement: idle hosts take work, overloaded ones shed it, the pool grows | MISSING | `kaji cluster load` shows this node alone, and its pool is off. Tests pass for the least loaded host, leaving an overloaded host and queueing. #1825 describes a live run in which an idle host took the work; shedding and growth were not tried live there. | On the control computer: one placement, one move off an overloaded host, one node created by the pool |
| 8 | Fresh `needs_input` within seconds | PASS | A separate daemon of release 0.2.4.101 with the demo agent: three questions were with the webhook receiver 20, 5 and 7 ms after the wait began, with `ageSeconds` 0. A Claude `Notification` event, sent by hand in a terminal, set `needs_input` before the command returned. One daemon, no backlog. | The same over a link between two hosts, with a real agent |
| 9 | Providers on pve9 after a rollout | MISSING | pve9 cannot be reached from here. | `kaji provider ls` and one short session on pve9 after a rollout |
| 10 | Published releases match the fleet | FAIL | This node matches: the SHA-256 of its command is that of `kaji-cli-linux-amd64` in v0.2.4.101. The fleet does not: #1842 names 0.2.3.157 and 0.2.3.158 as versions that hosts ran, and neither has a release. The fix was merged at 05:18; the rollout watch on the release Mac needs a new build and a restart to have it. | Restart the watch, then compare `kaji rollout status` with the releases over several versions |
| 11 | Import of a GitHub organization into Team | MISSING | A search of the code on `main` and of pull request titles found no such feature. The GitHub import adds single repositories as projects. | The pull request or a description of what was meant |
| 12 | Cloudflare OAuth in the native UI | MISSING | #1839 was merged at 05:18 and is in no release yet. Its daemon tests pass. The Cloudflare client ID is empty in the source and nothing in the repository sets it, so sign-in asks for one first. | A registered OAuth app, its client ID in the build or configuration, and one real sign-in on a phone |

At the end of the check the newest release was still v0.2.4.101, so nothing merged after `84b49d490` was running on this node.

## GitHub App write probe

At 05:29 UTC, the active `kaji-ade[bot]` installation token was tested against `librefang/librefang`, `nsgo-dev/nsgo`, and `yldm-ai/kaji`. Each probe used a unique temporary branch and an empty commit, so no project files changed. The first two pushes were rejected with HTTP 403. The third push succeeded, PR #1857 was created and observed through the API, then closed and deleted. No probe branch remains.

The installation repository endpoint listed only `yldm-ai/kaji`. Its repository JSON reported `push:false` for all three targets, which conflicts with the successful `yldm-ai/kaji` push and PR. Treat the actual push/PR result as authoritative for write access and the permission field as stale until refreshed.

## Tests that were run

All with `GOWORK=off` in `packages/daemon`. The first two lines ran on `8b96a3df7`, the third on `380414b21`.

- `./automation/eventhooks`, `./fleet/placement`, `./repo/githubauth`: pass.
- `./server`, six tests for placement, overload relief and fresh questions: pass.
- `./system/providerauth`, `./fleet/cloud`, `./release/rollout`: pass.
