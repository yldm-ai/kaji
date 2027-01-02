# Agent Note: The task board is a view of the task ledger

Status: implemented

## Problem

The [task ledger](../architecture/2026-12-26-task-ledger.md) says what became of each task, but not where it stands for the person who gave it out: whether it is only noted, is to be done next, or waits to be accepted. A merged or rolled out change looked finished although nobody had checked it. Tasks that no session works on yet had no place at all.

## Decision

- **The board is part of the record.** `protocol.TaskRecord` has a `Card` with the column, the order, priority (`urgent`, `high`, `medium`, `low`), labels, assignee, due time, board-written failure reason, the words of a person, links and evidence, in the same row of `task_records`. `task.board` sorts the records of the whole fleet into Backlog, To Do, Doing, In Review and Done, supports filtering by host, priority, label, assignee and overdue status, and counts overdue tasks alongside attention items.
- **A task without a session is a record with the status `planned`.** `task.link`, `kaji run --task` and the key of a dispatch let a session take it over under the same ID.
- **The session moves its card**: it goes to Doing while it works or waits, and to In Review when it ended, also when it failed or was archived in the middle. Doing would otherwise fill up with work that nobody does. A task that failed before it had a session stays in To Do. A merge also means In Review, but only once nothing works on the task: a session often goes on after its first merge, with the next change or a question, and stays in Doing until it ends. A task that was rejected stays in To Do until a session works on it again, and one that somebody edited or moved after it ended stays where they put it. Tasks that an older version or a lost host left in Doing leave Doing on read and on startup, unless somebody put them there after they ended.
- **Nothing automatic enters or leaves Done.** Done takes an acceptance, and an acceptance takes evidence: a text or a web address. The daemon refuses the move without it and validates the move before mutating the record, so failed updates never leave partial edits. Evidence from before the last rejection does not count (and is marked as before rejection in the CLI and apps), also once the task is accepted again: the acceptance keeps the time of the rejection it takes the place of. When the card is taken out of Done, the acceptance ends and the card keeps that time (`rejectedAt`). The old evidence is marked and not deleted, because copies of a record are merged with the evidence of both, which would bring it back. A rejected task is back in To Do. Both the desktop and phone editors support accepting and rejecting tasks and display the latest acceptance outcome.
- **Evidence that comes late completes an acceptance.** A task accepted without evidence waits in In Review and goes to Done with the first evidence added there; otherwise somebody would have to accept it twice.
- **Urgent tasks come first in every column but Done**, and by the order of the cards within a priority. One without a priority stands with the medium ones. Done keeps what was accepted last on top.
- **A failure always says why**, in up to 1,000 characters, because the cause often stands at the end of an error. A session that gives no reason is recorded with that fact.
- **An edit that a host drops is an error.** A daemon from before these fields answers an edit as if it had worked, so the one that sent it compares the card that comes back.
- **Failed, blocked and needs input are not columns.** They are said on the card in words and counted over the board, because such a task still stands somewhere. A person can also record or override a task's failure reason on `Card.FailureReason`, which surfaces as failed attention until cleared or accepted; session failure errors are preserved even when `session.failed` arrives ahead of `session.state` in the same ledger batch.
- **What a session left open is not blocked.** Nobody can answer a session that ended, so its card says what was left open and is not counted. What a person wrote as the reason still counts. An empty `--blocked` clears both.
- **An accepted task needs somebody again when its session goes on** and then fails or waits. The card stays in Done and says so. The record has the time of its status (`statusAt`) to tell this from what was known at the acceptance; records from before that field do not.
- **What runs is on the board from the start.** On an update the daemon gives a card to every record that has not ended. Those that ended before stay in the ledger only.
- **Archived conversations leave the board** unless a person wrote on the card or checked the task, or it has a key or a pull request. A check counts like an edit: a rejected task is still to be done, and would otherwise vanish from To Do with its session.
- **Work that was given out and did not get done stays** when its session is archived, its host is lost or the clock puts it away: it failed without a merge, or something still stopped it. Given out means by the command line, a session, a board card or an agent over MCP. Otherwise nobody learns that it has to be started again. It leaves with an acceptance or a move off the board.
- **`tasks archive` takes the card off the board**, also of a task that is archived already, because that is what somebody who types it wants. What is done stays in Done. Moving an archived task without a session to Backlog or To Do plans it again. The clock does not archive what a person wrote, checked or registered under a key.
- **The sessions of a canary are not work.** They carry the dispatcher `canary` and stay off the board, like the runs of a schedule or an arena.
- **A board that is not whole says so.** Only the control computer reads the records of all hosts, and the others ask it. While it does not answer, they show their own tasks and name the control computer and every other host as unread, since a board with one host on it looks like a quiet fleet. A daemon that reaches the control computer, but is not reached by it, gets a board without its own tasks, so it adds itself to the unread hosts of the answer.
- **An edit is written where the record belongs**, as an acceptance is. The host that gave the task out and the one that runs it can both have a card; the one edited last counts for card fields while evidence lists from both copies are merged without dropping entries. When a host is offline after a task has already ended, the control computer records the edit or the check on its copy. When the host reconnects, the newer words, the newer acceptance and the place that it gave the card are kept, each by its own time. Its column follows the host again once a session works on the task, except out of Done. Putting away such a task waits for the host, as its status comes from there with every copy. An edit sends only the fields it names, and the others too only when another record of the task was edited later than the one that is changed: the copy of a record is up to a second behind, and its fields would undo what was just written on the host.
- **The digest has the board** (`digest.board`): the counts, the overdue count, and the tasks that need somebody by title and reason, without what a person wrote on them. The digest is news when the board changed.
- **Copies outside Kaji read an export** (`task.export`, `kaji tasks export`): the whole board in the format `kaji.tasks/v1`, with a revision that says whether anything changed. It is a type of its own, so `TaskRecord` can go on changing with the clients. Additive fields (`priority`, `labels`, `assignee`, `due_at`, `failure_reason`, `question`) stay always-present in `kaji.tasks/v1`. It goes one way: Kaji keeps the board, and another program changes it only through the same commands as everybody.
- **A link to the [control pages](2026-12-26-control-pages-on-the-network.md) reads the export too**, at `/tasks.json`. An invitation is used up by its first connection and a link opens no socket, so a program without Kaji had no lasting way to the board. It has the question, the reason and the failure reason of a task, because a board elsewhere that says only "needs input" is of no use to whoever should answer. Known forms of credentials are masked in them. Commands that wait for a permission, notes and texts of evidence stay off the network, as on the pages. It answers only on the control computer, because a part of the board would look like the whole.

