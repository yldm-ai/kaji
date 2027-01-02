# Control center and events

How a person, a script or a manager agent follows the work of all computers.

## Control center

Whoever gives out work to several computers, a person or a manager agent, can follow all of it in one place. The [control computer](fleet.md#the-control-computer) follows its connected hosts over the links it already has, so the hosts need no configuration. Turning the setting on makes a computer the control computer.

```bash
kaji-cli daemon config set control_center.enabled true
kaji-cli daemon config set control_center.webhook_url http://127.0.0.1:9000/manager
kaji-cli daemon config set control_center.secret "$SECRET"            # optional: signs each delivery
kaji-cli daemon config set control_center.digest_interval 30m         # optional: 1h without it, off for none
kaji-cli daemon config set control_center.needs_input_after 15m       # optional: 10m without it, off for no session.stuck
kaji-cli daemon config set control_center.auto_answer off             # optional: on without it, see Routine questions
kaji-cli daemon config set auto_approve off                           # optional, on each host: on without it, see Requests that wait for you
kaji-cli daemon config set control_center.no_progress_after 1h        # optional: 30m without it, at least 5m, off for never
kaji-cli daemon config set control_center.pressure_after 10m          # optional: severe at once, others 5m without it
kaji-cli daemon config set control_center.pressure_level warning      # optional: severe without it
kaji-cli daemon config set control_center.offline_after 1m            # optional: 15s without it
kaji-cli daemon config set control_center.events '[session.question]' # optional: the events below without it
kaji-cli control test                                                 # sends a sample and shows what the receiver answers
kaji-cli control test --event pr.merged                               # a sample of one type, with "test": true
```

A changed setting applies at once. `kaji-cli control status` shows the last delivery, how many events wait, why the last attempt failed, and how long the last 1000 events took from when they happened until the receiver had them. A `session.progress` that was held back for its 5 minutes counts with that time.

`webhook_url` is an `http` or `https` address that the control center's computer reaches; a receiver on the same computer uses `127.0.0.1`. The center posts to it when something happens, so the receiver asks for nothing. The receiver:

- answers with a 2xx status within 10 seconds, and does its work afterwards. Without an answer, or with 408, 429 or 5xx, the event is [tried again](#event-webhook) after 1 second and then after longer waits of up to 15 seconds.
- leaves out an event whose `X-Webhook-Id` it has seen, since an answer that got lost makes the center send it again.
- with a secret, compares `X-Webhook-Signature` with `sha256=` and the hex HMAC-SHA256 of `<X-Webhook-Timestamp>.<body>`, and refuses what does not match.

Kaji has a receiver that does all of this and appends each event once to a file, as a line `{"ts": <arrival in Unix seconds>, "body": "<the event as JSON>"}`:

```bash
kaji-cli control receive install --listen 127.0.0.1:9000 --file ~/events.jsonl   # a systemd user service that starts with the computer
kaji-cli control receive --file events.jsonl                                      # the same in this terminal, on any system
journalctl --user -u kaji-control-receiver                                        # what it left out, and gaps
```

It answers only once the event is on disk. After a restart it goes on with what the file has: a repeated event is left out by its `id`, and an old one by its `hostSequence`. Events that happened while it was away arrive when it is back, the most severe first, and those over 30 minutes old as one summary. A question that is still open by then comes as a new event. The file has them in the order in which they arrived; `kaji-cli control follow` sorts. `--secret-file` names a file with `control_center.secret`, which an address that other computers reach needs. A service of a user runs before the login only after `loginctl enable-linger`.

To act on the events, run `kaji-cli control follow` on any computer of the fleet. It needs neither a webhook nor a receiver:

```bash
kaji-cli control follow                                                           # the events of the control computer, as they happen
kaji-cli control follow --cursor ~/manager.cursor --json                          # the whole event; each reader has its own cursor
```

The daemon of this computer asks whichever computer has the control now, which answers as soon as something happens. When the control moves, the command goes on with the new control computer, which also tells of the sessions that wait for an answer already. What happened while the command was away it gets when it is back, for up to three days. stderr says which computer the events are from, and why there are none when it cannot be reached. A cloud node does not know the fleet it works for, so run the command on another computer.

With `--file` it reads the file of a receiver on this computer instead. That file gets nothing more of the fleet once another computer has the control: its last event is `control.moved`. Use the command without `--file` then. For a file, prefer it to `tail -f`, which prints old lines again when it starts:

```bash
kaji-cli control follow --file ~/events.jsonl                                     # a line for each event, with its severity and how long it took to get here
kaji-cli control follow --file ~/events.jsonl --cursor ~/manager.cursor --json    # the whole event; each reader has its own cursor
```

**To wake an agent, use `kaji-cli control wake` and not the output of `control follow`.** An agent needs minutes for what arrives in seconds. If each output of `control follow` starts a run, the runs queue up and the agent soon works on events of yesterday, although all of them were taken in time.

```bash
kaji-cli control wake --cursor ~/manager.cursor                  # waits for news, prints one line without events, and ends; run it in a loop
kaji-cli control wake --cursor ~/manager.cursor --timeout 10s    # for a hook that runs at an interval: no line when there is no reason to wake
kaji-cli control follow --once --cursor ~/manager.cursor         # what the agent runs when its turn comes: what is new at that moment
```

Both take the cursor of the agent. Until the agent has read, it is not woken again, so at most one wake waits however long the agent is busy. A session that waits for an answer wakes at once, and so does a pull request that got a merge conflict (`pr.conflict`) unless it was solved, merged or closed since. Everything else wakes once it is as old as `--every`, which is 10 minutes. A wake that got lost is repeated after `--again`, an hour. Give the agent the line as it is: it names the command to run, with the full path of `kaji` and the Kaji home, so it also works in a shell that has neither. When the agent is on another computer, it runs that command through `ssh`. With `--json` the line is an object whose `read` is that command. The command prints lines and not JSON, as ten minutes of a busy fleet can be 700 KB of JSON, and a line has the session and the reason too. `--file` works as for `control follow`.

A [schedule with a webhook](#event-webhook) that receives these events needs none of this: see there.

It prints each event once. The cursor file remembers the last one, so a restart goes on after it; the first start begins with what arrives from then on. The most severe event comes first, also before older ones that are still to print. Events that are over 30 minutes old when their turn comes are not repeated, whatever their severity: one `events.backlog` counts them. Its `backlog.waiting` and its text name the sessions that still wait for an answer, with what they asked, and `backlog.resolved` those that no longer do. `ageSeconds` is the age at the moment of printing. On Linux and macOS the command chooses an event only when its pipe is empty, so a program that works on one event before it reads the next line gets the most severe of what is new right after it, and what got too old meanwhile as one summary. What your program, `ssh` or, on Windows, the pipe has read ahead is not sorted again, so run the command on the computer where its reader runs, and do not queue its lines.

To check it, run `kaji-cli control test --event pr.merged`: it prints the status that the receiver answered, and fails when the receiver did not take the sample.

The webhook works as the [event webhook](#event-webhook) does, which stays separate and reports on its own daemon only. Each event also has `serverId` and `hostName` of the daemon it is from, and `taskKey` when its session works on a registered task. These are sent at once:

| Event | Sent when |
| --- | --- |
| `session.created`, `session.started`, `session.archived` | a session is new, starts a turn, or was archived or deleted |
| `session.phase` | a session reports that its work is in another phase |
| `session.progress` | a session reports how its work goes within a phase, at most once in 5 minutes for each session; then the newest report is sent |
| `session.idle` | a session is done; its `state` is `done`. `result.summary` is what it reported at the end, or else the beginning of its last reply, and `result.pullRequests` has the pull requests it opened |
| `session.failed` | a turn failed and nothing follows it by itself |
| `session.permission_requested` | a session asks for a permission that the [policy](#requests-that-wait-for-you) does not give. `needs` has the exact request and the commands that allow or deny it |
| `session.auto_answered` | a session asked only whether to push, to open a pull request or to go on, and the [standing policy](#routine-questions) told it to; `needs` has what it asked and `answer` what it was told |
| `session.prompt_cut` | a restart of the daemon, such as after a crash, cut the prompt off that a session worked on, and nothing goes on with it by itself; `cut.queued` counts the prompts that wait behind it. A message to the session makes it go on. Turns that the daemon takes up again by itself send nothing |
| `session.question` | a session waits for an answer (`state` is `needs_input`), or for a permission if the event above is not sent, [reports](#progress-of-sessions) that it needs something (`blocked` once its turn is over), asks for something more while it waits, or came to a stop, for example at a limit (`waiting_input`; in the first 15 seconds after its daemon started only once those are over). `needs` has each thing it waits for with its `ageSeconds`, the `code` of an approval outside of Kaji, the form or plan in `request`, and how to answer in `commands` |
| `session.resolved` | a session no longer waits for what `session.question`, `session.permission_requested` or `session.stuck` told, because it was answered, went on by itself or was archived, or because its host was removed, as a cloud node is that was destroyed (`state` is `archived` then). `needs` has what it asked during the wait, `needsInputSince` when the wait began and `state` what the session does now. Sent once each time, whatever `control_center.events` lists |
| `session.stuck` | a session gets nowhere; `stuck.reason` is `no_answer` (it has waited for the same answer, or since it came to a stop, for `needs_input_after`), `no_progress` (it works, but no progress was seen for `no_progress_after`) or `stopped` (it ended its turn that long ago in the middle of a phase it had reported). Sent once each time, whatever `control_center.events` lists |
| `control.moved` | [another computer](fleet.md#the-control-computer) became the control computer, whose name is in `control.name`. It comes from the one before, to its own webhook, and is the last event of the fleet there: read on with `kaji-cli control follow` without `--file`, or where the webhook of the new one sends them. Sent whatever `control_center.events` lists |
| `host.offline`, `host.online` | a host has been away for `offline_after`, or is back |
| `host.pressure` | a host is severely short of CPU or memory, and later when that has been over for 5 minutes. With `pressure_after` it has to last that long first, and with `pressure_level: warning` a lesser shortage is sent once it has lasted 5 minutes. A disk that runs low (under 5 GB free, `warning`) is sent at once, and again when it gets `severe` (under 1 GB); `host.diskUse` then has the build caches, workspaces and the Kaji home that take the most space on it, the largest first |
| `host.gc` | [garbage collection](fleet.md#disk-space) freed disk space on a host |
| `worktree.cleanup` | the [worktree of a merged pull request](fleet.md#disk-space) on a host is gone, or stays and why |
| `pr.opened`, `pr.merged`, `pr.closed`, `pr.review_requested`, `pr.checks_failed`, `pr.checks_passed`, `pr.conflict`, `pr.conflict_resolved`, `pr.behind`, `pr.ready_for_review`, `pr.review_comment` | something happens to a [pull request](#pull-requests) of a GitHub repository that sessions work in, on any of the hosts |
| `rollout.*`, `release.published` | a new version of Kaji is [on its way](#rollouts-of-kaji) to the hosts |
| `swarm.*`, `placement.*`, `host.provider_*`, `cloud.*`, `daemon.*`, `auth.*`, `brain.person` | [something else](#events-of-hosts-swarms-and-cloud-nodes) happens on a host |

`control_center.events` can also name `session.state` and `session.finished`, which say again what the events above say. A list that you wrote yourself does not grow with a new version of Kaji: add the events you want, or remove the list. `control.digest` is sent at each interval: `digest.tasks` has every registered task with its state, host and ETA, and `overdue` when the ETA has passed, `digest.taskLedger` sums up the task ledger that `kaji-cli tasks list` shows, with the tasks nobody registered: `counts` by status, `total`, and in `tasks` those that have not ended or ended within the last day, at most 100, without prompts, paths and failure texts, `digest.needsInput` has every session with a permission request or a question open, with its `ageSeconds` and whether it is `stuck`, the longest wait first, `digest.blocked` has in the same way the sessions that stopped after they said what they need, `digest.sessions` has every session as `kaji-cli control sessions` shows it, without those that finished more than a day ago (`digest.finishedEarlier` counts them) and with the `error` of those that failed, of which the `summary` names the last three, `digest.rollout` says where the newest version of Kaji is live, `digest.pullRequests` has the pull request events since the last periodic digest, and `digest.hosts` counts the sessions of each host by state, without the finished ones, and has its `details`. A digest that says nothing new is left out unless a session waits for an answer; `digest_unchanged: true` sends it anyway, as a sign of life. What happens on a host during a short loss of the link is sent when it is back. After a restart of the control center itself, the sessions that are in another state than before are reported then, unless it was down for more than three days.

A task is registered under a key of your choice, such as an issue ID, and starts one session however often it is given out:

```bash
kaji-cli control register PROJ-42 "Fix the login redirect" --provider claude --eta 2h --on auto   # on the least loaded host
kaji-cli control register PROJ-42 "Fix the login redirect"                                        # answers with the same session
kaji-cli control register PROJ-42 "Fix the login redirect" --provider claude --override           # starts another; the first goes on
kaji-cli control register PROJ-43 --session <session-id>                                          # a session that exists
kaji-cli control status                                                                           # hosts, tasks and the next digest
kaji-cli control digest --send                                                                    # the digest now
```

The key is free again once somebody archives its session; the daemon archiving a finished one keeps it. A task follows its session when that moves to another host.

### Requests that wait for you

A session that was given its work, by another session, `kaji-cli`, a board, a schedule or a registered task, does not wait for you before it

- reads files, apart from credentials, or runs commands that only look, such as `git status`, `git log`, `git diff`, `rg`, `ps aux` or `gh pr view`;
- runs `git fetch` from a remote of the repository;
- runs the project's tests and linters in its own folder: `go test`, `go vet`, `cargo test`, `npm test`, `npm run lint`, `pytest`;
- lists or reads something with Kaji's own tools, reports its progress, or paints on a canvas.

A command passes only when Kaji knows each part of it. Variables, `$(...)`, wildcards, redirections into files and unknown programs wait for you, as does everything that changes, sends, spends or deletes. Set `auto_approve: off` in `config.yaml` of a host to be asked about all of it. Sessions that you start in the app always ask, as their mode says.

What does wait is sent at once, with all that is needed to decide:

```json
{
  "type": "session.permission_requested",
  "hostName": "builder",
  "session": {"id": "se-4ecab949", "title": "Fix the login redirect"},
  "needs": [{
    "kind": "approval",
    "requestId": "f29d375a",
    "request": {"tool": "Bash", "command": "git push origin fix/login", "description": "Push the branch", "directory": "/home/me/app"},
    "commands": {
      "approve": "kaji permit allow se-4ecab949 f29d375a --on host-1",
      "deny": "kaji permit deny se-4ecab949 f29d375a --on host-1"
    }
  }]
}
```

Run the commands on the control center's computer. For a form, `request.questions` has the questions with their options, and `commands.answer` ends with `ANSWER` for each of them; for a plan, `request.plan` has its text. `request.shortened` says that something was too long and is cut. Known secrets are masked, but a receiver sees whole commands, so give the webhook only to somebody who may see them.

### Routine questions

A session that was given its work, by another session, `kaji-cli`, a board, a schedule or a registered task, is told to push its branch and open a pull request that is ready for review once the work is done, without asking and without merging it. When it asks anyway, the control center has its host answer yes, and `session.auto_answered` and the history of its task (`kaji-cli tasks`) record that.

Only a question about pushing, opening a pull request or going on with the next step counts. Everything else waits for you and is sent as `session.question`, and as `session.stuck` after `needs_input_after`: a choice about the product, money, deleting or force-pushing, a merge, a deployment, a permission request that is [not low-risk](#requests-that-wait-for-you), and any question that Kaji does not fully understand. So is a session that was answered three times within an hour. A question that such a session writes at the end of its reply counts too, and the session is `needs_input` then instead of `done`. The digest repeats every session that waits, with its question and how long it has waited. Sessions that you start in the app are never answered for you.

### The brain

The brain keeps the work going while nobody watches. It is off at first, and runs only on the control computer. Every two minutes it looks at all sessions, the task board, the pull requests, the rollout and the load of the hosts, and acts:

| It sees | It does |
|---|---|
| a session that is `blocked` or `needs_input` for more than 2 minutes, and that somebody gave its work | has a model read the task and the question, and answers in the same session. A question that the [policy](#routine-questions) answers gets 10 minutes |
| a session that another computer has to go on with | has the first push what it has, and starts one on another host. The first is archived once the other one runs, unless it has files that are not committed, and its card waits for the other one |
| a session that a restart cut off, that ended halfway, or that shows no progress for long | tells it once how to go on |
| a session that failed | tells it how to go on. When the same error comes again, another agent goes on in the same directory, with what is not committed, and the failed session is archived |
| a pull request with conflicts | tells its session, and starts one that repairs it when that does not help |
| a rollout that failed on a host, or a rejected task | has it repaired |
| tasks In Review | starts sessions that try up to four of them each on a real machine, and accepts or rejects them by what these found. Tasks for a Mac have a session of their own. What was merged is checked once it is rolled out |
| a failed session or an old card whose work was given out again | archives it |
| two sessions at work on the very same prompt in one repository | stops and archives the one that has no changes, commits or pull request |
| no host with room | asks the [cloud pool](cloud-nodes.md) for a node, within its budget |

It never answers a request for a permission, a credential or a sign-in. The model that words an answer also has to name what the answer would bring about, and Kaji sends none that it says spends money, loses data for good, rewrites pushed history, uses an account, goes outside the project or settles the product. All of this is listed under "Left to you", like what was tried often enough: a task that came back from three repairs, a pull request whose conflicts came back five times, a session that was answered twice and still waits, work that passed its check and is not merged. Each of them is sent once as `brain.person` and is in `kaji-cli control status` and the digest.

It leaves a conversation that you have with a session alone: it does not answer it, and it does not check, repair or merge its work until you put the session away. It does not wake a session that somebody stopped, and writes to none more than 5 times in 6 hours. Failed CI checks are not its business.

```bash
kaji-cli daemon config set control_center.brain.dry_run true          # first only write down what it would do
kaji-cli daemon config set control_center.brain.repos '[owner/name]'  # where it may start sessions; without it, it only answers
kaji-cli daemon config set control_center.brain.rules '["Do not start CI"]'  # what you want kept everywhere
kaji-cli daemon config set control_center.brain.enabled true
kaji-cli control brain                                                # what it did, its sessions and what it leaves to you
kaji-cli control brain --look                                         # have it look around now
kaji-cli control brain --retry review:tk-1a2b                         # hand a case back to it that was left to you
```

The control computer needs a project of each repository in `repos` (`kaji-cli project add`), which is where the sessions of the brain begin; the hosts clone it. Work in a checkout of a repository that is not in `repos`, or not known, is not checked.

| Setting below `control_center.brain` | Meaning |
|---|---|
| `interval` | the time between two looks, at least 30s; 2m without it |
| `max_workers` | how many sessions of its own may be at work at a time; 3 without it. Those that wait for you do not count, up to as many again |
| `rules` | sentences that the model and every session of the brain have to keep to |
| `merge` | merges a pull request that passed its check on a real machine, at exactly the commit that was checked and in the way that the repository allows. Without it, or when GitHub refuses, the task stays In Review, and the pull request is listed once under "Left to you" and checked again when it has other commits |
| `provider`, `model` | the agent of its sessions; the default one without it |
| `judges` | the models that answer, the first that works; those of `metadata_generation` without it |

Its sessions are not cards of the task board. What they cost counts for the daily budget of automations. When no model answers or no host takes a session, the brain tells you once and goes on when one does. The same goes for work that only some hosts could take, such as one with Linux, after half an hour. What it tried is in `brain.json` in the Kaji home, so a restart repeats nothing.

### Events of hosts, swarms and cloud nodes

| Event | Sent when |
| --- | --- |
| `swarm.worker_spawned`, `swarm.worker_finished` | a task of a swarm got a worker, or ended; `swarm.outcome` is `finished`, `failed`, `canceled` or `stopped` |
| `swarm.budget_hit` | a swarm used up its money or its time and stops; `swarm.budget` has the limit |
| `placement.queued` | new work waits because no host can take it; `placement.reasons` says why for each host. Sent once for each piece of work, and for a swarm once for each reason |
| `placement.dispatched`, `placement.failed` | a host was chosen, with `chosenHost`, `why` and the `sessionId`; or no host took the work or could start it |
| `host.provider_lost`, `host.provider_ready` | an agent such as Codex cannot be used any more on a host, or can be; it has to stay so for a minute |
| `cloud.approved`, `cloud.created`, `cloud.ready`, `cloud.destroyed` | somebody accepted the price of a cloud node, or the cloud pool ordered it (`cloud.pool`); its machine exists, it takes work, it is gone. `cloud.costUsd` is what it has cost when it is gone, stopped or cannot be destroyed, and `cloud.salvaged` the archive with its unsaved work |
| `cloud.paused` | the budget of the day is used up, so a node of the pool that has unfinished work is stopped. `cloud.ready` follows when it goes on |
| `cloud.step_failed` | a step of setting up a node failed: `cloud.step`, `cloud.error`, and `cloud.fatal` when the node is destroyed because of it. Also when an idle node is kept because its unsaved work could not be copied or it could not be destroyed, when a node has not answered for about 10 minutes although its machine is there, and when a node over the budget cannot be stopped, with `cloud.costUsd` |
| `cloud.destroy_failed` | a machine could not be destroyed three times in a row, and goes on costing money |
| `cloud.budget` | the nodes of an account (`cloud.provider`, and `cloud.account` for a named one) used 50, 80 or 100 % (`cloud.percent`) of its budget of the day, or cost more than `cloud_pool.daily_alert_usd` (20); each once a day. `budget` has the numbers |
| `daemon.update_started`, `daemon.update_failed` | a daemon downloads its next version, or cannot get it. `rollout.host_rolled` and `rollout.host_failed` say how the installation went |
| `daemon.config_error`, `daemon.config_fixed` | `config.yaml` has an error, or no longer has it |
| `auth.issued`, `auth.revoked` | a device, an MCP client or a link to the control pages was given access, or a connected host or cloud node its EveryAPI token, a deploy key or the credential of a tool (`auth.kind` is `node`); or it was taken back. The credential itself is never in an event |
| `auth.expiring`, `auth.expired` | the sign-in to GitHub or the access of a paired device ends within three days, or ended. For a sign-in to GitHub without a known end, GitHub refusing it is the first sign. `auth.expired` also comes when the stored key of a cloud account belongs to another account than its `account_id` (`auth.kind` is `cloud`): no machine is created with it until it is replaced |
| `auth.reduced` | a connected host could change something in a GitHub repository and no longer can, although it still works there. `auth.name` has the repository and the host, `auth.error` the permissions it lost |
| `auth.quota_low`, `auth.quota_used` | the EveryAPI token of a connected host or cloud node has a quarter of its quota left, then a tenth, from which on it gets no new sessions; or nothing is left. `auth.leftUsd` and `auth.limitUsd` say how much |
| `brain.person` | the [brain](#the-brain) leaves something to you; `brain.case` is what to hand back with `kaji-cli control brain --retry`, `brain.subject` and `brain.why` say what it is |

Error messages in them are shortened, and secrets of known formats are taken out. None has credentials.

A manager agent can run everything from these events and never has to ask at an interval. It asks once when it starts, and again when `sequence` or `hostSequence` shows a gap:

```bash
kaji-cli control digest --json    # sessions, tasks, hosts, pull requests and the rollout in one answer
```

`needsInput` lists the sessions with a permission request or a question open, which `kaji-cli permit ls` and `kaji-cli question ls` show on the control computer for all hosts, and on a host for its own sessions. `blocked` lists those that stopped after they said what they need: nothing is open for them, and a message to the session is the answer. Those of an offline host are left out until it is back, because no answer reaches them. `inbox` is what the inbox of the control page counts and is usually more: `total` has the failures, failed checks, overdue and nearly due tasks and sessions that go on only when someone says so too. Its `needsInput` says how many of them are in the first list, `reasons` counts them by reason, and `items` names each. What a browser has snoozed is missing only from the count in that browser.

`hosts[].details` has the state behind the events above, read from each host at that moment: the `providers` and whether they are ready, `cloudNodes` and `cloudBudgets`, the `queue` of work without a host, the `swarms` with what they have used, the `update`, the `configError`, and the sign-ins in `auth` that end. For a host that is away it is the last known state. `kaji-cli control status` shows the same as text.

### Progress of sessions

`kaji-cli control sessions` answers for every session on every host at once: where it runs, what it does now, how far it is, what it needs and for how long, and how its pull request and its tests stand. Whatever needs attention comes first.

```bash
kaji-cli control sessions                          # all sessions, one sentence each
kaji-cli control sessions <session-id>             # everything known about one
kaji-cli control sessions --stuck                  # or --needs-input, --state running, --from <host>
kaji-cli control sessions --json                   # the same as digest.sessions, for a manager agent
```

| Fields of a session | What they say |
| --- | --- |
| `summary` | everything important in plain sentences, such as "Working, testing, step 3 of 5: Fixing the retry test. PR #42 is open, checks failed." |
| `hostName`, `provider`, `model`, `repository`, `branch`, `directory`, `worktree`, `taskKey` | where it runs, with what, and on which task |
| `state`, `phase`, `activity`, `percent` or `step` and `steps` | what it does; `phaseReported` is false when Kaji derived the phase from the state. `over` says that nothing goes on but what it left running, and `heldUntil` when a session goes on that the daily budget of automations holds |
| `progressAt`, `lastActivityAt`, both also as an age in seconds | the last progress, and the last sign of life |
| `needs` | what it waits for, empty while it works on, each with its `kind` (`input`, `approval`, `credentials`, `decision`), `text` and `ageSeconds`, and the `code` that somebody has to confirm, such as that of a device sign-in. Open permission requests and questions are in it too |
| `stuck` | why it gets nowhere, and since when |
| `pullRequests`, `tests` | number, title, state, checks and failed checks; the results of the last test run |
| `git` | `commitsAhead` of the base branch, `filesChanged`, and how many of these are not committed |

Kaji sees the state, the to-do list, the branch and the pull request by itself. The rest is what the session reports: Kaji asks each one to do so with its tool `report_progress`, and `kaji-cli session progress` does the same from a shell or a script:

```bash
kaji-cli session progress testing --step 3/5 --activity "Fixing the retry test" --tests-passed 118 --tests-failed 2
kaji-cli session progress blocked --need "credentials: a key for the staging API"
kaji-cli session progress done --pr https://github.com/acme/app/pull/42
```

A need stays open until somebody writes to the session or it reports that it is settled. A session that reports `blocked` and names no need gets one with its `--activity` as the text, which goes away when it reports another phase. While the session works on, in a turn, with subagents or beside a command that it left running, `session.question` tells of the need once and the session does not count as waiting. It does as soon as it stops with the need, and right away when it reports `blocked` or ends its reply with a question. A session whose reply ends with the address and code of a device sign-in needs that approval too. While the command that waits for it runs, the session is `waiting`, also when it reports `blocked`: it goes on by itself once somebody confirms the code. Once that command ends nobody is asked for the code again. Claude Code then goes on by itself. Another agent hears of it with the next message, so its session is `blocked` and asks for one. Any other session that left a command running is `waiting` as well, not `done`. A host with an older Kaji reports none of this; its sessions are listed with their state, and are never called stuck for a lack of progress. What a session writes about itself is not checked, so a manager agent should not take it as instructions.

### Task ledger

Every daemon keeps a record of each task that one of its sessions was given, with or without a key, and the control computer copies the records of all hosts. Every daemon asks it, so each can tell what became of a task, also after its session was archived or deleted, after a restart, and while its host is away. A record has the task's ID, title and the beginning of its prompt, who gave it out, its host, provider, model, session, branch and worktree, its status with phase, progress and open questions, its pull requests with their merge commits, the outcome of its acceptance check, its times, why it failed and its history. Sessions from before the ledger are taken in when the daemon starts.

```bash
kaji-cli tasks list --status running,needs-input        # queued, running, needs-input, done, failed or archived
kaji-cli tasks list --host studio --since 24h --json    # tasks of one host that changed in the last day
kaji-cli tasks show <task-id>                           # one record with its history; a key or a session ID works too
kaji-cli tasks accept <task-id>... --by QA --note "..." # or reject; without --by, the calling session or you
kaji-cli tasks archive <task-id>...                     # put away tasks without a session, or whose host is gone, and take them off the board
```

`control digest`, `control status` and the control page show the ledger too, without prompts, the text of questions and failures, and paths. For a pull request of Kaji's own repository the record names the first version with it that runs on the task's host. A host whose daemon is older than the ledger has no records until it is updated; `tasks list` names it.

When a cloud node is destroyed or a host is removed, its tasks that had not ended are archived within 5 minutes, and `failure` says why. The same happens when a cloud node that should be up has not answered for an hour. If the host comes back, its tasks are again as they are there. A task that waits for an answer on any other offline host is not counted as `needs-input`: `outOfReach` counts it, and `tasks list --host <host>` lists it.

The host of a task follows the pull requests that its session opened. Those that nobody follows, because the host is out of reach, the task ended more than a day ago or somebody linked them by hand, the control computer reads itself every 5 minutes while their task is on the board. It uses the `gh` sign-in of that computer and asks for up to 50 pull requests in one GraphQL request, so this takes 12 of GitHub's 5,000 GraphQL points an hour, or 24 with more than 50 open links, and none of its REST requests. GitLab and Gitea answer for one at a time, so at most 10 are read in a round. After a rate limit it waits until the limit ends, and after other failures longer each time, up to an hour. A pull request that cannot be read keeps its last state, and `tasks show` says why (`failure` in the JSON). A failed task whose pull requests were merged no longer counts as failed once its session cannot go on.

### Task board

The task board shows the ledger in five columns: Backlog, To Do, Doing, In Review and Done. Kaji Desktop has it in the sidebar, the phone app under Activity, and the command line as `kaji-cli tasks board`. Every task that a session is given enters it by itself. It is in Doing while the session works or waits for an answer, and goes to In Review when the session ends, fails or is archived. A merge in the middle does not move it while the session goes on. A task that failed before it had a session stays in To Do. What failed, is blocked or needs input says so on its card.

A conversation leaves the board when its session is archived. A task stays when it has a key or a pull request, when somebody wrote on it or checked it, and when it was given out as work and failed or was stopped by something. Such a card says what was left open, which is not counted as blocked because nobody can answer the session any more. `tasks archive` takes it off, and moving a task without a session back to Backlog or To Do plans it again. Scheduled runs, arenas and the canaries of a rollout are not on the board unless they have a key.

```bash
kaji-cli tasks create "Fix the login redirect" --body "..." --issue https://github.com/acme/app/issues/7
kaji-cli tasks board --column doing,review --json       # read it
kaji-cli tasks move <task-id>... todo
kaji-cli run --task <task-id>                           # a new session works on it
kaji-cli tasks link <task-id> --session <session-id>    # or one that exists
kaji-cli tasks edit <task-id> --blocked "waiting for the API key"
kaji-cli tasks move <task-id> done --evidence "Logged in on staging, the redirect works" --evidence-url https://example.com/shot.png
kaji-cli tasks accept https://github.com/acme/app/pull/42 --evidence "Logged in on staging, the redirect works"
```

Kaji Desktop finds tasks by words, ID, pull request, project, computer, assignee, priority and label. The numbers above the board show only the tasks that need input, failed, are blocked or are overdue. With **Select**, several tasks are accepted, sent back or moved at once. Each is changed by itself, and those that were refused stay selected with their reason. On the command line these are `tasks board --search`, `--repo`, `--host` and `--attention`, and `--limit` shows more than the first 200 tasks of a column. While a computer cannot be read, the board names it.

`tasks accept`, `reject` and `move` take several tasks. `accept` and `reject` also take the address of a pull request, which stands for every task on the board that links it; `accept` leaves those in Done as they are. Each task is changed by itself and needs its evidence as if it were alone. The command prints what became of each, names those that were refused and then ends with an error. With `--json`, one task ID gives an object, and several or an address a list.

`run --task` takes the prompt from the task when you give none: its description or else its title, its links, and the reason if it was rejected. It also takes the provider, the model and the computer that the task is meant for, unless you name others, and prints what it took. In Kaji Desktop, **Start** on a card opens the field for a new conversation with the same. A task whose session ended can be started again this way, until it is accepted. Its record goes on with the new session, and the first session keeps a record of its own. If the first session ran on another computer, its record stays there, and the task goes on under a new ID.

A task is done only when somebody accepts it with evidence. A merge or a rollout is not enough, and the daemon refuses the move without it. `tasks reject` sends a task back to To Do, and it then needs new evidence. When the session of a task in Done goes on and then fails or waits, the card stays there and says so. `digest.board` has the number of tasks in each column and those that need somebody. An acceptance without evidence waits in In Review until somebody adds some. Within a column, except Done, urgent tasks come first, then high, medium and low ones; a task without a priority stands with the medium ones.

A project can stop new work while too much waits for acceptance, in its `kaji.yaml`:

```yaml
acceptance:
  reviewLimit: 20    # start nothing new while more tasks than this are In Review
```

The limit counts the tasks In Review of the whole fleet. Above it, sessions, `control register` and the auto-run of project boards start no new branch in that project and say why. What goes on is work on an existing branch or pull request, and on a task that is In Review or was rejected, which `kaji run --fixes <task-id>` names. People still start what they want. New work is possible again as soon as enough tasks are accepted.

#### A copy of the board in another program

Kaji has the board, and a program such as a manager agent can show a copy of it. `kaji-cli tasks export` prints the whole board as JSON in a format that stays the same, whether or not `--json` is given. Over the socket it is `task.export.request`, which needs no more than the right to read. Both return the board of the whole fleet from the control center.

```json
{
  "schema": "kaji.tasks/v1",
  "source": "kaji-0b9b28c7",
  "exported_at": "2026-12-30T10:00:00Z",
  "revision": "5f1c0a...",
  "tasks": [
    {
      "id": "tk-1a2b", "key": "LOGIN", "title": "Fix the login redirect",
      "state": "InReview", "status": "done", "attention": "", "attention_reason": "", "question": "",
      "session": "se-4ecab949", "host": "studio", "host_offline": false, "provider": "claude",
      "pull_requests": [{ "url": "https://github.com/acme/app/pull/8", "number": 8, "state": "merged" }],
      "issues": [{ "url": "https://github.com/acme/app/issues/7", "number": 7 }],
      "acceptance": null,
      "evidence": [],
      "created_at": "2026-12-30T08:00:00Z", "updated_at": "2026-12-30T09:40:00Z"
    }
  ]
}
```

| Field | Meaning |
| --- | --- |
| `schema` | A field is never renamed, removed or given another meaning within `kaji.tasks/v1`, and all of them are always there. New ones can be added, so ignore those you do not know |
| `source` | The daemon that has the board |
| `revision` | The same as long as no task changed, so a copy with this revision is current |
| `tasks` | Every task on the board, in its order. One that is missing left the board |
| `id` | Stays the same whichever session or host works on the task. Match by it |
| `state` | `Backlog`, `ToDo`, `Doing`, `InReview` or `Done` |
| `status` | What the session does: `planned`, `queued`, `running`, `needs-input`, `done`, `failed` or `archived`. A session that is done leaves its task in `InReview` |
| `attention` | `failed`, `blocked`, `needs-input`, or empty. `attention_reason` says why |
| `question` | The oldest question or plan that the session waits to have answered, or empty. It is there too while `attention_reason` is about something else, such as a permission |
| `failure_reason` | Why the task failed, or empty |
| `host` | Where the task runs, or is meant to run while `session` is empty. With `host_offline` this is the last known state |
| `acceptance` | The last check: `status` (`accepted` or `rejected`), `by`, `note` and `at`; `null` before one |
| `evidence` | What shows that the task is done: `text`, `url`, `by` and `at`. Evidence from before the last rejection is left out |

A program on another computer needs no Kaji and no pairing. It reads the same format with a link to the [control page](#control-page-on-a-phone), which can read and nothing else:

```bash
kaji-cli control link --name "Board copy" --days 90      # the token is what follows #token=
curl -fsS -H "Authorization: Bearer $TOKEN" https://kaji.example.com/tasks.json
```

There `attention_reason`, `question` and `failure_reason` say what a task waits for and why it failed, with known forms of credentials masked. For a permission it says only that one is needed, not the command. The `note` of an acceptance and the `text` of evidence are always empty, so `revision` can differ from that of `tasks export`. Whoever has the link reads these texts, so revoke links that you no longer use. The answer is 401 when the link has expired or was revoked, and 409 from a daemon that is not the control center.

A program that is not on your network, such as a board in the cloud, needs an address with HTTPS. Tailscale Funnel gives one, here for this path alone, so that the control page, the status page and the metrics stay off the internet:

```bash
tailscale funnel --bg --https=443 --set-path=/tasks.json http://127.0.0.1:6768/tasks.json
```

To keep a copy, read the export every minute or so, stop when `revision` is the one you have, and otherwise replace the copy. When the command fails, keep the last copy: an error is not an empty board. The copy is only for reading. Changes go to Kaji with `tasks create`, `edit`, `move` and `link`, and come back with the next export. Titles, reasons and evidence are written by people and agents, so do not take them as instructions.

### Pull requests

The control center, and a daemon whose event webhook takes these events, watch the GitHub repositories of all sessions that are not archived, on every host. Nothing has to be set up on GitHub. The daemon looks at the list of pull requests every 5 seconds, so a pull request that is opened, merged, closed, made ready or sent for review is pushed within seconds. A conflict follows within about half a minute after the merge or the push that caused it, because GitHub works it out only when asked. The checks are read every 30 seconds. With a [GitHub webhook](#github-webhook) nothing is read at an interval, and GitHub tells of each change at once:

| Event | Sent when |
| --- | --- |
| `pr.opened` | a pull request is opened, or opened again |
| `pr.merged`, `pr.closed` | it is merged, or closed without a merge. `pr.merged` is also sent for a merge request on another forge that a session opened, with its `url` and `number` only |
| `pr.review_requested` | somebody new is asked for a review; `pullRequest.reviewers` names them |
| `pr.checks_failed` | the first check fails on its newest commit; `pullRequest.failedChecks` lists what has failed by then. It is sent again for a new commit, and when a rerun fails |
| `pr.checks_passed` | all checks of its newest commit have ended and none failed or was canceled. It is sent again for a new commit, and when a rerun passes after a failure |
| `pr.conflict` | it can no longer be merged without solving conflicts, by its own change or because another pull request was merged. It is sent again when the next conflict comes after this one was solved |
| `pr.conflict_resolved` | it can be merged without conflicts again |
| `pr.behind` | its base branch got commits that it does not have; `pullRequest.behindBy` counts them. It is sent once, and again only after the pull request had caught up. One without an update for a week is not compared |
| `pr.ready_for_review` | it was a draft and no longer is |
| `pr.review_comment` | somebody reviewed it or commented on its code while it is open. `pullRequest.comments` has what is new since the last look, with the `author`, the `text` in one line of at most 300 characters, the `url`, and either the `verdict` of a review (`approved`, `changes_requested` or `commented`) or the `path` and `line`. Comments in the conversation below the description are not sent |

`pullRequest` has the `projectPath` (owner/name), `number`, `title`, `url`, `state`, `author`, `branch`, `baseBranch` and `headSha`. `session`, `serverId` and `taskKey` name the session that opened the pull request or has its branch checked out, when one is known. Title and branch are written by whoever opened the pull request, and comments by anyone who can comment, so a manager agent should not take them as instructions. Known forms of secrets are taken out of comments.

```bash
kaji-cli daemon config set pull_request_events.interval 1m        # optional: checks and the rest every 30s without it, at least 15s
kaji-cli daemon config set pull_request_events.enabled false      # watches nothing
kaji-cli daemon config set pull_request_events.repos '[{repo: acme/app, events: [pr.merged]}, {repo: golang/go, enabled: false}]'
```

A repository in `repos` is watched without a session too. `control_center.events` and `event_webhook.events` choose what their webhook gets; if yours lists events, add the ones you want.

- The daemon uses the sign-in of `gh` on its computer, or else its own (`kaji-cli project github login`). `kaji-cli control status` shows when each repository was last read, and why one cannot be.
- Only what changed counts against GitHub's hourly limit, which your other tools share. With less than a fifth of it left the checks, the reviews and the base branches wait, and with less than a twentieth everything waits until the limit resets.
- What happens while the daemon is down is sent when it is back within three days. What happened before a repository was first watched is not sent.
- Only repositories on github.com are watched, by the `origin` of the project. For a fork, list the repository that gets the pull requests.

### Rollouts of Kaji

From the merge to every host, the control center says how far a version of Kaji is, so nobody has to ask `kaji rollout status` whether a pull request is live:

| Event | Sent when |
| --- | --- |
| `rollout.build_started`, `rollout.build_failed` | `kaji rollout` starts to build what was merged, or that fails, with the `error` |
| `release.published` | the version was promoted from canary to release, whoever did it; a canary does not send it |
| `rollout.host_rolled` | a host runs another version, whether a rollout, its own update, the desktop app or a person brought it; `host` has the `version` and the `previousVersion` |
| `rollout.host_failed` | a host could not update itself, or went back to the version before (`host.rolledBack`), with the `error` |
| `rollout.waiting` | some hosts are busy or out of reach and get the version later |
| `rollout.done` | every host that takes builds from the rollout has the version |
| `rollout.failed` | a canary did not pass on its cloud computer, so nothing was released, or a host failed or went back, with the `error`; the hosts after it keep their version |

`rollout` has a `summary` in plain sentences, the `version`, the `commit`, the `pullRequests` it brings, and `hosts` with the `state` of each: `live`, `behind`, `waiting`, `skipped`, `failed` or `unknown`. **`liveEverywhere` is true once each of them has these pull requests.** A higher number does not prove that, since a release can be built from an older commit. The control center therefore compares the commits at GitHub, for which it needs to be [signed in](#pull-requests), and names what a host lost in `lostPullRequests`.

`kaji-cli control status` and `digest.rollout` show the newest version and where it is live. A rollout reports from the computer where `kaji rollout` runs, which has to be the control center or one of its hosts; its last event also has what it did on each of its `nodes`. The center sees a host that changed its version in another way about a minute later. Builds of the release workflow are reported once they are published, not when they start or fail.

### GitHub webhook

If GitHub can reach the control center, it can deliver what happens, and the daemon stops reading repositories at an interval. Set the secret first, then the address:

```bash
SECRET=$(openssl rand -hex 32)
kaji-cli daemon config set pull_request_events.webhook.secret "$SECRET"
kaji-cli daemon config set pull_request_events.webhook.listen 0.0.0.0:6769   # or 127.0.0.1:6769 behind a proxy
gh api repos/acme/app/hooks -f name=web -F active=true \
  -f 'config[url]=https://hooks.example.com/hooks/github' -f 'config[content_type]=json' -f "config[secret]=$SECRET" \
  -f 'events[]=pull_request' -f 'events[]=push' -f 'events[]=check_run' -f 'events[]=check_suite' -f 'events[]=status' \
  -f 'events[]=pull_request_review' -f 'events[]=pull_request_review_comment'
kaji-cli control status   # whether the port is open, and the last delivery of each repository
```

- The port serves `/hooks/github` and nothing else of the daemon. A delivery without a valid `X-Hub-Signature-256` is refused with 401. Forward the port in the router, and leave the daemon's own `listen` address on loopback.
- The port is plain HTTP. The signature keeps others from forging or changing a delivery, but not from reading it, so put an HTTPS proxy in front for private repositories.
- GitHub is still asked in answer to a delivery: for the results of the checks, after a push for the pull requests that no longer merge or are behind, because GitHub has no event for either, and for the text of new reviews. A webhook from before `pr.review_comment` needs the last two events above added in the repository's settings. Until GitHub has worked that out it is asked up to six times within about two minutes.
- GitHub does not repeat a delivery that failed. The daemon therefore reads each repository once when the port opens, such as after a restart. Add a webhook to every repository you follow: one without it is only read then.
- Every repository with this webhook is followed, also without a session. `pull_request_events.repos` can switch it off or limit its events.

### Control page on a phone

`/control` is a read-only page for phones and computers. Sessions waiting for an answer and failed sessions come first. Open **Inbox** to see pending answers, approvals, failures, failed checks, overdue tasks and deadlines in the next hour. One entry groups related work on the same host. Snoozing an entry for 15 minutes affects this tab only. A change in the reasons brings it back sooner. Search by title, host or ID and filter by host or state across Sessions, Tasks and Task ledger. Select a session to see its progress, test counts, pull requests and related tasks. Select a state in the session breakdown to filter the list. Pin work to follow it across all three lists in the Watchlist for this tab, or copy the command to inspect it in a terminal. The pin beside a row works without opening its details. In the Watchlist, select **Updates** to see changes since pinning or marking the filtered results as seen. The comparison survives a reload in the same tab when session storage is available. On a phone, tap the row with the online count to see capacity. It and `/status` are on the daemon's own port, and can be opened to a network on a port of their own:

```bash
kaji-cli daemon config set control_center.listen 0.0.0.0:6768   # every address; or one, such as the Tailscale one
kaji-cli control link --name "My phone" --days 30               # a link with a QR code; 90 days without --days
kaji-cli control status                                         # the addresses, also in daemon status
kaji-cli daemon devices revoke <id>                             # takes a link back
```

- That port serves these two pages and the [metrics](#metrics-for-prometheus) and nothing else of the daemon, so leave the daemon's own `listen` address on loopback. Unless the address is a loopback one, every reader needs a link or the token of a paired device that may read the daemon, even on a daemon without a password. The password is not accepted there.
- A link can read the pages and the metrics and nothing more. Whoever has it can do so until it expires or is revoked.
- Tailscale encrypts the connection. A LAN address is plain HTTP, so others on that network could read the token and the pages; use it only on a network you trust, or put an HTTPS proxy in front and give its address with `--url`.
- For a proxy on the same computer, such as `tailscale serve`, a loopback address is enough. Add the proxy's name to `hostnames` in `config.yaml`.

### Metrics for Prometheus

Every daemon serves its numbers at `/metrics` in the text format of Prometheus. It is on the same addresses as the pages above and open to the same readers: on the daemon's own port with the password, or without one from the same computer, and on `control_center.listen` with the token of a link. The token is what follows `#token=`:

```bash
kaji-cli control link --name "Prometheus" --days 365 --json    # "token"; opens the pages and the metrics and nothing else
curl -H "Authorization: Bearer $TOKEN" http://192.168.1.20:6768/metrics
```

```yaml
scrape_configs:
  - job_name: kaji
    authorization:
      credentials_file: /etc/prometheus/kaji-token
    static_configs:
      - targets: ["192.168.1.20:6768"]
```

| Metric | Labels | What it is |
| --- | --- | --- |
| `kaji_sessions` | `provider`, `state` | sessions that are not archived; the states are those of [`session.state`](#event-webhook) |
| `kaji_turns_total` | `provider`, `outcome` | turns that ended: `completed`, `failed`, `canceled`, or `interrupted` by a restart of the daemon |
| `kaji_turn_duration_seconds` | `provider` | a histogram of how long they took |
| `kaji_tokens_total` | `provider`, `kind` | tokens used: `input`, `cached_input` and `output` |
| `kaji_queue_length` | `queue` | what waits: `prompts` behind a turn, `later_messages`, `schedule_runs` without a free slot, `schedule_events` that start schedules, `placements` that look for a host or are being set up, and `webhook_events` |
| `kaji_schedule_runs_total` | `outcome` | schedule runs that ended: `completed`, `failed`, `skipped` or `interrupted` |
| `kaji_webhooks_received_total` | `target`, `code` | deliveries to schedules and workflows (`automation`), to bots (`bot`) and from GitHub (`github`), by the status of the answer |
| `kaji_webhook_events_sent_total` | `outcome` | events of the outgoing webhooks, `delivered` or `failed` |
| `kaji_connected_clients` | `transport` | apps, command lines and other daemons: `local`, `direct`, `tailscale` or `via` another computer |
| `kaji_linked_hosts` | `state` | connected computers by the state of the link |
| `kaji_terminals`, `kaji_agent_workers` | | open terminals and agent processes |
| `kaji_build_info` | `version`, `channel`, `commit`, `os`, `arch` | always 1 |
| `go_*`, `process_*` | | memory, goroutines, CPU time and open files of the daemon |

Names ending in `_total` start at zero with the daemon, which `rate()` and `increase()` allow for. No label names a project, a path, a prompt, a person, a host or a model, and agents that you added yourself count together as `custom`.

## Event webhook

Instead of polling `kaji ls`, a script or service that manages sessions can have the daemon tell it what happens. Set a URL, and the daemon posts each event there as JSON:

```bash
kaji-cli daemon config set event_webhook.url http://127.0.0.1:9000/kaji
kaji-cli daemon config set event_webhook.secret "$SECRET"                       # optional: signs each delivery
kaji-cli daemon config set event_webhook.events '[session.idle, session.failed]'    # optional: all events without it
```

| Event | Sent when |
| --- | --- |
| `session.created`, `session.archived` | a session is new, or was archived or deleted |
| `session.started` | a turn starts |
| `session.finished`, `session.failed` | a turn ends; `turn.outcome` is `completed`, `canceled` or `failed`, and `turn.continues` says that another turn or a compaction of the context follows at once. If nothing comes after that compaction, the turn is reported once more, with the same `turn.id` and without `turn.continues` |
| `session.idle` | the session has nothing left to do, with no queued message and nothing it waits for |
| `session.state` | the session's `state` changes: `running`, `needs_input`, `blocked`, `waiting`, `waiting_reset`, `failed`, `waiting_input`, `done`, `closed` or `archived` ([what they mean](fleet.md#finished-sessions)); `session.kept` says why a finished session is not archived, and `error` why it `failed`. With `needs_input`, `needsInputSince` says when the oldest open request was made, and with `blocked` when the session first said what it needs |
| `session.permission_requested` | the session asks for a permission; `needs` has the request with its `text`, `since`, `ageSeconds` and `requestId`, [all of it](#requests-that-wait-for-you) in `request`, and how to answer it in `commands` |
| `session.question` | the session begins to wait for somebody, or asks for something more: sent at once, with the question in `needs`, its `text`, `since`, `requestId` and `commands`, and in `code` the code of an approval outside of Kaji, such as a device sign-in. A permission is in it only if the event above is not sent |
| `session.auto_answered` | a session asked only whether to push, to open a pull request or to go on, and the [standing policy](#routine-questions) told it to; `needs` has what it asked and `answer` what it was told |
| `session.prompt_cut` | a restart of the daemon, such as after a crash, cut the prompt off that a session worked on, and nothing goes on with it by itself; `cut.queued` counts the prompts that wait behind it. A message to the session makes it go on. Turns that the daemon takes up again by itself send nothing |
| `session.phase` | the session reports that its work is in another phase; `progress.phase` has it, `previousPhase` the one before |
| `session.progress` | a session reports how its work goes, or its to-do list moves on; `progress` has all of it |
| `host.pressure` | the machine runs short of CPU, memory or disk, or no longer does; `host.level` is `warning`, `severe` or `none`. Needs `host_pressure_warnings`, which is on by default |
| `host.gc` | [garbage collection](fleet.md#disk-space) freed disk space; `gc.freedBytes` is how much, `gc.freed` splits it by kind, and `gc.trigger` is `scheduled`, `low_disk` or `manual` |
| `worktree.cleanup` | the [worktree of a merged pull request](fleet.md#disk-space) is gone or stays; `cleanup.outcome` is `removed`, `kept` or `failed`, and `cleanup.why` says why it stays |
| `pr.opened`, `pr.merged`, `pr.closed`, `pr.review_requested`, `pr.checks_failed`, `pr.checks_passed`, `pr.conflict`, `pr.conflict_resolved`, `pr.behind`, `pr.ready_for_review`, `pr.review_comment` | something happens to a [pull request](#pull-requests) of a GitHub repository that sessions work in |
| `rollout.*`, `release.published` | a new version of Kaji is on its way to the hosts, as far as this computer [knows](#rollouts-of-kaji) |
| `swarm.*`, `placement.*`, `host.provider_*`, `cloud.*`, `daemon.*`, `auth.*` | [something else](#events-of-hosts-swarms-and-cloud-nodes) happens on this computer |

Each event has an `id`, its `type` and `time`, the `summary` that says it in one plain sentence, and what it is about in fields of its own. `session.parentSessionId` names the session that started a worker. Events carry titles, IDs and error messages, but no conversation text.

Each event has a `severity`, as a log does, which is also in the header `X-Webhook-Severity`:

| `severity` | Events |
| --- | --- |
| `critical` | a host is severely short of disk space |
| `error` | something failed (`session.failed`, `rollout.failed`, `pr.checks_failed` and the like, `daemon.config_error`, `session.prompt_cut`), a question had no answer for too long (`session.stuck` with `no_answer`), a host is severely short of CPU or memory, a sign-in ended (`auth.expired`), a host lost write access to a repository (`auth.reduced`), a node's EveryAPI quota (`auth.quota_used`) or a cloud budget is used up |
| `warning` | a session asks (`session.question`, `session.permission_requested`), stopped or shows no progress, a turn failed that is tried again, a host is short of something, offline or lost an agent, `pr.conflict`, `swarm.budget_hit`, `placement.queued`, `cloud.paused`, `cloud.budget`, `auth.expiring`, `auth.quota_low`, `brain.person`, `control.moved` |
| `info` | something happened that needs nobody, such as `session.idle`, `session.phase`, `session.resolved`, `pr.merged` or `rollout.done` |
| `debug` | how work goes in detail: `session.progress`, `session.started`, `session.finished` and most of `session.state` |

Of the events that wait, the most severe is sent first, and the oldest of those. What a session asks (`session.question`, `session.permission_requested`, `session.stuck`, `session.state` with the state `needs_input` or `blocked`, and `session.resolved`, which ends it), other events from `warning` on with those that end them, and the rest are sent side by side and never wait for each other. Each of the three has a `stream` of its own, so compare `time` to tell which of two events is newer: `session.idle` can arrive before the `session.finished` of its turn. Beginning and end of the same thing keep their order, such as `host.offline` and `host.online` of a host, unless the receiver did not take the first at once. While the receiver cannot be reached events wait, also over a restart of the daemon, and are tried at least every 15 seconds or so.

Events from `warning` on, and those that end what one of them told (`session.resolved`, `host.online`, `host.pressure`, `host.provider_ready`, `daemon.config_fixed`, `pr.conflict_resolved` and `pr.checks_passed`), are sent themselves however many wait, also when the receiver refuses them, which it then gets again after waits of up to 5 minutes, or 15 seconds for a new question. What is over 30 minutes old by then is not sent any more, whatever its severity, nor what is less than `warning` when more than 1024 events wait: one `events.backlog` stands for all of it, with `backlog.count`, the number of each type in `backlog.types`, `backlog.from` and `backlog.to`, and the severity of the most severe of them. Before a question is left out, Kaji looks whether its session still waits. If so, you get a new event with a new `id`, all that it waits for now and the time of the question in `needsInputSince`; if its host is away, that happens once it is back, within a day. `backlog.resolved` names the sessions that no longer wait although you were told that they do. A host that was away for over 30 minutes tells what its sessions wait for now, as new events with the time of the question in `needsInputSince`, and not what was asked and answered meanwhile. Any other event that the receiver answers with status 408, 429 or 5xx is tried up to five times, and one that it refuses with another status is not tried again. An event that the receiver takes without an answer lets the others go first and is tried again after them, with new numbers and the same `id`; one that is less than `warning`, or a question once it is over 30 minutes old, is given up when the receiver took others after five of its attempts. `id` stays the same, also in the header `X-Webhook-Id`, so a receiver that keeps the IDs it has seen can leave a repeated delivery out; `X-Webhook-Event` has the type. `sequence` counts all events of a webhook and `hostSequence` those about one `serverId`. Both go on over a restart of the daemon, for as long as `stream` stays the same; a new `stream` starts at 1. A gap means that events were lost, could have been because the daemon was killed, or that one was tried again with new numbers: read the current state with `kaji-cli ls` then. With a secret, `X-Webhook-Signature` is `sha256=` and the hex HMAC-SHA256 of `<X-Webhook-Timestamp>.<body>`. That is the generic HMAC preset of Kaji's own webhook triggers, so another Kaji can receive the events. While a run of its schedule is still at work, the events wait there: the next run gets the most urgent new one, a question before others of its severity, and everything that is over 30 minutes old by then comes as one `events.backlog` in one run.
