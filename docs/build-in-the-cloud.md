# Agents here, builds in the cloud

Agents run where you are signed in to your subscriptions, on your own computers. Cloud nodes only run commands for them: builds, tests and whatever else takes a processor for minutes. This page says how to use that, how it works and where it ends. Why it is so is in [the decision note](../.agents/notes/implemented/architecture/2027-01-01-the-brain-stays-local-and-the-cloud-builds.md).

```sh
kaji sandbox run -- go test ./...                     # on the cloud node with the most room
kaji sandbox run --timeout 20m -- 'make build && make test'
kaji sandbox ls                                       # what the nodes run, and ran in the last 3 days
```

The command gets the files of the Git checkout as they are now: commits that are not pushed, changes that are not committed, and new files. Files that Git ignores stay here. The output and the exit code come back as if the command ran here, so an agent, a script or a Git hook can use it in place of the command itself.

## Who does what

| | Own computers | Cloud nodes |
| --- | --- | --- |
| Agent process and conversation | yes | only as overflow, see below |
| Subscription sign-ins (Claude, ChatGPT, Google) | yes | never; a node that has one refuses to run commands |
| The checkout that counts, commits, pushes | yes | no, a copy for each command |
| Builds and tests | small ones | yes |
| EveryAPI | not needed | for overflow only |

## Setting it up

```sh
kaji daemon config set placement.builds_elsewhere true    # on each computer whose agents build in the cloud
kaji daemon config set cloud_pool.overflow_only true      # on the control computer
```

Both are off unless you set them, and `kaji sandbox` works without either.

- `placement.builds_elsewhere` tells the sessions on that computer to use `kaji sandbox run` for heavy commands, those that are there already with their next message, and counts a session as what it then is: an agent that mostly waits for its model. A session is expected to take 0.25 cores and 0.75 GB instead of 1 core and 2 GB, and the most sessions at once are four for each core, as far as the memory goes. `placement.max_sessions`, `placement.session_cores` and `placement.session_memory_gb` still go first when you set them. What is really free now limits new sessions as before, so a computer that is busy takes none.
- `cloud_pool.overflow_only` keeps new sessions on your own computers while any of them has room, and the pool makes no node for a session before that. Only then a session goes to a cloud node, where Claude Code, Codex, Antigravity, Pi and OpenCode run through EveryAPI, as nobody is signed in there. `kaji cluster load` and the answer of `kaji run --on auto` say so.

The agents are asked to build in the cloud, not forced to: a session that ignores it builds here.

## How a command runs

1. `kaji sandbox run` writes the state of the checkout into a commit that no branch has. Your index, branch and files stay as they are.
2. It picks a node: the one of the last run of this checkout while nobody uses it, because the results of that build are there, or else the one with the fewest commands and the least load. `--on` names any connected host instead.
3. The node says which commits it has. The first time it begins with its own clone of the repository, if there is one. Only what it lacks is sent, as a Git bundle through the connection to the host, so the node needs no access to your repository for it.
4. The node keeps one folder for each checkout. Files that Git ignores, such as build results, stay there from run to run; everything else is as in your checkout, and `git status` shows the same changes.
5. The command runs in a process of its own. It gets the `PATH`, the home folder and the language of the node, and what you pass with `--env`, and no other variable of the daemon.
6. Commands for the same checkout wait for each other. A node runs one command for every 4 cores at once; more wait in line.

To keep all of this off the public internet, let the nodes [join your tailnet](cloud-nodes.md#in-your-tailnet).

## When the connection breaks

The command does not depend on the connection. The node writes its output and its exit code to files, and the client asks for the output from the last byte it has.

- **The network breaks, this computer sleeps, or a daemon on the way restarts**: `kaji sandbox run` says so, tries again for up to 30 minutes, and goes on where it stopped.
- **The daemon of the node restarts or is updated**: the command runs on, and the new daemon takes it up.
- **The program here is ended**, such as by the time limit of an agent's tool: the command runs on, and the last line says how to read the rest: `kaji sandbox attach <host>/<id> --from <bytes>`.
- **Ctrl+C** stops the command, with everything it started.
- **The machine is gone**: the command and its build results are lost. Nothing else is, because the checkout is here. Run it again.

A node with a command is not idle, so it is not destroyed meanwhile. Commands and their output are kept for 3 days, and the folder of a checkout for 7 days after its last command.

## Credentials

- No part of `kaji sandbox` sends a sign-in, a key of an agent or a token for Git. What you pass with `--env` goes to the node, and is removed from its disk when the command ends.
- Before each command the node looks for sign-ins to subscriptions: those of Claude Code, Codex, Gemini, Antigravity and OpenCode in the home folder, and `CLAUDE_CODE_OAUTH_TOKEN`. If it finds one it refuses and names the file. It does not look into the keychain of macOS, which no cloud node has.
- Commands run as the user of the daemon there, without a container around them. They can read what that user can, such as the node's own EveryAPI token and deploy keys, and each other's files. Do not run code there that you would not run in a session on that node.
- `cloud.<provider>.everyapi_quota_usd` set to 0 makes nodes without an EveryAPI token. Then they only run commands, and there is no overflow.

## What it does not do yet

- Files that a command makes do not come back. Print what you need, or build a release where you need it.
- Submodules and files of Git LFS are not sent, and neither is anything that Git ignores, such as `.env`.
- Nodes need Linux or macOS. Windows hosts run no commands for others, but can send them.
- The pool makes no node for a waiting command. If no node is up, `kaji cloud create` makes one.
- The output of a command has no size limit on the node.
