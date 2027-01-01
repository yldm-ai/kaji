# Getting started

The first session, the agents Kaji runs, projects from GitHub, the phone, and [what else Kaji can do](#what-kaji-can-do).

## First run

Open Kaji and choose **Try interactive demo workspace** to explore chat, files and diffs with the built-in Demo agent. In [Skyport](skyport.md), choose **Use the festival demo** to rehearse a team project.

For a real project, open a repository and choose an agent configured on the host that will run it. Kaji supports Claude Code, Codex, OpenCode (version 2 or later), Cursor, Kimi, Pi, OMP, Gemini CLI, official provider plugins and custom ACP providers. Claude Code, Codex, Antigravity and Pi can also run [through EveryAPI](#agents-through-everyapi).

## Try it with sample work

`kaji demo` runs an isolated host with two sample projects and sessions that wait for an answer, work or are done. Only the built-in demo provider runs, so no agent account is used. Its data is deleted when you press Ctrl+C, unless `--home` names a folder to keep it in.

To open it on a phone, run `kaji demo --lan` and scan the QR code with Kaji in the same local network. The code pairs one device. The connection is not encrypted, so use it only in a network you trust.

## Agents through EveryAPI

If the [EveryAPI](https://docs.everyapi.ai/) CLI is installed on the host and signed in (`everyapi auth login`), pick **Claude Code (EveryAPI)**, **Codex (EveryAPI)**, **Antigravity (EveryAPI)**, **Pi (EveryAPI)** or **OpenCode (EveryAPI)** like any other agent, or use `everyapi-claude`, `everyapi-codex`, `everyapi-antigravity`, `everyapi-pi` and `everyapi-opencode` on the command line:

```sh
kaji-cli run --provider everyapi-claude --model opus "<task>"
```

EveryAPI starts the agent program installed on the host, so `claude`, `codex`, `agy`, `pi` or `opencode` has to be there too; a provider is unavailable while either is missing, and `kaji-cli provider diagnostic everyapi-codex` says which. Codex and Pi list the models your EveryAPI key can use, so a small task can go to a cheap one (`--provider everyapi-pi --model deepseek-v4.1-flash`), and Antigravity those of `agy`. OpenCode uses `everyapi/smart-everyapi`, with which EveryAPI picks a model for each request, unless you choose one. Sessions of every agent, through EveryAPI or not, skip approvals: they start in the mode `full-access` unless you choose another. Plain **Pi** runs through EveryAPI in the same way as long as it has no account or key of its own. The mode chosen in Kaji always applies. To be asked by default, set `default_mode_id: default` for the provider in `config.yaml`, or for agents through EveryAPI run `everyapi settings set dangerous_mode false`. That holds as root too, where the agent then runs any command as root without asking.

To pass options to EveryAPI, such as a routing group, set the whole command in `config.yaml`. A command set there always wins, for these providers and for `claude` or `codex` themselves:

```yaml
providers:
  everyapi-claude:
    command: [everyapi, use, claude, --group, work, --]
```

## Agents through Magpie

Pick **Claude Code (Magpie)** (`magpie-claude`) or **Codex (Magpie)** (`magpie-codex`) to run the installed native agent through Magpie. Their default models are `claude/claude-opus-5-6` and `codex/gpt-6.2-sol`, respectively. The gateway defaults to `http://127.0.0.1:3425` with key `magpie`; no EveryAPI CLI or sign-in is needed. Claude Code uses Magpie's `/v1/messages` API and Codex its `/v1/responses` API. The usual Kaji permission modes apply.

Loopback refers to the computer running the daemon, and the two agents are unavailable there while Magpie does not run. When Magpie runs on another computer, set an address that the daemon can reach in its `config.yaml`:

```yaml
providers:
  magpie-claude:
    env:
      ANTHROPIC_BASE_URL: http://macbook-pro:3425
      ANTHROPIC_AUTH_TOKEN: magpie
  magpie-codex:
    env:
      OPENAI_BASE_URL: http://macbook-pro:3425/v1
      OPENAI_API_KEY: magpie
```

Use the gateway root for Claude Code and the `/v1` URL for Codex. Profiles also accept the usual `models`, `default_model`, `command`, `binary_path`, and `disabled` overrides.

```sh
kaji-cli run --provider magpie-claude --model claude/claude-opus-5-6 "<task>"
kaji-cli run --provider magpie-codex --model codex/gpt-6.2-sol "<task>"
```

## Projects from GitHub

**Add project > GitHub** signs the connected computer in to GitHub, lists your repositories and imports the one you choose. Kaji decides where it lies: `~/.kaji/projects/<host>/<owner>/<repo>`, or below `projects.root` of the daemon's configuration.

```sh
kaji project github login          # enter the code it shows on GitHub, on any device
kaji project repos kaji            # search your repositories
kaji project import owner/repo
kaji project import --org acme shop ledger   # several of an organization, or --all of them
kaji project sync <project-id> --to <host>   # clone it on another connected computer too
```

**Import organization** in Team takes several repositories of one organization at once. An organization that restricts third-party apps has to approve the OAuth app before its repositories show. A build without a GitHub app of its own needs `--client-id` once, with the client ID of an [OAuth app](https://github.com/settings/developers) that has device flow enabled. The token stays in the daemon's secret store: sessions do not get it, and it is not sent to other computers.

## Pair a phone

Talk to Luna at the Signal house on the computer to start pairing. On the phone, choose a saved computer or tap **Add host** and enter the pairing link. In a terminal, `kaji pair` prints a QR code and the link. One computer is enough for a fleet: the phone reaches [the others through it](fleet.md#the-control-computer).

The phone opens on **Control**. What waits for you comes first, as cards: allow a command, answer a question or accept an order there. Everything that works for you stands below as conversations, and the chips above the list show only what waits, runs, is new or has failed. Swipe a row to mark it done, put it off or stop it.

**Spaces** lists your workspaces. **Hosts** shows the load of every computer and starts a session on the one you pick. **Team** has the orders, groups, staff and bots of the company, without the 3D scene. The key next to the tabs starts a new conversation. The name of the computer at the top switches to another paired one, and the portrait beside it opens the settings, which also lead to projects, automations and the session fleet. No agent runs on the phone, and the computer keeps working when the phone disconnects.

## What Kaji can do

- **Sessions.** Run several agents side by side. Queue a message, send it at a later time or start a side chat that only reads. Go back to an earlier message, with or without its files, and draw on a picture before you send it.
- **Voice and languages.** Call the agent of a session, have a reply read aloud, or have it translated into the language of the app.
- **Review.** See what each turn changed, comment on lines, and commit. Create and merge pull requests on GitHub, GitLab, Gitea, Forgejo and Codeberg, and send a failed check to the agent. The Deploy tab shows every change before it makes it.
- **Repeat and plan.** `/loop 10m Check the deploy` repeats a prompt in a session until a number of runs, a time or a condition. Schedules start work at set times, once, on a webhook or when a pull request changes. Workflows run steps from a YAML file and can wait for your approval.
- **Boards.** Cards start their own sessions, as many at a time as you allow and not in the hours you exclude. A board can follow the issues of its repository or a GitHub project.
- **Teams of agents.** Arena gives several agents the same task. A swarm splits one task among workers within a budget, who can write to each other and hear from you while they work. Bots remember their work and can answer in Telegram, Discord, Feishu, Lark and DingTalk.
- **What sessions know.** Rules, skills from a repository and MCP servers are set once and reach every session they are meant for, whatever its agent.
- **Accounts and quotas.** Claude Code and Codex can use several accounts side by side. Backup models go on with a turn when its own model stops.
- **Other computers.** Connect them, let Kaji choose where work runs, move a session, control a desktop from afar, or run work on [cloud nodes](cloud-nodes.md).
- **Phones and tablets on a computer.** With the remote desktop on, `kaji simulator` lists, starts and stops the iOS simulators and Android emulators of a computer, presses their buttons and saves pictures of their screens. On Linux x86-64 it also runs Tinydroid, one per computer. [Cloud nodes](cloud-nodes.md) come with it; elsewhere put `tinydroid` on the `PATH` with its `image` folder beside it, or set `KAJI_TINYDROID_PATH` and `KAJI_TINYDROID_SYS`, and install `adb`. `kaji simulator install Tinydroid ./app-debug.apk` installs a debuggable app, and `kaji simulator logcat Tinydroid` reads its log.
- **Your data.** Deleted files go to the trash with an Undo. The daemon copies its database once a day while it changes, and Settings > Daemon or `kaji daemon export` writes everything to one encrypted file for another computer.
