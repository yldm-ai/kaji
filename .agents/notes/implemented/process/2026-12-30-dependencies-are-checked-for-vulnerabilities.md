# Agent Note: Dependencies are checked for known vulnerabilities

Status: implemented

## Problem

Nothing told anybody that a dependency had a known vulnerability. `github.com/pkg/sftp` v1.13.11 (GO-2026-7077) and `vite-plus` 1.5.1 (five advisories, the last fixed in 1.12.0) stayed until somebody looked by hand. Tests start only by hand ([2026-12-26-releases-start-by-hand](2026-12-26-releases-start-by-hand.md)), so a check inside `ci.yml` would seldom run.

## Decision

- `.github/workflows/vulnerabilities.yml` runs `make vulnerabilities` every day, and on pull requests that change a `go.mod`, a `pnpm-lock.yaml` or the check itself. It is no test and stops no release.
- The check is OSV-Scanner over all `go.mod` and `pnpm-lock.yaml` files, without call analysis. It builds nothing and must never need a secret, so it covers `apps` with its private modules and runs for forks.
- An advisory that does not apply is listed in `.github/osv-scanner.toml` by its ID, with a reason and an `ignoreUntil` date. A whole package is never ignored, so that a new advisory about it is still reported. The first entries are nine advisories about the Ollama server without a fixed version; the daemon imports only Ollama's client and types.
- `.github/dependabot.yml` proposes minor and patch updates every week, in one group each for Go, npm and GitHub Actions. Major updates of Go modules and npm packages are left to people. Each major update of an action gets a pull request of its own, because the workflows pin actions to commits and nothing else tells that a pin falls behind. `apps/go.mod` is not in it, because Dependabot cannot read the private modules of other organizations.

## Alternatives considered

- **`govulncheck` with call analysis**: it reports only vulnerable functions that the code reaches, so it would need fewer exceptions. On a computer with 15 GB of memory it was killed on `apps/cli` and did not finish `packages/daemon` in 280 seconds, and it cannot load `apps` without the private modules.
- **`govulncheck -scan package`**: it takes seconds, but still reports the Ollama server, has no list of exceptions, and cannot load `apps` either.
- **`pnpm audit` for npm**: it finds the same advisories for `vite-plus`, but needs a second tool, Node and a second list of exceptions.
- **OSV-Scanner 2.4.0**: it reads only the first of the two YAML documents that pnpm 12 writes into `pnpm-lock.yaml`, and so missed `vite-plus`. The version must not go below 2.8.1 without a test of that.
- **Ignore major updates of actions too**: one rule for all three, and fewer pull requests. The pins would fall behind unnoticed, actions have few breaking changes, and no update merges by itself.

## Consequences

- A new advisory shows within a day as a failed run, also when the vulnerable code is never called. Somebody then updates the module or adds an exception with a reason.
- The exceptions run out on 2027-03-31, and the check fails until somebody has looked at them again.
- A Dependabot update of a Go module that `apps` also requires needs the same change in `apps/go.mod` by hand.
- Dependabot pull requests start no tests; whoever merges one runs them. `ci.yml` does not use every action, so an update of the others is first tried by the next run of their workflow.

## Verification

With the `go.mod` and lockfiles of d488b5429 the scanner reports GO-2026-7077 and the five advisories about `vite-plus` 1.5.1. With those of this change it reports nothing.
