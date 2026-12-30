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
- With the pool enabled, the daemon creates nodes by itself from what the budget has left, up to `cloud_pool.hourly_cap_usd` (3) per hour in all accounts together, and shares them between sessions. When the budget is used up it destroys idle nodes, and stops the others until the next day. `kaji cloud pool` shows every setting with its source, and `kaji daemon config set cloud.aws.daily_budget_usd 10` changes one. Without `cloud_pool.accounts` the pool uses Google Cloud, Azure and AWS, each once you signed in to it with `kaji cloud login`, and leaves out one of which `cloud_pool.types` names no machine. To keep a provider that you signed in to out of the pool, list the others: `kaji daemon config set cloud_pool.accounts '[gcp]'`.
- New nodes go to Google Cloud first, then to Azure, then to AWS: the next provider gets one when the one before has no budget, credentials or machine. `kaji daemon config set cloud_pool.prefer '[azure, gcp]'` changes the order; providers that are not in it come last. With `'[]'` the account with the most budget left goes first, whatever its provider.
- When a zone has no machine of the type left, the node is created in the next zone of the region, and only after the last one at the next provider. A zone or subnet that you choose is the only one tried. At AWS the credentials need `ec2:DescribeInstanceTypeOfferings` for that; without it only the zone that AWS chooses is tried.
- When a provider has none of the machine type in any zone, or its credentials may not create it, the pool asks the next provider, and then tries the other types of `cloud_pool.types` that cost no more, from 0.08 USD per hour. List only one type of a provider to keep to it.
- `kaji cloud create --repo owner/repo` creates a node now, `--exclusive` one that automatic placement keeps off, for heavy or untrusted work. If the pool does not cover it, the command shows its hourly price and asks. In a script, pass `--max-hourly "0.20 USD"`, or use `kaji cloud quote` and `kaji cloud approve`. Volcengine does not tell its price.
- Google Cloud needs the Compute Engine and Cloud Billing APIs enabled in the project. Without the second one, prices are unknown.
- At AWS, Google Cloud and Azure a node comes with EveryAPI, Claude Code, Codex, Antigravity, Pi, gh, git and the tools of the project's language; see [images](#images). `--repo` clones a repository there, and `--setup`, or `cloud_pool.setup_file` for every node, runs your shell script on the node before it takes work.
- Nodes with these tools and an x86-64 processor also come with Tinydroid and `adb`, in fixed versions with checksums. Nodes that exist already get them within minutes after the daemon that manages them was updated. Turn on the remote desktop of the node (`kaji daemon config set remote_desktop true` there), and `kaji simulator start Tinydroid` works. An `adb` or `tinydroid` that you put into `/usr/local/bin` yourself stays.
- Each node with these tools gets an EveryAPI token of its own, made with the `everyapi` CLI that is signed in on the daemon's computer. The token works only from the node's address, has no spending limit unless `cloud.<provider>.everyapi_quota_usd` sets one in US dollars (-1 for no limit, 0 for no token), ends after 90 days and is revoked with the node. Your account's sign-in never goes to a node.
- A node takes work once at least one agent works on it (`cloud_pool.providers`, the four of EveryAPI by default), and is destroyed with the reason when none does. `kaji cloud list` shows what a ready node lacks.
- For its GitHub repositories each node gets deploy keys of its own, which are removed with it. This needs `gh`, signed in on the daemon's computer with the right to administer them. A node gets them for the project of its work and for every repository that the work names, as `owner/repo` or by its address, if you have a project of the same owner on the daemon's computer, or your GitHub App (below) is installed on the owner's account. The name alone, without its owner, opens nothing. List private dependencies in `cloud_pool.projects`, which every node clones. Commits on a node carry the `user.name` and `user.email` of the daemon's computer, unless the setup script set others.
- Nodes push with these keys. To let them open and merge pull requests too, and push where an organization has deploy keys turned off, [create a GitHub App](https://github.com/settings/apps/new) with the repository permissions Pull requests: write and Contents: write (Workflows: write lets a node push changes to workflows; Checks, Actions and Commit statuses: read let it follow its checks), install it on the repositories, and name it in `config.yaml` on the daemon's computer:

  ```yaml
  cloud_pool:
    github_app:
      id: 123456
      key_file: /home/me/.config/kaji/github-app.pem # chmod 600
  ```

  `gh` on each node then has a token for the node's repositories only. It is for one owner at a time: that of the repository which work named last. To see what it opens, run `gh api installation/repositories` on the node. It has the permissions of the app for code, pull requests, issues, workflows and checks, never for administration or secrets. With Contents: read instead, nodes cannot merge. A token ends after an hour and the daemon replaces it before, and within minutes after you change the permissions or installations of the app. The app's key stays on the daemon's computer.
- Repositories that nodes only have to read, such as private Go modules, go into `cloud_pool.read_repos`. The app has to be installed on them, also in another organization, with Contents: read:

  ```yaml
  cloud_pool:
    read_repos: [acme/private-module]
  ```

  Git and `go build` on each node then read them over https with a token of its own that can write nothing. It works beside the token of `gh`, for several owners at once, and is replaced and revoked in the same way. Nodes that exist already get it within minutes. Every session on every node can read these repositories.
- A pool node's default disk is sized for its compile load: 40 GB for Ubuntu, the image tools and the free-space reserve, plus 30 GB per `cloud_pool.sessions_per_node` session, and never less than 100 GB, which is also the size at the default of two sessions. `kaji cloud create --disk` and `cloud_pool.disk_gb` override it for new nodes; at AWS, Google Cloud and Azure its price counts against the budget. Azure bills disks by fixed sizes, so a node there gets the next one: 128 GB for 100. Cloud-init expands the root filesystem to the provisioned volume before the node is ready, including when an image was built on a smaller root disk. The daemon checks that, grows the file system itself if it is too small, and gives up the node when that fails; its log has the size and the free space of each new node (`cloud node disk`).
- A disk is not enlarged later. A `cloud_pool.disk_gb` in `config.yaml` is used as it is, also below 100 GB; `kaji cloud pool` shows whether the size comes from there. A node of the pool whose disk is full takes no new work. It is replaced: once it was idle for `cloud_pool.idle_destroy`, its unsaved work is copied as described below and the node destroyed, and waiting work gets a new one.
- A node stays while it runs a session, script or terminal, has an active schedule, or was idle for less than two hours and holds changes, commits or stashes that exist nowhere else. Its session history is destroyed with it.
- Unsaved work ends up on the daemon's computer: after two idle hours, or the node's idle time if that is longer or a node of the pool has a full disk, the daemon copies it to `~/.kaji/cloud-salvage/<node>-<time>.tar.gz`, checks the copy and then destroys the node. Nothing is pushed, and nothing deletes the archives. `README.txt` in one says how to get the work back: commits, uncommitted files and stashes are in a Git bundle for `git fetch`, and what no bundle can hold is there as a copy of its folder. When the copy fails, for example because it is larger than 8 GB, the node stays, `kaji cloud list` says why, and a `cloud.step_failed` event tells you once. The daemon tries again after half an hour, and then less and less often, up to every six hours. Files that Git ignores, such as `.env`, are not copied out of a repository, but a repository inside an ignored folder is, when it has work of its own.
- **Only a running daemon destroys its idle nodes.** While it is off, or cannot reach a node, the machine goes on costing money. `--idle never` turns the automatic destruction off.
- SSH on the node is open to the internet and accepts only the daemon's key. Alibaba Cloud, Tencent Cloud and Volcengine use a security group of yours (`--security-group`), which has to allow port 22 from the daemon. Alibaba Cloud and Volcengine also need a `--subnet`.
- Use credentials that may only manage virtual machines; for Azure there is [a role](#azure). Temporary AWS credentials are not supported.

Region, machine type, allowed types, budget and images of each provider are set in `config.yaml` on the daemon's computer:

```sh
kaji daemon config set cloud.gcp.daily_budget_usd 50
kaji daemon config set cloud.gcp.region europe-west4                         # default: asia-northeast1
kaji daemon config set cloud.gcp.allowed_types '[e2-medium, n2-standard-8]'  # "*" allows every type
kaji daemon config set cloud.gcp.image go                                    # for nodes whose project names no image
kaji daemon config set cloud.gcp.everyapi_quota_usd 20                       # limits what the EveryAPI token of a node may spend; default: no limit
```

## Machine size

A node has at least 4 cores by default, because agents build and test. With 2 cores it runs one session at a time and suits light work, such as documents, reviews or small scripts.

| Machine | Cores, memory | Machine per hour | With disk and address | Per day | Sessions | Per session and hour |
| --- | --- | --- | --- | --- | --- | --- |
| Google Cloud `e2-standard-2` | 2, 8 GB | 0.086 | 0.109 | 2.61 | 1 | 0.109 |
| **Google Cloud `e2-standard-4`** | 4, 16 GB | 0.172 | 0.195 | 4.68 | 2 | 0.097 |
| Azure `Standard_D2s_v5` | 2, 8 GB | 0.096 | 0.114 | 2.74 | 1 | 0.114 |
| **Azure `Standard_D4s_v5`** | 4, 16 GB | 0.192 | 0.210 | 5.04 | 2 | 0.105 |
| Azure `Standard_D4as_v5` | 4, 16 GB | 0.172 | 0.190 | 4.56 | 2 | 0.095 |
| AWS `c7i.large` | 2, 4 GB | 0.112 | 0.131 | 3.13 | 1 | 0.131 |
| AWS `c7i.xlarge` | 4, 8 GB | 0.225 | 0.243 | 5.83 | 2 | 0.121 |
| **AWS `c7i.2xlarge`** | 8, 16 GB | 0.449 | 0.468 | 11.22 | 2 | 0.234 |

Prices are the list prices in US dollars that the pool counts with, for its default regions and a disk of 100 GB (128 GB at Azure). The defaults are bold. The sessions are those that the pool creates a node for (`cloud_pool.sessions_per_node`); a node with free cores and memory takes more.

- **`instance_type`, `allowed_types` and `cloud_pool.types` in your `config.yaml` win over the defaults.** `kaji cloud pool` shows where the machine type comes from. To use 4 cores where another type is set: `kaji daemon config set cloud.gcp.instance_type e2-standard-4`. If you have a list in `cloud_pool.types`, the type has to be in it.
- When the usual type of an account is not among the approved ones, the pool takes the cheapest approved one with at least 4 cores. Only if there is none does it take one with 2, then the most expensive, as the cheap ones have too little memory. A type with 2 cores also comes last when the provider refuses the others.
- Automatic placement uses hosts with 2 cores or fewer only while no larger one has room. Kaji does not know in advance whether work is light. To keep everything else off such a host, give it a taint and let light work tolerate it:

  ```sh
  kaji daemon config set placement.taints light        # on the small host
  kaji run --on auto --toleration light "Fix the typos in the README"
  ```

  Do not do this with nodes that the pool makes: work without the toleration would wait while the pool goes on making nodes that it may not use.
- `kaji daemon config set placement.max_sessions 2` on a small host lets it run two sessions again.
- Four cores use twice as much of a provider's core quota. When it is used up, the pool goes on with the next provider.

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
- New subscriptions, also those with credits, may use only a few cores. Ask for more under Quotas in the portal: a `Standard_D4s_v5` needs 4 of the family Dsv5.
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
- Images made with `build.sh` belong to one account. In another one a node starts from plain Ubuntu and installs the tools, unless `images` of that account names an image that it may read.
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

`packages/daemon/fleet/cloud/images/build.sh` makes the images in your own account, with the newest version of every tool. It needs [Packer](https://developer.hashicorp.com/packer), jq, and the `aws` or `gcloud` command signed in:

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
