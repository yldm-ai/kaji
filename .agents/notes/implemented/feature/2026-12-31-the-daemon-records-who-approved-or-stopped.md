# Agent Note: The daemon records who approved or stopped something

Status: implemented

## Problem

Several people and devices can share a daemon, and sessions can answer for each other. Nothing said afterwards who had allowed a command or stopped a session: the conversation shows the decision and not the device, and what a deleted session was asked went with it (#1851).

## Decision

- **The table `access_log` has one entry for each decision that took effect**: answers to permissions, questions and plans, stops of turns, sessions, background work, swarms and terminals, archiving and deleting a session, and inviting, pairing, changing and revoking a device. What failed, such as an answer that came second, is not in it.
- **The daemon says who it was, from what it knows itself.** A connection counts as the principal it was admitted as, with its transport and address. A tool of Kaji counts as the session whose token it was called with, or as the outside MCP client. An answer in Telegram or another chat service counts as the person with the ID there. Only the name of the app and its platform are what the client says of itself.
- **Every path goes through `Daemon.recordAccess`**, which is called before the action and returns what writes the entry once the outcome is known. An answer takes the request away and a deletion takes the title, so both must be read first. The MCP server and the bots get it as `Record`. A new way to approve or stop something must call it.
- **An entry has the request, with secrets masked and at most 500 characters, and never the answer to a question**, which can be a password.
- **The log keeps 10,000 entries and refers to no other table**, so revoking a device or deleting a session leaves its entries. It belongs to the computer (`hostTables`): it does not move with the data to another one.
- **`access.log.list` needs `access.manage`**, as the list of devices does. `kaji daemon access-log` shows it.

A log that cannot be written stops no decision; the daemon's own log gets an error. A stop must work on a computer whose disk is full.

## Alternatives considered

- **The event hooks (`HookEvent`)**: they already report approvals that are needed and access that was given. They are sent and not kept, and whoever wants a record would have to run a receiver.
- **Rows in the conversation**, as answers from chat services have: they are where people look, but go with the session, are open to everybody who may read it, and have no place for a terminal, a swarm or a device.
- **One hook in the dispatch of requests, by message type**: it cannot be forgotten for a new request, but sees neither the tools of Kaji nor the chats, and would write down requests without knowing whether they did anything.
- **`Manager.ResolvePermission` and `Stop` take who asks**: the session manager would then know connections, devices and chat services, and also be asked about its own stops, such as at a time limit, which nobody decided.

## Consequences

- What Kaji decides by itself is not in the log: the auto mode, rules, time limits, and answers that the control computer gives to sessions of its own. A routine answer that it gives on another host is entered there, as that computer.
- A device that reaches a daemon through another computer is entered as that computer, since that is the credential the daemon sees.
- Everybody who knows the password, and every program of the user on the same computer, is `owner`. The address and the app are all that tells them apart. Separate people need separate paired devices.
- The apps do not show the log yet.
- Access per project, another part of that item of #1851, is not part of this. The third part, the endpoint for metrics, has [a note of its own](2026-12-31-the-daemon-serves-metrics.md).

## Verification

`access_log_test.go` in `server` approves from a paired device, answers too late, refuses and stops from another session over MCP, stops and deletes as the owner, reads as an operator and revokes the device. The one in `store` covers filters, pages and the limit. `chat_approvals_test.go` checks that an answer in a chat is recorded with the person.
