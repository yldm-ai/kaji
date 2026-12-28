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

- `TestTransactionsWaitForAnotherConnection` writes secrets over a second connection while the store changes a rate. Without the change it fails within the first 300 transactions.
