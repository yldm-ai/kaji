# Agent Note: A bot lists without a question and in short rows

Status: implemented

## Problem

The first real question to a bot in Lark, "list all connected hosts and the running sessions", took twelve minutes and 371,000 input tokens.

- Most of the time the bot waited for approvals. Each of its looks at the hosts, sessions and workspaces asked the person in the chat, who was the one who had just asked for the list.
- `list_sessions` and `list_workspaces` returned whole records. One host with hundreds of finished sessions filled the context, and each host needed a call of its own.
- `list_hosts` gave only the hosts this one connected itself. `kaji host ls` also lists those that the control computer reaches, among them all cloud nodes.
- In Feishu and Lark nothing showed that the bot was at work, because these services have no typing sign for bots.
- The prompt named the person by the ID of the service, although the access rule had a name.

## Decision

- Four tools of the daemon's own server, `list_hosts`, `list_labels`, `list_sessions` and `list_workspaces`, run without a question when the turn answers a person whose rule may approve requests and reaches everything, in a conversation with the bot alone and to words of their own. That person would only approve their own question. A group, a person who is kept to their own chat or has no right to approve, a turn that the owner began in Kaji or another session caused, and a turn the daemon does not know the asker of (after a restart) still get the question, and `auto_approve: off` keeps it for everybody. The rules are read for each request (`AskerDecides` in `packages/daemon/automation/bots/chat_approvals.go`), so a right that is taken away during a turn is gone at once.
- A message that the person forwarded gets the question where the service says that it is one, which only Telegram does. Feishu, Lark and DingTalk do not mark them, as for answers to approvals. What such a message can reach this way is a list in the chat of the person who may see it anyway; everything that carries it elsewhere still asks.
- The list of these tools is written out. None of them returns the contents of a file or a conversation, a secret, a setting or a terminal. A tool that is added later asks, which a test holds for every tool of the server and for names nobody listed.
- `list_sessions` and `list_workspaces` give rows with what identifies the work: ID, title, status, agent, folder, what it waits for. They take `status` and `limit` (30 unless asked, 200 at most), say with `more` how many are left out, and never include the environment of a workspace or the input of a request.
- `list_sessions` with `server_id: "all"` asks every host at once, eight seconds at most for each, and names those that did not answer in `unreachable`.
- `list_hosts` lists what `kaji host ls` lists, and the tools reach a host through the control computer when there is no link of its own or it does not answer. `request_session_move` takes the same hosts, as the move itself does. Until the control computer has said which hosts there are, after a start or while it is away, an unknown host counts as not online and not as gone, so that the wish to stop a subagent there is kept. An error that a session gets has no query of an address, which can hold a token. A client with limited rights still sees and reaches only the linked hosts, and a swarm still places work only on those and says so when a task names another one.
- The bot sets the reaction "Typing" on the message in Feishu and Lark and takes it away with the answer. For this the app needs `im:message.reactions:write_only`, which Kaji asks for in the apps it has made or switched on; without it the bot works as before and says nothing about it.
- The name of the access rule goes into the prompt before the name the service gives, and the ID only when there is neither.

## Alternatives considered

- Treating every tool with the permission to read workspaces as harmless. That permission also covers files, conversations and terminals.
- Approving for everybody who may talk to the bot. The titles and folders of all hosts are not for a guest.
- A first message such as "Working on it" in Feishu and Lark. It stays in the conversation and notifies the person for nothing.

## Consequences

- Whoever reads `list_sessions` as a script gets an object with `sessions` and no longer the whole records; `get_session_status` has the record of one session.
- The settings, plugins and memory that a user's own agent loads count for every request of the bot and are not touched here.
- When the daemon ends while a bot works, taking the reaction away has three seconds, and a daemon that is killed leaves it on the message.
