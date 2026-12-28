# Agent Note: The check of a path reads it as the handler does

Status: implemented

## Problem

A device or client that may only read is held inside the registered workspaces by `checkReadPaths` (`packages/daemon/server/read_paths.go`), which decodes the paths of a request before its handler does. Since #433 this check has a decoder of its own for flat requests. It kept bytes that are no UTF-8 as they are, while `encoding/json`, which the handlers use, puts the replacement character U+FFFD in their place. For a path such as `\xff/secret.txt` the check therefore looked at an entry that does not exist, which counts as inside the workspace, and the handler opened the entry named U+FFFD. Where a workspace holds a link of that name to a folder outside, for example from a cloned repository, the read-only client could read through it.

## Decision

`decodeRequestPaths` leaves a value that is no valid UTF-8 to `encoding/json`, as it does already with escapes and with field names outside ASCII. Both then see the same path.

## Alternatives considered

- **Refuse such requests**: a file name that is no UTF-8 is legal on Linux, and the handler already answers for it.
- **Drop the check's own decoder**: it saves time on every request of a read-only client, and the difference is this small.

## Consequences

- Requests with valid text take the same way as before.

## Verification

- `TestReadPathsWithBrokenText` in `packages/daemon/server/read_paths_test.go`, which fails without the change.
