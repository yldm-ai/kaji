# Several computers

How the computers of a fleet share work, credentials and disk space. To connect one, see [Install and update](install.md#another-computer-over-ssh).

## The control computer

One computer of a fleet is the control computer. It places new work, runs the [control center](control-center.md#control-center), issues credentials and keeps a link to every host. The others run sessions, report to it and pass your questions on, so `kaji cluster load`, `kaji tasks` and `kaji control status` give the same answer everywhere.

The first computer on which you add a host has the role. `kaji cluster load` names it, and one command moves it:

```bash
kaji control promote     # on the computer that is to have the role
```

If the control computer is gone, sessions go on and every other computer starts new work itself until you run that command on one of them or a [standby](#roles-cordon-and-drain) takes over. The former control computer steps down when it is back. The webhook, node credentials, cloud pools and `kaji rollout watch` are settings of one computer: set them up on the new one too.

Every computer opens the whole fleet. An app or phone that is connected to one of them lists the sessions, approvals and hosts of all, and opens and answers them through that one, so it needs no way of its own to the others. It has the same rights on all of them: a device that may only look on the computer it is paired with may only look everywhere.

`kaji pair` prints a QR code for a phone on any computer of the fleet. On one that listens only for itself, the code leads to another computer that the phone can reach, and through it to all of them. The code works once, for 15 minutes, and gives full control unless you add `--preset operator` or `--preset viewer`.

The phone also keeps the fleet when the computer it is paired with goes away: it enters by another one, at any address where that one takes paired devices: at home, over Tailscale, or one you added in Settings. For that, at least one more computer has to take them: one that listens for other devices (`--listen 0.0.0.0:6767`), that is signed in with `kaji tailscale login`, or that is on Tailscale already. There the daemon opens port 6767 on the computer's Tailscale address by itself, for encrypted connections of paired devices and nothing else; `kaji daemon config set tailnet_entry false` closes it. To revoke a device on one computer revokes it on all.

## Automatic placement

`kaji run --on auto` starts a session in a new worktree on the least loaded host of the fleet, which the control computer chooses. That can also be the worktree of a pull request (`--worktree-mode checkout-pr --pr-number 12`). Labels say what a host is, and taints keep work off it that was not meant for it:

```bash
kaji daemon config set placement.labels gpu=yes,zone=home   # on the host; os and arch are always there
kaji daemon config set placement.taints ci,team=web         # an empty value removes them
kaji run --on auto --node-selector gpu=yes "Train the model"
kaji run --on auto --toleration ci "Run the slow tests"
kaji run --on auto --tier heavy "Run the whole test suite"  # on a host or new cloud node with 8 cores
kaji cluster load                                           # load and free slots of every host, and why the next one is next
```

- While no host has room, the work is queued on the daemon. `kaji tasks` lists it as `queued`, and it starts by itself once a host is ready, even if the command was stopped. With `--no-wait` the command ends there, with the status `queued` and the ID of the task: `kaji tasks show <id>` says where it runs. Runs with `--image` or `--file` need the command until a host is chosen. With `--env` it stays as well, because the daemon never writes an environment to disk and the run would be lost if an update replaced it.
- A host gets work only if it has every label the work selects, with the same value, and if the work tolerates each of its taints. `--toleration team` accepts the taint `team` with any value, and `--toleration '*'` accepts every taint.
- Work that no host can match fails at once and says which label or taint is in the way. When a host that matches is only busy, the work waits for it for up to 30 seconds, up to 5 minutes while a host is only full (its CPU, memory, sessions or free slots), or up to 30 minutes while a new [cloud node](cloud-nodes.md) starts.
- While work waits, the command says for what. If the daemon is replaced by an update meanwhile, the command goes on with the new one.
- Taints do not limit what you start on a host by choosing it yourself.
- Work is light, standard or heavy, which `--tier` or `cloud.tier` in `kaji.yaml` says, or else [fixed rules](cloud-nodes.md#machine-size). Light work goes to hosts with 1 or 2 cores first. Other work goes there only when no larger host has room and the cloud pool can make none, and heavy work treats hosts with fewer than 8 cores the same way.
- A host with 1 or 2 cores runs one placed session at a time, and one with 3 or 4 cores up to three, unless `placement.max_sessions` says otherwise. How many sessions a host can start is worked out from what is free now, whatever uses the rest, and what one session is expected to take: `placement.session_cores`, `placement.session_memory_gb` and `placement.session_disk_gb`. A host without a free slot gets no work, also when all others are full. One where nothing runs needs only half of the memory and disk space of a session to get its first. In the last tenth below its CPU or memory cap a host gets no new work either, so that what runs there can grow; for the memory that is at most the size of three sessions. `placement.max_memory_percent` is 85 unless you set it, and more on a computer with over 53 GB, where 8 GB stay free. When busy CPU telemetry is unavailable, a load average above the number of cores leaves no slot; a measured CPU percentage takes precedence over a stale load average. A session that started less than a minute ago still counts with what it is expected to take, as the readings do not show it yet.
- A host that stays overloaded for 3 minutes gives a session away, while another host has clear room and no work is queued: its CPU or memory is at the cap. The turn is cut, the session [moves](#roles-cordon-and-drain) with its uncommitted files, and goes on by itself. Only sessions that were placed automatically without rules for the host leave, one at a time and each once, and none that waits for you, is waited for, has subagents or background commands, or would lose full access on the other host. `kaji daemon config set placement.keep_sessions true` on a host keeps its sessions there.
- A host without the project clones it first, with its own access to the repository. If it cannot, the work goes to the next host.

### Hosts that pause while they are idle

Some cloud machines pause by themselves when nothing uses them, such as those of InstaBox. Kaji lets them, and wakes one when work waits for it. Say how in `config.yaml` on the control computer, by the name or ID of the host, and run `kaji daemon reload`:

```yaml
wake_hosts:
  instabox-free: instabox wake my-machine
```

- The command names the machine as the provider does (`instabox ls`), which may differ from the name of the host in Kaji. `instabox wake` resumes only a machine that paused by itself, not one that you paused.
- The command runs on the control computer, so that one needs the provider's CLI and a sign-in. For InstaBox, `instabox login --agent --scope machines:read,machines:write` is enough. It has to end once the machine runs, within 2 minutes. Clients neither see nor change it.
- It runs when new work with `--on auto` finds no other host with room, before a cloud node is made for it, or when a session of Kaji or the app's control center starts work on that host or writes to a session there. Heavy work asks for a cloud node first. Looking at the host does not wake it, and neither does `kaji run --on <host>`; send work to just that host with `--on auto --node-selector kaji/host=<serverId>`.
- Kaji never runs it on a timer and does nothing to keep the machine awake. The free plan of InstaBox [forbids that](https://instabox.sh/terms).
- Connect the host so that Kaji's standing link does not count as use. For InstaBox that is a background SSH token (`instabox ssh-token --background`), which does not wake the machine either. With an ordinary token the link itself would keep the machine from pausing.
- When the command fails, for example in the cooldown after the longest run, the work says why, goes to another host if one gets room, and the command is tried again after a minute at the earliest.

One agent can also split a task among many hosts at once: [Swarms](swarm.md) says how many workers run and how to limit them. How a host is chosen and when the cloud pool grows, step by step, is in [How placement and autoscaling decide](placement-autoscaling.md).

## Roles, cordon and drain

By default every host does both: it can be the control computer and it takes work. These commands change that for any host of the fleet, from any other one:

```bash
kaji cluster role server control               # takes no placed work at all, whatever the work tolerates
kaji cluster role gpu-box worker              # never takes over as the control computer
kaji cluster role server any                   # both again
kaji cluster label gpu-box gpu=yes zone-      # add or change a label, remove zone
kaji cluster taint gpu-box ci team=web slow-  # add taints, remove slow
kaji cluster cordon nas                       # no new placed work; what runs there goes on
kaji cluster drain nas                        # cordon, then wait until nothing runs there
kaji cluster drain nas --move                 # also move idle sessions to other hosts
kaji cluster uncordon nas
```

- To change another computer, the one you ask needs owner access to it. Without that, run the command on the computer itself.
- The role and the cordon are separate: `uncordon` does not make a control host take work.
- A swarm does not use a control host even if one of its tasks names it. What you start on a host by choosing it yourself still runs there.
- `drain` never stops a session. With `--move`, sessions that cannot move, for example without a Git remote, are listed and stay.

A standby takes over when the control computer is gone:

```bash
kaji cluster standby nas            # --off to end it
```

It does so after 3 minutes, and only if more than half of the computers of the fleet have lost the control computer and none of them still reaches it. That takes at least three computers; with two, use `kaji control promote`. The former control computer steps down when it is back. The settings of one computer named above do not move, so set them up on the standby too.

## Credentials for connected hosts

A computer that joins the fleet needs no manual sign-in to EveryAPI or GitHub. While the [control computer](#the-control-computer) is signed in (`everyapi auth login`), each host gets the EveryAPI CLI, its agents and a token of its own within a few minutes, and then checks that Claude Code through EveryAPI is ready. While the control computer has a GitHub App configured (`node_credentials.github_app` or `cloud_pool.github_app`), each host also gets `gh` installed if missing, signed in with a short-lived GitHub App installation token renewed every 30 minutes, a Git credential helper and HTTPS push rules so `git push` and `gh pr create` work without manual login, read-only tokens for `read_repos`, and the control computer's Git author identity when the host has none. `kaji host credentials` says so, or what is missing.

Deploy keys and custom tool credentials take one command more, run once on the control computer, signed in there with `gh auth login` too:

```sh
kaji host credentials enable --repo owner/repo               # --quota 50 limits each host to 50 USD in 30 days
kaji host add --ssh user@server --bootstrap --service      # nothing to sign in to there
kaji host credentials                                      # who has what, until when, and which host is ready; --all also lists what was revoked
kaji host credentials disable                              # revokes everything, and hosts that join get nothing
```

- **EveryAPI:** each host gets a token without a spending limit, which is replaced after 30 days. `--quota` (`node_credentials.everyapi_quota_usd`) sets a limit in US dollars for those 30 days, `-1` takes it off again and `0` gives no token. A token that was issued with a limit loses it within 5 minutes once the settings have none, and the host keeps its key. It can use models and cannot manage your account. A host that lacks the `everyapi` CLI, Claude Code, Codex, Antigravity, Pi or OpenCode gets them installed for the user of its daemon, about 1.5 GB in all, also when somebody signed in to EveryAPI there. An OpenCode older than version 2, which Kaji cannot run, stays and gets version 2 beside it. The last four follow in the background, and `kaji host credentials` says what failed. This computer gets Pi alone, if it lacks it. `node_credentials.install_agents: false` on this computer installs none.
- **When a quota that you set runs out:** the computer that issued the tokens, also those of [cloud nodes](cloud-nodes.md), looks every 5 minutes at what each has left, and every minute once one is low. At a quarter it sends `auth.quota_low`. From a tenth on, new sessions go to other hosts. At zero it sends `auth.quota_used`, and sessions on that host fail with "EveryAPI quota used up". Kaji never raises a quota that the settings have and never replaces a used-up token before its 30 days are over. Raise it in your EveryAPI account, and the host gets its key back and takes work again.
- **GitHub:** when a GitHub App is configured (`node_credentials.github_app`, or `cloud_pool.github_app` as fallback), each connected host automatically gets an installation token for the repositories the app is installed on, signing `gh` in and letting Git push over HTTPS wherever the host has no deploy key. A token works for one GitHub owner, so a host gets one more for each further owner whose repositories its work names, and Git and `gh` there take the one that fits the repository (on Windows a host has one token, which goes to the owner named last). When a host can no longer write to a repository it works on, `kaji host credentials` says so and the [event](control-center.md#control-center) `auth.reduced` is sent. Tokens last an hour, are renewed 30 minutes before expiry, and are revoked when the host is removed or credentials are disabled. The host deletes a read-only token once it expired or is not needed any more. Private module dependencies in `node_credentials.read_repos` (or `cloud_pool.read_repos`) get read-only tokens in the same way. Without a GitHub App, and after `kaji host credentials enable`, hosts get a deploy key per repository for those named with `--repo` and for the projects they share with the control computer (the private key is made on the host and never leaves it; your `gh` account needs admin access to add them). With an app no key is added any more, and a host keeps those that it has. Set `node_credentials.github: off` to disable both.
- **Anything else:** `node_credentials.tools` in `config.yaml` names a command that issues a credential, one that revokes it, and the file it goes to on the host. The commands get `KAJI_CREDENTIAL_NAME`, `KAJI_NODE_NAME` and `KAJI_EXPIRES_AT`:

  ```yaml
  node_credentials:
    tools:
      - {name: npm, issue: ./issue-npm-token, revoke: ./revoke-npm-token, file: .npmrc}
  ```
- Removing a host, on any computer of the fleet, revokes its credentials. So does an absence of 37 days. This computer has to run for that; until then an EveryAPI token still ends by its own expiry.
- A host where somebody signed in to EveryAPI or GitHub keeps that sign-in and gets no other. Credentials only go over SSH, `wss://`, AnyTLS or Tailscale.
- Sessions on a host run as the same user as Kaji, so they can read that host's credentials. The limits and the revocation are what bounds them.

## Who approved or stopped something

Each daemon keeps the last 10,000 decisions about its sessions and its access: who allowed or refused a permission, answered or declined a question or a plan, stopped, archived or deleted a session, ended background work, a swarm or a terminal, and who invited, paired, changed or revoked a device. An entry names the paired device with its app and address, the session whose agent did it with a tool of Kaji, or the person who answered in a chat service. It outlives the session and the device.

```bash
kaji-cli daemon access-log                       # the newest 50
kaji-cli daemon access-log --session <id>        # what was done to one session
kaji-cli daemon access-log --device <id>         # what one device did; "owner" for the owner
```

Reading it needs the permission `access.manage`, which only the preset owner has. A device that reaches this computer through another one is entered as that other computer. Answers to questions are left out because they can be secrets. Decisions that Kaji takes by itself, such as in the auto mode, are not in it, nor is anything from before the update that brought it.

## Disk space

The daemon removes what Kaji leaves on the disk and nothing needs any more: every 6 hours, and within a minute when a disk it uses has less than 15 GB free, or less than 1.2 times `placement.min_free_disk_gb` if that is more. Old daemon builds and build caches grow faster than that on a busy host, so it looks at those every 30 minutes, every 10 while the disk is low, and after each update of itself. A build cache that grew is also cut to its limit in the first pause between builds; while builds run, it is cut every 5 minutes, but what was used within two hours stays, so it can be larger for that time. None of this has to be set up: without a `gc` section in `config.yaml` the defaults below apply. A collection that an update interrupts is done again by the new daemon.

| What goes | Setting | Default |
| --- | --- | --- |
| daemon builds and downloads other than the current and the previous one | | always |
| worktrees and branches of merged pull requests | `auto_archive_on_merge` | on |
| worktrees of workspaces archived this many days ago, on a low disk an hour ago | `gc.archived_worktree_days` | 7 |
| the least recently used part of the Go build and test cache (wherever `GOCACHE` or `go env -w` puts it) and of the golangci-lint cache, when one is larger than this or than a quarter of its disk; what a running build may have read stays, also on a disk below the reserve, until less than 3 GB are left | `gc.build_cache_max_gb` | 20 |
| temporary files that Kaji and Go builds left behind this many hours ago | `gc.temp_hours` | 24 |
| of these the `go-build` directories of killed builds, 3 hours after the last change in them | `gc.temp_hours`, when it is less than 3 | |

```bash
kaji-cli gc --dry-run                                  # what would go, and which worktrees stay and why
kaji-cli gc                                            # now
kaji-cli daemon status                                 # what was freed last and in total, and when it runs next
kaji-cli daemon config set gc.build_cache_max_gb 10    # 0 leaves the caches alone; 0 also switches off the days and the hours
kaji-cli daemon config set gc.low_disk_gb 30           # 0 for no collection on a low disk
kaji-cli daemon config set gc.interval_hours 12
kaji-cli daemon config set gc.auto false               # only on request
```

When a pull request is merged, the daemon archives its workspace with the sessions in it and removes the worktree and the branch, usually within a minute and without waiting for the schedule. While a session or a terminal is at work there it waits until an hour after that. When unsaved work keeps the worktree, `kaji-cli daemon status` and the event `worktree.cleanup` say which, and the worktree goes by itself about an hour after the work is dealt with. `kaji-cli daemon config set auto_archive_on_merge false` switches this off.

A worktree stays when it has uncommitted changes, commits that are nowhere else or were made after the merge, ignored files that only exist there, an open pull request, or a session, terminal or setup at work, when its workspace is pinned, and when workspace cleanup is off for its project. Its branch stays unless its work is in the base branch. A build that a process still runs from stays too, and so does a newer one that the daemon may be about to switch to. On a low disk the `go-build` directories go first. Then the caches shrink below their limit until half as much again as that is free, the least recently used entries first. While a build runs, what it may have read stays, which is what was used since an hour before it started and at most in the last two hours, so a host that builds a lot within that time has larger caches than the limit, and `kaji-cli gc --dry-run` says by how much. Only when less than 3 GB are left do the caches go down to their limit all the same, except for entries that are open at that moment.

## Finished sessions

`kaji-cli ls`, the status page and the control page say for each session what it is waiting for:

| State | The session |
| --- | --- |
| `running` | works on a turn |
| `needs_input` | asked a question or for a permission that is still open: `kaji-cli question ls` or `kaji-cli permit ls` has it |
| `blocked` | ended its turn and said what it needs from somebody. A message to it is the answer |
| `waiting_input` | goes on only when you say so: it has no message yet, its goal is paused or blocked, it stopped at a limit, or it proposed a move or a project rule |
| `waiting`, `waiting_reset` | goes on by itself, after its subagents, a command that it left running, a lock, a later message or the reset of a usage limit |
| `failed` | ended its turn with an error |
| `done`, `closed` | has nothing left to do, and is left out of the counts of active sessions |
| `archived` | is out of the list; `kaji-cli search` still finds it |

A session whose own pull requests are merged is archived an hour after it is done, what it left running ends, and its worktree goes with the last session in it. It has to be over: a session with another pull request open, or one that stopped in the middle of its work or asks for something, stays. `auto_archive_on_merge` switches this off. Other sessions that are done are archived after a day, or the time in `archive_finished_after`: what they left running ends, and the worktree goes with the last session in it, by the rules above. One with uncommitted changes, commits on no remote, an open pull request or an unmerged branch stays, and the list says why, as in `done, kept: 2 commits on no remote`. Pinned and snoozed workspaces, side chats, bots and sessions that a schedule or another session comes back to are left alone.

```bash
kaji-cli daemon config set archive_finished_after 3d    # another time; off for never
kaji-cli daemon config set archive_failed_after 30m      # the same for failed sessions
kaji-cli session archive --undo <session-id>            # brings one back; so does a message to it
```

A failed session is archived after 2 hours, or the time in `archive_failed_after`, also when its work is not committed or pushed. Only an open pull request keeps it, or that it goes on by itself, such as at the reset of a usage limit or once a refused sign-in works again. Its branch stays. Before its worktree is removed, the uncommitted and untracked files are saved in the main repository as `refs/kaji/reclaimed/<workspace-id>`, and taking the session back puts them into the new worktree. When the branch has other commits by then, they stay saved: `git diff <ref>^ <ref>` shows them. Files that Git ignores are not saved. They keep the worktree, unless a session, a script, the board or a schedule started the work.

When nobody answers a `blocked` session for 2 hours, the daemon asks it whether that still applies, and again after 4 and 8 more hours. The session then finishes, goes on, or says that it still needs it. The daemon approves nothing with this. When credentials are missing, or a turn failed because the sign-in was refused, it restarts the agent first, so that the agent reads them anew. After the third time the session waits for you. Open questions and permissions always do.

```bash
kaji-cli daemon config set recheck_needs_after 6h       # another first pause; off for never
```
