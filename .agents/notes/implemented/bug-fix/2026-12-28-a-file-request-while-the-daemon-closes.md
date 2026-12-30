# Agent Note: A file request while the daemon closes

Status: implemented

## Problem

A request to observe a file that ran while the daemon closed ended the whole process with a nil pointer. `files.Service.Close` used up the `sync.Once` that creates the observer without creating one, so `Service.Observer` returned nil from then on, and `Observer.Subscribe` locked a mutex of a nil observer. It only happened when no file had been observed before. The daemon then ended in the middle of `Daemon.Close`, before it closed its plugins, reviews and database. A test run of the state package on a busy machine stopped this way.

## Decision

`Service.Close` (`packages/daemon/workspace/files/files.go`) puts a closed observer in the place of the missing one. A late request then gets the answer it gets from an observer that was in use, "file observer closed".

## Alternatives considered

- **Check for nil in the request's handler**: the next caller of `Observer` would have to know it too.
- **Wait in `Daemon.Close` for running requests**: a request can wait for a long command, and closing would hang on it.

## Consequences

- None for a daemon that runs.

## Verification

- `TestClosedServiceObservesNothing` in `packages/daemon/workspace/files/version_test.go`.
- `TestFileRequestWhileClosing` in `packages/daemon/server/file_observation_test.go`; without the change it ends with the same nil pointer.
