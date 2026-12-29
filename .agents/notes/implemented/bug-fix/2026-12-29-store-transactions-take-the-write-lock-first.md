# Agent Note: Transactions of the store take the write lock first

Status: implemented

## Problem

The daemon keeps one connection for writing, so its own transactions never meet. The settings of agents open a second one for a moment, to seal their secrets, and the CLI does so from its own process. SQLite starts a transaction as a reader and takes the write lock at its first write. When another connection has written in between, that first write fails at once with "database is locked", and `busy_timeout` does not apply, because waiting cannot help a transaction that has read an older state.

## Decision

- The writing connection begins every transaction with the write lock (`_txlock=immediate`, and `BEGIN IMMEDIATE` for the prepared statement of the timeline). A transaction then waits up to five seconds for the other connection, as single statements already do.
- The database is named to the driver as a URL for writing too, as it already was for reading.

## Alternatives considered

- **Try a failed transaction again**: each of the 39 places would need it, and what a transaction read before would have to be read again.
- **One connection for the settings and the sessions**: the settings are read before the store is open, and the CLI is a process of its own.

## Consequences

- A transaction that turns out to have nothing to write holds the lock for that moment. All transactions of the store are there to write; reading has its own connections, which nothing here holds up.

## Verification

- `TestTransactionsWaitForAnotherConnection` has a second connection hold the write lock while the store changes a rate: the change waits, and succeeds once the other one commits. Without the decision it fails at once. An earlier version of the test had the second connection write in a loop without a pause. SQLite keeps no queue for the lock, and a waiting connection only looks again every 100 ms, so on a busy computer it missed every gap for five seconds. The settings and the CLI open their connection for a few writes and close it again.
