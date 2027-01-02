# Cloud nodes

Kaji can create virtual machines in your own account at AWS, Google Cloud, Azure, Alibaba Cloud, Tencent Cloud or Volcengine. Each one runs a Kaji daemon and joins the connected hosts, so placement can put work on it. After 30 minutes without work, the daemon that created it destroys it.

```sh
kaji cloud login aws                       # the daemon stores the credentials encrypted and never returns them
kaji cloud pool enable                     # approve the machine types and the budget, once
kaji run --on auto "Fix the login"         # creates a node when no host has room
kaji cloud list                            # the budget, and what each node is doing and lacks
kaji cloud destroy <node>
```

- Every [account](#several-cloud-accounts) has its own daily budget, 30 USD per UTC day by default (`daily_budget_usd`), and `kaji cloud list` shows what each one spends. A node you approve yourself has to fit into it for whole days. The budget counts list prices; traffic, what agents use at EveryAPI, and nodes without a price in USD are not in it. Disks and addresses count at AWS, Google Cloud and Azure only.
- With the pool enabled, the daemon creates nodes by itself from what the budget has left, up to `cloud_pool.hourly_cap_usd` per hour in all accounts together (unless you set it, the daily budgets of the pool's accounts divided by 24, and at least 3), and shares them between sessions. When the budget is used up it destroys idle nodes, and stops the others until the next day, also an idle one that it could not destroy. `kaji cloud pool` shows every setting with its source, and `kaji daemon config set cloud.aws.daily_budget_usd 10` changes one. Without `cloud_pool.accounts` the pool uses AWS, Google Cloud and Azure, each once you signed in to it with `kaji cloud login`, and leaves out one of which `cloud_pool.types` names no machine. To keep a provider that you signed in to out of the pool, list the others: `kaji daemon config set cloud_pool.accounts '[gcp]'`.
- New nodes go to AWS first, then to Google Cloud, then to Azure: the next provider gets one when the one before has no budget, credentials or machine. `kaji daemon config set cloud_pool.prefer '[azure, gcp]'` changes the order; providers that are not in it come last. With `'[]'` the account with the most budget left goes first, whatever its provider.
- When a zone has no machine of the type left, the node is created in the next zone of the region, and only after the last one at the next provider. A zone or subnet that you choose is the only one tried. At AWS the credentials need `ec2:DescribeInstanceTypeOfferings` for that, which [the policy](#aws) has; without it only the zone that AWS chooses is tried.
- A node without an [image](#images) installs its tools itself, which takes about 4 minutes. `kaji cloud list` shows the tool it is at. When a download or a step hangs, nothing happens for 5 minutes, or it is not done after 12, the machine is replaced once by one in the next zone. The log of the daemon has what the installation printed.
- When a provider has none of the machine type in any zone, or its credentials may not create it, the pool asks the next provider, and then tries the other types of `cloud_pool.types` that cost no more, from 0.08 USD per hour. List only one type of a provider to keep to it.
- `kaji cloud create --repo owner/repo` creates a node now, `--exclusive` one that automatic placement keeps off, for heavy or untrusted work. If the pool does not cover it, the command shows its hourly price and asks. In a script, pass `--max-hourly "0.20 USD"`, or use `kaji cloud quote` and `kaji cloud approve`. Volcengine does not tell its price.
- Google Cloud needs the Compute Engine and Cloud Billing APIs enabled in the project. Without the second one, prices are unknown.
- At AWS, Google Cloud and Azure a node comes with EveryAPI, Claude Code, Codex, Antigravity, Pi, OpenCode, gh, git and the tools of the project's language; see [images](#images). The `kaji` command is on the PATH there, also over SSH. `--repo` clones a repository there, and `--setup`, or `cloud_pool.setup_file` for every node, runs your shell script on the node before it takes work.
- Nodes with these tools and an x86-64 processor also come with Tinydroid and `adb`, in fixed versions with checksums. Nodes that exist already get them within minutes after the daemon that manages them was updated. Turn on the remote desktop of the node (`kaji daemon config set remote_desktop true` there), and `kaji simulator start Tinydroid` works. An `adb` or `tinydroid` that you put into `/usr/local/bin` yourself stays.
- Each node with these tools gets an EveryAPI token of its own, made with the `everyapi` CLI that is signed in on the daemon's computer. The token works only from the node's address, has no spending limit unless `cloud.<provider>.everyapi_quota_usd` sets one in US dollars (-1 for no limit, 0 for no token), ends after 90 days and is revoked with the node. Your account's sign-in never goes to a node.
- A node takes work once at least one agent works on it (`cloud_pool.providers`, the five of EveryAPI by default), and is destroyed with the reason when none does. `kaji cloud list` shows what a ready node lacks.
- A node opens the GitHub repository of its work, and every repository that the work names, as `owner/repo` or by its address, if you have a project of the same owner on the daemon's computer, or your GitHub App is installed on the owner's account. The name alone, without its owner, opens nothing. List private dependencies in `cloud_pool.projects`, which every node clones. Commits on a node carry the `user.name` and `user.email` of the daemon's computer, unless the setup script set others.
- Nodes clone, push, and open and merge pull requests with tokens of a GitHub App of yours, which end after an hour. [Create a GitHub App](https://github.com/settings/apps/new) with the repository permissions Pull requests: write and Contents: write (Workflows: write lets a node push changes to workflows; Checks, Actions and Commit statuses: read let it follow its checks), install it on the repositories, and name it in `config.yaml` on the daemon's computer:

  ```yaml
  cloud_pool:
    github_app:
      id: 123456
      key_file: /home/me/.config/kaji/github-app.pem # chmod 600
  ```

  Git on each node then has a token for each owner, and `gh` one for the owner of the repository which work named last, all of them for the node's repositories only. The daemon's computer needs no `gh` for this. Connected hosts that join the fleet also use this GitHub App automatically (unless `node_credentials.github_app` sets another or `node_credentials.github: off` disables it). To see what it opens, run `gh api installation/repositories` on the node. It has the permissions of the app for code, pull requests, issues, workflows and checks, never for administration or secrets. With Contents: read instead, nodes can neither push nor merge. A token ends after an hour and the daemon replaces it half an hour before, and within minutes after you change the permissions or installations of the app. While the daemon is off for longer than that, nodes cannot push. The app's key stays on the daemon's computer. A repository without the app is named in `missing` of `kaji cloud list --json`.
- Without a GitHub App each node gets a deploy key for each of its repositories, which is removed with it. This needs `gh`, signed in on the daemon's computer with the right to administer them. GitHub mails you about every such key. With an app no node gets one, and nodes that have some use the tokens and keep the keys until they are destroyed.
- Repositories that nodes only have to read, such as private Go modules, go into `cloud_pool.read_repos`. The app has to be installed on them, also in another organization, with Contents: read:

  ```yaml
  cloud_pool:
    read_repos: [acme/private-module]
  ```

  Git and `go build` on each node then read them over https with a token of its own that can write nothing. It works beside the token of `gh`, for several owners at once, and is replaced and revoked in the same way. Nodes that exist already get it within minutes. Every session on every node can read these repositories. Name a repository as `go.mod` does, also when it has moved to another owner or name since: Git asks for it by the old address.
- The default disk of a standard node is sized for its compile load: 40 GB for Ubuntu, the image tools and the free-space reserve, plus 30 GB per `cloud_pool.sessions_per_node` session, and never less than 100 GB, which is also the size at the default of two sessions. A light node has 100 GB and a heavy one at least 160. `kaji cloud create --disk` and `cloud_pool.disk_gb` override it for new nodes; at AWS, Google Cloud and Azure its price counts against the budget. Azure bills disks by fixed sizes, so a node there gets the next one: 128 GB for 100, and 256 GB for 160. Cloud-init expands the root filesystem to the provisioned volume before the node is ready, including when an image was built on a smaller root disk. The daemon checks that, grows the file system itself if it is too small, and gives up the node when that fails; its log has the size and the free space of each new node (`cloud node disk`).
- A disk is not enlarged later. A `cloud_pool.disk_gb` in `config.yaml` is used as it is, also below 100 GB; `kaji cloud pool` shows whether the size comes from there. A node of the pool whose disk is full takes no new work. It is replaced: once it was idle for `cloud_pool.idle_destroy`, its unsaved work is copied as described below and the node destroyed, and waiting work gets a new one.
- A node stays while it runs a session, script or terminal, or has an active schedule, and until it was idle for its idle time, 30 minutes by default. Only turns, scripts, terminals and the like are work: opening, renaming or archiving a session does not start the idle time over, and neither does an update of Kaji. A session with the label `kaji.inspection: true`, for checking a node or accepting work on it, holds the node only while its turn runs. The session history of a node is destroyed with it.
- **A session that waits keeps its node for a day.** That is one with an open question or permission, one that said what it needs or was cut off, one with a paused goal, and one that goes on by itself when its usage limit resets or the time of a message comes. The day counts from the last time something ran on the node, without the time in which the node was stopped, and the node costs its usual price meanwhile. `kaji cloud list` names the sessions. Archive a session that you do not need any more, and the usual idle time applies again. When the budget of the day is used up, such a node of the pool is stopped with its disk instead of destroyed.
- Unsaved work ends up on the daemon's computer: after 30 idle minutes, or the node's idle time if that is longer or a node of the pool has a full disk, and not while a session keeps the node, the daemon copies it to `~/.kaji/cloud-salvage/<node>-<time>.tar.gz`, checks the copy and then destroys the node. Nothing is pushed, and nothing deletes the archives. `README.txt` in one says how to get the work back: commits, uncommitted files and stashes are in a Git bundle for `git fetch`, and what no bundle can hold is there as a copy of its folder. When the copy fails, for example because it is larger than 8 GB, the node stays, `kaji cloud list` says why, and a `cloud.step_failed` event tells you once. The daemon tries again after half an hour, and then less and less often, up to every six hours. Commits whose patches are all in a remote branch already, such as after a rebase merge, are no unsaved work; the node fetches the default branch to find that out. When a session ran in `/tmp`, only the files there that belong to the user of the daemon are copied. Files that Git ignores, such as `.env`, are not copied out of a repository, but a repository inside an ignored folder is, when it has work of its own.
- **An idle node that is kept for too long shows it.** `kaji cloud list` has `OVERDUE by` in the column IDLE, the reason, and what the node has cost so far. `cloud.step_failed` tells you once, with the cost, when the copy fails or the node cannot be destroyed three times in a row.
- **A node that does not answer is not left alone.** After about 10 minutes `cloud.step_failed` tells you once, with the cost. A node of the pool is stopped and started again after about 40 minutes. What was running on it is cut off, its files stay. If it does not come up then, it is stopped between the attempts, for 5 minutes at first and up to an hour later, and costs only its disk meanwhile. One whose machine was shut down in another way is started again too. All this needs an answer from the provider, so nothing happens while the daemon's own computer is offline.
- A node of the pool that never came up stays in `kaji cloud list` for a day with the reason. Others stay until you dismiss them with `kaji cloud destroy`.
- **Only a running daemon destroys its idle nodes.** While it is off, or cannot reach a node that you approved yourself, the machine goes on costing money. `--idle never` turns the automatic destruction off.
- Nodes can work over your Tailscale network instead of the internet: see [In your tailnet](#in-your-tailnet).
- SSH on the node is open to the internet and accepts only the daemon's key. Alibaba Cloud, Tencent Cloud and Volcengine use a security group of yours (`--security-group`), which has to allow port 22 from the daemon. Alibaba Cloud and Volcengine also need a `--subnet`.
- Nodes can also only build and test for agents that stay on your own computers: see [Agents here, builds in the cloud](build-in-the-cloud.md).
- Use credentials that may only manage virtual machines; for AWS there is [a policy](#aws), and for Azure [a role](#azure). Temporary AWS credentials are not supported.

Region, machine type, allowed types, budget and images of each provider are set in `config.yaml` on the daemon's computer:

```sh
kaji daemon config set cloud.gcp.daily_budget_usd 50
kaji daemon config set cloud.gcp.region europe-west4                         # default: asia-northeast1
kaji daemon config set cloud.gcp.allowed_types '[e2-medium, n2-standard-8]'  # "*" allows every type
kaji daemon config set cloud.gcp.image go                                    # for nodes whose project names no image
kaji daemon config set cloud.gcp.everyapi_quota_usd 20                       # limits what the EveryAPI token of a node may spend; default: no limit
```

## In your tailnet

With this, every new node joins your [Tailscale](https://tailscale.com) network by itself and leaves it when it is destroyed. Builds, files and everything else that the daemon does with the node go to its address there.

1. Install Tailscale on the daemon's computer and sign in. The one built into Kaji is not enough.
2. In the [access rules](https://login.tailscale.com/admin/acls) of your tailnet, add the tag and let yourself reach it. Nodes need no access to your other devices:

   ```json
   "tagOwners": {"tag:kaji-node": ["autogroup:admin"]},
   "grants": [{"src": ["autogroup:member"], "dst": ["tag:kaji-node"], "ip": ["tcp:22", "tcp:6767"]}]
   ```

3. Create an [OAuth client](https://login.tailscale.com/admin/settings/oauth) with the scopes **Auth Keys** and **Devices Core**, both for writing, and the tag. Put its secret into a file with `chmod 600`, and name both in `config.yaml`:

   ```yaml
   cloud_pool:
     tailscale:
       client_id: kABC123CNTRL
       secret_file: /home/me/.config/kaji/tailscale-oauth
       tag: tag:kaji-node # the default
   ```

- A node is an ephemeral device called `kaji-node-<id>`. Its key works once and for ten minutes, and the secret of the OAuth client stays on the daemon's computer.
- The public address of a node is used only until it joined. A node that cannot join or does not answer in the tailnet fails with the reason in `kaji cloud list`; its builds never go to the public address instead. When Tailscale is off on the daemon's computer or the OAuth client is refused, no machine is created.
- Tailscale connects the computers directly where it can. Where it cannot, its relays pass on the encrypted traffic, which is slower; `tailscale ping kaji-node-<id>` shows the way.
- Nodes that are up already stay at their public address.

## Machine size

A node is made for one of three tiers of work. Light and heavy work name themselves or are recognized by their prompt; everything else is standard.

| Tier | Machine | Cores, memory | Disk | Machine per hour | With disk and address | Per day | Sessions | Per session and hour |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| light | **Azure `Standard_B2als_v2`** | 2, 4 GB | 100 GB | 0.038 | 0.056 | 1.34 | 1 | 0.056 |
| light | Google Cloud `e2-standard-2` | 2, 8 GB | 100 GB | 0.086 | 0.109 | 2.61 | 1 | 0.109 |
| light | AWS `t3.medium` | 2, 4 GB | 100 GB | 0.054 | 0.073 | 1.74 | 1 | 0.073 |
| standard | **Google Cloud `e2-standard-4`** | 4, 16 GB | 100 GB | 0.172 | 0.195 | 4.68 | 2 | 0.097 |
| standard | Azure `Standard_D4s_v5` | 4, 16 GB | 100 GB | 0.192 | 0.210 | 5.04 | 2 | 0.105 |
| standard | AWS `m7i.xlarge` | 4, 16 GB | 100 GB | 0.260 | 0.279 | 6.69 | 2 | 0.139 |
| heavy | **Google Cloud `e2-standard-8`** | 8, 32 GB | 160 GB | 0.344 | 0.377 | 9.06 | 2 | 0.189 |
| heavy | Azure `Standard_D8s_v5` | 8, 32 GB | 160 GB | 0.384 | 0.415 | 9.97 | 2 | 0.208 |
| heavy | AWS `c7i.2xlarge` | 8, 16 GB | 160 GB | 0.449 | 0.475 | 11.41 | 2 | 0.238 |

Prices are the list prices in US dollars that the pool counts with, for its default regions. Azure bills 128 GB for a disk of 100 and 256 GB for one of 160. The provider that is asked first is bold. The sessions are those that the pool makes a node for: one on a light node, `cloud_pool.sessions_per_node` (2) on a standard one, and two on a heavy one. A standard node with free cores and memory takes a third, which costs less for each. `kaji cloud pool` shows this table for your own settings, `kaji cloud quote` the cost of a session on one node, and `kaji cloud list` that of each node.

The tier of work is, in this order:

1. `kaji run --on auto --tier light|standard|heavy`, `kaji control register --on auto --tier`, or `tier` of the MCP tool `create_session`
2. `cloud.tier` in the project's `kaji.yaml`
3. heavy when the prompt asks for a full or release build, the whole test suite, cross-compiling, an image or installer, benchmarks, load or end-to-end tests, or an emulator
4. light when a short prompt is about typos, wording, documentation, translations or summaries, and mentions no building, testing, bugs or features
5. what EveryAPI's classifier Jev says about any other prompt, when the daemon's computer is signed in to EveryAPI
6. standard

```yaml
# kaji.yaml
cloud:
  tier: heavy
```

The first four are rules that run on the daemon and send the prompt nowhere. **For the fifth, the daemon sends the first 2000 bytes of the prompt to EveryAPI.** When no clear answer comes within 2 seconds, the work is standard. Name the tier with `--tier` or in `kaji.yaml`, and nothing is sent. The answer of `kaji run` and the log say when work was light or heavy, and why.

- **Hosts:** light work goes to hosts with 1 or 2 cores first, and leaves larger ones free. Standard work needs more than 2 cores, and heavy work 8. While only smaller hosts have room, the work waits for a new node of its size, for up to 30 minutes. If the pool is off, or has no such machine, budget or credentials, the work starts on the smaller host at once.
- **Providers:** all tiers use the order of `cloud_pool.prefer`. A small machine costs least at Azure.
- **When a machine cannot be had:** light and heavy work get a standard node when no account has their own type. Each tier waits for its own nodes: a small one on its way is no room for a build.
- **`instance_type`, `allowed_types`, `cloud_pool.types` and `cloud_pool.disk_gb` in your `config.yaml` win over the defaults.** `instance_type` is the machine for standard work. If you have a list in `cloud_pool.types`, only types in it are used, so add those of the tiers. Every type there with 8 or more cores serves heavy work, the cheapest first after the default one. Name other types with `tiers`:

  ```yaml
  cloud_pool:
    types: {e2-standard-4: 0.172, n2-standard-8: 0.50, n2-standard-2: 0.125}
    tiers:
      light: [n2-standard-2]
      heavy: [n2-standard-8]
  ```

- When the usual type of an account is not among the approved ones, standard work gets the cheapest approved one with at least 4 cores. Only if there is none does it get one with 2, then the most expensive, as the cheap ones have too little memory. A type with 2 cores also comes last when the provider refuses the others.
- `kaji cloud create --tier heavy` makes a node of a tier yourself; `--type` and `--disk` go first. The disk follows the size of the machine.
- `kaji daemon config set placement.max_sessions 2` on a small host lets it run two sessions again.
- Larger machines use more of a provider's core quota. When it is used up, the pool goes on with the next provider. At Google Cloud Kaji reads the quotas before it asks for a machine and names the one that is short. With 32 `CPUS` and 500 GB of `SSD_TOTAL_GB` in a region, the disks are the limit: 5 standard nodes of 100 GB fit, or 3 heavy ones of 160 GB.

## AWS

The daemon signs in with the access key of an IAM user. `aws-nodes.yaml` gives this user, `kaji-cloud` unless you name another, a policy with what the daemon calls: it creates the machine types that the pool uses, and stops and destroys only machines with the tag `kaji-node`. With the `aws` command signed in as somebody who may manage IAM:

```sh
aws sts get-caller-identity --query Account --output text        # has to be the account for the nodes
aws iam get-user --user-name kaji-cloud                          # if there is none: aws iam create-user --user-name kaji-cloud
aws cloudformation deploy --region ap-northeast-1 --stack-name kaji-nodes --capabilities CAPABILITY_IAM \
  --template-file packages/daemon/fleet/cloud/aws-nodes.yaml
kaji daemon config set cloud.aws.account_id 123456789012         # refuses keys of every other account
kaji cloud login aws                                             # an access key of kaji-cloud
kaji cloud quote aws                                             # checks the key and creates nothing
```

- **Deploy the policy again when Kaji's default machine types change.** With an older policy AWS refuses the new types with `UnauthorizedOperation`, and `kaji cloud list` shows that at the failed node. The policy adds to those that the user has; a `Deny` in another one still wins.
- Instead of this policy, three that AWS manages also cover what the daemon calls, in all regions and for all machine types: `AmazonEC2FullAccess`, `AmazonSSMReadOnlyAccess` (finds the Ubuntu image) and `AWSPriceListServiceFullAccess` (reads prices). They never have to be deployed again, but let the key create, change and delete every machine and network of the account, so use them only in an account for the nodes alone.
- `PendingVerification` is no missing permission: AWS is still checking the account for this region, and new machines are refused until it is done. Nodes that run are not affected. The pool leaves the account alone for a while, uses the next one and tries again by itself.
- The policy is for one region. For another region or other types, deploy a second stack with its own name: `--region eu-west-1 --parameter-overrides User=kaji-cloud InstanceTypes=m7i.xlarge,m7i.2xlarge`.
- With `cloud.aws.account_id` set, `kaji cloud login`, `kaji cloud quote` and every creation of a node ask AWS which account the key belongs to, and stop when it is another one. Nodes that exist can still be destroyed. Put an ID that starts with 0 in quotes: `'"012345678901"'`. A [named account](#several-cloud-accounts) does not take this setting from its provider: `cloud.aws.accounts.work.account_id`.
- New AWS accounts may use only a few cores. Ten standard nodes need 40 of the quota "Running On-Demand Standard instances", which you raise in the console under Service Quotas. They cost 2.79 USD per hour with disks and addresses, which the hourly cap has to allow. Ask for a quota that matches your budget: 300 USD per day keep about 44 standard nodes running, which need 176 cores.

## Azure

Use a subscription for the nodes alone: Azure cannot limit a role to the resource groups that Kaji makes. With the `az` command signed in as its owner:

```sh
ID=$(az account show --query id -o tsv)
az role definition create --role-definition "$(sed "s/SUBSCRIPTION_ID/$ID/" packages/daemon/fleet/cloud/azure-role.json)"
az ad sp create-for-rbac --name kaji-nodes --role "Kaji cloud nodes" --scopes "/subscriptions/$ID" --years 1 |
  jq --arg id "$ID" '{tenantId: .tenant, clientId: .appId, clientSecret: .password, subscriptionId: $id}' | kaji cloud login azure
kaji daemon config set cloud.azure.daily_budget_usd 30     # what the pool may spend there per day
kaji cloud quote azure                                     # checks the credentials and creates nothing
```

- A new role can take some minutes to work. The client secret ends after a year. Repeat the second `az` command before that, or the daemon can no longer destroy its nodes there.
- New subscriptions, also those with credits, may use only a few cores. Ask for more under Quotas in the portal: a `Standard_D4s_v5` needs 4 of the family Dsv5, and a `Standard_B2als_v2` 2 of the family Basv2.
- Nodes are in `eastus` unless `cloud.azure.region` names another region. The prices in `cloud_pool.types` are for `eastus`, so set your own for a dearer region. That list replaces the types of all providers.
- A stopped node keeps its disk and its address, and both go on costing money. Each node has a resource group `kaji-node-<id>`, which is deleted with it.
- Kaji counts list prices and does not know how much credit is left. When credits end, Azure bills the subscription or turns it off.

## Several cloud accounts

A provider can have any number of named accounts beside its default one, each with its own credentials, region and daily budget. Commands call them `<provider>/<account>`:

```sh
kaji daemon config set cloud.gcp.accounts.work.daily_budget_usd 20      # adds the account
kaji daemon config set cloud.gcp.accounts.work.region europe-west4
kaji cloud login gcp/work < work-key.json
kaji cloud create gcp/work --repo owner/repo
kaji daemon config set cloud_pool.accounts '[gcp/work, gcp/private, aws]'
kaji cloud pool                                                         # the accounts, types and budgets the pool uses
```

- A name has lower case letters, digits and dashes. An account takes every setting that it leaves out from its provider. Its daily budget is its own: without `daily_budget_usd` it is that of the provider, but at most 30 USD.
- Among the accounts of one provider in `cloud_pool.accounts`, the pool creates each new node in the one that has the most of today's budget left, and goes on with the next one when an account has no budget, credentials or machine. An account that you add to the list while the pool is on is used at once.
- `cloud_pool.types` replaces the machine types of all providers, so it needs at least one for each provider in the list.
- Budgets limit spending per day. Kaji does not know how much credit an account has left.
- Images belong to the account that they were made in. In another one a node starts from plain Ubuntu and installs the tools, unless `images` of that account names an image that it may read.
- Before you remove an account from `config.yaml`, destroy its nodes and run `kaji cloud logout gcp/work`. Without its settings an account has a budget of 0.

## Images

An image is a layer: `base`, or `go`, `node`, `rust` or `python`, which add one language to it. `ubuntu` is plain Ubuntu without any tools. A node gets the first of these that is set:

1. `--image` of `kaji cloud create` and `kaji cloud quote`
2. `cloud.image` in the project's `kaji.yaml`
3. `cloud.<provider>.image` in the daemon's `config.yaml`
4. at AWS, Google Cloud and Azure, the language of the project by the files in its root folder, such as `go.mod`, and otherwise `base`; elsewhere `ubuntu`

```yaml
# kaji.yaml
cloud:
  image: go
```

The project is the one of `--repo`, or the one that `--project` names. The quote shows the image and why it was chosen.

At AWS the daemon makes an image itself, with the credentials that it stores. Nobody has to sign in, and the key does not leave the daemon:

```sh
kaji cloud image build go                     # for amd64, in the region of the account
kaji cloud image build go --type t4g.large    # for arm64
kaji cloud image list
```

It starts a machine from plain Ubuntu, installs the newest version of every tool, removes the keys and accounts of the machine, saves the disk as an image and destroys the machine. The machine counts against the budget like a node, and a pool that covers it needs no approval. `kaji cloud list` shows how far it is. The two newest images of a layer are kept. AWS starts no machine while it still checks a new account (`PendingVerification`): the build then asks again every 5 minutes, for up to 6 hours. The credentials need `ec2:CreateImage`, `ec2:CreateTags`, `ec2:DeregisterImage`, `ec2:DeleteSnapshot`, `ec2:DescribeImages` and `ec2:StopInstances` besides what nodes need.

`packages/daemon/fleet/cloud/images/build.sh` makes the images at AWS and Google Cloud without a daemon, each language on a base image. It needs [Packer](https://developer.hashicorp.com/packer), jq, and the `aws` or `gcloud` command signed in:

```sh
packages/daemon/fleet/cloud/images/build.sh aws                                    # all layers, in ap-northeast-1
KAJI_IMAGE_PROJECT=my-project packages/daemon/fleet/cloud/images/build.sh gcp go   # base and go, in asia-northeast1
packages/daemon/fleet/cloud/images/build.sh aws --check                            # only say which are outdated
```

It skips images that are current and keeps the two newest of each layer. The workflow `cloud-images.yml` runs it every day once its repository variables are set. Nodes start from the newest image called `kaji-<layer>-<arch>`: an image family at Google Cloud, the tag `kaji-image` at AWS, where every region has its own images. **Without such an image a node starts from plain Ubuntu and installs the same tools itself**, which takes some minutes longer. Azure nodes always do that, and nodes at the other providers when you name a layer.

Use other images by layer, for all regions or for one. `{arch}` becomes `amd64` or `arm64`:

```sh
kaji daemon config set cloud.aws.images '{go@ap-northeast-1: ami-0123456789abcdef0, cuda: my-cuda-image}'
kaji daemon config set cloud.gcp.images '{go: "my-go-{arch}", cuda: projects/shared/global/images/family/cuda}'
```

At AWS an image is an ID or a value of the tag `kaji-image`. At Google Cloud it is a family in your project or `projects/PROJECT/global/images/[family/]NAME`. An image of your own has to be made from Ubuntu with cloud-init. Run `cloud-init clean` before you save it, and leave credentials out. The daemon's AWS credentials need `ec2:DescribeImages`.
