# Live acceptance of the remaining gaps

Updated: 2026-12-30, 07:40 UTC (16:40 JST). The first check of the same day, 05:12 to 05:29 UTC, is kept below.

- **PASS**: seen working live, within the limits named in the row.
- **FAIL**: checked or reported live, and it does not hold.
- **MISSING**: no live evidence. Merged code, passing tests and an uploaded build do not count as accepted.

Result: 3 PASS, 3 FAIL, 8 MISSING.

Evidence marked *reported* comes from the owner at 16:16 JST. The rest was checked from one cloud node, which runs release 0.2.4.103 and cannot reach the other hosts, a phone or App Store Connect.

| # | Gap | Result | Evidence | Exact blocker |
| --- | --- | --- | --- | --- |
| 1 | UI private module | PASS, on this node | `go build` of `./ade` and `./companion` passes on `d58edd74d` with the real modules, on Linux. With them both GitHub import tests of the phone sheets pass too, on `45084fe13`. | None here. A node of the pool created with `cloud_pool.read_repos` (#1863) was not tried |
| 2 | Real Tinydroid phone view | MISSING | Only the device itself was shown to work, in the first check. | Nobody has shown and tapped it through Kaji on a phone |
| 3 | GitHub App and key push from a cloud node | PASS, scoped | The App token pushed to `yldm-ai/kaji` and opened #1857, and later the branch of #1880. | Pushing to `librefang/librefang` and `nsgo-dev/nsgo` was refused with HTTP 403 in the first check: the App needs write access there |
| 4 | Remote desktop on all hosts | MISSING | #1885, which turns it on by default on Macs and Windows, is merged and *reported* in the TestFlight build. | #1885 changes the daemon and is in no release, so hosts on 0.2.4.103 do not have it. Then one connection to each host |
| 5 | Simulator entry | MISSING | #1872 is in v0.2.4.103 and *reported* in the TestFlight build. | TestFlight processing (row 13), then opening a simulator from a phone. Listing servers with simulators also needs a release with #1885 |
| 6 | Tap on an Activity card | MISSING | #1860 is in v0.2.4.102 and *reported* in the TestFlight build. | TestFlight processing (row 13), then a tap on a card of each state |
| 7 | Placement: idle hosts take work, overloaded ones shed it, the pool grows | MISSING | No new evidence. The cost of a check on GCP is approved. | Has to run on the control computer: one placement, one move off an overloaded host, one node created by the pool and removed again |
| 8 | Fresh `needs_input` within seconds | PASS, scoped | First check: three questions reached the webhook in 20, 5 and 7 ms on one daemon. | Not tried over a link between two hosts with a real agent. Row 14 is a different state, `waiting_input` |
| 9 | Providers on pve9 after a rollout | FAIL | *Reported*: pve9 is still on 0.2.4.101 because its disk is too full, so the rollout did not arrive. | Free space on pve9, let the rollout finish, then `kaji provider ls` and one short session there |
| 10 | Published releases match the fleet | FAIL | *Reported* at 16:16 JST: 11 hosts on 0.2.4.103 while the newest release was v0.2.4.102. That part has ended: v0.2.4.103 was published at 16:21 JST, and the SHA-256 of this node's command is that of its `kaji-cli-linux-amd64`. | pve9 is still two versions behind (row 9). The other hosts' commands were not compared with the release. Hosts ran 0.2.4.103 before it was published, so the order needs one more rollout to be accepted |
| 11 | Import of a GitHub organization into Team | MISSING | #1858 did not work: pressing an organization did nothing. #1880 fixes it. The command line of `main` imported one real repository by name and reported a made-up one as failed. | #1880 is in no release. The TestFlight build should have its app half, since #1885 comes after it on `main`, but hosts need the daemon half to list more than the newest 50 repositories. Then a person signs in to GitHub and imports from the Team dialog |
| 12 | Cloudflare OAuth in the native UI | MISSING | #1839 is in v0.2.4.102 and *reported* in the TestFlight build. | No OAuth app is known to be registered: the repository sets no client ID, and Cloudflare is not connected on this node. Then one real sign-in on a phone |
| 13 | TestFlight 0.2.4 (2388) | MISSING | *Reported*: uploaded, and Apple shows PROCESSING. It has #1839, #1858, #1860, #1862, #1872 and #1885. | Apple has to finish, then it has to be installed on a phone. #1889, how Team leads to its people, bots and groups, was merged after it and needs another build |
| 14 | No ghost sessions | FAIL | *Reported*: the bot session `se-e1a532ef` on macbook-pro has shown `waiting_input` for 1 day 4 hours without activity. | The cause is not known. See below |

## The ghost session

`waiting_input` means that the session goes on only when somebody writes to it or decides something. By the code (`waitsForInput` in `packages/protocol/event_webhook.go`) these lead to it: no message yet, queued messages that nothing sends, a turn that was cut off, a reached limit, a stopped goal, or an open proposal. The state does not count as finished, so the session is not put away by itself and stays in the inbox as waiting.

Which one applies can only be read on macbook-pro, from the session's last sequence number, queued messages, last error, limits, goal and proposals. Decide on a fix after that. Do not archive the session first, since that takes away the evidence.

## Order of the remaining work

1. Free space on pve9 and finish its rollout: rows 9 and 10.
2. Publish a release with #1880 and #1885, and only then roll it out: rows 4, 5, 10 and 11.
3. When Apple has finished, install 0.2.4 (2388) and check rows 2, 5, 6 and 12. Row 12 needs the OAuth app first. Check #1889 in the build after it.
4. On the control computer, check placement and the growth of the pool on GCP, and remove the machines: row 7.
5. Read the ghost session on macbook-pro: row 14.

## First check, 05:12 to 05:29 UTC

As it was then; the table above replaces its results.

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

### GitHub App write probe

At 05:29 UTC, the active `kaji-ade[bot]` installation token was tested against `librefang/librefang`, `nsgo-dev/nsgo`, and `yldm-ai/kaji`. Each probe used a unique temporary branch and an empty commit, so no project files changed. The first two pushes were rejected with HTTP 403. The third push succeeded, PR #1857 was created and observed through the API, then closed and deleted. No probe branch remains.

The installation repository endpoint listed only `yldm-ai/kaji`. Its repository JSON reported `push:false` for all three targets, which conflicts with the successful `yldm-ai/kaji` push and PR. Treat the actual push/PR result as authoritative for write access and the permission field as stale until refreshed.

### Tests that were run

All with `GOWORK=off` in `packages/daemon`. The first two lines ran on `8b96a3df7`, the third on `380414b21`.

- `./automation/eventhooks`, `./fleet/placement`, `./repo/githubauth`: pass.
- `./server`, six tests for placement, overload relief and fresh questions: pass.
- `./system/providerauth`, `./fleet/cloud`, `./release/rollout`: pass.
