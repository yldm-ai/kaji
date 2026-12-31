# Agent Note: A failed read is not an empty store

Status: implemented

## Problem

Several parts of the daemon keep a state in memory that they read once, when the daemon starts or when something is first used, and write back whole. When that read failed, or one record in it did not parse, they went on as if nothing had been saved. The next write then put the empty state over the real one, or the missing entry was made a second time:

- The money that automations have spent today started at zero again, and with it the budget of the day.
- A trigger on a pull request took the current state as its first one, so what had happened in between started no run.
- The watches of pull requests that sessions had asked for were gone after the next session asked for one.
- A lock that a session held was free for the next one that asked.
- One control task that did not parse hid all of them, so a key given out again started a second session.
- The ledger replaced the record of a dispatched task by one that knew neither who had dispatched it nor its history.
- Removing a project left the sign-in of an MCP server behind when a server's settings did not parse. A project that is added again has the same ID.
- The variables of a workspace were put together without those of its project when the workspace could not be read.
- A main bot that the configuration names and that is gone made every request for it fail.
- One damaged record emptied whole lists of the store. A damaged cloud node kept the daemon from watching any node, while new ones could still be ordered.
- The desk of a person of the company with a damaged record looked free, so hiring onto it failed for ever on the unique desk of the table.
- An export left out a damaged entry of a conversation without a word, while `kaji logs` shows the gap.

## Decision

- **A state that could not be read is unread, not empty.** Its owner remembers that, reads it again before the next change, and writes nothing over it until that works. What came in meanwhile is added to what was saved.
- **An answer that depends on it is an error meanwhile**, wherever a wrong "there is none" would start, give away or delete something: a lock, a control task, a watch that is to end, the variables of a process.
- **A record that does not parse stands for itself.** The others are used, and the one is logged. A control task is refused by its key until the user overrides it. Where the content can never be read, as with the state of a trigger, the owner starts over and says so in the log. Every list of the store that leaves a row out names it in the log, a push device by its row and not by its token. A subagent on another computer that is still to be stopped is kept as far as its record can be read, because nobody else would stop it.
- **A row is left out of a list only where its absence does no harm.** That holds by itself for finished work and for history: arena results, uses of prompts, pending restacks, review notes, moves of sessions, webhook deliveries and clean-ups of workspaces. Elsewhere the absence is guarded or does not happen:
  - A cloud node stays in the list under its ID (`CloudNodeRecord.Damaged`), with the reason as its error. Its machine may cost money, so it counts in the budget with the price of its open span and keeps its account signed in. The daemon does not drive it or write over its record. `kaji cloud destroy <id> --forget` drops it once the machine is deleted at the provider.
  - A damaged credential of a node stays an error that names the record. It could belong to any node and still work, so nothing is issued or revoked until it is resolved.
  - A project's MCP server with damaged settings still replaces the daemon's server of that name, because the project may have turned that one off.
  - A damaged prompt of the user is refused by name. The built-in prompt of the same name does not run in its place.
  - A session with a damaged link to a pull request does not count as merged work, so it is not archived by itself. A mere mention does not replace the link, and one that says that the session opened the pull request does.
- **The desk of a person whose record is damaged stays taken**, by the columns of the row (`Store.StudioRoster`). The next one hired gets the next free desk, and a head is not appointed twice.
- **Every export has the sentence of `kaji logs` where an entry is damaged** (`protocol.TimelineDamagedText`), also the short one, which has no other notices. `kaji session prompts` has none: each of its lines is a position for `rewind` and `fork`, and a damaged entry is none.
- **What is deleted with something else is found by its columns**, not by a record that has to parse first: `Store.McpServerNames`, `Store.WorkspaceProject`.
- **Only a main bot that is certainly missing is made again.** A read that fails leaves the name in the configuration.

The getters of the store follow this already: `ok` is false without an error only for a record that does not exist.

## Alternatives considered

- **Refusing to start the daemon.** Nothing could be written over. One damaged record would then keep every session away, which the store avoids on purpose.
- **Reading from the store each time instead of keeping a state.** There would be nothing to go stale. The budget is asked for with each answer of an agent, and the watches live in a file.
- **Moving the unreadable state aside and starting over.** It keeps the data for a person who looks for it. A read that failed once, for a full table of open files for example, would cost the state all the same.
- **Leaving a damaged cloud node out and naming it in the log.** The machine would run on without anyone seeing it, outside the budget, and its credentials would end as those of a node that is gone.
- **Leaving a damaged credential out.** The node would get a second one, and the first would never be revoked.
- **Freeing the desk by deleting or moving the damaged row.** The row is what is left of that person, and may be repaired from a copy of the database.

## Consequences

- While the store cannot be read, locks and control tasks are refused with the reason instead of being given out.
- A lock whose own record does not parse counts as free, because nobody could release it. The log names it.
- There is no command that drops a damaged credential of a node. Until its row is repaired or removed, credentials of nodes that have left are not revoked either, as before.
- A damaged MCP server or prompt is named in the log and when it is asked for, not in the list.
- A floor or desk that the company gives up may still hold a person with a damaged record, because such a person cannot be moved.
- New code that keeps a state in memory and writes it back has to tell a failed first read from an empty one.

## Verification

- `packages/daemon/agents/session/day_budget_unread_test.go`, `packages/daemon/agents/session/prwatch/triggers_unread_test.go`, `packages/daemon/agents/session/prwatch/watches_unread_test.go`, `packages/daemon/agents/session/locks/unread_test.go`: the first read fails, something changes, and the saved state is still there with the change.
- `packages/daemon/server/unread_state_test.go`: a control task, a task record, the settings of an MCP server and the link to a pull request that do not parse.
- `packages/daemon/system/secrets/unreadable_test.go`, `packages/daemon/automation/bots/primary_missing_test.go`.
- `packages/daemon/store/damage_lists_test.go`: a damaged row in each list, and the stop of a subagent whose record is damaged.
- `packages/daemon/fleet/cloud/damaged_test.go`, `packages/daemon/agents/prompts/damaged_test.go`, `packages/daemon/automation/bots/studio_damaged_test.go`: a damaged cloud node, prompt and person of the company next to good ones.
- `TestConversationMarkdownShowsDamagedEntries` in `packages/protocol/conversation_markdown_test.go`.
- `packages/daemon/automation/workflows/unread_runs_test.go`.
