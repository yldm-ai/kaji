# Agent Note: Dependencies are checked for known vulnerabilities

Status: implemented

## Problem

Nothing told anybody that a dependency had a known vulnerability. `github.com/pkg/sftp` v1.13.11 (GO-2026-7077) and `vite-plus` 1.5.1 (five advisories, the last fixed in 1.12.0) stayed until somebody looked by hand. Tests start only by hand ([2026-12-26-releases-start-by-hand](2026-12-26-releases-start-by-hand.md)), so a check inside `ci.yml` would seldom run.

Many maintainers publish an advisory only in the repository of the package (`GET /repos/{owner}/{repo}/security-advisories`). OSV and GitHub's global database get it late or never, so a scan of OSV alone says nothing about it. On 2027-01-02 this was true of 42 advisories about versions that Kaji used.

## Decision

- `.github/workflows/vulnerabilities.yml` runs `make vulnerabilities` every day and by hand. Since 2027-01-02 pull requests do not start it, as they [start no workflow](2026-12-26-releases-start-by-hand.md); whoever changes a `go.mod` or a `pnpm-lock.yaml` runs the command. It is no test and stops no release.
- The check is OSV-Scanner over all `go.mod` and `pnpm-lock.yaml` files, without call analysis. It builds nothing and must never need a secret, so it covers `apps` with its private modules.
- An advisory that does not apply is listed in `.github/osv-scanner.toml` by its ID, with a reason and an `ignoreUntil` date. A whole package is never ignored, so that a new advisory about it is still reported. The first entries are nine advisories about the Ollama server without a fixed version; the daemon imports only Ollama's client and types.
- A second job, `make advisories`, asks the repositories themselves. It runs every day and by hand. It has the workflow's own token with `contents: read` and no secret.
- `.github/dependabot.yml` proposes minor and patch updates every week, in one group each for npm and GitHub Actions. Major updates of npm packages are left to people. Each major update of an action gets a pull request of its own, because the workflows pin actions to commits and nothing else tells that a pin falls behind.
- Go modules have no entry there since 2027-01-02. Dependabot runs `go get` with the `go.work` of the root, which contains `./apps`, so it also has to read the private modules `nsgo-voice` and `nsgo-office`, and it cannot. Minor and patch updates of Go modules are listed for the maintainers every Monday and made by hand, for all modules at once. A major update stays a decision of its own.
- Dependabot alerts and Dependabot security updates stay on in the settings of the repository. They do not replace the two daily checks, which cover all Go modules.

### Advisories of the repositories

`apps/tools/advisories` is a module of its own with `golang.org/x/mod` as its only dependency, so it runs without the private modules. It takes the packages from OSV-Scanner, finds the GitHub repository of each, gets the published advisories, and writes them as a local OSV database, which OSV-Scanner then reads with `--offline`. Comparing versions, exceptions and their dates stay with OSV-Scanner, and both jobs share `.github/osv-scanner.toml`.

- An advisory that OSV has is left out, because its ranges there are reviewed. So is a withdrawn one.
- The affected versions are free text. What the parser does not understand completely must count as affected and is listed for a person; it never passes as safe.
- A Go advisory about another major version of a module is compared with the version in use. One about a path below the module counts unless the Go proxy knows that path as a module of its own. The proxy is asked only about advisories that match, since asking about all of them (`aws-sdk-go-v2/service/*`) is slow. One about the module above, or with an incomplete name, is listed for a person. In npm another name is another package.
- A request that still fails after five tries fails the job. Only a 404 is an answer: a repository that is gone is listed.
- Modules of `nsgo-dev`, `oneo-dev` and `yldm-ai` are left out, and this job names them to no service.

## Alternatives considered

