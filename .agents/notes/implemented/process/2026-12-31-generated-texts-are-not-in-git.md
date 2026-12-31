# Agent Note: The generated functions of the texts are not in Git

Status: implemented

## Problem

`apps/internal/locales/catalog_gen.go` has a function for each text of the clients, 4 MB in all. NSGo writes it from the YAML catalogs beside it. It was committed, as NSGo recommends, so that plain `go build` needs no tool. Every new text changed it, so two pull requests with texts conflicted in a file that nobody writes by hand, and each conflict was solved by generating it again (#1851).

## Decision

- **The file is in `.gitignore`, and whoever compiles the clients writes it first.** `nsgo dev`, `build` and `test` do so by themselves. For plain `go` commands there is `make catalog`, which `make test` and `make check` run, as do `test-clients.sh`, `clients.yml` and `devrelease.Store.Pack` (`kaji lab pack`).
- **NSGo is always given a client, never the directory of the catalogs.** `nsgo i18n apps/internal/locales` succeeds too when the file is missing, but leaves out `i18n.SetApp(Catalog)`: NSGo knows only from the `nsgo.yaml` of a client that the catalog is that of an app. Every client names the same directory, so it does not matter which one is given.
- **`locales.go` refers to `Catalog`.** Without the file, Go then stops at one line whose comment says what to run, and not at hundreds of undefined functions. It also keeps the directory a Go package, so that `go list` works in a new checkout.

## Alternatives considered

- **Keep it in Git with a merge driver or `merge=union`**: plain Go commands would go on working in a new checkout. GitHub does not run merge drivers, so pull requests would conflict there as before, and a union can join lines into code that does not compile.
- **A file per language or per part of the app**: conflicts would be rarer, but NSGo writes one file per directory, and texts added next to each other would still conflict.
- **A job that writes the file on `main` after each merge**: pull requests would be free of it, but a branch would not compile until its author generates the file, and `main` would get a commit of a robot after each merge.

## Consequences

- Texts conflict only where two people change the same lines of a YAML catalog.
- Someone who runs plain `go` commands on the clients has to run `make catalog` once in a new checkout, and again after the texts change. An old file does not say that it is old: a new text is then undefined, and a changed one shows its former words. It takes about a second once NSGo is compiled.
- Git deletes the file from a checkout that updates across this change, so `make catalog` is needed there as well.
- A build of `kaji lab` from before this change cannot pack later commits.
- The backend and the CLI do not use the catalog, so their builds and releases stay as they are.

## Verification

From a checkout without the file, `nsgo i18n apps/ade`, `nsgo i18n apps/companion`, `make catalog` and `nsgo build -target web apps/ade` each write exactly the file that was committed last. `go vet ./apps/...` passes after `make catalog`.
