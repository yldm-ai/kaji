# Kaji

Kaji runs all your coding agents in one app. Start Claude Code, Codex, OpenCode and dozens of others side by side, see what every turn changed, and approve what needs you, on your own computer or on any other one you connect.

[Website](https://kaji.yldm.ai) · [Download](https://kaji.yldm.ai/download) · [Documentation](#documentation) · [Release notes](https://github.com/yldm-ai/kaji/releases)

![A Kaji workspace: sessions on the left, the chat with an agent in the middle, the files of the project on the right](docs/images/workspace.png)

## What it does

- **Every agent in one place.** Kaji runs the tools you have installed, with your own accounts. Sessions can go on after you quit the app.
- **Review by turn.** Kaji takes a Git snapshot around every turn. Read the diff of one turn, comment on a line, send the comments back, or rewind the files, the conversation or both.
- **You decide what runs.** Let agents ask before they change files or run commands. In Auto mode, safe actions go through and a small model checks the rest.
- **From branch to merge.** Each task can have a worktree of its own. Create, review and merge pull requests on GitHub, GitLab, Gitea, Forgejo and Codeberg, and send a failed check back to the agent.
- **Agents that work together.** An agent can start another one and hear back from it. Arena gives several agents the same task and you keep the best result. A swarm splits one task among workers.
- **Work without you.** Schedules, webhooks, boards and YAML workflows start sessions. Bots answer in Telegram, Discord, Feishu, Lark and DingTalk.
- **More than one computer.** Connect others over Tailscale or SSH, let Kaji choose where work runs, or have it create machines in your cloud account within a daily budget.

A terminal, an editor, a browser and your scripts are in the same window.

## Install

**macOS** (Apple silicon, macOS 13 or later): [download the disk image](https://kaji.yldm.ai/download) and drag Kaji to Applications.

**Linux** (x64 and arm64):

```sh
curl -fsSL https://github.com/yldm-ai/kaji/releases/latest/download/install.sh | sh
```

This installs the desktop app, or only the command on a computer without a desktop. The app needs GTK 4.14 or later, as in Ubuntu 24.04 and Debian 13.

Kaji updates itself, and running sessions and terminals go on meanwhile. For servers, Intel Macs, single files and an installation over SSH, see [Install and update](docs/install.md).

There is no public release for iPhone and iPad yet. You can [build the app yourself](docs/development.md).

## Start

Open Kaji and choose **Try interactive demo workspace** to look around without an account. For real work, open a repository, pick an agent and write what you want done.

The same works from a terminal:

```sh
kaji run --provider claude "Fix the failing login test"
kaji ls                                   # what runs, and what waits for you
kaji send <session> "Now add a test"      # go on with a session
kaji permit ls                            # requests that wait for your approval
```

The command is called `kaji-cli` in the downloads. `kaji-cli daemon link-cli` makes it available as `kaji`.

## Agents

| | |
| --- | --- |
| Built in | Claude Code, Codex, OpenCode 2, Cursor, Gemini CLI, Grok, Kimi CLI, Pi, Oh My Pi |
| As a plugin | Antigravity, Goose, Hermes, Muse Code, FX, Hoplite |
| From the catalog | Amp, Cline, Devin CLI, Qwen Code and [many more](https://kaji.yldm.ai/agents) |
| Your own | Any agent that speaks the [Agent Client Protocol](https://agentclientprotocol.com) |

## Documentation

| Guide | What is in it |
| --- | --- |
| [Getting started](docs/getting-started.md) | The first session, sample work, projects from GitHub, EveryAPI, pairing a phone |
| [Install and update](docs/install.md) | Every way to install, other computers over SSH or AnyTLS, updates, crash reports |
| [Several computers](docs/fleet.md) | The control computer, automatic placement, roles, credentials, disk space |
| [Swarms](docs/swarm.md) | One task among many workers: how many run, their budget, painting one picture together |
| [Cloud nodes](docs/cloud-nodes.md) | Machines in your own cloud account, their budget and images |
| [Agents here, builds in the cloud](docs/build-in-the-cloud.md) | Building and testing on cloud nodes while the agents and their sign-ins stay on your computers |
| [Control center and events](docs/control-center.md) | Following all sessions, approvals, webhooks and pull requests |
| [Skyport](docs/skyport.md) | The 3D world of Kaji Studio, an app of its own for macOS |
| [Architecture](docs/architecture.md) | What each part of the repository does |
| [Development](docs/development.md) | Build, test and release Kaji |

`kaji <command> --help` explains every command, and the website has the [command line reference](https://kaji.yldm.ai/cli).

## Privacy

Your code and conversations stay on the computers you connect; the agents you use talk to their own providers. Kaji collects no usage statistics, and crash reports are off until you turn them on. [What a crash report holds](docs/install.md#crash-reports).

## Build from source

You need the Go version in [go.work](go.work).

```sh
make cli   # build the command into bin/kaji
make dev   # build and open the desktop app
```

The desktop app also needs access to two private modules, see [Development](docs/development.md). Kaji is written in Go with [NSGo](https://github.com/nsgo-dev/nsgo) and started as a native reimplementation of [Paseo](https://github.com/getpaseo/paseo).
