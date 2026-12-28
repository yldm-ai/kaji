# Agent Note: Removed computers stay gone, and a push holds only its own token

Status: implemented

## Problem

The speed work of December put two shortcuts in front of data that must not go astray.

`LinkManager.Resolve` finds a saved computer in an index instead of the store. Every reader of the list wrote the index afterwards, without an order between them. A `Sync` that had read the list before a computer was removed could therefore write its index after the `Sync` of the removal. The removed computer was found again by name, and a request could be sent there with the credential that was saved for it. The links had the same gap, older than the index: a `Sync` that was busy during a removal started the link of the removed computer again. Both lasted until the next change of the list.

`Manager.sendPush` gave each worker one buffer and one reader for all its pushes. `http.Client.Do` returns as soon as an answer is there, also when the request is still being sent. A webhook that answers early could then receive the rest of its push from the buffer of the next one, with the token of another device. The rewritten request also had no `GetBody`, so a push over a connection that the server had just closed was lost, which `http.NewRequest` had prevented.

## Decision

Reading the saved computers and storing the index happens under one lock, `indexing`, in `refreshIndex`. `Sync` lets the links follow the list under a second one, `syncing`, so an older list never comes last. Links are stopped and listeners told outside of both.

Every push has its own body and reader, and the request can be repeated.

## Alternatives considered

- Count the changes of the store and drop an index with an old number. The store would need a counter for one caller, and the links would still need an order.
- Wait for the end of the request before the buffer is used again. `net/http` does not say when that is.

## Consequences

- Two `Sync` calls at the same time wait for each other. Each only reads the store and starts goroutines, so this is short.
- A push allocates its body again. Its size is that of one notification.

## Verification

- `TestSyncDoesNotBringBackARemovedHost`, `TestARemovedHostIsNotFound` and `TestAPushHoldsOnlyItsOwnDevice`, each run without the fix, where it fails, and with it.