## Alternatives considered

- **Use the Kanban boards of a project**: they exist. Their cards start sessions in one project on one host, and have no place for work that came in another way. Their sessions are tasks, so they are on this board too.
- **A table of its own for the board**: simpler to write. It would have to follow the sessions, hosts and pull requests a second time, and would disagree with the ledger after a lost link.
- **Move a merged task to Done**: saves a step. It is what made unchecked work look finished.
- **Keep failed tasks in Doing**: it was so at first, because a retry goes on there. The column then no longer said what is being worked on, and a retry moves the card back by itself.
- **Columns for blocked and failed**: visible at once, but a task would lose the place it returns to.
- **Let other programs read `task.board`**: nothing to add. It leaves out tasks of a long column, which a copy would take for removed, and its fields are those of a record that changes with the app.
- **Mark the card as edited by a check**: one rule for everything that keeps a card. Where the host that gave the task out and the one that runs it both have a card, the one edited last has the word on title and description, so an acceptance on the other would empty them.
- **Keep every archived task until it is accepted**: nothing could be missed. Conversations would fill In Review, and nobody accepts those.
- **Know a canary by its title**: it would cover the records that are there. Anything else with that title would vanish too, and the old ones can be taken off once.
- **Push the board to an address**: works from behind a NAT. Each receiver has its own API and credential, which Kaji would have to know, and a missed push leaves the copy wrong.
- **Send each change to a copy instead of the whole board**: less to send. A copy that missed one would be wrong until somebody noticed; the whole board repairs itself with the next read.
- **Keep the reasons out of `/tasks.json`**: it was so at first, for the reason that the pages show none. Every card that waited for an answer was then empty in the copy. A link is read-only, expires and can be revoked.

## Consequences

- A host whose daemon is older than the board has its tasks on it in the column of their status. They cannot be edited until it is updated.
- A column sends at most 200 tasks and says how many more there are.
- A client gets `task.changed` from the daemon it reads the board from. Clients read it again every 30 seconds too, for changes that daemon learns later.
- Kaji Desktop and the phone app show the board. Kaji Studio does not have a place for it.
- Links made before the reasons were added read them too.
- The export is one message of at most 16 MB, enough for more than ten thousand tasks. Beyond that it fails instead of leaving some out, and needs pages.
- There is no MCP tool for the board: agents use `kaji tasks`.

## Verification

`task_board_test.go` in `packages/protocol` checks the moves and what stays on the board, and the one in `packages/daemon/server` a task through all columns past a restart, records from before the board, a task that a session on another host takes over, and the digest. `TestTaskExportFormat` holds the export to its exact text. `TestCLITaskBoard` covers the commands, `TestKajiDesktopTaskBoard` and `TestKajiMobileTaskBoard` both views, each with Done refused without evidence.