- **Grype for the advisories of the repositories**: its database builder vunnel reads them since November 2026, and a maintained tool would be better than our own. By default it reads only `ruby/ruby`, so we would have to build and host a database with a list of some 460 repositories.
- **Compare the versions in our program too**: one run of OSV-Scanner less. It would need a second implementation of ranges, exceptions and their dates.
- **Run `make advisories` on pull requests**: a new dependency would be checked before it is merged. Each run takes about 470 requests of the 1,000 that the workflow's token has in an hour, and an unreviewed advisory about something else would stop the pull request.

- **`govulncheck` with call analysis**: it reports only vulnerable functions that the code reaches, so it would need fewer exceptions. On a computer with 15 GB of memory it was killed on `apps/cli` and did not finish `packages/daemon` in 280 seconds, and it cannot load `apps` without the private modules.
- **`govulncheck -scan package`**: it takes seconds, but still reports the Ollama server, has no list of exceptions, and cannot load `apps` either.
- **`pnpm audit` for npm**: it finds the same advisories for `vite-plus`, but needs a second tool, Node and a second list of exceptions.
- **OSV-Scanner 2.4.0**: it reads only the first of the two YAML documents that pnpm 12 writes into `pnpm-lock.yaml`, and so missed `vite-plus`. The version must not go below 2.8.1 without a test of that.
- **Ignore major updates of actions too**: one rule for npm and actions, and fewer pull requests. The pins would fall behind unnoticed, actions have few breaking changes, and no update merges by itself.
- **A read-only token for Dependabot**: with access to the two private modules it could resolve the workspace and propose Go updates again. It would be one more secret to keep and renew, with access to private code of other organizations. It was turned down, and no token is created.
- **Keep the entry for the modules outside `apps`**: leaving `apps` out of `directories` does not leave it out of `go.work`. Runs 52708401443, 52708407849 and 53111331363 failed with `git_dependencies_not_reachable`. The last one logged 93 errors and still opened #2460, with three updates of `packages/daemon` only.
- **Let Dependabot run with `GOWORK=off`**: the same `go get` works that way, but no option of Dependabot for it was found.

## Consequences

- A new advisory shows within a day as a failed run, also when the vulnerable code is never called. Somebody then updates the module or adds an exception with a reason.
- The exceptions run out on 2027-03-31, and the check fails until somebody has looked at them again.
- The daily run is red until every advisory it reports has an update or an exception with a reason. Advisories of repositories are not reviewed, so some of them will be wrong.
- Packages without a known GitHub repository, such as `golang.org/x` and `modernc.org`, are not covered by `make advisories`. It lists them every time.
- When an advisory names only a lower bound, the lowest patched version above it ends the range. An advisory with patches for several release lines can then miss the later lines.
- Dependabot proposes no version updates of Go modules, so they fall behind when nobody works through the Monday list. In return there is no weekly run that fails and no pull request with a part of the updates, and an update by hand reaches all modules together, `apps` included.
- A Dependabot security update of a Go module may fail for the same reason; this was not tried. GitHub documents that security updates need no `dependabot.yml`, but not what they do for an ecosystem that an existing file leaves out. The daily checks report a vulnerable Go module in any case, and somebody then updates it by hand.
- Dependabot pull requests start no tests; whoever merges one runs them. `ci.yml` does not use every action, so an update of the others is first tried by the next run of their workflow.

## Verification

With the `go.mod` and lockfiles of d488b5429 the scanner reports GO-2026-7077 and the five advisories about `vite-plus` 1.5.1. With those of this change it reports nothing.

With the dependency files of f769be5fb9 the job of the workflow reports 42 advisories and two for a person, about `moby/moby` and `prettier`. It finds 444 advisories in 465 repositories with 1,053 requests and takes two minutes. The workflow's own token reads the advisories of other public repositories. GHSA-mp3f-9hf2-3vrm names two major versions of `html-to-markdown`, neither with v2.6.0, and is not reported. An exception in `.github/osv-scanner.toml` hides an advisory, and one with a date in the past does not. The tests of `apps/tools/advisories` use no network.
