# Agent Note: Removed computers stay gone

Status: implemented

## Problem

The speed work of December put a shortcut in front of data that must not go astray.

`LinkManager.Resolve` finds a saved computer in an index instead of the store. Every reader of the list wrote the index afterwards, without an order between them. A `Sync` that had read the list before a computer was removed could therefore write its index after the `Sync` of the removal. The removed computer was found again by name, and a request could be sent there with the credential that was saved for it. The links had the same gap, older than the index: a `Sync` that was busy during a removal started the link of the removed computer again. Both lasted until the next change of the list.

## Decision

Reading the saved computers and storing the index happens under one lock, `indexing`, in `refreshIndex`. `Sync` lets the links follow the list under a second one, `syncing`, so an older list never comes last. Links are stopped and listeners told outside of both.

## Alternatives considered

- Count the changes of the store and drop an index with an old number. The store would need a counter for one caller, and the links would still need an order.

## Consequences

- Two `Sync` calls at the same time wait for each other. Each only reads the store and starts goroutines, so this is short.

## Verification

- `TestSyncDoesNotBringBackARemovedHost` and `TestARemovedHostIsNotFound`, each run without the fix, where it fails, and with it.
